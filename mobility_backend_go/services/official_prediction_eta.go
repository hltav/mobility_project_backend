package services

import (
	"encoding/json"
	"regexp"
	"time"
	_ "time/tzdata"
)

type OfficialPredictionETA struct{}

type PredictionETA struct {
	Status             string  `json:"status"`
	Source             string  `json:"source"`
	Reason             *string `json:"reason"`
	ReferenceStopCode  *int64  `json:"reference_stop_code"`
	PredictedArrivalAt *string `json:"predicted_arrival_at"`
	ETASeconds         *int64  `json:"eta_seconds"`
	ETAMinutes         *int64  `json:"eta_minutes"`
	ObservedAt         *string `json:"observed_at"`
	DiagnosticReason   *string `json:"diagnostic_reason,omitempty"`
}

type predictionSnapshot map[string]json.RawMessage

type predictionVehicle struct {
	Prefix     json.RawMessage `json:"p"`
	CapturedAt string          `json:"ta"`
	Arrival    string          `json:"t"`
}

type predictionStop struct {
	Code     json.RawMessage   `json:"cp"`
	Vehicles []json.RawMessage `json:"vs"`
}

func UnavailablePredictionETA(reason string) PredictionETA {
	return PredictionETA{Status: "unavailable", Source: "sptrans", Reason: &reason}
}

func (OfficialPredictionETA) ForStop(raw json.RawMessage, cl int64, direction int, prefix string, cp int64, now time.Time) PredictionETA {
	snapshot := readPredictionSnapshot(raw)
	if issue := snapshot.issue(cl, direction); issue != "" {
		result := UnavailablePredictionETA("prediction_snapshot_or_identity_unavailable")
		result.DiagnosticReason = &issue
		return result
	}
	fetched, fetchedOK := providerTimestamp(predictionField[string](snapshot["fetched_at"]))
	until, untilOK := providerTimestamp(predictionField[string](snapshot["valid_until"]))
	if !fetchedOK || !untilOK {
		return UnavailablePredictionETA("prediction_invalid_or_time_unproved")
	}
	if fetched.After(now) || !until.After(fetched) || !now.Before(until) || now.Unix()-fetched.Unix() >= 20 {
		return UnavailablePredictionETA("prediction_expired_or_invalid_time")
	}
	predictions := predictionField[map[string]json.RawMessage](snapshot["predictions"])
	vehicle, matched := matchingPredictionVehicle(predictions["ps"], prefix, cp)
	if !matched {
		return UnavailablePredictionETA("prediction_vehicle_stop_missing_or_ambiguous")
	}
	var observation predictionVehicle
	if json.Unmarshal(vehicle, &observation) != nil {
		return UnavailablePredictionETA("prediction_invalid_or_time_unproved")
	}
	capture, ok := providerTimestamp(observation.CapturedAt)
	if !ok {
		return UnavailablePredictionETA("prediction_invalid_or_time_unproved")
	}
	if capture.After(fetched.Add(time.Second)) || fetched.Unix()-capture.Unix() > 120 {
		return UnavailablePredictionETA("provider_observation_stale_or_invalid")
	}
	referenceClock, refOK := providerClock(predictionField[string](predictions["hr"]))
	arrivalClock, arrivalOK := providerClock(observation.Arrival)
	if !refOK || !arrivalOK {
		return UnavailablePredictionETA("prediction_invalid_or_time_unproved")
	}
	ref, ok := providerReference(fetched, capture, referenceClock)
	if !ok {
		return UnavailablePredictionETA("provider_reference_date_unproved")
	}
	predicted := clockOnDate(ref, arrivalClock)
	if predicted.Before(ref) {
		predicted = predicted.AddDate(0, 0, 1)
	}
	seconds := predicted.Unix() - now.Unix()
	if predicted.Unix()-ref.Unix() > 7200 || seconds < 0 {
		return UnavailablePredictionETA("prediction_past_or_outside_supported_horizon")
	}
	return PredictionETA{
		Status: "available", Source: "sptrans", ReferenceStopCode: &cp,
		PredictedArrivalAt: new(predicted.Format(providerISO8601)), ETASeconds: &seconds,
		ETAMinutes: new((seconds + 59) / 60), ObservedAt: new(capture.Format(providerISO8601)),
	}
}

