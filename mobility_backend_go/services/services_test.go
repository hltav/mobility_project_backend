package services

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"app/models"
)

func TestSanctumTokenPrefixChecksumAndDigest(t *testing.T) {
	plain, digest := sanctumToken("ot_", "123456789")
	if plain != "ot_123456789cbf43926" {
		t.Fatalf("unexpected token format for fixed test entropy")
	}
	expected := sha256.Sum256([]byte(plain))
	if digest != hex.EncodeToString(expected[:]) {
		t.Fatal("stored token must be the SHA-256 of the complete plaintext token")
	}
}

func TestPredictionSnapshotKeyAndAbsentData(t *testing.T) {
	if key, ok := predictionSnapshotKey(246, 2); !ok || key != "sptrans:prediction:v1:cl:246:sl:2" {
		t.Fatalf("snapshot key = %q", key)
	}
	for _, input := range [][2]int{{0, 1}, {246, 0}, {246, 3}} {
		if _, ok := predictionSnapshotKey(int64(input[0]), input[1]); ok {
			t.Fatalf("accepted invalid identity %v", input)
		}
	}
	for _, raw := range []string{"", "null", "[]", "{}", "{invalid}"} {
		if got := predictionSnapshotObject([]byte(raw)); got != nil {
			t.Fatalf("invalid snapshot %q = %s", raw, got)
		}
	}
	if got := predictionSnapshotObject([]byte(`{"status":"empty"}`)); got == nil {
		t.Fatal("an explicit provider status must remain distinguishable from absent data")
	}
}

func TestOperationalStopIdentityRejectsMismatches(t *testing.T) {
	line := &models.Line{ID: 9, Provider: "sptrans", SPTransID: new(int64(15)), SPTransDirection: new(int16(2))}
	for _, tc := range []struct {
		line  *models.Line
		input OperationalStopInput
		want  string
	}{
		{nil, OperationalStopInput{}, "operational_line_not_found"},
		{&models.Line{Provider: "other"}, OperationalStopInput{}, "operational_identity_unconfirmed"},
		{line, OperationalStopInput{SPTransLineID: new(int64(16))}, "operational_identity_mismatch"},
		{line, OperationalStopInput{SPTransDirection: new(1)}, "operational_identity_mismatch"},
	} {
		if got, reason := resolveOperationalStopLine(tc.line, tc.input); got != nil || reason != tc.want {
			t.Fatalf("identity = %v, reason = %q, want %q", got, reason, tc.want)
		}
	}
	got, reason := resolveOperationalStopLine(line, OperationalStopInput{})
	if reason != "" || got == nil || *got != (OperationalLineIdentity{9, 15, 2}) {
		t.Fatalf("confirmed identity = %v, reason = %q", got, reason)
	}
}

func TestOfficialETAUsesConfirmedIdentityAndCrossesMidnight(t *testing.T) {
	const snapshot = `{
		"schema_version":1,"source":"sptrans","sptrans_line_id":15,"sptrans_direction":2,"status":"available",
		"fetched_at":"2026-11-19T02:59:52Z","valid_until":"2026-11-19T03:00:12Z",
		"predictions":{"hr":"23:59","ps":[{"cp":831,"vs":[{"p":"5055","ta":"2026-11-19T02:59:40Z","t":"00:02"}]}]}
	}`
	now := time.Date(2026, 11, 19, 2, 59, 55, 0, time.UTC)
	eta := (OfficialPredictionETA{}).ForStop(json.RawMessage(snapshot), 15, 2, "5055", 831, now)
	if eta.Status != "available" || eta.Reason != nil || *eta.ETASeconds != 125 || *eta.ETAMinutes != 3 ||
		*eta.PredictedArrivalAt != "2026-11-19T00:02:00-03:00" || *eta.ObservedAt != "2026-11-19T02:59:40+00:00" {
		t.Fatalf("midnight ETA = %#v", eta)
	}
	mismatch := (OfficialPredictionETA{}).ForStop(json.RawMessage(snapshot), 15, 1, "5055", 831, now)
	if *mismatch.Reason != "prediction_snapshot_or_identity_unavailable" || *mismatch.DiagnosticReason != "snapshot_direction_mismatch" {
		t.Fatalf("identity mismatch = %#v", mismatch)
	}
	expired := (OfficialPredictionETA{}).ForStop(json.RawMessage(snapshot), 15, 2, "5055", 831, now.Add(17*time.Second))
	if *expired.Reason != "prediction_expired_or_invalid_time" {
		t.Fatalf("expired ETA = %#v", expired)
	}
	missing := (OfficialPredictionETA{}).ForStop(json.RawMessage(snapshot), 15, 2, "5055", 832, now)
	if *missing.Reason != "prediction_vehicle_stop_missing_or_ambiguous" {
		t.Fatalf("missing CP = %#v", missing)
	}
}

func TestOfficialETASnapshotDiagnosticsKeepStablePublicReason(t *testing.T) {
	for _, tc := range []struct {
		raw    string
		reason string
	}{
		{`{}`, "snapshot_missing_or_unreadable"},
		{`{"schema_version":"1"}`, "snapshot_schema_mismatch"},
		{`{"schema_version":1,"source":"other"}`, "snapshot_source_mismatch"},
		{`{"schema_version":1,"source":"sptrans","sptrans_line_id":99}`, "snapshot_cl_mismatch"},
		{`{"schema_version":1,"source":"sptrans","sptrans_line_id":15,"sptrans_direction":2,"status":"empty"}`, "provider_returned_no_predictions"},
		{`{"schema_version":1,"source":"sptrans","sptrans_line_id":15,"sptrans_direction":2,"status":"provider_error"}`, "provider_collection_failed"},
		{`{"schema_version":1,"source":"sptrans","sptrans_line_id":15,"sptrans_direction":2,"status":"available","provider_error_code":42}`, "snapshot_contains_provider_error"},
	} {
		got := (OfficialPredictionETA{}).ForStop(json.RawMessage(tc.raw), 15, 2, "5055", 831, time.Time{})
		if got.Reason == nil || *got.Reason != "prediction_snapshot_or_identity_unavailable" ||
			got.DiagnosticReason == nil || *got.DiagnosticReason != tc.reason || got.ETASeconds != nil {
			t.Fatalf("wanted diagnostic %q, got %#v", tc.reason, got)
		}
	}
}
