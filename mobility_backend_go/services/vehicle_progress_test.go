package services

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"testing"
	"time"

	"app/models"
	"app/repositories"
	"app/support/stopprofile"
)

const progressFixtureStops = `[
	{"id":11,"gtfs_stop_id":"stop-0","name":"A","pattern_sequence":10,"along_m":100,"lateral_distance_m":0,"ambiguous":false},
	{"id":12,"gtfs_stop_id":"stop-1","name":"B","pattern_sequence":11,"along_m":200,"lateral_distance_m":0,"ambiguous":false},
	{"id":13,"gtfs_stop_id":"stop-2","name":"C","pattern_sequence":12,"along_m":300,"lateral_distance_m":0,"ambiguous":false}
]`

func TestVehicleProgressInterpretPreservesOrderBoundariesAndPreview(t *testing.T) {
	service := VehicleProgressService{}
	projection := repositories.Projection{FeedVersionID: 10, PatternID: 20, TotalM: 400,
		AlongM: 101, SegmentIndex: 2, ExpectedStops: 3, Stops: json.RawMessage(progressFixtureStops)}
	row, err := projectionFields(projection)
	if err != nil {
		t.Fatal(err)
	}
	preview := service.Interpret(row, true)
	upcoming, _ := etaRecords(preview["upcoming_stops"])
	if preview["match_status"] != "provisional" || etaMap(preview["next_stop"])["gtfs_stop_id"] != "stop-0" ||
		len(upcoming) != 3 || upcoming[0]["distance_remaining_m"] != 0.0 || upcoming[1]["progress_fraction"] != 0.5 ||
		etaMap(upcoming[0]["eta"])["reason"] != "preview_pattern_operational_link_unconfirmed" {
		t.Fatalf("preview candidate projection = %v", preview)
	}
	for _, tc := range []struct {
		change map[string]any
		status string
		reason string
	}{
		{map[string]any{"lateral_m": 101.0}, "unavailable", "gps_outside_shape_tolerance"},
		{map[string]any{"ambiguous": true}, "ambiguous", "projection_or_stop_order_ambiguous"},
		{map[string]any{"expected_stops": 4}, "unavailable", "pattern_stops_or_geometry_unavailable"},
		{map[string]any{"along_m": nil}, "unavailable", "pattern_stops_or_geometry_unavailable"},
	} {
		copy := maps.Clone(row)
		maps.Copy(copy, tc.change)
		got := service.Interpret(copy, false)
		if got["match_status"] != tc.status || got["confidence_reason"] != tc.reason || got["upcoming_stops"] != nil {
			t.Fatalf("invalid projection = %v", got)
		}
	}
	row["along_m"] = 500.0
	end := service.Interpret(row, false)
	stops, _ := etaRecords(end["upcoming_stops"])
	if end["progress_fraction"] != 1.0 || stops == nil || len(stops) != 0 ||
		etaMap(end["next_stop"]) != nil || end["remaining_distance_m"] != nil {
		t.Fatalf("end of pattern = %v", end)
	}
}

