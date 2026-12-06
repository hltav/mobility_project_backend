package gtfsstudio

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mobility_processor/internal/matching"
)

type mappingInput struct {
	Line      int64           `json:"operational_line_id"`
	Feed      int64           `json:"feed_version_id"`
	Route     int64           `json:"route_id"`
	Pattern   int64           `json:"pattern_id"`
	Direction json.RawMessage `json:"gtfs_direction_id"`
	Confirm   *bool           `json:"confirm"`
	Reason    string          `json:"reason"`
	Replace   *int64          `json:"replace_mapping_id"`
	Actor     string          `json:"actor"`
}

type mappingSelection struct {
	lineIdentity
	provider, sourceProvider, sourceKind, state, routeCode string
	active, validGeometry, validDerivation                 bool
	derived                                                bool
	direction                                              *int
	shape                                                  *int64
	stopCount                                              int
	origin, destination                                    *string
}

type mappingRow struct {
	ID                int64      `json:"id"`
	Status            string     `json:"status"`
	ValidFrom         *time.Time `json:"valid_from"`
	ValidUntil        *time.Time `json:"valid_until"`
	Actor             *string    `json:"actor_reference"`
	Reason            *string    `json:"reason"`
	ReplacedMappingID *int64     `json:"replaced_mapping_id"`
	effective         bool
	snapshot          []byte
}

type mappingResult struct {
	mappingRow
	OperationalLineID      int64         `json:"operational_line_id"`
	FeedVersionID          int64         `json:"feed_version_id"`
	RouteID                int64         `json:"route_id"`
	PatternID              int64         `json:"pattern_id"`
	Direction              *int          `json:"gtfs_direction_id"`
	OperationallyAvailable bool          `json:"operationally_available"`
	Line                   lineSemantics `json:"line"`
	ShapeID                *int64        `json:"shape_id"`
	IsDerived              bool          `json:"is_derived"`
	StopCount              int           `json:"stop_count"`
	Origin                 *string       `json:"origin"`
	Destination            *string       `json:"destination"`
}

type mappingProblem struct {
	status   int
	code     string
	ids      []int64
	revision *int64
}

func (e *mappingProblem) Error() string { return e.code }

func invalidMapping(code string) error {
	return &mappingProblem{status: 422, code: code}
}

func mappingConflict(code string, ids ...int64) error {
	return &mappingProblem{status: 409, code: code, ids: ids}
}

func (s *Service) storeMapping(w http.ResponseWriter, r *http.Request) {
	var in mappingInput
	if !decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Line <= 0 || in.Feed <= 0 || in.Route <= 0 || in.Pattern <= 0 || in.Confirm == nil ||
		!validDecisionActor(in.Actor) || !validDecisionText(in.Reason, 500) {
		respond(w, 422, map[string]any{"error": "invalid_mapping_request"})
		return
	}
	if in.Replace != nil && (*in.Replace <= 0 || !*in.Confirm) {
		respond(w, 422, map[string]any{"error": "replacement_requires_confirmation"})
		return
	}
	result, created, err := s.saveMapping(r.Context(), in)
	if err != nil {
		respondMappingProblem(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	respond(w, status, map[string]any{"data": result})
}

func validDecisionActor(value string) bool {
	id, err := strconv.ParseInt(value, 10, 64)
	return err == nil && id > 0
}

func validDecisionText(value string, limit int) bool {
	return value != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= limit && !strings.ContainsRune(value, 0)
}

func respondMappingProblem(w http.ResponseWriter, err error) {
	var problem *mappingProblem
	if !errors.As(err, &problem) {
		failure(w, err)
		return
	}
	body := map[string]any{"error": problem.code}
	if len(problem.ids) > 0 {
		body["existing_mapping_ids"] = problem.ids
	}
	if problem.revision != nil {
		body["current_revision"] = *problem.revision
	}
	respond(w, problem.status, body)
}

func (s *Service) saveMapping(ctx context.Context, in mappingInput) (mappingResult, bool, error) {
	var result mappingResult
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return result, false, err
	}
	defer tx.Rollback()
	if err = lockMapping(ctx, tx, in.Line); err != nil {
		return result, false, err
	}
	var now time.Time
	if err = tx.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		return result, false, err
	}

	selection, err := selectMapping(ctx, tx, in)
	if err != nil {
		return result, false, err
	}
	if selection.derived && *in.Confirm {
		return result, false, invalidMapping("operational_approval_required")
	}
	exact, err := findExactMapping(ctx, tx, in, selection.direction, now)
	if err != nil {
		return result, false, err
	}
	conflicts, err := conflictingMappings(ctx, tx, in, selection.direction, now)
	if err != nil {
		return result, false, err
	}
	if in.Replace != nil {
		activeApproval, err := hasEligibleOperationalApproval(ctx, tx, *in.Replace)
		if err != nil {
			return result, false, err
		}
		if activeApproval {
			return result, false, mappingConflict("operational_approval_requires_revocation", *in.Replace)
		}
	}
	id, created, err := persistMapping(ctx, tx, in, selection, exact, conflicts, now)
	if err != nil {
		return result, false, err
	}
	row, err := readMapping(ctx, tx, id, now)
	if err != nil {
		return result, false, err
	}

	available := row.Status == "confirmed" && row.effective && selection.active
	if selection.derived && row.Status == "confirmed" {
		available, err = hasEligibleOperationalApproval(ctx, tx, row.ID)
		if err != nil {
			return result, false, err
		}
	}
	result = mappingResult{mappingRow: row, OperationalLineID: in.Line, FeedVersionID: in.Feed,
		RouteID: in.Route, PatternID: in.Pattern, Direction: selection.direction,
		OperationallyAvailable: available,
		Line:                   selection.lineIdentity.semantics(), ShapeID: selection.shape, IsDerived: selection.derived,
		StopCount: selection.stopCount, Origin: selection.origin, Destination: selection.destination}
	return result, created, tx.Commit()
}

