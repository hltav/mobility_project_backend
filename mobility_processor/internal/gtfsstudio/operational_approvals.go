package gtfsstudio

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type decisionInput struct {
	Expected *int64 `json:"expected_revision"`
	Actor    string `json:"actor"`
	Reason   string `json:"reason"`
	Evidence string `json:"evidence_reference"`
}

func (in *decisionInput) valid() bool {
	in.Reason = strings.TrimSpace(in.Reason)
	in.Evidence = strings.TrimSpace(in.Evidence)
	return in.Expected != nil && *in.Expected >= 0 && *in.Expected < math.MaxInt64 &&
		validDecisionActor(in.Actor) && len(in.Actor) <= 19 && !strings.HasPrefix(in.Actor, "+") &&
		validDecisionText(in.Reason, 500) && validDecisionText(in.Evidence, 2000)
}

type approvalInput struct {
	decisionInput
	Line       int64           `json:"operational_line_id"`
	Feed       int64           `json:"feed_version_id"`
	Route      int64           `json:"route_id"`
	Pattern    int64           `json:"pattern_id"`
	Direction  json.RawMessage `json:"gtfs_direction_id"`
	ValidUntil *time.Time      `json:"valid_until"`
}

type operationalDecision struct {
	Revision   int64      `json:"revision"`
	Decision   string     `json:"decision"`
	Actor      string     `json:"actor_reference"`
	Reason     string     `json:"reason"`
	Evidence   string     `json:"evidence_reference"`
	ValidFrom  *time.Time `json:"valid_from"`
	ValidUntil *time.Time `json:"valid_until"`
	RecordedAt time.Time  `json:"recorded_at"`
}

type operationalResult struct {
	operationalDecision
	MappingID              int64  `json:"mapping_id"`
	OperationallyAvailable bool   `json:"operationally_available"`
	PublicationStatus      string `json:"publication_status"`
}

// This read contract represents a mapping without an event as revision zero.
type operationalMappingState struct {
	MappingID              int64      `json:"mapping_id"`
	Revision               int64      `json:"revision"`
	Decision               *string    `json:"decision"`
	ValidFrom              *time.Time `json:"valid_from"`
	ValidUntil             *time.Time `json:"valid_until"`
	PublicationStatus      string     `json:"publication_status"`
	OperationallyAvailable bool       `json:"operationally_available"`
}

func (s *Service) showOperationalMappingApproval(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		respondMappingProblem(w, invalidMapping("invalid_operational_mapping_id"))
		return
	}
	state := operationalMappingState{MappingID: id}
	// Publication, approval revision and eligibility must describe the same snapshot.
	err = s.db.QueryRowContext(r.Context(), `SELECT COALESCE(d.revision,0),d.decision,d.valid_from,d.valid_until,`+
		operationalAvailabilitySQL+operationalMappingSQL+`
  LEFT JOIN LATERAL ingest.latest_operational_pattern_decision(m.id) d ON true
  WHERE m.id=$1`, id).Scan(&state.Revision, &state.Decision, &state.ValidFrom, &state.ValidUntil,
		&state.PublicationStatus, &state.OperationallyAvailable)
	if errors.Is(err, sql.ErrNoRows) {
		err = &mappingProblem{status: 404, code: "operational_mapping_not_found"}
	}
	if err != nil {
		respondMappingProblem(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"data": state})
}

func (s *Service) approveMapping(w http.ResponseWriter, r *http.Request) {
	var in approvalInput
	if !decode(w, r, &in) {
		return
	}
	if !in.valid() || in.Line <= 0 || in.Feed <= 0 || in.Route <= 0 || in.Pattern <= 0 {
		respondMappingProblem(w, invalidMapping("invalid_operational_approval_request"))
		return
	}
	if in.ValidUntil != nil {
		normalized := in.ValidUntil.UTC().Truncate(time.Microsecond)
		in.ValidUntil = &normalized
	}
	result, added, err := s.saveOperationalApproval(r.Context(), in)
	if err != nil {
		respondMappingProblem(w, err)
		return
	}
	status := http.StatusOK
	if added {
		status = http.StatusCreated
	}
	respond(w, status, map[string]any{"data": result})
}

