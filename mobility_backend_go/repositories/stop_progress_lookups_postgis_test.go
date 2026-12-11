package repositories

import (
	"cmp"
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/db"
)

func testStopProgressLookups(t *testing.T, ctx context.Context) {
	t.Helper()
	fixture, err := os.ReadFile("testdata/stop_progress_lookups.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Unprepared(ctx, string(fixture)); err != nil {
		t.Fatal(err)
	}
	initial := readJourneyPlannerSettings(t, ctx)

	t.Run("eligibility equivalence and prepared plan", func(t *testing.T) {
		lines := []struct {
			id       int64
			mappings []int64
		}{
			{9, []int64{1}}, {10, []int64{2}}, {11, nil}, {12, nil},
			{13, nil}, {14, nil}, {15, []int64{8, 9}}, {99, nil},
		}
		var baseline [][]ProgressMapping
		for _, line := range lines {
			rows, err := db.Select[ProgressMapping](ctx, stopProgressMappingsQuery+" /* baseline */", line.id, line.id)
			if err != nil {
				t.Fatal(err)
			}
			baseline = append(baseline, selectProgressMappings(rows))
		}
		verifyLookupPlan(t, ctx, stopProgressMappingsQuery, "WITH published AS (", len(lines), func() {
			for i, line := range lines {
				actual, err := (JourneyPattern{}).ForStopProgress(ctx, line.id)
				if err != nil {
					t.Fatal(err)
				}
				order := func(a, b ProgressMapping) int { return cmp.Compare(a.MappingID, b.MappingID) }
				slices.SortFunc(baseline[i], order)
				slices.SortFunc(actual, order)
				if !reflect.DeepEqual(actual, baseline[i]) {
					t.Fatalf("eligibility differs from baseline for line %d", line.id)
				}
				var ids []int64
				for _, row := range actual {
					ids = append(ids, row.MappingID)
				}
				if !slices.Equal(ids, line.mappings) || readJourneyPlannerSettings(t, ctx) != initial {
					t.Fatalf("unexpected mapping IDs or planner settings for line %d: %v", line.id, ids)
				}
			}
		})
	})

	t.Run("confirmed CP equivalence and prepared plan", func(t *testing.T) {
		cases := []struct {
			line, cl      int64
			sl            int
			feed, pattern int64
			valid         bool
		}{
			{9, 900, 1, 1, 101, true}, {10, 901, 2, 2, 202, true},
			{10, 900, 2, 2, 202, false}, {10, 901, 1, 2, 202, false},
			{10, 901, 2, 1, 202, false}, {11, 902, 2, 2, 203, false},
		}
		var baseline []map[int]PatternCode
		for _, c := range cases {
			rows, err := db.Select[confirmedPatternRow](ctx, confirmedPatternCodesQuery+" /* baseline */", c.line, c.cl, c.sl, c.feed, c.pattern)
			if err != nil {
				t.Fatal(err)
			}
			baseline = append(baseline, uniquePatternCodes(rows))
		}
		verifyLookupPlan(t, ctx, confirmedPatternCodesQuery, "WITH linked AS (", len(cases), func() {
			for i, c := range cases {
				actual, err := (OperationalStop{}).ConfirmedPatternCodes(ctx, c.line, c.cl, c.sl, c.feed, c.pattern)
				if err != nil {
					t.Fatal(err)
				}
				expected := map[int]PatternCode{}
				if c.valid {
					expected[20] = PatternCode{StopID: "stop-11", CP: 5002}
				}
				if !reflect.DeepEqual(actual, baseline[i]) || !reflect.DeepEqual(actual, expected) ||
					readJourneyPlannerSettings(t, ctx) != initial {
					t.Fatalf("unexpected CP codes or planner settings for case %d: %v", i, actual)
				}
			}
		})
	})

	t.Run("nested settings, errors and cancellation", func(t *testing.T) {
		lookups := []func(context.Context) error{
			func(ctx context.Context) error { _, err := (JourneyPattern{}).ForStopProgress(ctx, 9); return err },
			func(ctx context.Context) error {
				_, err := (OperationalStop{}).ConfirmedPatternCodes(ctx, 9, 900, 1, 1, 101)
				return err
			},
		}
		for _, lookup := range lookups {
			if err := db.Transaction(ctx, func(outer context.Context) error {
				if _, err := db.From(outer).ExecContext(outer, "SET LOCAL join_collapse_limit = 6; SET LOCAL from_collapse_limit = 5; SET LOCAL plan_cache_mode = force_custom_plan"); err != nil {
					return err
				}
				if err := lookup(outer); err != nil {
					return err
				}
				if got := readJourneyPlannerSettings(t, outer); got != ([3]string{"6", "5", "force_custom_plan"}) {
					t.Errorf("lookup changed the caller's settings: %v", got)
				}
				if _, err := db.Exec(outer, "SET LOCAL ROLE ope68_progress_denied"); err != nil {
					return err
				}
				if err := lookup(outer); err == nil {
					t.Error("expected nested permissions error")
				}
				if got := readJourneyPlannerSettings(t, outer); got != ([3]string{"6", "5", "force_custom_plan"}) {
					t.Errorf("nested rollback changed the caller's settings: %v", got)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			canceled, cancel := context.WithCancel(ctx)
			err := lookup(context.WithValue(canceled, cancelProjectionAfterSettings{}, cancel))
			cancel()
			if !errors.Is(err, context.Canceled) || readJourneyPlannerSettings(t, ctx) != initial {
				t.Fatalf("lookup failed to isolate cancellation: %v", err)
			}
		}
	})
}

func verifyLookupPlan(t *testing.T, ctx context.Context, query, prefix string, count int, run func()) {
	t.Helper()
	const read = `SELECT coalesce(sum(plans),0)::bigint FROM pg_stat_statements
		WHERE query LIKE ? AND dbid=(SELECT oid FROM pg_database WHERE datname=current_database())`
	before, err := db.SelectOne[int64](ctx, read, prefix+"%")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := db.SelectOne[int](ctx, "SELECT pg_backend_pid()")
	if err != nil {
		t.Fatal(err)
	}
	run()

	var native strings.Builder
	parts := strings.Split(query, "?")
	native.WriteString(parts[0])
	for i, part := range parts[1:] {
		native.WriteString("$" + strconv.Itoa(i+1))
		native.WriteString(part)
	}
	type prepared struct {
		PID                       int
		GenericPlans, CustomPlans int64
	}
	stats, err := db.SelectOne[prepared](ctx, `SELECT pg_backend_pid() AS pid,generic_plans,custom_plans
		FROM pg_prepared_statements WHERE statement=?`, native.String())
	if err != nil {
		t.Fatal(err)
	}
	after, err := db.SelectOne[int64](ctx, read, prefix+"%")
	if err != nil {
		t.Fatal(err)
	}
	if stats.PID != pid || stats.GenericPlans != int64(count) || stats.CustomPlans != 0 || after-before != 1 {
		t.Fatalf("expected one planning and %d generic executions on the original connection: %+v, planning delta %d", count, stats, after-before)
	}
	t.Logf("one planning and %d generic executions on one connection", count)
}