func TestVehicleProgressUsesOnePredictionSnapshotAndPreservesETAOrder(t *testing.T) {
	_, pattern, raw, _ := anchoredFixture(t, []float64{100, 200, 300}, map[int]int{0: 120, 2: 240})
	pattern["mapping_id"] = 50
	line := models.Line{ID: 7, Provider: "sptrans", SPTransID: new(int64(99)), SPTransDirection: new(int16(2))}
	reads := 0
	codes := 0
	sources := vehicleProgressSources{
		now: func() time.Time { return estimatorFixtureNow },
		snapshot: func(context.Context, int64) []models.VehicleObservation {
			return models.DecodeVehicleSnapshot([]byte(`[{"prefix":"bus-A","lat":-23.55,"lng":-46.63,"captured_at":"2026-11-20T12:00:00Z"}]`))
		},
		project: func(_ context.Context, p []repositories.ProjectionPattern, obs []repositories.ProjectionObservation, preview bool) ([]repositories.Projection, error) {
			if len(p) != 1 || len(obs) != 1 || p[0].PatternID != 20 || obs[0].Lat != -23.55 ||
				(preview && p[0].MappingID != nil) || (!preview && (p[0].MappingID == nil || *p[0].MappingID != 50)) {
				t.Fatalf("projection input = %v, %v, preview=%v", p, obs, preview)
			}
			return []repositories.Projection{{N: 0, FeedVersionID: 10, PatternID: 20, GTFSDirectionID: new(int16(0)),
				TotalM: 400, ExpectedStops: 3, Stops: json.RawMessage(progressFixtureStops)}}, nil
		},
		codes: func(_ context.Context, lineID, cl int64, sl int, feed, pattern int64) (map[int]repositories.PatternCode, error) {
			codes++
			if lineID != 7 || cl != 99 || sl != 2 || feed != 10 || pattern != 20 {
				t.Fatal("lost confirmed line or pattern identity")
			}
			return map[int]repositories.PatternCode{10: {StopID: "stop-0", CP: 1000}, 12: {StopID: "stop-2", CP: 1002}}, nil
		},
		prediction: func(context.Context, int64, int) json.RawMessage { reads++; return raw },
	}
	service := VehicleProgressService{}
	ctx, profile := stopprofile.Start(t.Context())
	out, err := service.forLine(ctx, line, []map[string]any{pattern}, false, sources, nil)
	if err != nil || len(out.Vehicles) != 1 {
		t.Fatalf("vehicle progress = %v, %v", out, err)
	}
	for metric, want := range map[string]int{
		"snapshot_entries": 1, "vehicles": 1, "projected_observations": 1, "project_calls": 1,
		"projection_rows": 1, "stop_code_queries": 1, "prediction_reads": 1, "eta_stops": 3,
		"processor_http_calls": 0, "prediction_snapshot_bytes": len(raw),
	} {
		if got := profile.Counts[metric]; got != want {
			t.Errorf("%s = %d, want %d", metric, got, want)
		}
	}
	for _, stage := range []string{"vehicle_snapshot", "observation_filtering", "project", "progress_calculation", "prediction_stop_codes", "prediction_snapshot", "eta_calculation"} {
		if _, exists := profile.Milliseconds[stage]; !exists {
			t.Errorf("missing recorded stage %s", stage)
		}
	}
	vehicle := out.Vehicles[0]
	stops, _ := etaRecords(vehicle["upcoming_stops"])
	if reads != 1 || codes != 1 || vehicle["passage_status"] != "not_observed" ||
		etaMap(stops[0]["eta"])["source"] != "sptrans" || etaMap(stops[1]["eta"])["source"] != "sptrans_anchored_distance" ||
		etaMap(stops[1]["eta"])["eta_seconds"] != int64(180) || etaMap(vehicle["eta"])["eta_seconds"] != int64(120) {
		t.Fatalf("wrong ETA priority or request count: %v", out)
	}

	out, err = service.forLine(t.Context(), line, []map[string]any{pattern}, true, sources, nil)
	if err != nil || reads != 1 || codes != 1 || out.Vehicles[0]["match_status"] != "provisional" {
		t.Fatalf("preview should use projections alone: %v, %v", out, err)
	}
	sources.codes = func(context.Context, int64, int64, int, int64, int64) (map[int]repositories.PatternCode, error) {
		return nil, errors.New("fixture database unavailable")
	}
	out, err = service.forLine(t.Context(), line, []map[string]any{pattern}, false, sources, nil)
	if err != nil || reads != 1 || out.Vehicles[0]["match_status"] != "matched" ||
		etaMap(out.Vehicles[0]["eta"])["reason"] != "prediction_dependencies_unavailable" {
		t.Fatalf("ETA failure changed progress: %v, %v", out, err)
	}
}

func TestVehicleProgressSnapshotAvailabilityAndFreshness(t *testing.T) {
	line := models.Line{ID: 7, SPTransID: new(int64(99)), SPTransDirection: new(int16(2))}
	pattern := map[string]any{"feed_version_id": 10, "pattern_id": 20}
	for _, tc := range []struct {
		snapshot string
		status   string
		reason   string
	}{
		{"null", "unavailable", "vehicle_snapshot_unavailable"},
		{"[]", "available", ""},
		{`[{"prefix":"A","lat":-23.5,"lng":-46.5,"captured_at":"2026-11-20T11:57:59Z"}]`, "available", "gps_observation_expired"},
		{`[{"prefix":"A","lat":-23.5,"lng":-46.5}]`, "available", "observation_invalid"},
	} {
		sources := vehicleProgressSources{
			now: func() time.Time { return estimatorFixtureNow },
			snapshot: func(context.Context, int64) []models.VehicleObservation {
				return models.DecodeVehicleSnapshot([]byte(tc.snapshot))
			},
		}
		out, err := (VehicleProgressService{}).forLine(t.Context(), line, []map[string]any{pattern}, false, sources, nil)
		reason := defaultValue(out.Reason, "")
		if len(out.Vehicles) > 0 {
			reason = etaText(out.Vehicles[0]["confidence_reason"])
		}
		if err != nil || out.Status != tc.status || reason != tc.reason || out.Vehicles == nil {
			t.Fatalf("snapshot %s produced %v, %v", tc.snapshot, out, err)
		}
	}
}
