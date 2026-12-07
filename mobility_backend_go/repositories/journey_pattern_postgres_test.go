package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
)

type cancelJourneyAfterSettings struct{}
type sqlStateError interface {
	error
	SQLState() string
}

func TestOfficialJourneyPatternsPostgres(t *testing.T) {
	socket := filepath.Clean(os.Getenv("OPE68_JOURNEY_FIXTURE_SOCKET"))
	if socket == "." {
		t.Skip("requires a fresh PostgreSQL fixture with pg_stat_statements and planning tracking enabled")
	}
	if filepath.Dir(socket) != "/tmp" || !strings.HasPrefix(filepath.Base(socket), "ope68-journey.") {
		t.Fatal("expected a disposable journey fixture directory under /tmp")
	}
	dsn := url.URL{Scheme: "postgres", User: url.User("ope68_journey"), Host: "localhost", Path: "/ope68_journey_fixture"}
	dsn.RawQuery = url.Values{"host": {socket}, "port": {"55474"}, "sslmode": {"disable"}}.Encode()
	conn, err := db.Open(db.Config{
		URL: dsn.String(), MaxConnections: 1,
		Listener: func(ctx context.Context, query db.ExecutedQuery) {
			if cancel, ok := ctx.Value(cancelJourneyAfterSettings{}).(context.CancelFunc); ok && query.SQL == officialJourneyPatternsPlanner {
				cancel()
			}
		},
	}, postgres.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(t.Context())

	execute := func(sql string) {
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
	execute("CREATE EXTENSION pg_stat_statements")
	execute(read("testdata/official_journey_patterns.sql"))
	canonical := "../../mobility_backend/database/postgresql/sql/"
	const view = "CREATE VIEW gtfs.operational_journey_pattern_mappings AS"
	_, definition, found := strings.Cut(read(canonical+"operational_pattern_approvals.up.sql"), view)
	if !found {
		t.Fatal("canonical eligibility view is missing")
	}
	execute(view + definition)
	execute(read(canonical + "operational_journey_pattern_geometry.up.sql"))

	repo := JourneyPattern{}
	initialSettings := readJourneyPlannerSettings(t, ctx)
	lineIDs := []int64{9, 10, 14}
	expectedIDs := [][]int64{{101, 202}, {202}, {}}
	baseline := make(map[int64]string, len(lineIDs))
	for _, lineID := range lineIDs {
		rows, err := db.Select[journeyPatternRow](ctx, officialJourneyPatternsQuery, lineID)
		if err != nil {
			t.Fatal(err)
		}
		patterns := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			pattern, err := formatPattern(row, "preview", true)
			if err != nil {
				t.Fatal(err)
			}
			if row.DerivedPatternCode != nil {
				addDerivation(pattern, row)
			}
			patterns = append(patterns, pattern)
		}
		baseline[lineID] = journeyJSON(t, patterns)
	}

	type planStats struct {
		BackendPID   int
		Name         string
		GenericPlans int64
		CustomPlans  int64
		Plans        int64
		Calls        int64
	}
	readPlan := func() planStats {
		t.Helper()
		const query = `SELECT pg_backend_pid() AS backend_pid, p.name, p.generic_plans, p.custom_plans, s.plans, s.calls
			FROM pg_prepared_statements p JOIN pg_stat_statements s ON p.statement = s.query
			WHERE p.statement = ? AND s.dbid = (SELECT oid FROM pg_database WHERE datname = current_database())`
		stats, err := db.SelectOne[planStats](ctx, query, strings.Replace(officialJourneyPatternsQuery, "?", "$1", 1))
		if err != nil {
			t.Fatal(err)
		}
		return stats
	}
	t.Run("equivalence and generic plan reuse across transactions", func(t *testing.T) {
		before := readPlan()
		for i, lineID := range lineIDs {
			patterns, err := repo.OfficialForLine(ctx, lineID)
			if err != nil {
				t.Fatal(err)
			}
			if got := journeyJSON(t, patterns); got != baseline[lineID] {
				t.Fatalf("line %d changed JSON\ngot  %s\nwant %s", lineID, got, baseline[lineID])
			}
			ids := make([]int64, 0, len(patterns))
			for _, pattern := range patterns {
				ids = append(ids, pattern["pattern_id"].(int64))
				if pattern["pattern_id"] == int64(202) && (pattern["is_derived"] != true ||
					pattern["derived_pattern_code"] != "8.1" || pattern["publication_status"] != "inactive") {
					t.Fatalf("line %d lost approved derivation metadata", lineID)
				}
			}
			if !slices.Equal(ids, expectedIDs[i]) {
				t.Fatalf("line %d pattern order or eligibility: %v", lineID, ids)
			}
			if readJourneyPlannerSettings(t, ctx) != initialSettings {
				t.Fatal("settings leaked after commit")
			}
		}

		after := readPlan()
		executions := int64(len(lineIDs))
		if after.BackendPID != before.BackendPID || after.Name != before.Name ||
			after.CustomPlans != before.CustomPlans || after.GenericPlans-before.GenericPlans != executions ||
			after.Calls-before.Calls != executions || after.Plans-before.Plans != 1 {
			t.Fatalf("expected one generic planning for %d executions on the same statement and backend; before=%+v after=%+v", executions, before, after)
		}
		t.Logf("same prepared statement across %d transactions: %d planning, %d generic executions, %d custom executions",
			executions, after.Plans-before.Plans, after.GenericPlans-before.GenericPlans, after.CustomPlans-before.CustomPlans)
	})

	t.Run("nested settings and query failure", func(t *testing.T) {
		err := db.Transaction(ctx, func(outer context.Context) error {
			if _, err := db.From(outer).ExecContext(outer, "SET LOCAL join_collapse_limit = 6; SET LOCAL from_collapse_limit = 5; SET LOCAL plan_cache_mode = force_custom_plan"); err != nil {
				return err
			}
			settings := readJourneyPlannerSettings(t, outer)
			patterns, err := repo.OfficialForLine(outer, 9)
			if err != nil {
				return err
			}
			if journeyJSON(t, patterns) != baseline[9] || readJourneyPlannerSettings(t, outer) != settings {
				t.Error("nested success changed the result or caller's settings")
			}
			if _, err := db.Exec(outer, "SET LOCAL ROLE ope68_journey_denied"); err != nil {
				return err
			}
			patterns, err = repo.OfficialForLine(outer, 9)
			if state, ok := errors.AsType[sqlStateError](err); patterns != nil || !ok || state.SQLState() != "42501" {
				t.Errorf("nested query did not propagate the permissions error: %v", err)
			}
			if readJourneyPlannerSettings(t, outer) != settings {
				t.Error("nested failure changed the caller's settings")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if readJourneyPlannerSettings(t, ctx) != initialSettings {
			t.Fatal("settings leaked after outer commit")
		}
	})

	t.Run("rollback on select failure", func(t *testing.T) {
		execute("SET ROLE ope68_journey_denied")
		t.Cleanup(func() { execute("RESET ROLE") })
		patterns, err := repo.OfficialForLine(ctx, 9)
		if state, ok := errors.AsType[sqlStateError](err); patterns != nil || !ok || state.SQLState() != "42501" {
			t.Fatalf("query did not propagate the permissions error: %v", err)
		}
		if readJourneyPlannerSettings(t, ctx) != initialSettings {
			t.Fatal("settings leaked after query failure")
		}
	})

	t.Run("rollback when canceled after settings", func(t *testing.T) {
		canceled, cancel := context.WithCancel(ctx)
		defer cancel()
		patterns, err := repo.OfficialForLine(context.WithValue(canceled, cancelJourneyAfterSettings{}, cancel), 9)
		if patterns != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation after SET LOCAL, got %v", err)
		}
		if readJourneyPlannerSettings(t, ctx) != initialSettings {
			t.Fatal("settings leaked after cancellation")
		}
	})
}

func readJourneyPlannerSettings(t *testing.T, ctx context.Context) [3]string {
	t.Helper()
	type settingsRow struct{ JoinLimit, FromLimit, PlanMode string }
	const query = `SELECT current_setting('join_collapse_limit') AS join_limit,
		current_setting('from_collapse_limit') AS from_limit, current_setting('plan_cache_mode') AS plan_mode`
	settings, err := db.SelectOne[settingsRow](ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	return [3]string{settings.JoinLimit, settings.FromLimit, settings.PlanMode}
}

func journeyJSON(t *testing.T, patterns []map[string]any) string {
	t.Helper()
	value, err := json.Marshal(patterns)
	if err != nil {
		t.Fatal(err)
	}
	return string(value)
}