func selectMapping(ctx context.Context, tx *sql.Tx, in mappingInput) (mappingSelection, error) {
	var x mappingSelection
	err := tx.QueryRowContext(ctx, `SELECT id,provider,sptrans_line_id,sptrans_direction,display_code,
        headsign_primary_to_secondary,headsign_secondary_to_primary,is_circular
        FROM public.lines WHERE id=$1`, in.Line).
		Scan(&x.ID, &x.provider, &x.CL, &x.SL, &x.Code, &x.TP, &x.TS, &x.Circular)
	if errors.Is(err, sql.ErrNoRows) {
		return x, &mappingProblem{status: 404, code: "operational_line_not_found"}
	}
	if err != nil {
		return x, err
	}
	err = tx.QueryRowContext(ctx, `SELECT v.state,s.provider,s.source_kind,
        coalesce(pub.active_feed_version_id=v.id,false)
        FROM ingest.feed_versions v JOIN ingest.feed_sources s ON s.id=v.feed_source_id
        LEFT JOIN ingest.feed_publications pub ON pub.feed_source_id=s.id WHERE v.id=$1`, in.Feed).
		Scan(&x.state, &x.sourceProvider, &x.sourceKind, &x.active)
	if errors.Is(err, sql.ErrNoRows) {
		return x, &mappingProblem{status: 404, code: "feed_version_not_found"}
	}
	if err != nil {
		return x, err
	}
	err = tx.QueryRowContext(ctx, mappingPatternSQL, in.Feed, in.Route, in.Pattern, in.Line).
		Scan(&x.routeCode, &x.direction, &x.shape, &x.validGeometry, &x.derived, &x.validDerivation,
			&x.stopCount, &x.origin, &x.destination)
	if errors.Is(err, sql.ErrNoRows) {
		return x, invalidMapping("feed_route_pattern_mismatch")
	}
	if err != nil {
		return x, err
	}

	switch {
	case x.provider != "sptrans" || x.provider != x.sourceProvider || x.sourceKind != "gtfs_schedule" ||
		x.CL == nil || x.SL == nil || x.routeCode == "" || (*x.SL != 1 && *x.SL != 2) || x.routeCode != x.Code:
		return x, invalidMapping("incompatible_line_source")
	case x.derived && !x.validDerivation:
		return x, invalidMapping("incompatible_pattern_derivation")
	case !x.validGeometry || x.stopCount < 2:
		return x, invalidMapping("pattern_geometry_or_stops_unavailable")
	case x.state != "ready":
		return x, invalidMapping("feed_not_ready")
	}
	if len(in.Direction) > 0 {
		var supplied *int
		if json.Unmarshal(in.Direction, &supplied) != nil || !sameDirection(supplied, x.direction) {
			return x, invalidMapping("gtfs_direction_mismatch")
		}
	}
	return x, nil
}

