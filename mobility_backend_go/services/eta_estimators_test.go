package services

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"testing"
	"time"
)

var estimatorFixtureNow = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func anchoredFixture(t *testing.T, distances []float64, seconds map[int]int) (map[string]any, map[string]any, json.RawMessage, []map[string]any) {
	t.Helper()
	now := estimatorFixtureNow
	predictions := []map[string]any{}
	for i, value := range seconds {
		predictions = append(predictions, map[string]any{"cp": 1000 + i, "vs": []map[string]any{{
			"p": "bus-A", "t": now.Add(time.Duration(value) * time.Second).In(saoPaulo).Format("15:04:05"),
			"ta": now.Format(providerISO8601),
		}}})
	}
	raw, err := json.Marshal(map[string]any{
		"schema_version": 1, "source": "sptrans", "status": "available", "sptrans_line_id": 99, "sptrans_direction": 2,
		"fetched_at": now.Format(providerISO8601), "valid_until": now.Add(20 * time.Second).Format(providerISO8601),
		"predictions": map[string]any{"hr": "09:00", "ps": predictions},
	})
	if err != nil {
		t.Fatal(err)
	}
	stops := make([]map[string]any, len(distances))
	for i, distance := range distances {
		eta := UnavailablePredictionETA("confirmed_stop_cp_or_occurrence_missing")
		if _, exists := seconds[i]; exists {
			eta = (OfficialPredictionETA{}).ForStop(raw, 99, 2, "bus-A", int64(1000+i), now)
		}
		stops[i] = map[string]any{
			"stop_id": fmt.Sprintf("stop-%d", i), "stop_sequence": 10 + i, "distance_remaining_m": distance,
			"eta_status": eta.Status, "eta_minutes": nullableETAValue(eta.ETAMinutes), "eta": predictionETARecord(eta),
		}
	}
	vehicle := map[string]any{
		"operational_line_id": 7, "sptrans_line_id": 99, "sptrans_direction": 2, "feed_version_id": 10,
		"pattern_id": 20, "gtfs_direction_id": 0, "vehicle_prefix": "bus-A", "match_status": "matched",
		"observed_at": now.Format(providerISO8601), "upcoming_stops": stops, "eta": stops[0]["eta"],
		"eta_minutes": stops[0]["eta_minutes"],
		"next_stop":   map[string]any{"gtfs_stop_id": stops[0]["stop_id"], "pattern_sequence": stops[0]["stop_sequence"]},
	}
	pattern := map[string]any{"feed_version_id": 10, "pattern_id": 20, "gtfs_direction_id": 0,
		"publication_status": "inactive", "operationally_eligible": true, "matching_status": "confirmed"}
	return vehicle, pattern, raw, stops
}

func TestAnchoredETAInterpolatesWithoutExtrapolating(t *testing.T) {
	v, p, raw, original := anchoredFixture(t, []float64{100, 200, 300, 400}, map[int]int{0: 120, 2: 240})
	out := (AnchoredETAEstimator{}).Estimate(v, p, raw, estimatorFixtureNow, nil)
	stops, _ := etaRecords(out["upcoming_stops"])
	eta := etaMap(stops[1]["eta"])
	if eta["eta_seconds"] != int64(180) || stops[1]["eta_minutes"] != int64(3) ||
		stops[1]["eta_status"] != "estimated" || eta["source"] != "sptrans_anchored_distance" || eta["reference_stop_code"] != nil {
		t.Fatalf("interpolated stop = %v", stops[1])
	}
	for _, i := range []int{0, 2, 3} {
		if !reflect.DeepEqual(original[i], stops[i]) || original[1]["eta_status"] != "unavailable" {
			t.Fatalf("original stop %d or input was changed", i)
		}
	}
}

