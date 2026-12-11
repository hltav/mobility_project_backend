package services

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"math"
	"time"

	"go.laravel.com/date"

	"app/models"
	"app/repositories"
	"app/support/stopprofile"
)

type VehicleProgressService struct {
	MaxAgeSeconds    *int64
	MaxLateralM      *float64
	ETAInterpolation map[string]any
}

type VehicleProgressResult struct {
	ContractVersion int              `json:"contract_version"`
	Mode            string           `json:"mode"`
	Source          string           `json:"source"`
	Status          string           `json:"status"`
	Reason          *string          `json:"reason"`
	Vehicles        []map[string]any `json:"vehicles"`
}

type vehicleProgressSources struct {
	snapshot   func(context.Context, int64) []models.VehicleObservation
	project    func(context.Context, []repositories.ProjectionPattern, []repositories.ProjectionObservation, bool) ([]repositories.Projection, error)
	codes      func(context.Context, int64, int64, int, int64, int64) (map[int]repositories.PatternCode, error)
	prediction func(context.Context, int64, int) json.RawMessage
	now        func() time.Time
}

func (s VehicleProgressService) ForOperationalLine(ctx context.Context, line models.Line, rows []repositories.ProgressMapping, vehiclePrefix *string) (VehicleProgressResult, error) {
	patterns := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		patterns = append(patterns, map[string]any{
			"mapping_id": row.MappingID, "feed_version_id": row.FeedVersionID, "pattern_id": row.PatternID,
			"gtfs_direction_id": nullableETAValue(row.GTFSDirectionID), "matching_status": row.MatchingStatus,
			"operationally_eligible": row.OperationallyEligible,
		})
	}
	return s.ForLine(ctx, line, patterns, false, vehiclePrefix)
}

func (s VehicleProgressService) ForLine(ctx context.Context, line models.Line, patterns []map[string]any, preview bool, vehiclePrefix *string) (VehicleProgressResult, error) {
	return s.forLine(ctx, line, patterns, preview, vehicleProgressSources{
		snapshot:   (Valkey{}).GetVehicleSnapshot,
		project:    (repositories.VehicleProgress{}).Project,
		codes:      (repositories.OperationalStop{}).ConfirmedPatternCodes,
		prediction: (Valkey{}).GetPredictionSnapshot,
		now:        func() time.Time { return date.Now(ctx).UTC() },
	}, vehiclePrefix)
}

