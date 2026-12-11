package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
)

type cancelProjectionAfterSettings struct{}

func TestVehicleProgressPostGIS(t *testing.T) {
	socket := filepath.Clean(os.Getenv("OPE68_PROGRESS_FIXTURE_SOCKET"))
	if socket == "." {
		t.Skip("requires a new disposable PostgreSQL/PostGIS database with planning statistics enabled")
	}
	if filepath.Dir(socket) != "/tmp" || !strings.HasPrefix(filepath.Base(socket), "ope68-progress.") {
		t.Fatal("expected a disposable progress fixture directory under /tmp")
	}
	dsn := url.URL{Scheme: "postgres", User: url.User("ope68_progress"), Host: "localhost", Path: "/ope68_progress_fixture"}
	dsn.RawQuery = url.Values{"host": {socket}, "port": {"55475"}, "sslmode": {"disable"}}.Encode()
	conn, err := db.Open(db.Config{
		URL: dsn.String(), MaxConnections: 1,
		Listener: func(ctx context.Context, query db.ExecutedQuery) {
			if cancel, ok := ctx.Value(cancelProjectionAfterSettings{}).(context.CancelFunc); ok && (query.SQL == projectionPlannerSettings ||
				query.SQL == officialJourneyPatternsPlanner) {
				cancel()
			}
		},
	}, postgres.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(t.Context())

	execute := func(t *testing.T, sql string) {
		t.Helper()
		if _, err := db.Unprepared(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	execute(t, read("testdata/vehicle_progress_postgis.sql"))
	canonical := "../../mobility_backend/database/postgresql/sql/"
	const view = "CREATE VIEW gtfs.operational_journey_pattern_mappings AS"
	_, definition, found := strings.Cut(read(canonical+"operational_pattern_approvals.up.sql"), view)
	if !found {
		t.Fatal("canonical eligibility view is missing")
	}
	execute(t, view+definition)
	execute(t, read(canonical+"operational_journey_pattern_geometry.up.sql"))
	execute(t, read(canonical+"operational_vehicle_progress_geometry.up.sql"))

	const prepared = "../database/migrations/sql/"
	for _, migration := range []string{
		"prepared_pattern_geometry.up.sql",
		"prepare_pattern_geometry.up.sql",
		"prepared_geometry_permissions.up.sql",
		"prepared_geometry_views.up.sql",
	} {
		execute(t, read(prepared+migration))
	}

	type plannerSettings struct{ JoinLimit, FromLimit, PlanMode string }
	settings := func(t *testing.T, ctx context.Context) plannerSettings {
		t.Helper()
		const query = `SELECT current_setting('join_collapse_limit') AS join_limit,
			current_setting('from_collapse_limit') AS from_limit, current_setting('plan_cache_mode') AS plan_mode`
		result, err := db.SelectOne[plannerSettings](ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	t.Run("line_eligibility_join", func(t *testing.T) {
		testStopProgressJoin(t, ctx)
	})

	t.Run("prepared_equivalence", func(t *testing.T) {
		discard := errors.New("discard prepared equivalence fixture")

		err := db.Transaction(ctx, func(tx context.Context) error {
			testPreparedProjection(t, tx)
			return discard
		})

		if !errors.Is(err, discard) {
			t.Fatal(err)
		}
	})

	initial := settings(t, ctx)
	repo := VehicleProgress{}
	patterns := []ProjectionPattern{
		{MappingID: new(int64(1)), LineID: 9, FeedVersionID: 1, PatternID: 101},
		{MappingID: new(int64(2)), LineID: 10, FeedVersionID: 2, PatternID: 202},
		{MappingID: new(int64(3)), LineID: 11, FeedVersionID: 2, PatternID: 203},
		{MappingID: new(int64(4)), LineID: 12, FeedVersionID: 2, PatternID: 204},
		{MappingID: new(int64(5)), LineID: 13, FeedVersionID: 2, PatternID: 205},
		{MappingID: new(int64(6)), LineID: 14, FeedVersionID: 3, PatternID: 301},
	}
	firstObservation := ProjectionObservation{N: 0, Lat: 0.0001, Lng: 0.0015}
	for _, mode := range []struct {
		name                       string
		preview                    bool
		paths, occurrences, marker string
		wantIDs                    []int64
	}{
		{"operational", false, operationalPaths, operationalOccurrences, "FROM gtfs.operational_journey_pattern_paths", []int64{101, 202}},
		{"preview", true, previewPaths, previewOccurrences, "FROM requested r JOIN gtfs.journey_patterns", []int64{101, 202, 203, 204, 205}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			query := fmt.Sprintf(projectionSQL, mode.paths, mode.occurrences)
			stageTwo := strings.Replace(query, projectionRankingBlock(query), stageTwoProjectionRanking, 1)
			original := strings.Replace(stageTwo, "alternatives AS MATERIALIZED (", "alternatives AS (", 1)
			nativeSQL := strings.Replace(strings.Replace(query, "?", "$1", 1), "?", "$2", 1)
			type preparedStats struct {
				PID                       int
				Name                      string
				GenericPlans, CustomPlans int64
			}
			readPrepared := func() preparedStats {
				t.Helper()
				const prepared = `SELECT pg_backend_pid() AS pid, name, generic_plans, custom_plans
					FROM pg_prepared_statements WHERE statement = ?`
				result, err := db.SelectOne[preparedStats](ctx, prepared, nativeSQL)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			readPlanningCount := func() int64 {
				t.Helper()
				// pg_stat_statements normalizes SQL literals, unlike pg_prepared_statements.
				const stats = `SELECT coalesce(sum(plans),0)::bigint FROM pg_stat_statements
					WHERE query LIKE 'WITH requested AS (%' AND strpos(query, 'WINDOW target AS (') > 0
					AND strpos(query, ?) > 0 AND dbid = (SELECT oid FROM pg_database WHERE datname=current_database())`
				count, err := db.SelectOne[int64](ctx, stats, mode.marker)
				if err != nil {
					t.Fatal(err)
				}
				return count
			}
			var firstPrepared preparedStats
			for _, size := range []int{1, 8, 64} {
				observations := make([]ProjectionObservation, size)
				observations[0] = firstObservation
				for i := 1; i < size; i++ {
					observations[i] = ProjectionObservation{N: i, Lat: 0.0001, Lng: 0.0001 + float64(i%27)*0.0001}
				}
				patternJSON, err := json.Marshal(patterns)
				if err != nil {
					t.Fatal(err)
				}
				observationJSON, err := json.Marshal(observations)
				if err != nil {
					t.Fatal(err)
				}
				started := time.Now()
				want, err := db.Select[Projection](ctx, original, string(patternJSON), string(observationJSON))
				originalElapsed := time.Since(started)
				if err != nil {
					t.Fatal(err)
				}
				started = time.Now()
				got, err := repo.Project(ctx, patterns, observations, mode.preview)
				optimizedElapsed := time.Since(started)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("projection differs from original SQL for %d observations", size)
				}
				t.Logf("fixture with %d requested patterns and %d observations: original %s, optimized %s", len(patterns), size, originalElapsed, optimizedElapsed)
				if len(got) != size*len(mode.wantIDs) {
					t.Fatalf("got %d rows for %d observations, expected %d patterns per observation", len(got), size, len(mode.wantIDs))
				}
				for i, row := range got {
					if row.N != int64(i/len(mode.wantIDs)) || row.PatternID != mode.wantIDs[i%len(mode.wantIDs)] {
						t.Fatalf("unexpected projection order or eligibility at row %d: pattern=%d observation=%d", i, row.PatternID, row.N)
					}
				}
				if size == 1 {
					assertFixtureProjection(t, got)
					firstPrepared = readPrepared()
				}
				if settings(t, ctx) != initial {
					t.Fatal("planner settings leaked after commit")
				}
			}
			last := readPrepared()
			if last.PID != firstPrepared.PID || last.Name != firstPrepared.Name ||
				last.GenericPlans-firstPrepared.GenericPlans != 2 ||
				last.CustomPlans != firstPrepared.CustomPlans ||
				last.CustomPlans != 0 || readPlanningCount() != 1 {
				t.Fatalf("expected one planning and three generic executions on the same connection: first=%+v last=%+v planning=%d", firstPrepared, last, readPlanningCount())
			}
			t.Log("pg_stat_statements and pg_prepared_statements: one planning for three generic executions")
		})
	}

	t.Run("fixed HTTP cardinality", func(t *testing.T) {
		testStopProgressHTTPCardinality(t, ctx, patterns[1])
	})

	t.Run("projection ranking", func(t *testing.T) {
		testStopProgressRanking(t, ctx, patterns[1])
	})

	t.Run("directed mapping lookup", func(t *testing.T) {
		testDirectedStopProgress(t, ctx, patterns, firstObservation)
	})

	t.Run("transaction isolation", func(t *testing.T) {
		isPermissionError := func(err error) bool {
			state, ok := errors.AsType[interface {
				error
				SQLState() string
			}](err)
			return ok && state.SQLState() == "42501"
		}
		if err := db.Transaction(ctx, func(outer context.Context) error {
			if _, err := db.From(outer).ExecContext(outer, "SET LOCAL join_collapse_limit = 6; SET LOCAL from_collapse_limit = 5; SET LOCAL plan_cache_mode = force_custom_plan"); err != nil {
				return err
			}
			expected := settings(t, outer)
			if _, err := repo.Project(outer, patterns, []ProjectionObservation{firstObservation}, false); err != nil {
				return err
			}
			if settings(t, outer) != expected {
				t.Error("nested success changed the caller's settings")
			}
			if _, err := db.Exec(outer, "SET LOCAL ROLE ope68_progress_denied"); err != nil {
				return err
			}
			if result, err := repo.Project(outer, patterns, []ProjectionObservation{firstObservation}, true); result != nil || !isPermissionError(err) {
				t.Errorf("nested query did not return a permissions error: %v", err)
			}
			if settings(t, outer) != expected {
				t.Error("nested failure changed the caller's settings")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		execute(t, "SET ROLE ope68_progress_denied")
		result, err := repo.Project(ctx, patterns, []ProjectionObservation{firstObservation}, false)
		execute(t, "RESET ROLE")
		if result != nil || !isPermissionError(err) || settings(t, ctx) != initial {
			t.Fatalf("top-level failure leaked settings or did not return a permissions error: %v", err)
		}

		canceled, cancel := context.WithCancel(ctx)
		defer cancel()
		result, err = repo.Project(context.WithValue(canceled, cancelProjectionAfterSettings{}, cancel), patterns, []ProjectionObservation{firstObservation}, true)
		if result != nil || !errors.Is(err, context.Canceled) || settings(t, ctx) != initial {
			t.Fatalf("cancellation leaked settings or returned an unexpected error: %v", err)
		}
	})

	t.Run("stop progress lookups", func(t *testing.T) {
		testStopProgressLookups(t, ctx)
	})
}

func assertFixtureProjection(t *testing.T, rows []Projection) {
	t.Helper()
	original, derived := rows[0], rows[1]
	if original.Ambiguous || original.SegmentIndex != 2 || !derived.Ambiguous ||
		math.Abs(original.AlongM-166.979) > 0.05 || math.Abs(original.LateralM-11.057) > 0.05 ||
		math.Abs(original.TotalM-333.958) > 0.05 ||
		math.Abs(original.ProjectedLng-0.0015) > 1e-9 || math.Abs(original.ProjectedLat) > 1e-9 {
		t.Fatalf("unexpected projection of the equatorial segment or coincident return segments: original=%+v derived=%+v", original, derived)
	}
	for _, projection := range rows[:2] {
		var stops []struct {
			ID       int64 `json:"id"`
			Sequence int   `json:"pattern_sequence"`
		}
		if err := json.Unmarshal(projection.Stops, &stops); err != nil {
			t.Fatal(err)
		}
		if projection.ExpectedStops != 3 || len(stops) != 3 || stops[0].ID != 10 ||
			stops[1].ID != 11 || stops[2].ID != 10 || stops[0].Sequence != 10 ||
			stops[1].Sequence != 20 || stops[2].Sequence != 30 {
			t.Fatalf("unexpected stop occurrence order for pattern %d: %+v", projection.PatternID, stops)
		}
	}
}