func (OfficialPredictionETA) SnapshotIssue(raw json.RawMessage, cl int64, direction int) string {
	return readPredictionSnapshot(raw).issue(cl, direction)
}

func readPredictionSnapshot(raw json.RawMessage) predictionSnapshot {
	var snapshot predictionSnapshot
	if json.Unmarshal(raw, &snapshot) != nil {
		return nil
	}
	return snapshot
}

func (s predictionSnapshot) issue(cl int64, direction int) string {
	switch {
	case len(s) == 0:
		return "snapshot_missing_or_unreadable"
	case !predictionEquals(s["schema_version"], 1):
		return "snapshot_schema_mismatch"
	case !predictionEquals(s["source"], "sptrans"):
		return "snapshot_source_mismatch"
	case !predictionEquals(s["sptrans_line_id"], cl):
		return "snapshot_cl_mismatch"
	case !predictionEquals(s["sptrans_direction"], direction):
		return "snapshot_direction_mismatch"
	}
	switch predictionField[string](s["status"]) {
	case "empty":
		return "provider_returned_no_predictions"
	case "provider_error":
		return "provider_collection_failed"
	case "available":
		if hasProviderError(s["provider_error_code"]) {
			return "snapshot_contains_provider_error"
		}
		return ""
	default:
		return "snapshot_status_invalid"
	}
}

func hasProviderError(raw json.RawMessage) bool {
	switch value := predictionField[any](raw).(type) {
	case nil:
		return false
	case string:
		return value != "" && value != "0"
	case float64:
		return value != 0
	case bool:
		return value
	case []any:
		return len(value) != 0
	case map[string]any:
		return len(value) != 0
	default:
		return false
	}
}

func matchingPredictionVehicle(raw json.RawMessage, prefix string, cp int64) (json.RawMessage, bool) {
	var match json.RawMessage
	for _, item := range predictionField[[]json.RawMessage](raw) {
		stop := predictionField[predictionStop](item)
		if !predictionEquals(stop.Code, cp) {
			continue
		}
		for _, vehicle := range stop.Vehicles {
			fields := predictionField[map[string]json.RawMessage](vehicle)
			if predictionEquals(fields["p"], prefix) {
				if match != nil {
					return nil, false
				}
				match = vehicle
			}
		}
	}
	return match, match != nil
}

func predictionField[T any](raw json.RawMessage) T {
	var value T
	if json.Unmarshal(raw, &value) != nil {
		var zero T
		return zero
	}
	return value
}

func predictionEquals[T comparable](raw json.RawMessage, expected T) bool {
	var actual *T
	return json.Unmarshal(raw, &actual) == nil && actual != nil && *actual == expected
}

const providerISO8601 = "2006-01-02T15:04:05-07:00"

var predictionClockPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9](:[0-5][0-9])?$`)
var predictionTimestampPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})$`)
var saoPaulo, _ = time.LoadLocation("America/Sao_Paulo")

func providerTimestamp(value string) (time.Time, bool) {
	if !predictionTimestampPattern.MatchString(value) {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	return parsed, err == nil
}

func providerClock(value string) (time.Time, bool) {
	if !predictionClockPattern.MatchString(value) {
		return time.Time{}, false
	}
	if len(value) == 5 {
		value += ":00"
	}
	parsed, err := time.Parse("15:04:05", value)
	return parsed, err == nil
}

func clockOnDate(date, clock time.Time) time.Time {
	return time.Date(date.Year(), date.Month(), date.Day(), clock.Hour(), clock.Minute(), clock.Second(), 0, date.Location())
}

func providerReference(fetched, capture, clock time.Time) (time.Time, bool) {
	var reference time.Time
	local := fetched.In(saoPaulo)
	for _, day := range []int{-1, 0, 1} {
		candidate := clockOnDate(local.AddDate(0, 0, day), clock)
		if candidate.Unix() < fetched.Unix()-90 || candidate.Unix() > fetched.Unix()+90 ||
			candidate.Unix() < capture.Unix()-120 || candidate.Unix() > capture.Unix()+120 {
			continue
		}
		if !reference.IsZero() {
			return time.Time{}, false
		}
		reference = candidate
	}
	return reference, !reference.IsZero()
}