func (s *Service) revokeMappingApproval(w http.ResponseWriter, r *http.Request) {
	var in decisionInput
	if !decode(w, r, &in) {
		return
	}
	mappingID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || mappingID <= 0 || !in.valid() {
		respondMappingProblem(w, invalidMapping("invalid_operational_revocation_request"))
		return
	}
	result, err := s.saveOperationalRevocation(r.Context(), mappingID, in)
	if err != nil {
		respondMappingProblem(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"data": result})
}

func lockMapping(ctx context.Context, tx *sql.Tx, lineID int64) error {
	if _, err := tx.ExecContext(ctx, "SET LOCAL lock_timeout = '5s'"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "SELECT ingest.lock_gtfs_studio_mapping($1)", lineID)
	return err
}

func (s *Service) saveOperationalApproval(ctx context.Context, in approvalInput) (operationalResult, bool, error) {
	var result operationalResult
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return result, false, err
	}
	defer tx.Rollback()
	if err = lockMapping(ctx, tx, in.Line); err != nil {
		return result, false, err
	}
	confirmed := true
	mapping := mappingInput{Line: in.Line, Feed: in.Feed, Route: in.Route, Pattern: in.Pattern,
		Direction: in.Direction, Confirm: &confirmed, Actor: in.Actor, Reason: in.Reason}
	selection, err := selectMapping(ctx, tx, mapping)
	if err != nil {
		return result, false, err
	}
	if !selection.derived {
		return result, false, invalidMapping("pattern_is_not_derived")
	}
	// Use the same timestamp as the eligibility view, including for writes.
	var now, wallClock time.Time
	if err = tx.QueryRowContext(ctx, "SELECT CURRENT_TIMESTAMP,clock_timestamp()").Scan(&now, &wallClock); err != nil {
		return result, false, err
	}
	exact, err := findExactMapping(ctx, tx, mapping, selection.direction, now)
	if err != nil {
		return result, false, err
	}
	prior, err := latestOperationalDecision(ctx, tx, exact.ID)
	if err != nil {
		return result, false, err
	}
	replay, err := checkDecisionRevision(prior, in.decisionInput, "approved", in.ValidUntil)
	if err != nil {
		return result, false, err
	}
	if replay {
		result, err = readOperationalResult(ctx, tx, exact.ID, prior)
		return result, false, err
	}
	if in.ValidUntil != nil && !in.ValidUntil.After(wallClock) {
		return result, false, invalidMapping("invalid_approval_valid_until")
	}
	if exact.ID != 0 && (!exact.effective || exact.Status == "rejected") {
		return result, false, mappingConflict("mapping_requires_review", exact.ID)
	}
	id := exact.ID
	if exact.Status != "confirmed" {
		id, _, err = writeMapping(ctx, tx, mapping, selection.direction, exact, now)
		if err != nil {
			return result, false, err
		}
	}
	decision, err := appendOperationalDecision(ctx, tx, id, in.decisionInput, "approved", in.ValidUntil)
	if err != nil {
		return result, false, err
	}
	result, err = readOperationalResult(ctx, tx, id, decision)
	if err != nil {
		return result, false, err
	}
	if !result.OperationallyAvailable {
		return result, false, invalidMapping("feed_not_operationally_eligible")
	}
	if err := tx.Commit(); err != nil {
		return operationalResult{}, false, err
	}
	return result, true, nil
}

func (s *Service) saveOperationalRevocation(ctx context.Context, mappingID int64, in decisionInput) (operationalResult, error) {
	var result operationalResult
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var lineID int64
	err = tx.QueryRowContext(ctx, "SELECT line_id FROM public.line_route_mappings WHERE id=$1", mappingID).Scan(&lineID)
	if errors.Is(err, sql.ErrNoRows) {
		return result, &mappingProblem{status: 404, code: "operational_mapping_not_found"}
	}
	if err != nil {
		return result, err
	}
	if err = lockMapping(ctx, tx, lineID); err != nil {
		return result, err
	}
	prior, err := latestOperationalDecision(ctx, tx, mappingID)
	if err != nil {
		return result, err
	}
	replay, err := checkDecisionRevision(prior, in, "revoked", nil)
	if err != nil {
		return result, err
	}
	if replay {
		return readOperationalResult(ctx, tx, mappingID, prior)
	}
	if prior.Decision != "approved" {
		return result, &mappingProblem{status: 409, code: "operational_approval_not_found", revision: &prior.Revision}
	}
	decision, err := appendOperationalDecision(ctx, tx, mappingID, in, "revoked", nil)
	if err != nil {
		return result, err
	}
	result, err = readOperationalResult(ctx, tx, mappingID, decision)
	if err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return operationalResult{}, err
	}
	return result, nil
}

