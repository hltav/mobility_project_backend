package gtfsstudio

import (
	"cmp"
	"context"
	"crypto/subtle"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"mobility_processor/internal/gtfs"
	"mobility_processor/internal/gtfs/parser"
	"mobility_processor/internal/normalizer"
)

var actorID = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
var hashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (s *Service) submit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Plan  Input  `json:"plan"`
		Hash  string `json:"plan_hash"`
		Actor string `json:"actor"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !actorID.MatchString(req.Actor) || !hashPattern.MatchString(req.Hash) {
		failure(w, invalidPlan)
		return
	}
	if s.sourceDir == "" {
		respond(w, 503, map[string]any{"error": "gtfs_source_directory_required"})
		return
	}
	p, err := s.simulate(r.Context(), req.Plan)
	if err != nil {
		failure(w, err)
		return
	}
	if subtle.ConstantTimeCompare([]byte(p.Hash), []byte(req.Hash)) != 1 {
		respond(w, 409, map[string]any{"error": "gtfs_plan_changed"})
		return
	}
	conn, err := s.db.Conn(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	var locked bool
	if err = conn.QueryRowContext(r.Context(), "SELECT pg_try_advisory_lock(467983901)").Scan(&locked); err != nil {
		_ = conn.Close()
		failure(w, err)
		return
	}
	if !locked {
		_ = conn.Close()
		var id int64
		var state string
		err = s.db.QueryRowContext(r.Context(), "SELECT id,state FROM ingest.gtfs_studio_jobs WHERE plan_hash=$1 AND state IN ('running','succeeded')", req.Hash).Scan(&id, &state)
		if err == nil {
			status := http.StatusAccepted
			if state == "succeeded" {
				status = http.StatusOK
			}
			respond(w, status, map[string]any{"data": map[string]any{"id": id, "state": state}})
			return
		}
		if !errors.Is(err, sql.ErrNoRows) {
			failure(w, err)
			return
		}
		respond(w, 409, map[string]any{"error": "gtfs_normalization_in_progress"})
		return
	}
	owns := true
	defer func() {
		if owns {
			release(conn)
		}
	}()
	var id int64
	var state string
	err = conn.QueryRowContext(r.Context(), "SELECT id,state FROM ingest.gtfs_studio_jobs WHERE plan_hash=$1", req.Hash).Scan(&id, &state)
	if err == nil && state == "succeeded" {
		respond(w, 200, map[string]any{"data": map[string]any{"id": id, "state": state}})
		return
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		failure(w, err)
		return
	}
	payload, err := json.Marshal(p.Plan)
	if err != nil {
		failure(w, err)
		return
	}
	if _, err = conn.ExecContext(r.Context(), `UPDATE ingest.gtfs_studio_jobs SET state='failed',finished_at=now(),
  error_code='worker_interrupted' WHERE state='running'`); err != nil {
		failure(w, err)
		return
	}
	id, err = startAttempt(r.Context(), conn, req.Hash, req.Actor, string(payload))
	if err != nil {
		failure(w, err)
		return
	}
	owns = false
	go s.run(conn, id, p, req.Actor)
	respond(w, 202, map[string]any{"data": map[string]any{"id": id, "state": "running"}})
}

type jobQueries interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func startAttempt(ctx context.Context, db jobQueries, hash, actor, payload string) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, `INSERT INTO ingest.gtfs_studio_jobs AS j(plan_hash,actor,plan,state)
 VALUES($1,$2,$3::jsonb,'running')
 ON CONFLICT(plan_hash) DO UPDATE SET actor=excluded.actor,state='running',error_code=NULL,finished_at=NULL,
 attempts=j.attempts+1,started_at=clock_timestamp(),
 failure_history=j.failure_history || jsonb_build_array(jsonb_build_object(
  'attempt',j.attempts,'actor',j.actor,'error_code',j.error_code,'started_at',j.started_at,'finished_at',j.finished_at))
 WHERE j.state='failed' RETURNING id`, hash, actor, payload).Scan(&id)
	return id, err
}

func release(conn *sql.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_unlock(467983901)"); err != nil {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	}
	_ = conn.Close()
}

func (s *Service) run(conn *sql.Conn, id int64, p preview, actor string) {
	defer release(conn)
	ctx, cancel := context.WithTimeout(s.ctx, 45*time.Minute)
	defer cancel()
	feed, patterns, code, err := s.persist(ctx, conn, p, actor)
	finish, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if err != nil {
		log.Printf("[gtfs studio] job %d failed: %v", id, err)
		if _, err = conn.ExecContext(finish, `UPDATE ingest.gtfs_studio_jobs SET state='failed',
   error_code=$2,finished_at=now() WHERE id=$1`, id, code); err != nil {
			log.Printf("[gtfs studio] cannot record failure for job %d: %v", id, err)
		}
		return
	}
	if _, err = conn.ExecContext(finish, `UPDATE ingest.gtfs_studio_jobs SET state='succeeded',feed_version_id=$2,
  patterns=$3::jsonb,finished_at=now() WHERE id=$1`, id, feed, string(patterns)); err != nil {
		log.Printf("[gtfs studio] cannot record result for job %d: %v", id, err)
	}
}

func (s *Service) persist(ctx context.Context, conn *sql.Conn, p preview, actor string) (int64, []byte, string, error) {
	fresh, err := s.simulate(ctx, p.Plan)
	if err != nil {
		return 0, nil, "invalid_normalization_plan", fmt.Errorf("revalidate plan: %w", err)
	}
	if fresh.Hash != p.Hash {
		return 0, nil, "invalid_normalization_plan", errors.New("plan changed during execution")
	}
	opt := parser.PrepareOptions{MaxRows: 20000000, ChunkRows: 25000, MaxGroupRows: 100000}
	sourceOpt := opt
	sourceOpt.ExpectedChecksum = fresh.config.Checksum
	source, err := parser.Prepare(ctx, s.sourceDir, sourceOpt)
	if errors.Is(err, parser.ErrChecksumMismatch) {
		return 0, nil, "source_checksum_mismatch", err
	}
	if err != nil {
		return 0, nil, "source_validation_failed", err
	}
	defer source.Close()
	rules, err := cumulativeRules(ctx, conn, fresh.config)
	if errors.Is(err, parser.ErrChecksumMismatch) {
		return 0, nil, "source_checksum_mismatch", err
	}
	if err != nil {
		return 0, nil, "invalid_normalization_plan", err
	}
	fresh.config.Rules = rules
	dir, err := os.MkdirTemp("", "gtfs-studio-")
	if err != nil {
		return 0, nil, "normalization_failed", err
	}
	defer os.RemoveAll(dir)
	output := filepath.Join(dir, "derived")
	plan, err := normalizer.Plan(ctx, source, fresh.config)
	if err != nil {
		return 0, nil, "invalid_normalization_plan", err
	}
	if err = normalizer.Emit(ctx, s.sourceDir, output, opt, fresh.config, plan); err != nil {
		if errors.Is(err, parser.ErrChecksumMismatch) {
			return 0, nil, "source_checksum_mismatch", err
		}
		return 0, nil, "normalization_failed", err
	}
	manifest, err := gtfs.LoadDerivations(filepath.Join(output, "manifest.json"))
	if err != nil {
		return 0, nil, "normalization_failed", err
	}
	result, err := gtfs.NewImporter(s.db).RunStream(ctx, filepath.Join(output, "gtfs"), gtfs.StreamOptions{
		Options: gtfs.Options{MaxRows: opt.MaxRows}, ChunkRows: opt.ChunkRows, BatchRows: 1000, Derivations: manifest,
		Resume: true, Actor: "gtfs-studio-user:" + actor, RecoveryReason: "Retry experimental normalization",
	})
	if err != nil {
		return 0, nil, "import_failed", err
	}
	var patterns []byte
	err = conn.QueryRowContext(ctx, `SELECT jsonb_agg(jsonb_build_object('pattern_id',pattern_id,'feed_version_id',feed_version_id,
  'derived_pattern_code',derived_pattern_code,'parent_pattern_id',parent_pattern_id,'operational_line_id',line_id,
  'stop_count',jsonb_array_length(stops)) ORDER BY derived_pattern_code)
  FROM gtfs.derived_pattern_preview WHERE feed_version_id=$1 AND parent_pattern_id=$2
  HAVING count(*)=$3`, result.FeedVersionID, p.Plan.Parent, len(p.Plan.Segments)).Scan(&patterns)
	if err != nil {
		return 0, nil, "persistence_failed", err
	}
	if err := prepareFeedGeometry(
		ctx,
		conn,
		result.FeedVersionID,
	); err != nil {
		return 0, nil, "geometry_preparation_failed", err
	}
	return result.FeedVersionID, patterns, "", nil
}

// Reapply previously persisted experimental rules from the immutable original.
// Identical partitions share one rule; divergent partitions require review.
func cumulativeRules(ctx context.Context, conn *sql.Conn, c normalizer.Config) ([]normalizer.Rule, error) {
	rows, err := conn.QueryContext(ctx, `SELECT m.manifest->'configuration'
 FROM ingest.derivation_manifests m JOIN ingest.feed_versions v ON v.id=m.feed_version_id AND v.state='ready'
 WHERE m.source_feed_version_id=$1 ORDER BY m.feed_version_id`, c.Feed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var existing []normalizer.Config
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var previous normalizer.Config
		if err = json.Unmarshal(raw, &previous); err != nil {
			return nil, err
		}
		existing = append(existing, previous)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return mergeRules(c, existing)
}

func mergeRules(c normalizer.Config, existing []normalizer.Config) ([]normalizer.Rule, error) {
	byParent := map[int64]normalizer.Rule{}
	lineParents := map[int64]int64{}
	add := func(r normalizer.Rule) error {
		if prior, ok := byParent[r.Parent]; ok {
			if prior.Route != r.Route || prior.Shape != r.Shape || !slices.Equal(prior.Segments, r.Segments) {
				return fmt.Errorf("divergent existing rule for parent %d", r.Parent)
			}
			return nil
		}
		for _, segment := range r.Segments {
			if old, ok := lineParents[segment.Line]; ok && old != r.Parent {
				return fmt.Errorf("competing derived parents for operational line %d", segment.Line)
			}
			lineParents[segment.Line] = r.Parent
		}
		byParent[r.Parent] = r
		return nil
	}
	for _, previous := range existing {
		if !previous.Experimental || previous.Feed != c.Feed || len(previous.Rules) == 0 {
			return nil, errors.New("previous derivation has incompatible source identity")
		}
		if previous.Checksum != c.Checksum {
			return nil, fmt.Errorf("previous derivation has a different source checksum: %w", parser.ErrChecksumMismatch)
		}
		for _, r := range previous.Rules {
			if err := add(r); err != nil {
				return nil, err
			}
		}
	}
	for _, r := range c.Rules {
		if err := add(r); err != nil {
			return nil, err
		}
	}
	result := make([]normalizer.Rule, 0, len(byParent))
	for _, r := range byParent {
		result = append(result, r)
	}
	slices.SortFunc(result, func(a, b normalizer.Rule) int { return cmp.Compare(a.Parent, b.Parent) })
	return result, nil
}