func sameDirection(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func findExactMapping(ctx context.Context, tx *sql.Tx, in mappingInput, direction *int, now time.Time) (mappingRow, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM public.line_route_mappings
        WHERE feed_version_id=$1 AND line_id=$2 AND route_id=$3 AND pattern_id=$4
          AND gtfs_direction_id IS NOT DISTINCT FROM $5::smallint`,
		in.Feed, in.Line, in.Route, in.Pattern, direction).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return mappingRow{}, nil
	}
	if err != nil {
		return mappingRow{}, err
	}
	return readMapping(ctx, tx, id, now)
}

func readMapping(ctx context.Context, tx *sql.Tx, id int64, now time.Time) (mappingRow, error) {
	var row mappingRow
	err := tx.QueryRowContext(ctx, `SELECT m.id,m.status,m.valid_from,m.valid_until,
        (m.valid_from IS NULL OR m.valid_from<=$2) AND (m.valid_until IS NULL OR m.valid_until>$2),
        e.actor_reference,e.reason,e.replaced_mapping_id,to_jsonb(m)
        FROM public.line_route_mappings m
        LEFT JOIN ingest.gtfs_studio_mapping_events e ON e.mapping_id=m.id AND e.status=m.status
        WHERE m.id=$1`, id, now).Scan(&row.ID, &row.Status, &row.ValidFrom, &row.ValidUntil,
		&row.effective, &row.Actor, &row.Reason, &row.ReplacedMappingID, &row.snapshot)
	return row, err
}

func conflictingMappings(ctx context.Context, tx *sql.Tx, in mappingInput, direction *int, now time.Time) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, mappingConflictsSQL, in.Feed, in.Line, in.Route, in.Pattern, direction, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func persistMapping(ctx context.Context, tx *sql.Tx, in mappingInput, selection mappingSelection,
	exact mappingRow, conflicts []int64, now time.Time) (int64, bool, error) {
	if exact.ID != 0 && (!exact.effective || exact.Status == "rejected") {
		return 0, false, mappingConflict("mapping_requires_review", exact.ID)
	}
	if in.Replace == nil && len(conflicts) > 0 {
		return 0, false, mappingConflict("mapping_conflict", conflicts...)
	}
	if in.Replace != nil && (exact.Status == "confirmed" || len(conflicts) != 1 || !slices.Contains(conflicts, *in.Replace)) {
		if exact.Status == "confirmed" && exact.ReplacedMappingID != nil &&
			*exact.ReplacedMappingID == *in.Replace && len(conflicts) == 0 {
			return exact.ID, false, nil
		}
		if len(conflicts) == 0 && exact.ID != 0 {
			conflicts = append(conflicts, exact.ID)
		}
		return 0, false, mappingConflict("replacement_conflict", conflicts...)
	}
	if exact.Status == "confirmed" || (exact.Status == "pending" && exact.Actor != nil && !*in.Confirm) {
		return exact.ID, false, nil
	}
	if *in.Confirm && !selection.active {
		return 0, false, invalidMapping("feed_not_operationally_eligible")
	}

	if in.Replace != nil {
		updated, err := tx.ExecContext(ctx, `UPDATE public.line_route_mappings
            SET valid_until=$3,updated_at=$3 WHERE id=$1 AND line_id=$2 AND status='confirmed'
              AND (valid_from IS NULL OR valid_from<=$3) AND (valid_until IS NULL OR valid_until>$3)`,
			*in.Replace, in.Line, now)
		if err != nil {
			return 0, false, err
		}
		count, err := updated.RowsAffected()
		if err != nil {
			return 0, false, err
		}
		if count != 1 {
			return 0, false, mappingConflict("mapping_not_replaceable", *in.Replace)
		}
	}
	return writeMapping(ctx, tx, in, selection.direction, exact, now)
}

func writeMapping(ctx context.Context, tx *sql.Tx, in mappingInput, direction *int, exact mappingRow,
	now time.Time) (int64, bool, error) {
	status := "pending"
	var validFrom *time.Time
	if *in.Confirm {
		status, validFrom = "confirmed", &now
	}
	id := exact.ID
	created := id == 0
	var err error
	if created {
		err = tx.QueryRowContext(ctx, `INSERT INTO public.line_route_mappings
            (feed_version_id,line_id,route_id,pattern_id,gtfs_direction_id,confidence_score,matching_method,
             status,valid_from,created_at,updated_at)
            VALUES ($1,$2,$3,$4,$5,0,$6,$7,$8,$9,$9) RETURNING id`,
			in.Feed, in.Line, in.Route, in.Pattern, direction, matching.StudioAdministrativeMethod, status, validFrom, now).Scan(&id)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE public.line_route_mappings
            SET status=$2,valid_from=coalesce($3,valid_from),updated_at=$4,matching_method=$5,confidence_score=0
            WHERE id=$1`, id, status, validFrom, now, matching.StudioAdministrativeMethod)
	}
	if err != nil {
		return 0, false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ingest.gtfs_studio_mapping_events
        (mapping_id,actor_reference,reason,status,replaced_mapping_id,previous_mapping,created_at)
        VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7)`, id, in.Actor, in.Reason, status, in.Replace, exact.snapshot, now)
	return id, created, err
}

const mappingPatternSQL = `
SELECT coalesce(r.short_name,''),p.gtfs_direction_id,p.shape_id,
 coalesce(sh.geometry_status='valid' AND sh.path_geom IS NOT NULL,false),
 d.pattern_id IS NOT NULL, coalesce(
   d.line_id=l.id AND (d.operational_cl,d.operational_sl)=(l.sptrans_line_id,l.sptrans_direction)
   AND parent_version.state='ready' AND parent_version.feed_source_id=v.feed_source_id
   AND parent_route.gtfs_route_id=r.gtfs_route_id
   AND parent.gtfs_direction_id IS NOT DISTINCT FROM p.gtfs_direction_id,false),
 stops.n, stops.first, stops.last