func checkDecisionRevision(prior operationalDecision, in decisionInput, decision string, until *time.Time) (bool, error) {
	expected := *in.Expected
	if prior.Revision == expected {
		return false, nil
	}
	sameUntil := prior.ValidUntil == nil && until == nil ||
		prior.ValidUntil != nil && until != nil && prior.ValidUntil.Equal(*until)
	if prior.Revision == expected+1 && prior.Decision == decision && prior.Actor == in.Actor &&
		prior.Reason == in.Reason && prior.Evidence == in.Evidence && sameUntil {
		return true, nil
	}
	return false, &mappingProblem{status: 409, code: "operational_approval_revision_conflict", revision: &prior.Revision}
}

func latestOperationalDecision(ctx context.Context, tx *sql.Tx, id int64) (operationalDecision, error) {
	var d operationalDecision
	if id == 0 {
		return d, nil
	}
	err := tx.QueryRowContext(ctx, `SELECT revision,decision,actor_reference,reason,evidence_reference,valid_from,valid_until,recorded_at
 FROM ingest.latest_operational_pattern_decision($1)`, id).Scan(&d.Revision, &d.Decision, &d.Actor, &d.Reason, &d.Evidence, &d.ValidFrom, &d.ValidUntil, &d.RecordedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return d, err
}

func appendOperationalDecision(ctx context.Context, tx *sql.Tx, id int64, in decisionInput, decision string, until *time.Time) (operationalDecision, error) {
	var conflicts []byte
	err := tx.QueryRowContext(ctx, `SELECT to_jsonb(ingest.append_operational_pattern_decision($1,$2,$3,$4,$5,$6,$7))`,
		id, *in.Expected, decision, in.Actor, in.Reason, in.Evidence, until).Scan(&conflicts)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			switch pg.Code {
			case "40001":
				return operationalDecision{}, mappingConflict("operational_approval_revision_conflict")
			case "23514":
				return operationalDecision{}, invalidMapping("incompatible_operational_approval")
			}
		}
		return operationalDecision{}, err
	}
	var ids []int64
	if err := json.Unmarshal(conflicts, &ids); err != nil {
		return operationalDecision{}, err
	}
	if len(ids) > 0 {
		return operationalDecision{}, mappingConflict("operational_approval_conflict", ids...)
	}
	return latestOperationalDecision(ctx, tx, id)
}

func hasEligibleOperationalApproval(ctx context.Context, tx *sql.Tx, id int64) (bool, error) {
	var available bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM gtfs.operational_journey_pattern_mappings
 WHERE mapping_id=$1 AND eligibility_basis='approved_derivation')`, id).Scan(&available)
	return available, err
}

const operationalAvailabilitySQL = `CASE WHEN pub.active_feed_version_id=m.feed_version_id THEN 'active' ELSE 'inactive' END,
 EXISTS(SELECT 1 FROM gtfs.operational_journey_pattern_mappings WHERE mapping_id=m.id)`

const operationalMappingSQL = ` FROM public.line_route_mappings m JOIN ingest.feed_versions v ON v.id=m.feed_version_id
 LEFT JOIN ingest.feed_publications pub ON pub.feed_source_id=v.feed_source_id`

func readOperationalResult(ctx context.Context, tx *sql.Tx, id int64, d operationalDecision) (operationalResult, error) {
	result := operationalResult{MappingID: id, operationalDecision: d}
	err := tx.QueryRowContext(ctx, `SELECT `+operationalAvailabilitySQL+operationalMappingSQL+` WHERE m.id=$1`, id).
		Scan(&result.PublicationStatus, &result.OperationallyAvailable)
	return result, err
}