func TestAnchoredETABeforeFirstRequiresOptInAndExactOccurrence(t *testing.T) {
	v, p, raw, _ := anchoredFixture(t, []float64{64, 739, 1125, 1494, 1866, 2380, 2771}, map[int]int{2: 180, 3: 300, 4: 420, 5: 540, 6: 600})
	a := AnchoredETAEstimator{}
	out := a.Estimate(v, p, raw, estimatorFixtureNow, nil)
	stops, _ := etaRecords(out["upcoming_stops"])
	if stops[0]["eta_minutes"] != nil || stops[1]["eta_minutes"] != nil {
		t.Fatal("the before-first path must be opt-in")
	}
	opts := map[string]any{"before_first_enabled": true}
	out = a.Estimate(v, p, raw, estimatorFixtureNow, opts)
	stops, _ = etaRecords(out["upcoming_stops"])
	for i, minutes := range []int64{1, 2, 3, 5, 7, 9, 10} {
		if stops[i]["eta_minutes"] != minutes {
			t.Fatalf("stop %d minutes = %v", i, stops[i]["eta_minutes"])
		}
	}
	if etaMap(stops[1]["eta"])["eta_seconds"] != int64(119) || out["eta_minutes"] != int64(1) ||
		!reflect.DeepEqual(out["eta"], etaMap(out["next_stop"])["eta"]) {
		t.Fatalf("before-first result = %v", out)
	}
	v["next_stop"] = map[string]any{"gtfs_stop_id": "stop-0", "pattern_sequence": 999}
	out = a.Estimate(v, p, raw, estimatorFixtureNow, opts)
	if _, hasETA := etaMap(out["next_stop"])["eta"]; hasETA || out["eta_minutes"] != nil {
		t.Fatal("ETA was applied to a different occurrence")
	}
}

func TestAnchoredETARejectsInvalidInputAndPreservesOfficialStops(t *testing.T) {
	a := AnchoredETAEstimator{}
	now := estimatorFixtureNow
	v, p, raw, stops := anchoredFixture(t, []float64{100, 200, 300}, map[int]int{0: 120, 2: 240})
	reject := func(vehicle map[string]any, snapshot json.RawMessage, at time.Time, limits map[string]any) {
		t.Helper()
		if got := a.Estimate(vehicle, p, snapshot, at, limits); !reflect.DeepEqual(vehicle, got) {
			t.Fatalf("estimator changed an ineligible result: %v", got)
		}
	}
	reject(v, nil, now, nil)
	reject(v, raw, now.Add(20*time.Second), nil)
	for key, value := range map[string]any{"vehicle_prefix": "bus-B", "sptrans_direction": 1, "sptrans_line_id": 100,
		"feed_version_id": 11, "pattern_id": 21, "gtfs_direction_id": 1, "match_status": "provisional"} {
		changed := maps.Clone(v)
		changed[key] = value
		reject(changed, raw, now, nil)
	}
	for _, distances := range [][]float64{{100, 200, 300}, {100, 100, 100}} {
		backwards, _, snapshot, _ := anchoredFixture(t, distances, map[int]int{0: 240, 2: 120})
		reject(backwards, snapshot, now, nil)
	}
	for _, invalid := range []any{-1, math.Inf(1), math.NaN(), "invalid"} {
		changed := maps.Clone(v)
		bad := maps.Clone(stops[1])
		bad["distance_remaining_m"] = invalid
		changed["upcoming_stops"] = []map[string]any{stops[0], bad, stops[2]}
		out := a.Estimate(changed, p, raw, now, nil)
		got, _ := etaRecords(out["upcoming_stops"])
		if got[1]["eta_status"] != "unavailable" {
			t.Fatalf("estimated invalid distance: %v", invalid)
		}
	}
	repeated := maps.Clone(stops[1])
	repeated["stop_id"] = "stop-0"
	v["upcoming_stops"] = []map[string]any{stops[0], repeated, stops[2]}
	reject(v, raw, now, nil)
	v["upcoming_stops"] = stops
	for _, limits := range []map[string]any{{"max_gap_m": 100}, {"max_gap_seconds": 60}, {"enabled": false}} {
		reject(v, raw, now, limits)
	}
	empty, _, emptySnapshot, _ := anchoredFixture(t, []float64{100, 200, 300}, nil)
	reject(empty, emptySnapshot, now, map[string]any{"before_first_enabled": true})
}