func (s VehicleProgressService) forLine(ctx context.Context, line models.Line, patterns []map[string]any, preview bool, sources vehicleProgressSources, vehiclePrefix *string) (VehicleProgressResult, error) {
	profile := stopprofile.From(ctx)
	finishSnapshot := profile.Time("vehicle_snapshot")
	snapshot := sources.snapshot(ctx, defaultValue(line.SPTransID, 0))
	finishSnapshot()
	profile.Count("snapshot_entries", len(snapshot))
	snapshot = filterVehicleSnapshot(snapshot, vehiclePrefix)
	profile.Count("patterns", len(patterns))
	profile.Count("processor_http_calls", 0)
	finishFiltering := profile.Time("observation_filtering")
	vehicles := make([]map[string]any, 0, len(snapshot))
	var observations []repositories.ProjectionObservation
	prefixCounts := make(map[string]int, len(snapshot))
	for _, sample := range snapshot {
		prefixCounts[defaultValue(sample.Prefix, "")]++
	}
	for i, sample := range snapshot {
		vehicle := initialVehicleProgress(line, sample, preview)
		vehicles = append(vehicles, vehicle)
		observed, ok := providerTimestamp(defaultValue(sample.CapturedAt, ""))
		if !ok {
			continue
		}
		vehicle["observed_at"] = observed.Format(providerISO8601)
		age := sources.now().Unix() - observed.Unix()
		prefix := defaultValue(sample.Prefix, "")
		lat, latOK := etaNumber(nullableETAValue(sample.Lat), true)
		lng, lngOK := etaNumber(nullableETAValue(sample.Lng), true)
		switch {
		case age > defaultValue(s.MaxAgeSeconds, 120):
			vehicle["match_status"], vehicle["confidence_reason"] = "stale", "gps_observation_expired"
		case age < -30:
			vehicle["confidence_reason"] = "gps_observation_in_future"
		case prefix == "" || prefix == "0" || !latOK || !lngOK || math.Abs(lat) > 90 || math.Abs(lng) > 180:
			vehicle["confidence_reason"] = "gps_coordinates_or_identity_invalid"
		case prefixCounts[prefix] > 1:
			vehicle["match_status"], vehicle["confidence_reason"] = "ambiguous", "duplicate_vehicle_observation"
		case len(patterns) == 0:
			vehicle["confidence_reason"] = "no_active_confirmed_pattern"
			if preview {
				vehicle["confidence_reason"] = "ready_pattern_not_found"
			}
		case len(patterns) > 1:
			vehicle["match_status"], vehicle["confidence_reason"] = "ambiguous", "multiple_confirmed_patterns"
		default:
			vehicle["confidence_reason"] = "pattern_geometry_unavailable"
			observations = append(observations, repositories.ProjectionObservation{N: i, Lat: lat, Lng: lng})
		}
	}
	finishFiltering()
	profile.Count("vehicles", len(vehicles))
	profile.Count("projected_observations", len(observations))
	if len(observations) > 0 {
		ids := projectionIdentities(line.ID, patterns, preview)
		profile.Count("project_calls", 1)
		finishProject := profile.Time("project")
		projections, err := sources.project(ctx, ids, observations, preview)
		finishProject()
		profile.Count("projection_rows", len(projections))
		if err != nil {
			return VehicleProgressResult{}, err
		}
		finishInterpretation := profile.Time("progress_calculation")
		for _, projection := range projections {
			row, err := projectionFields(projection)
			if err != nil {
				finishInterpretation()
				return VehicleProgressResult{}, err
			}
			maps.Copy(vehicles[projection.N], s.Interpret(row, preview))
		}
		finishInterpretation()
	}
	finishETA := profile.Time("eta_total")
	s.withOfficialETA(ctx, line, patterns, vehicles, preview, sources)
	finishETA()

	result := VehicleProgressResult{ContractVersion: 1, Mode: "operational", Source: "processor_snapshot", Status: "available", Vehicles: vehicles}
	if preview {
		result.Mode = "preview"
	}
	switch {
	case snapshot == nil:
		result.Reason = new("vehicle_snapshot_unavailable")
	case len(patterns) == 0:
		result.Reason = new("no_eligible_pattern")
	case len(patterns) > 1:
		result.Reason = new("multiple_confirmed_patterns")
	}
	if result.Reason != nil {
		result.Status = "unavailable"
	}
	return result, nil
}

func projectionIdentities(lineID int64, patterns []map[string]any, preview bool) []repositories.ProjectionPattern {
	ids := make([]repositories.ProjectionPattern, 0, len(patterns))
	for _, pattern := range patterns {
		feed, _ := etaInteger(pattern["feed_version_id"])
		id, _ := etaInteger(pattern["pattern_id"])
		value := repositories.ProjectionPattern{FeedVersionID: feed, PatternID: id}
		if !preview {
			mapping, _ := etaInteger(pattern["mapping_id"])
			value.MappingID, value.LineID = &mapping, lineID
		}
		ids = append(ids, value)
	}
	return ids
}

func projectionFields(p repositories.Projection) (map[string]any, error) {
	var stops []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(p.Stops))
	decoder.UseNumber()
	if err := decoder.Decode(&stops); err != nil {
		return nil, err
	}
	return map[string]any{
		"feed_version_id": p.FeedVersionID, "pattern_id": p.PatternID, "gtfs_direction_id": nullableETAValue(p.GTFSDirectionID),
		"along_m": p.AlongM, "lateral_m": p.LateralM, "ambiguous": p.Ambiguous, "segment_index": p.SegmentIndex,
		"projected_lat": p.ProjectedLat, "projected_lng": p.ProjectedLng, "total_m": p.TotalM,
		"expected_stops": p.ExpectedStops, "stops": stops,
	}, nil
}

func initialVehicleProgress(line models.Line, sample models.VehicleObservation, preview bool) map[string]any {
	return map[string]any{
		"vehicle_prefix": nullableETAValue(sample.Prefix), "operational_line_id": line.ID,
		"sptrans_line_id": nullableETAValue(line.SPTransID), "sptrans_direction": nullableETAValue(line.SPTransDirection),
		"observed_at": nil, "feed_version_id": nil, "pattern_id": nil, "gtfs_direction_id": nil,
		"progress_fraction": nil, "lateral_distance_m": nil, "projected_position": nil, "shape_segment_index": nil,
		"previous_stop": nil, "next_stop": nil, "remaining_distance_m": nil, "upcoming_stops": nil,
		"match_status": "unavailable", "confidence_reason": "observation_invalid",
		"passage_status": "not_observed", "stop_status": "candidate_only",
		"eta_minutes": nil, "eta": initialProgressETA(preview),
	}
}

