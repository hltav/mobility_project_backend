package gtfsstudio

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"mobility_processor/internal/database"
	"mobility_processor/internal/gtfs/parser"
	"mobility_processor/internal/normalizer"
)

func TestMergeRulesRetainsPreviousDerivations(t *testing.T) {
	previous := normalizer.Rule{Parent: 11, Route: "old", Shape: "old-shape", Evidence: "previous review",
		Segments: []normalizer.Segment{{Line: 41, Start: 1, End: 9}, {Line: 42, Start: 9, End: 17}}}
	next := normalizer.Rule{Parent: 7, Route: "new", Shape: "new-shape", Evidence: "new review",
		Segments: []normalizer.Segment{{Line: 43, Start: 1, End: 8}, {Line: 44, Start: 8, End: 16}}}
	plan := normalizer.Config{Experimental: true, Feed: 19, Checksum: "canonical", Rules: []normalizer.Rule{next}}
	existing := plan
	existing.Rules = []normalizer.Rule{previous}
	got, err := mergeRules(plan, []normalizer.Config{existing, existing})
	if err != nil || !reflect.DeepEqual(got, []normalizer.Rule{next, previous}) {
		t.Fatalf("lost or duplicated rules: %+v, %v", got, err)
	}
	existing.Checksum = "different"
	if _, err = mergeRules(plan, []normalizer.Config{existing}); !errors.Is(err, parser.ErrChecksumMismatch) {
		t.Fatalf("expected source mismatch for earlier rules, got %v", err)
	}
}

func TestStudioFailedJobRetryKeepsIdentityAndFailure(t *testing.T) {
	if os.Getenv("PROCESSOR_POSTGRES_TESTS") != "1" {
		t.Skip("isolated PostgreSQL opt-in required")
	}
	cfg, err := database.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database != "open_transit_test" || cfg.Host != "postgres" {
		t.Fatal("refusing writes outside the dedicated PostgreSQL test database/network")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := database.OpenFromEnv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano()))))
	id, err := startAttempt(ctx, tx, hash, "71", `{"code":"fixture"}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE ingest.gtfs_studio_jobs SET state='failed',
 error_code='normalization_failed',finished_at=clock_timestamp() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	retry, err := startAttempt(ctx, tx, hash, "72", `{"code":"fixture"}`)
	if err != nil || retry != id {
		t.Fatalf("did not retry same job: %d, %v", retry, err)
	}
	if _, err = startAttempt(ctx, tx, hash, "73", `{"code":"fixture"}`); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("running retry was accepted twice: %v", err)
	}
	var attempts int
	var actor, state string
	var failure []byte
	if err = tx.QueryRowContext(ctx, `SELECT attempts,actor,state,failure_history
 FROM ingest.gtfs_studio_jobs WHERE id=$1`, id).Scan(&attempts, &actor, &state, &failure); err != nil {
		t.Fatal(err)
	}
	var history []struct {
		Attempt int    `json:"attempt"`
		Actor   string `json:"actor"`
		Code    string `json:"error_code"`
	}
	if err = json.Unmarshal(failure, &history); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || actor != "72" || state != "running" || len(history) != 1 ||
		history[0].Attempt != 1 || history[0].Actor != "71" || history[0].Code != "normalization_failed" {
		t.Fatalf("retry or history incorrect: %d %s %s %s", attempts, actor, state, failure)
	}
}