FROM gtfs.journey_patterns p
JOIN gtfs.routes r ON (r.feed_version_id,r.id)=(p.feed_version_id,p.route_id)
JOIN ingest.feed_versions v ON v.id=p.feed_version_id
JOIN public.lines l ON l.id=$4
LEFT JOIN gtfs.shapes sh ON (sh.feed_version_id,sh.id)=(p.feed_version_id,p.shape_id)
LEFT JOIN gtfs.pattern_derivations d ON (d.feed_version_id,d.pattern_id)=(p.feed_version_id,p.id)
LEFT JOIN ingest.feed_versions parent_version ON parent_version.id=d.source_feed_version_id
LEFT JOIN gtfs.journey_patterns parent ON (parent.feed_version_id,parent.id)=(d.source_feed_version_id,d.parent_pattern_id)
LEFT JOIN gtfs.routes parent_route ON (parent_route.feed_version_id,parent_route.id)=(parent.feed_version_id,parent.route_id)
CROSS JOIN LATERAL (
 SELECT count(*) AS n,(array_agg(st.name ORDER BY ps.pattern_sequence))[1] AS first,
  (array_agg(st.name ORDER BY ps.pattern_sequence DESC))[1] AS last
 FROM gtfs.journey_pattern_stops ps
 JOIN gtfs.stops st ON (st.feed_version_id,st.id)=(ps.feed_version_id,ps.gtfs_stop_pk)
 WHERE (ps.feed_version_id,ps.pattern_id)=(p.feed_version_id,p.id)
) stops
WHERE (p.feed_version_id,p.route_id,p.id)=($1,$2,$3)`

const mappingConflictsSQL = `
SELECT m.id FROM public.line_route_mappings m
CROSS JOIN (SELECT $1::bigint AS feed_version_id,$2::bigint AS line_id,$3::bigint AS route_id,
 $4::bigint AS pattern_id,$5::smallint AS gtfs_direction_id) x
WHERE (m.status='confirmed' AND (m.valid_until IS NULL OR m.valid_until>$6) AND (
   ` + matching.ConfirmedMappingConflictSQL + `
   OR (m.line_id=x.line_id AND EXISTS (
    SELECT 1 FROM gtfs.operational_journey_pattern_mappings o
    WHERE o.mapping_id=m.id AND o.eligibility_basis='approved_derivation'
      AND (m.feed_version_id,m.route_id,m.pattern_id,m.gtfs_direction_id)
          IS DISTINCT FROM (x.feed_version_id,x.route_id,x.pattern_id,x.gtfs_direction_id)
   ))
 ))
 OR (m.status='rejected' AND m.feed_version_id=x.feed_version_id AND m.line_id=x.line_id
     AND (m.pattern_id=x.pattern_id OR (m.pattern_id IS NULL AND m.route_id=x.route_id
          AND (m.gtfs_direction_id IS NULL OR m.gtfs_direction_id=x.gtfs_direction_id))))
ORDER BY m.id`
