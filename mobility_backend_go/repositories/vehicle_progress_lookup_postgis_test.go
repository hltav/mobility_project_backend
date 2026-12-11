package repositories

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/db"
)

// Retain the stage-one joins as the comparison baseline, with the same projection SQL.
const stageOneOperationalPaths = `SELECT p.feed_version_id,p.pattern_id,p.gtfs_direction_id,p.path_geom,p.mapping_id
                FROM requested r JOIN gtfs.operational_journey_pattern_paths p
                 ON (p.mapping_id,p.line_id,p.feed_version_id,p.pattern_id)=(r.mapping_id,r.line_id,r.feed_version_id,r.pattern_id)`

const stageOneOperationalOccurrences = `SELECT o.feed_version_id,o.pattern_id,o.gtfs_stop_pk,o.pattern_sequence,o.gtfs_stop_id,o.name,o.position_geom
                FROM paths p JOIN gtfs.operational_journey_pattern_occurrences o
                 ON (o.mapping_id,o.feed_version_id,o.pattern_id)=(p.mapping_id,p.feed_version_id,p.pattern_id)`

func testDirectedStopProgress(t *testing.T, ctx context.Context, patterns []ProjectionPattern, observation ProjectionObservation) {
	t.Helper()
	if _, err := db.Exec(ctx, "GRANT USAGE ON SCHEMA gtfs TO mobility_app"); err != nil {
		t.Fatal(err)
	}
	stageOne := fmt.Sprintf(projectionSQL, stageOneOperationalPaths, stageOneOperationalOccurrences)
	directed := fmt.Sprintf(projectionSQL, operationalPaths, operationalOccurrences)
	stageOne = strings.Replace(stageOne, projectionRankingBlock(stageOne), stageTwoProjectionRanking, 1)
	directed = strings.Replace(directed, projectionRankingBlock(directed), stageTwoProjectionRanking, 1)
	withRole := func(t *testing.T, work func(context.Context) error) {
		t.Helper()
		err := db.Transaction(ctx, func(tx context.Context) error {
			if _, err := db.From(tx).ExecContext(tx, "SET LOCAL ROLE mobility_app; "+projectionPlannerSettings); err != nil {
				return err
			}
			return work(tx)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	compare := func(tx context.Context, requested []ProjectionPattern, observations []ProjectionObservation) error {
		patternJSON, err := json.Marshal(requested)
		if err != nil {
			return err
		}
		observationJSON, err := json.Marshal(observations)
		if err != nil {
			return err
		}
		baseline, err := db.Select[Projection](tx, stageOne, string(patternJSON), string(observationJSON))
		if err != nil {
			return err
		}
		candidate, err := (VehicleProgress{}).Project(tx, requested, observations, false)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(candidate, baseline) {
			return fmt.Errorf("directed lookup differs from stage one")
		}
		return nil
	}

	t.Run("full identity and eligibility", func(t *testing.T) {
		invalid := []ProjectionPattern{
			{MappingID: patterns[0].MappingID, LineID: 10, FeedVersionID: 1, PatternID: 101},
			{MappingID: patterns[0].MappingID, LineID: 9, FeedVersionID: 2, PatternID: 101},
			{MappingID: patterns[0].MappingID, LineID: 9, FeedVersionID: 1, PatternID: 202},
			{MappingID: patterns[1].MappingID, LineID: 9, FeedVersionID: 1, PatternID: 101},
			{LineID: 9, FeedVersionID: 1, PatternID: 101},
		}
		invalid = append(invalid, patterns[2:]...)
		two := []ProjectionObservation{observation, {N: 2, Lng: .0025}}
		withRole(t, func(tx context.Context) error {
			if err := compare(tx, invalid, two); err != nil {
				return err
			}
			result, err := (VehicleProgress{}).Project(tx, invalid, two, false)
			if err != nil || len(result) != 0 {
				return fmt.Errorf("inconsistent or ineligible identities returned %d rows: %w", len(result), err)
			}
			mixed := append(append([]ProjectionPattern(nil), patterns[:2]...), invalid...)
			if err := compare(tx, mixed, two); err != nil {
				return err
			}
			result, err = (VehicleProgress{}).Project(tx, mixed, two, false)
			if err != nil || len(result) != 4 {
				return fmt.Errorf("expected 4 projections for the two valid identities: %w", err)
			}
			return nil
		})
	})

	// Add equal-sized sets of original and approved derived mappings without
	// changing the selected path or its three requested occurrences.
	for _, size := range []int{100, 1000, 3000} {
		t.Run(fmt.Sprintf("%d unrelated mappings", size), func(t *testing.T) {
			start := map[int]int{100: 1, 1000: 101, 3000: 1001}[size]
			if _, err := db.Exec(ctx, "SELECT pg_temp.add_progress_catalog(?, ?)", start, size); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, "ANALYZE"); err != nil {
				t.Fatal(err)
			}
			withRole(t, func(tx context.Context) error {
				requested := patterns[1:2]
				observations := []ProjectionObservation{observation}
				if err := compare(tx, requested, observations); err != nil {
					return err
				}
				for _, plan := range []struct{ label, query string }{{"stage-one", stageOne}, {"directed", directed}} {
					if err := explainStopProgress(t, tx, fmt.Sprintf("progress_%d_%d", size, len(plan.label)), plan.label, plan.query, requested, observations, 1); err != nil {
						return err
					}
				}
				return nil
			})
		})
	}
}

type stopProgressPlan struct {
	NodeType      string             `json:"Node Type"`
	CTE           string             `json:"CTE Name"`
	TempRead      int                `json:"Temp Read Blocks"`
	TempWritten   int                `json:"Temp Written Blocks"`
	SortSpace     int                `json:"Sort Space Used"`
	SortType      string             `json:"Sort Space Type"`
	Relation      string             `json:"Relation Name"`
	Subplan       string             `json:"Subplan Name"`
	Rows          float64            `json:"Actual Rows"`
	Loops         float64            `json:"Actual Loops"`
	FilterRemoved float64            `json:"Rows Removed by Filter"`
	JoinRemoved   float64            `json:"Rows Removed by Join Filter"`
	Hit           int                `json:"Shared Hit Blocks"`
	Read          int                `json:"Shared Read Blocks"`
	Children      []stopProgressPlan `json:"Plans"`
}

func explainStopProgress(t *testing.T, ctx context.Context, name, label, query string, requested []ProjectionPattern, observations []ProjectionObservation, warmRuns int) error {
	t.Helper()
	native := strings.Replace(strings.Replace(query, "?", "$1", 1), "?", "$2", 1)
	if _, err := db.From(ctx).ExecContext(ctx, "PREPARE "+name+" (jsonb,jsonb) AS "+native); err != nil {
		return err
	}
	patternJSON, err := json.Marshal(requested)
	if err != nil {
		return err
	}
	observationJSON, err := json.Marshal(observations)
	if err != nil {
		return err
	}
	// The two literals contain only synthetic numeric fields.
	statement := fmt.Sprintf("EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) EXECUTE %s ('%s','%s')", name, patternJSON, observationJSON)
	for i := 0; i <= warmRuns; i++ {
		run := "reuse"
		if i == 0 {
			run = "first"
		}
		raw, err := db.SelectOne[string](ctx, statement)
		if err != nil {
			return err
		}
		var docs []struct {
			Plan      stopProgressPlan `json:"Plan"`
			Planning  float64          `json:"Planning Time"`
			Execution float64          `json:"Execution Time"`
		}
		if err := json.Unmarshal([]byte(raw), &docs); err != nil {
			return err
		}
		doc := docs[0]
		t.Logf("%s %s: Planning %.3f ms Execution %.3f ms rows %.0f loops %.0f buffers hit/read %d/%d temp read/written %d/%d",
			label, run, doc.Planning, doc.Execution, doc.Plan.Rows, doc.Plan.Loops, doc.Plan.Hit, doc.Plan.Read,
			doc.Plan.TempRead, doc.Plan.TempWritten)
		if i == warmRuns {
			reportStopProgressLookup(t, doc.Plan)
		}
	}
	return nil
}

func reportStopProgressLookup(t *testing.T, plan stopProgressPlan) {
	t.Helper()
	if plan.CTE == "alternatives" || plan.Subplan == "CTE ranked" || plan.NodeType == "WindowAgg" ||
		plan.NodeType == "Sort" || plan.JoinRemoved > 0 || plan.FilterRemoved > 0 {
		t.Logf("  %s %s %s rows %.2f loops %.0f filter removed %.2f join-filter removed %.2f sort %d kB %s",
			plan.NodeType, plan.Subplan, plan.CTE, plan.Rows, plan.Loops, plan.FilterRemoved, plan.JoinRemoved, plan.SortSpace, plan.SortType)
	}
	if plan.Relation == "line_route_mappings" || plan.Relation == "journey_pattern_stops" ||
		plan.Subplan == "CTE paths" || plan.Subplan == "CTE occurrences" {
		t.Logf("  %s%s rows %.2f loops %.0f filter removed %.2f join-filter removed %.2f buffers hit/read %d/%d",
			plan.Subplan, plan.Relation, plan.Rows, plan.Loops, plan.FilterRemoved, plan.JoinRemoved, plan.Hit, plan.Read)
	}
	for _, child := range plan.Children {
		reportStopProgressLookup(t, child)
	}
}