func TestAnchoredETABeforeFirstRequiresFreshGPSAndBoundedSpeed(t *testing.T) {
	v, p, raw, _ := anchoredFixture(t, []float64{50, 1000}, map[int]int{1: 180})
	a := AnchoredETAEstimator{}
	for key, limit := range map[string]any{"before_first_max_speed_mps": 2, "before_first_max_distance_m": 500} {
		if got := a.Estimate(v, p, raw, estimatorFixtureNow, map[string]any{"before_first_enabled": true, key: limit}); !reflect.DeepEqual(v, got) {
			t.Fatalf("changed result outside %s", key)
		}
	}
	v["observed_at"] = estimatorFixtureNow.Add(-21 * time.Second).Format(providerISO8601)
	if got := a.Estimate(v, p, raw, estimatorFixtureNow, map[string]any{"before_first_enabled": true}); !reflect.DeepEqual(v, got) {
		t.Fatal("used stale GPS")
	}
}

func observedFixture() []map[string]any {
	current := map[string]any{
		"operational_line_id": 7, "sptrans_line_id": 99, "sptrans_direction": 2,
		"vehicle_prefix": "000bus-A", "feed_version_id": 10, "pattern_id": 20, "gtfs_direction_id": 0,
		"journey_instance_id": "synthetic-run-A", "lap_index": 0, "match_status": "matched",
		"projection_ambiguous": false, "lateral_distance_m": 3.0, "shape_length_m": 5000.0,
		"observed_at": estimatorFixtureNow.Format(providerISO8601), "along_m": 400.0,
	}
	previous := maps.Clone(current)
	previous["observed_at"] = estimatorFixtureNow.Add(-30 * time.Second).Format(providerISO8601)
	previous["along_m"] = 100.0
	return []map[string]any{previous, current}
}

func TestObservedTravelETAUsesMetresAgeAndContinuity(t *testing.T) {
	a := ObservedTravelETAEstimator{}
	now := estimatorFixtureNow
	rows := observedFixture()
	got := a.Estimate(rows, 600, now, nil, nil)
	if got["status"] != "estimated" || got["source"] != observedTravelSource || got["speed_mps"] != 10.0 ||
		got["eta_seconds"] != int64(60) || got["eta_minutes"] != int64(1) ||
		got["predicted_arrival_at"] != "2026-11-20T09:01:00-03:00" || got["valid_until"] != "2026-11-20T12:00:15.000000+00:00" ||
		got["experimental"] != true || got["reference_stop_code"] != nil {
		t.Fatalf("estimated result = %v", got)
	}
	rows[0]["observed_at"] = now.Add(-35 * time.Second).Format(providerISO8601)
	rows[1]["observed_at"] = now.Add(-5 * time.Second).Format(providerISO8601)
	if result := a.Estimate(rows, 600, now, nil, nil); result["eta_seconds"] != int64(55) {
		t.Fatalf("GPS age was lost: %v", result)
	}
	if result := a.Estimate(rows, 10, now, nil, nil); result["reason"] != "prediction_elapsed_or_horizon_exceeded" {
		t.Fatalf("elapsed prediction: %v", result)
	}
	for _, existing := range []map[string]any{{"status": "available", "source": "sptrans"}, {"status": "estimated", "source": "sptrans_anchored_distance"}} {
		if result := a.Estimate(nil, 600, now, nil, existing); !reflect.DeepEqual(result, existing) {
			t.Fatal("observed ETA replaced a higher-priority estimate")
		}
	}
	if result := a.Estimate(observedFixture(), 600, now.Add(20*time.Second), nil, got); result["reason"] != "observation_or_velocity_expired" || result["eta_seconds"] != nil {
		t.Fatalf("previous experimental ETA bypassed expiration: %v", result)
	}
}

