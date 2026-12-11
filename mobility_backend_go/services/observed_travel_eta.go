package services

import (
	"math"
	"regexp"
	"strings"
	"time"
)

type ObservedTravelETAEstimator struct{}

const observedTravelSource = "observed_gps_along_shape"

var observedTravelDefaults = map[string]float64{
	"max_observation_age_seconds": 90, "max_velocity_age_seconds": 15,
	"min_interval_seconds": 5, "max_interval_seconds": 60,
	"min_progress_m": 10, "max_jump_m": 1000, "min_speed_mps": 0.5,
	"max_speed_mps": 25, "max_lateral_distance_m": 100, "max_eta_seconds": 1800,
}

var observedTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6})?(Z|[+-](0[0-9]|1[0-3]):[0-5][0-9]|[+-]14:00)$`)

// Estimate is the experimental PHP fallback. Vehicle progress continues to
// use official and anchored estimates because its snapshot proves no continuity.
func (ObservedTravelETAEstimator) Estimate(observations any, remainingDistanceM any, now time.Time, limits, existingETA map[string]any) map[string]any {
	if (existingETA["status"] == "available" || existingETA["status"] == "estimated") && existingETA["source"] != observedTravelSource {
		return existingETA
	}
	cfg, ok := observedTravelConfig(limits)
	if !ok {
		return unavailableObservedETA("invalid_estimator_configuration")
	}
	rows, ok := etaRecords(observations)
	if !ok || len(rows) != 2 {
		return unavailableObservedETA("two_consecutive_observations_required")
	}
	previous, current := rows[0], rows[1]
	if previous == nil || current == nil {
		return unavailableObservedETA("invalid_observation")
	}
	for _, row := range rows {
		if reason := validateTravelObservation(row, cfg["max_lateral_distance_m"]); reason != "" {
			return unavailableObservedETA(reason)
		}
	}
	for _, key := range []string{"operational_line_id", "sptrans_line_id", "sptrans_direction", "vehicle_prefix",
		"feed_version_id", "pattern_id", "gtfs_direction_id", "journey_instance_id", "lap_index"} {
		if !sameETAIdentity(previous[key], current[key]) {
			return unavailableObservedETA("observation_context_changed")
		}
	}
	previousLength, _ := etaNumber(previous["shape_length_m"], false)
	length, _ := etaNumber(current["shape_length_m"], false)
	if math.Abs(previousLength-length) > 0.000001 {
		return unavailableObservedETA("shape_context_changed")
	}
	from, fromOK := parseObservedTravelTime(previous["observed_at"])
	to, toOK := parseObservedTravelTime(current["observed_at"])
	if !fromOK || !toOK {
		return unavailableObservedETA("invalid_observation_time")
	}
	nowSeconds := float64(now.UnixMicro()) / 1e6
	fromSeconds := float64(from.UnixMicro()) / 1e6
	toSeconds := float64(to.UnixMicro()) / 1e6
	interval, age := toSeconds-fromSeconds, nowSeconds-toSeconds
	switch {
	case interval <= 0:
		return unavailableObservedETA("observation_times_not_increasing")
	case fromSeconds > nowSeconds || toSeconds > nowSeconds:
		return unavailableObservedETA("observation_in_future")
	case nowSeconds-fromSeconds >= cfg["max_observation_age_seconds"] || age >= cfg["max_velocity_age_seconds"]:
		return unavailableObservedETA("observation_or_velocity_expired")
	case interval < cfg["min_interval_seconds"] || interval > cfg["max_interval_seconds"]:
		return unavailableObservedETA("observation_interval_outside_limits")
	}

	previousAlong, _ := etaNumber(previous["along_m"], false)
	along, _ := etaNumber(current["along_m"], false)
	progress := along - previousAlong
	switch {
	case progress < 0:
		return unavailableObservedETA("progress_regressed_or_lap_reset")
	case progress == 0:
		return unavailableObservedETA("vehicle_stationary")
	case progress < cfg["min_progress_m"] || progress > cfg["max_jump_m"]:
		return unavailableObservedETA("movement_noise_or_position_jump")
	}
	speed := progress / interval
	if math.IsInf(speed, 0) || math.IsNaN(speed) || speed < cfg["min_speed_mps"] || speed > cfg["max_speed_mps"] {
		return unavailableObservedETA("observed_speed_outside_limits")
	}
	distance, distanceOK := etaNumber(remainingDistanceM, false)
	if !distanceOK || distance <= 0 || distance > length-along {
		return unavailableObservedETA("invalid_remaining_distance")
	}
	travel := distance / speed
	remaining := travel - age
	if remaining <= 0 || travel > cfg["max_eta_seconds"] {
		return unavailableObservedETA("prediction_elapsed_or_horizon_exceeded")
	}
	seconds := int64(math.Ceil(remaining))
	validUntil := to.Add(time.Duration(math.Floor(cfg["max_velocity_age_seconds"]*1e6)) * time.Microsecond)
	return map[string]any{
		"status": "estimated", "source": observedTravelSource, "reason": nil, "reference_stop_code": nil,
		"eta_seconds": seconds, "eta_minutes": (seconds + 59) / 60,
		"predicted_arrival_at": now.Add(time.Duration(seconds) * time.Second).In(saoPaulo).Format(providerISO8601),
		"observed_at":          to.Format(providerISO8601), "estimated_at": now.Format(providerISO8601),
		"valid_until": validUntil.Format("2006-01-02T15:04:05.000000-07:00"),
		"speed_mps":   speed, "observation_interval_seconds": interval,
		"method": "observed_along_shape_displacement", "experimental": true,
	}
}

func observedTravelConfig(limits map[string]any) (map[string]float64, bool) {
	config := make(map[string]float64, len(observedTravelDefaults))
	for key, fallback := range observedTravelDefaults {
		config[key] = fallback
		if value, exists := limits[key]; exists {
			parsed, ok := etaNumber(value, false)
			if !ok || parsed <= 0 {
				return nil, false
			}
			config[key] = parsed
		}
	}
	valid := config["min_interval_seconds"] <= config["max_interval_seconds"] &&
		config["min_speed_mps"] <= config["max_speed_mps"] && config["min_progress_m"] <= config["max_jump_m"] &&
		config["max_velocity_age_seconds"] >= 1 && config["max_velocity_age_seconds"] <= config["max_observation_age_seconds"] &&
		config["max_velocity_age_seconds"] <= 60 && config["max_observation_age_seconds"] <= 300 &&
		config["max_interval_seconds"] <= 120 && config["max_eta_seconds"] <= 3600 &&
		config["max_speed_mps"] <= 40 && config["max_jump_m"] <= 3000 && config["max_lateral_distance_m"] <= 100
	return config, valid
}

func validateTravelObservation(row map[string]any, maxLateral float64) string {
	for _, key := range []string{"operational_line_id", "sptrans_line_id", "feed_version_id", "pattern_id"} {
		if value, ok := etaInteger(row[key]); !ok || value <= 0 {
			return "operational_identity_missing"
		}
	}
	direction, _ := etaInteger(row["sptrans_direction"])
	gtfs, present := row["gtfs_direction_id"]
	directionID, gtfsOK := etaInteger(gtfs)
	if phpTrim(etaText(row["vehicle_prefix"])) == "" || (direction != 1 && direction != 2) || !present ||
		(gtfs != nil && (!gtfsOK || (directionID != 0 && directionID != 1))) {
		return "operational_identity_missing"
	}
	lap, lapOK := etaInteger(row["lap_index"])
	if phpTrim(etaText(row["journey_instance_id"])) == "" || !lapOK || lap < 0 {
		return "journey_continuity_unproved"
	}
	lateral, lateralOK := etaNumber(row["lateral_distance_m"], false)
	if row["match_status"] != "matched" || row["projection_ambiguous"] != false || !lateralOK || lateral < 0 || lateral > maxLateral {
		return "projection_not_reliable"
	}
	along, alongOK := etaNumber(row["along_m"], false)
	length, lengthOK := etaNumber(row["shape_length_m"], false)
	if !alongOK || !lengthOK || along < 0 || length <= 0 || along > length {
		return "invalid_projected_distance"
	}
	return ""
}

func phpTrim(text string) string {
	return strings.Trim(text, " \t\n\r\x00\v")
}

func parseObservedTravelTime(value any) (time.Time, bool) {
	text := etaText(value)
	if !observedTimestamp.MatchString(text) {
		return time.Time{}, false
	}
	return providerTimestamp(text)
}

func unavailableObservedETA(reason string) map[string]any {
	return map[string]any{
		"status": "unavailable", "source": observedTravelSource, "reason": reason, "reference_stop_code": nil,
		"predicted_arrival_at": nil, "eta_seconds": nil, "eta_minutes": nil, "observed_at": nil,
		"valid_until": nil, "speed_mps": nil,
	}
}
