package models

import (
	"encoding/json"
	"testing"
	"time"

	"go.laravel.com/numeric"
)

func TestLegacyTimestampsKeepUTCAndSixDecimalPlaces(t *testing.T) {
	at := time.Date(2026, 12, 5, 18, 5, 6, 123400000, time.FixedZone("BRT", -3*60*60))
	for _, record := range []any{
		User{CreatedAt: &at, EmailVerifiedAt: &at},
		Favorite{CreatedAt: &at},
		BusStop{CreatedAt: &at},
	} {
		fields := modelJSONFields(t, record)
		if string(fields["created_at"]) != `"2026-12-05T21:05:06.123400Z"` || string(fields["updated_at"]) != "null" {
			t.Errorf("%T timestamps = %s, %s", record, fields["created_at"], fields["updated_at"])
		}
	}
}

func TestPostgresDecimalsKeepLegacyJSONTypes(t *testing.T) {
	scaled, err := numeric.Parse("23.1234500")
	if err != nil {
		t.Fatal(err)
	}
	line := modelJSONFields(t, Line{OriginLat: new(23.12345), DestinationLat: &scaled})
	if string(line["origin_lat"]) != "23.12345" || string(line["destination_lat"]) != `"23.1234500"` || string(line["destination_lng"]) != "null" {
		t.Fatalf("line coordinates = %s, %s, %s", line["origin_lat"], line["destination_lat"], line["destination_lng"])
	}
	shape := modelJSONFields(t, Shape{DistanceTraveled: &scaled})
	if string(shape["distance_traveled"]) != "23.12345" {
		t.Fatalf("shape distance = %s", shape["distance_traveled"])
	}
}

func TestVehicleSnapshotDistinguishesMissingEmptyAndInvalidObservation(t *testing.T) {
	for _, payload := range []string{"", "null", "{}", "[1]", "[null]", "["} {
		if got := DecodeVehicleSnapshot([]byte(payload)); got != nil {
			t.Errorf("payload %q should be unavailable, got %v", payload, got)
		}
	}
	if empty := DecodeVehicleSnapshot([]byte("[]")); empty == nil || len(empty) != 0 {
		t.Fatalf("available empty snapshot = %v", empty)
	}
	observations := DecodeVehicleSnapshot([]byte(`[
		{"prefix":"5038","accessible":false,"captured_at":"2026-11-18T12:00:00.010Z","lat":-23.5640000,"lng":"-46.6530"},
		{"lat":"invalid","lng":-46.61,"prefix":"5039"},
		[]
	]`))
	if len(observations) != 3 {
		t.Fatalf("observations = %v", observations)
	}
	first, second := observations[0], observations[1]
	if first.Prefix == nil || *first.Prefix != "5038" || first.Lat == nil ||
		first.Lat.String() != "-23.5640000" || first.Lng == nil || first.Lng.String() != "-46.6530" ||
		first.CapturedAt == nil || *first.CapturedAt != "2026-11-18T12:00:00.010Z" {
		t.Fatalf("valid observation did not preserve provider values: %#v", first)
	}
	if second.Lat != nil || second.Lng == nil || second.Prefix == nil || *second.Prefix != "5039" {
		t.Fatalf("invalid field affected the rest of the observation: %#v", second)
	}
}

func modelJSONFields(t *testing.T, record any) map[string]json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}
