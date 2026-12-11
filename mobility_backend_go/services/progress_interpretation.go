package services

import (
	"maps"
	"math"
)

func (s VehicleProgressService) Interpret(row map[string]any, preview bool) map[string]any {
	feedID, _ := etaInteger(row["feed_version_id"])
	patternID, _ := etaInteger(row["pattern_id"])
	var direction any
	if value, ok := etaInteger(row["gtfs_direction_id"]); ok {
		direction = value
	}
	lateral, _ := etaNumber(row["lateral_m"], true)
	result := map[string]any{
		"feed_version_id": feedID, "pattern_id": patternID, "gtfs_direction_id": direction,
		"lateral_distance_m": lateral, "match_status": "unavailable",
		"confidence_reason": "gps_outside_shape_tolerance", "upcoming_stops": nil,
	}
	if lateral > defaultValue(s.MaxLateralM, 100) {
		return result
	}
	stops, _ := etaRecords(row["stops"])
	ambiguous := row["ambiguous"] == true
	lastAlong := math.Inf(-1)
	var lastSequence int64
	for i, stop := range stops {
		along, ok := etaNumber(stop["along_m"], true)
		if !ok {
			result["confidence_reason"] = "pattern_stops_or_geometry_unavailable"
			return result
		}
		sequence, _ := etaInteger(stop["pattern_sequence"])
		ambiguous = ambiguous || stop["ambiguous"] == true || along < lastAlong-1 || (i > 0 && sequence <= lastSequence)
		lastAlong, lastSequence = along, sequence
		stopLateral, _ := etaNumber(stop["lateral_distance_m"], true)
		if stopLateral > 100 {
			result["confidence_reason"] = "gtfs_stop_outside_shape_tolerance"
			return result
		}
	}
	if ambiguous {
		result["match_status"], result["confidence_reason"] = "ambiguous", "projection_or_stop_order_ambiguous"
		return result
	}
	expected := int64(len(stops))
	if value, ok := etaInteger(row["expected_stops"]); ok {
		expected = value
	}
	total, totalOK := etaNumber(row["total_m"], true)
	vehicleAlong, alongOK := etaNumber(row["along_m"], true)
	if len(stops) == 0 || int64(len(stops)) != expected || !totalOK || total <= 0 || !alongOK {
		result["confidence_reason"] = "pattern_stops_or_geometry_unavailable"
		return result
	}

	var previous, next map[string]any
	var remaining any
	upcoming := make([]map[string]any, 0, len(stops))
	for _, stop := range stops {
		stopAlong, _ := etaNumber(stop["along_m"], true)
		fraction := min(1, max(0, stopAlong/total))
		candidate := maps.Clone(stop)
		candidate["progress_fraction"] = fraction
		if stopAlong < vehicleAlong-1 {
			if next != nil {
				result["match_status"], result["confidence_reason"] = "ambiguous", "stop_eligibility_conflicts_with_pattern_order"
				return result
			}
			previous = candidate
			continue
		}
		distance := max(0, stopAlong-vehicleAlong)
		if next == nil {
			next, remaining = candidate, distance
		}
		sequence, _ := etaInteger(stop["pattern_sequence"])
		upcoming = append(upcoming, map[string]any{
			"stop_id": stop["gtfs_stop_id"], "stop_sequence": sequence, "stop_name": stop["name"],
			"distance_remaining_m": distance, "progress_fraction": fraction, "eta_minutes": nil,
			"eta_status": "unavailable", "eta": initialProgressETA(preview),
		})
	}
	var segment any
	if value, ok := etaInteger(row["segment_index"]); ok {
		segment = value
	}
	lat, _ := etaNumber(row["projected_lat"], true)
	lng, _ := etaNumber(row["projected_lng"], true)
	result["progress_fraction"], result["shape_segment_index"] = min(1, max(0, vehicleAlong/total)), segment
	result["projected_position"] = Coordinates{Lat: lat, Lng: lng}
	result["previous_stop"], result["next_stop"] = previous, next
	result["remaining_distance_m"], result["upcoming_stops"] = remaining, upcoming
	result["match_status"], result["confidence_reason"] = "matched", "confirmed_pattern_single_observation_candidates_only"
	if preview {
		result["match_status"], result["confidence_reason"] = "provisional", "explicit_pattern_unconfirmed_spatial_candidates_only"
	}
	return result
}