func TestObservedTravelETARejectsInvalidObservations(t *testing.T) {
	now := estimatorFixtureNow
	a := ObservedTravelETAEstimator{}
	check := func(rows any, distance any, limits map[string]any, reason string) {
		t.Helper()
		if got := a.Estimate(rows, distance, now, limits, nil); got["reason"] != reason || got["eta_seconds"] != nil {
			t.Fatalf("wanted %s, got %v", reason, got)
		}
	}
	check(observedFixture()[:1], 600, nil, "two_consecutive_observations_required")
	for _, tc := range []struct {
		key    string
		value  any
		reason string
	}{
		{"along_m", 100.0, "vehicle_stationary"}, {"along_m", 50.0, "progress_regressed_or_lap_reset"},
		{"along_m", 1600.0, "movement_noise_or_position_jump"}, {"along_m", 101.0, "movement_noise_or_position_jump"},
		{"along_m", 1000.0, "observed_speed_outside_limits"}, {"along_m", math.Inf(1), "invalid_projected_distance"},
		{"shape_length_m", 5010.0, "shape_context_changed"}, {"journey_instance_id", nil, "journey_continuity_unproved"},
		{"projection_ambiguous", true, "projection_not_reliable"}, {"match_status", "provisional", "projection_not_reliable"},
		{"lateral_distance_m", 101, "projection_not_reliable"},
		{"observed_at", now.Add(-30 * time.Second).Format(providerISO8601), "observation_times_not_increasing"},
		{"observed_at", now.Add(time.Second).Format(providerISO8601), "observation_in_future"},
	} {
		rows := observedFixture()
		rows[1][tc.key] = tc.value
		check(rows, 600, nil, tc.reason)
	}
	for key, value := range map[string]any{"operational_line_id": 8, "sptrans_line_id": 100, "sptrans_direction": 1,
		"vehicle_prefix": "bus-B", "feed_version_id": 11, "pattern_id": 21, "gtfs_direction_id": 1,
		"journey_instance_id": "synthetic-run-B", "lap_index": 1} {
		rows := observedFixture()
		rows[1][key] = value
		check(rows, 600, nil, "observation_context_changed")
	}
	for _, stamp := range []any{nil, "invalid", "12:00", "2026-02-30T12:00:00Z", "2026-11-20T12:00:00", "2026-11-20T12:00:00.1234567Z"} {
		rows := observedFixture()
		rows[1]["observed_at"] = stamp
		check(rows, 600, nil, "invalid_observation_time")
	}
	for _, age := range []time.Duration{15, 16, 60} {
		rows := observedFixture()
		rows[0]["observed_at"] = now.Add(-(age + 30) * time.Second).Format(providerISO8601)
		rows[1]["observed_at"] = now.Add(-age * time.Second).Format(providerISO8601)
		check(rows, 600, nil, "observation_or_velocity_expired")
	}
	rows := observedFixture()
	rows[0]["observed_at"] = now.Add(-4 * time.Second).Format(providerISO8601)
	check(rows, 600, nil, "observation_interval_outside_limits")
	for _, distance := range []any{-1, 0, math.Inf(1), math.NaN(), nil, "600", 4601} {
		check(observedFixture(), distance, nil, "invalid_remaining_distance")
	}
	check(observedFixture(), 600, map[string]any{"max_eta_seconds": 30}, "prediction_elapsed_or_horizon_exceeded")
	check(observedFixture(), 600, map[string]any{"max_speed_mps": 0}, "invalid_estimator_configuration")
	check(observedFixture(), 600, map[string]any{"max_velocity_age_seconds": 61}, "invalid_estimator_configuration")
}