func initialProgressETA(preview bool) map[string]any {
	reason := "confirmed_pattern_stop_cp_link_missing"
	if preview {
		reason = "preview_pattern_operational_link_unconfirmed"
	}
	return predictionETARecord(UnavailablePredictionETA(reason))
}

func (s VehicleProgressService) withOfficialETA(ctx context.Context, line models.Line, patterns, vehicles []map[string]any, preview bool, sources vehicleProgressSources) {
	cl, direction := defaultValue(line.SPTransID, 0), int(defaultValue(line.SPTransDirection, 0))
	if preview || len(patterns) != 1 || line.Provider != "sptrans" || cl <= 0 || (direction != 1 && direction != 2) ||
		patterns[0]["matching_status"] != "confirmed" || patterns[0]["operationally_eligible"] != true {
		return
	}
	eligible := make([]int, 0, len(vehicles))
	for i, vehicle := range vehicles {
		if stops, ok := etaRecords(vehicle["upcoming_stops"]); vehicle["match_status"] == "matched" && ok && len(stops) > 0 {
			eligible = append(eligible, i)
		}
	}
	if len(eligible) == 0 {
		return
	}
	pattern := patterns[0]
	feed, _ := etaInteger(pattern["feed_version_id"])
	patternID, _ := etaInteger(pattern["pattern_id"])
	profile := stopprofile.From(ctx)
	profile.Count("stop_code_queries", 1)
	finishCodes := profile.Time("prediction_stop_codes")
	codes, err := sources.codes(ctx, line.ID, cl, direction, feed, patternID)
	finishCodes()
	if err != nil {
		for _, i := range eligible {
			applyPredictionDependencyFailure(vehicles[i])
		}
		return
	}
	if len(codes) == 0 {
		return
	}
	profile.Count("prediction_reads", 1)
	finishPrediction := profile.Time("prediction_snapshot")
	snapshot := sources.prediction(ctx, cl, direction)
	finishPrediction()
	profile.Count("prediction_snapshot_bytes", len(snapshot))
	profile.Count("eta_vehicles", len(eligible))
	finishCalculation := profile.Time("eta_calculation")
	defer finishCalculation()
	now := sources.now()
	for _, index := range eligible {
		vehicle := vehicles[index]
		stops, _ := etaRecords(vehicle["upcoming_stops"])
		profile.Count("eta_stops", len(stops))
		for _, stop := range stops {
			sequence, _ := etaInteger(stop["stop_sequence"])
			code, found := codes[int(sequence)]
			eta := UnavailablePredictionETA("confirmed_stop_cp_or_occurrence_missing")
			if found && code.StopID == etaText(stop["stop_id"]) {
				eta = (OfficialPredictionETA{}).ForStop(snapshot, cl, direction, etaText(vehicle["vehicle_prefix"]), code.CP, now)
			}
			stop["eta"], stop["eta_minutes"], stop["eta_status"] = predictionETARecord(eta), nullableETAValue(eta.ETAMinutes), eta.Status
		}
		first := stops[0]
		vehicle["eta"], vehicle["eta_minutes"] = first["eta"], first["eta_minutes"]
		if next := etaMap(vehicle["next_stop"]); next != nil {
			next["eta"], next["eta_minutes"] = first["eta"], first["eta_minutes"]
		}
		vehicles[index] = (AnchoredETAEstimator{}).Estimate(vehicle, pattern, snapshot, now, s.ETAInterpolation)
	}
}

func applyPredictionDependencyFailure(vehicle map[string]any) {
	eta := predictionETARecord(UnavailablePredictionETA("prediction_dependencies_unavailable"))
	vehicle["eta"], vehicle["eta_minutes"] = eta, nil
	stops, _ := etaRecords(vehicle["upcoming_stops"])
	for _, stop := range stops {
		stop["eta"], stop["eta_minutes"], stop["eta_status"] = eta, nil, "unavailable"
	}
}

func filterVehicleSnapshot(
	snapshot []models.VehicleObservation,
	vehiclePrefix *string,
) []models.VehicleObservation {
	if vehiclePrefix == nil || snapshot == nil {
		return snapshot
	}

	filtered := make([]models.VehicleObservation, 0, 1)

	for _, sample := range snapshot {
		if sample.Prefix != nil &&
			*sample.Prefix == *vehiclePrefix {
			filtered = append(filtered, sample)
		}
	}

	return filtered
}
