package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/db"
)

func testStopProgressHTTPCardinality(t *testing.T, ctx context.Context, pattern ProjectionPattern) {
	t.Helper()
	discard := errors.New("discard synthetic catalog and GPS fixture")
	err := db.Transaction(ctx, func(tx context.Context) error {
		if err := seedRankingGeometry(tx, 293, 23); err != nil {
			return err
		}
		if _, err := db.Exec(tx, "SELECT pg_temp.add_progress_catalog(1, 1000)"); err != nil {
			return err
		}
		if _, err := db.Exec(tx, "ANALYZE"); err != nil {
			return err
		}
		if _, err := db.From(tx).ExecContext(tx, projectionPlannerSettings); err != nil {
			return err
		}

		stageThree := fmt.Sprintf(projectionSQL, operationalPaths, operationalOccurrences)
		stageTwo := strings.Replace(stageThree, projectionRankingBlock(stageThree), stageTwoProjectionRanking, 1)
		stageOne := fmt.Sprintf(projectionSQL, stageOneOperationalPaths, stageOneOperationalOccurrences)
		stageOne = strings.Replace(stageOne, projectionRankingBlock(stageOne), stageTwoProjectionRanking, 1)
		requested := []ProjectionPattern{pattern}
		patternJSON, err := json.Marshal(requested)
		if err != nil {
			return err
		}
		observations := []ProjectionObservation{
			{N: 0, Lat: -23.5501, Lng: -46.629},
			{N: 1, Lat: -23.5502, Lng: -46.627},
			{N: 2, Lat: -23.5503, Lng: -46.625},
			{N: 3, Lat: -23.5504, Lng: -46.623},
		}
		for _, count := range []int{3, 4} {
			t.Logf("fixed input: 1000 unrelated mappings, 293 segments, 23 stops, %d observations", count)
			observationJSON, err := json.Marshal(observations[:count])
			if err != nil {
				return err
			}
			var baseline []Projection
			for i, query := range []string{stageOne, stageTwo, stageThree} {
				label := fmt.Sprintf("stage-%d_gps-%d", i+1, count)
				name := fmt.Sprintf("regression_stage_%d_gps_%d", i+1, count)
				if err := explainStopProgress(t, tx, name, label, query, requested, observations[:count], 3); err != nil {
					return err
				}
				rows, err := db.Select[Projection](tx, query, string(patternJSON), string(observationJSON))
				if err != nil {
					return err
				}
				if i == 0 {
					baseline = rows
				}
				if len(rows) != count || !reflect.DeepEqual(baseline, rows) {
					return fmt.Errorf("%s did not preserve the fixed projection result", label)
				}
			}
		}
		return discard
	})
	if !errors.Is(err, discard) {
		t.Fatal(err)
	}
}
