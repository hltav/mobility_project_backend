package repositories

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"go.laravel.com/db"
)

func testStopProgressJoin(t *testing.T, ctx context.Context) {
	t.Helper()

	rollback := errors.New("rollback join fixture")

	_, err := db.TransactionValue(ctx, func(txCtx context.Context) (bool, error) {
		verifyStopProgressJoin(t, txCtx)
		return false, rollback
	})

	if !errors.Is(err, rollback) {
		t.Fatalf("join fixture transaction: %v", err)
	}
}

func verifyStopProgressJoin(t *testing.T, ctx context.Context) {
	t.Helper()

	_, err := db.Unprepared(ctx, `
		CREATE OR REPLACE VIEW gtfs.active_journey_patterns AS
        SELECT p.*
        FROM gtfs.journey_patterns p
        JOIN ingest.feed_versions v
            ON v.id = p.feed_version_id
        JOIN ingest.feed_publications pub
            ON pub.feed_source_id = v.feed_source_id
           AND pub.active_feed_version_id = v.id
        WHERE v.state = 'ready';

        CREATE TABLE IF NOT EXISTS public.lines (
			id bigint PRIMARY KEY,
			provider text NOT NULL,
			sptrans_id bigint,
			sptrans_direction smallint
		);

		INSERT INTO public.lines (
			id, provider, sptrans_id, sptrans_direction
		)
		SELECT n, 'sptrans', 33000+n, 1
		FROM generate_series(9,15) n;
	`)
	if err != nil {
		t.Fatal(err)
	}

	for id := int64(9); id <= 15; id++ {
		expected, err := (JourneyPattern{}).ForStopProgress(ctx, id)
		if err != nil {
			t.Fatal(err)
		}

		line, actual, err := (Line{}).FindForStopProgress(ctx, id)
		if err != nil {
			t.Fatal(err)
		}

		if line == nil || line.ID != id || line.Provider != "sptrans" ||
			line.SPTransID == nil || *line.SPTransID != 33000+id ||
			line.SPTransDirection == nil || *line.SPTransDirection != 1 {
			t.Fatalf("invalid line identity: %+v", line)
		}

		if !reflect.DeepEqual(expected, actual) {
			t.Fatalf("line %d: expected=%+v actual=%+v", id, expected, actual)
		}

		t.Logf("line=%d eligible_patterns=%d equivalence=OK", id, len(actual))
	}

	line, mappings, err := (Line{}).FindForStopProgress(ctx, 999999)
	if err != nil || line != nil || len(mappings) != 0 {
		t.Fatalf("unexpected missing line result: %v %v %v", line, mappings, err)
	}

	t.Log("missing line: OK")
}
