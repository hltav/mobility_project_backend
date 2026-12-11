package repositories

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"go.laravel.com/db"
)

func testPreparedProjection(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, pair := range [][2]int64{{1, 101}, {2, 202}} {
		version, err := db.SelectOne[string](ctx, "SELECT gtfs.prepare_pattern_geometry(?, ?)", pair[0], pair[1])
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("prepared pattern %d: %v", pair[1], version)
	}

	patterns := []ProjectionPattern{
		{MappingID: new(int64(1)), LineID: 9, FeedVersionID: 1, PatternID: 101},
		{MappingID: new(int64(2)), LineID: 10, FeedVersionID: 2, PatternID: 202},
	}

	patternJSON, err := json.Marshal(patterns)
	if err != nil {
		t.Fatal(err)
	}

	for _, size := range []int{1, 8, 64} {
		t.Run(fmt.Sprintf("observations_%d", size), func(t *testing.T) {
			observations := make([]ProjectionObservation, size)

			for i := range observations {
				observations[i] = ProjectionObservation{
					N:   i,
					Lat: float64(i%3-1) * 0.0001,
					Lng: 0.003 * float64(i%17) / 16,
				}
			}

			observationJSON, err := json.Marshal(observations)
			if err != nil {
				t.Fatal(err)
			}

			query := fmt.Sprintf(projectionSQL, operationalPaths, operationalOccurrences)

			_, err = db.TransactionValue(ctx, func(txCtx context.Context) (bool, error) {
				if _, err := db.From(txCtx).ExecContext(txCtx, projectionPlannerSettings); err != nil {
					return false, err
				}

				start := time.Now()
				reference, err := db.Select[Projection](txCtx, query, string(patternJSON), string(observationJSON))
				referenceTime := time.Since(start)
				if err != nil {
					return false, err
				}

				start = time.Now()
				prepared, err := db.Select[Projection](txCtx, preparedProjectionSQL, string(patternJSON), string(observationJSON))
				preparedTime := time.Since(start)
				if err != nil {
					return false, err
				}

				expected := len(patterns) * size
				if len(reference) != expected || len(prepared) != expected {
					t.Fatalf("expected %d rows, reference=%d prepared=%d", expected, len(reference), len(prepared))
				}

				for i := range reference {
					assertPreparedProjection(t, reference[i], prepared[i])
				}

				t.Logf("observations=%d rows=%d reference=%v prepared=%v", size, expected, referenceTime, preparedTime)
				return true, nil
			})

			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func assertPreparedProjection(t *testing.T, a, b Projection) {
	t.Helper()

	if a.N != b.N || a.PatternID != b.PatternID || a.FeedVersionID != b.FeedVersionID ||
		a.SegmentIndex != b.SegmentIndex || a.Ambiguous != b.Ambiguous ||
		a.ExpectedStops != b.ExpectedStops || !reflect.DeepEqual(a.GTFSDirectionID, b.GTFSDirectionID) {
		t.Fatalf("projection identity differs: reference=%+v prepared=%+v", a, b)
	}

	for _, field := range []struct {
		name      string
		a, b      float64
		tolerance float64
	}{
		{"along_m", a.AlongM, b.AlongM, 0.000001},
		{"lateral_m", a.LateralM, b.LateralM, 0.000001},
		{"total_m", a.TotalM, b.TotalM, 0.000001},
		{"latitude", a.ProjectedLat, b.ProjectedLat, 0.000000001},
		{"longitude", a.ProjectedLng, b.ProjectedLng, 0.000000001},
	} {
		if math.IsNaN(field.a) || math.IsNaN(field.b) || math.Abs(field.a-field.b) > field.tolerance {
			t.Errorf("%s differs: reference=%.12f prepared=%.12f", field.name, field.a, field.b)
		}
	}

	var stopsA, stopsB []map[string]any

	if err := json.Unmarshal(a.Stops, &stopsA); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b.Stops, &stopsB); err != nil {
		t.Fatal(err)
	}
	if len(stopsA) != len(stopsB) {
		t.Fatalf("stop count differs: %d != %d", len(stopsA), len(stopsB))
	}

	for i := range stopsA {
		for _, key := range []string{"along_m", "lateral_distance_m"} {
			x, okA := stopsA[i][key].(float64)
			y, okB := stopsB[i][key].(float64)

			if okA != okB || (okA && math.Abs(x-y) > 0.000001) {
				t.Errorf("stop %d field %s differs: %v != %v", i, key, stopsA[i][key], stopsB[i][key])
			}

			if okA && okB {
				delete(stopsA[i], key)
				delete(stopsB[i], key)
			}
		}

		if !reflect.DeepEqual(stopsA[i], stopsB[i]) {
			t.Errorf("stop %d differs: %v != %v", i, stopsA[i], stopsB[i])
		}
	}
}
