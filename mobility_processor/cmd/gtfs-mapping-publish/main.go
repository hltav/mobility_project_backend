package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mobility_processor/internal/database"
)

type options struct {
	dir, ids, actor, reason, output, rollback, expected string
	feed                                                int64
	limit                                               int
	apply                                               bool
}

type plan struct {
	Database string            `json:"database"`
	Feed     int64             `json:"feed_version_id"`
	Evidence map[string]string `json:"evidence_sha256"`
	Batch    []decision        `json:"batch"`
	// Omit only when verifying manifests created before selection was recorded.
	Selection *selection `json:"selection,omitempty"`
}

type selection struct {
	LineIDs []int64 `json:"line_ids"`
	Limit   int     `json:"limit"`
}

func selectionFor(ids map[int64]bool, limit int) *selection {
	lines := make([]int64, 0, len(ids))
	for id := range ids {
		lines = append(lines, id)
	}
	slices.Sort(lines)
	return &selection{LineIDs: lines, Limit: limit}
}

func digest(p plan) string {
	data, _ := json.Marshal(p) // only scalar fields, slices and string maps
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func main() {
	var o options
	flag.StringVar(&o.dir, "evidence-dir", "", "directory containing the four OPE-39 evidence files and SHA256SUMS")
	flag.Int64Var(&o.feed, "feed-version", 0, "explicit feed version")
	flag.StringVar(&o.ids, "line-ids", "", "comma-separated internal IDs; required for publication")
	flag.IntVar(&o.limit, "limit", 20, "maximum insertions per batch (up to 100)")
	flag.BoolVar(&o.apply, "apply", false, "authorize writes explicitly")
	flag.StringVar(&o.expected, "expect-plan", "", "plan_sha256 from the dry-run with the same selection")
	flag.StringVar(&o.actor, "actor", "", "operator reference")
	flag.StringVar(&o.reason, "reason", "", "reason for the approved write")
	flag.StringVar(&o.output, "manifest", "", "new rollback manifest path for publication")
	flag.StringVar(&o.rollback, "rollback-manifest", "", "review or revert this publication manifest")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, o); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(parent context.Context, o options) error {
	ids, err := parseIDs(o.ids)
	if err != nil {
		return err
	}
	if o.apply && (strings.TrimSpace(o.actor) == "" || strings.TrimSpace(o.reason) == "") {
		return fmt.Errorf("--apply requires --actor and --reason")
	}
	enc := json.NewEncoder(os.Stdout)
	if o.rollback != "" {
		if o.dir != "" || o.ids != "" || o.feed != 0 || o.output != "" || o.expected != "" {
			return fmt.Errorf("rollback only accepts its manifest and explicit write options")
		}
		m, err := readManifest(o.rollback)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
		defer cancel()
		db, err := database.OpenFromEnv(ctx)
		if err != nil {
			return err
		}
		defer db.Close()
		tx, err := startTx(ctx, db, o.apply)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var dbName string
		if err = tx.QueryRowContext(ctx, "SELECT current_database()").Scan(&dbName); err != nil {
			return err
		}
		if dbName != m.Plan.Database {
			return fmt.Errorf("manifest database does not match connection")
		}
		deleted, err := rollbackRows(ctx, tx, m, o.apply)
		if err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		return enc.Encode(map[string]any{"mode": "rollback", "applied": o.apply, "run_id": m.RunID,
			"selected_mapping_ids": deleted, "actor": o.actor, "reason": o.reason})
	}
	if o.feed <= 0 || o.dir == "" || o.limit <= 0 || o.limit > maxBatch {
		return fmt.Errorf("require --feed-version, --evidence-dir and --limit between 1 and %d", maxBatch)
	}
	if o.apply {
		token, err := hex.DecodeString(o.expected)
		if len(ids) == 0 || o.output == "" || err != nil || len(token) != sha256.Size {
			return fmt.Errorf("publication requires --line-ids, --expect-plan and a new --manifest")
		}
	}
	all, hashes, err := loadEvidence(o.dir, o.feed)
	if err != nil {
		return err
	}
	selected, eligible := make([]decision, 0, len(all)), make([]decision, 0, len(all))
	for _, d := range all {
		if len(ids) > 0 && !ids[d.Line] {
			continue
		}
		selected = append(selected, d)
		if d.Status == "eligible_in_evidence" {
			eligible = append(eligible, d)
		}
	}
	if len(ids) > 0 && len(selected) != len(ids) {
		return fmt.Errorf("one or more selected lines are absent from TextShadow")
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	db, err := database.OpenFromEnv(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := startTx(ctx, db, o.apply)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	p := plan{Feed: o.feed, Evidence: hashes, Batch: []decision{}, Selection: selectionFor(ids, o.limit)}
	if err = tx.QueryRowContext(ctx, "SELECT current_database()").Scan(&p.Database); err != nil {
		return err
	}
	live := map[int64]string{}
	if len(eligible) > 0 {
		live, err = revalidate(ctx, tx, o.feed, eligible, o.apply)
		if err != nil {
			return err
		}
	}
	statuses := map[string]int{}
	usedPatterns, usedCLs := map[int64]bool{}, map[int64]bool{}
	for i := range selected {
		d := &selected[i]
		if d.Status == "eligible_in_evidence" {
			d.Status = live[d.Line]
			if d.Status == "" {
				return fmt.Errorf("no live decision for line %d", d.Line)
			}
		}
		statuses[d.Status]++
		if d.Status == "eligible" && len(p.Batch) < o.limit {
			if usedPatterns[d.Pattern] || usedCLs[d.CL] {
				return fmt.Errorf("batch repeats a CL or pattern")
			}
			usedPatterns[d.Pattern], usedCLs[d.CL] = true, true
			p.Batch = append(p.Batch, *d)
		}
	}
	sha := digest(p)
	if !o.apply {
		if err = tx.Commit(); err != nil {
			return err
		}
		return enc.Encode(map[string]any{"mode": "dry_run", "plan": p, "plan_sha256": sha,
			"counts": statuses, "decisions": selected})
	}
	if len(p.Batch) == 0 && len(eligible) > 0 && statuses["already_confirmed_live"] == len(eligible) {
		if sha != o.expected {
			// A retry of a committed write can only acknowledge its original manifest.
			m, err := readManifest(o.output)
			if err != nil || m.PlanSHA != o.expected {
				return fmt.Errorf("no matching approved manifest for retry; repeat dry-run")
			}
			previous := p
			previous.Batch = m.Plan.Batch
			if digest(previous) != o.expected {
				return fmt.Errorf("publication selection or evidence changed; repeat dry-run")
			}
			found, err := rollbackRows(ctx, tx, m, false)
			if err != nil || len(found) != len(m.Rows) {
				return fmt.Errorf("previously published rows differ from the approved manifest")
			}
		}
		return enc.Encode(map[string]any{"mode": "apply", "inserted": 0, "counts": statuses})
	}
	if len(p.Batch) == 0 || sha != o.expected {
		return fmt.Errorf("no eligible approved batch or plan changed; repeat dry-run")
	}
	var token [16]byte
	if _, err = rand.Read(token[:]); err != nil {
		return err
	}
	m := manifest{Version: 1, RunID: hex.EncodeToString(token[:]), Actor: o.actor, Reason: o.reason, Plan: p, PlanSHA: sha}
	for _, d := range p.Batch {
		row, err := insertMapping(ctx, tx, o.feed, d, methodPrefix+m.RunID)
		if err != nil {
			return err
		}
		m.Rows = append(m.Rows, row)
	}
	if err = saveManifest(o.output, m); err != nil {
		return fmt.Errorf("persist rollback manifest before commit: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit outcome requires verification with manifest %s: %w", o.output, err)
	}
	return enc.Encode(map[string]any{"mode": "apply", "run_id": m.RunID, "inserted": len(m.Rows), "manifest": o.output})
}

func parseIDs(raw string) (map[int64]bool, error) {
	out := map[int64]bool{}
	if raw == "" {
		return out, nil
	}
	for _, f := range strings.Split(raw, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64)
		if err != nil || id <= 0 || out[id] {
			return nil, fmt.Errorf("line IDs must be positive and unique")
		}
		out[id] = true
	}
	return out, nil
}
