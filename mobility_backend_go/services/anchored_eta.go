package services

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"time"
)

type AnchoredETAEstimator struct{}

type etaAnchor struct {
	Index    int     `json:"index"`
	Distance float64 `json:"distance"`
	Seconds  int64   `json:"seconds"`
	StopID   string  `json:"stop_id"`
	Sequence int64   `json:"sequence"`
	CP       int64   `json:"cp"`
	Observed string  `json:"observed_at"`
}

func (AnchoredETAEstimator) Estimate(vehicle, pattern map[string]any, snapshot json.RawMessage, now time.Time, limits map[string]any) map[string]any {
	if (limits["enabled"] != nil && limits["enabled"] != true) || vehicle["match_status"] != "matched" ||
		pattern["operationally_eligible"] != true || pattern["matching_status"] != "confirmed" {
		return vehicle
	}
	for _, key := range []string{"feed_version_id", "pattern_id", "gtfs_direction_id"} {
		a, presentA := pattern[key]
		b, presentB := vehicle[key]
		if !presentA || !presentB || !sameETAIdentity(a, b) {
			return vehicle
		}
	}
	for _, key := range []string{"operational_line_id", "sptrans_line_id", "feed_version_id", "pattern_id"} {
		if value, ok := etaInteger(vehicle[key]); !ok || value <= 0 {
			return vehicle
		}
	}
	direction, _ := etaInteger(vehicle["sptrans_direction"])
	prefix := etaText(vehicle["vehicle_prefix"])
	if (direction != 1 && direction != 2) || prefix == "" {
		return vehicle
	}
	maxDistance, distanceOK := anchorLimit(limits, "max_gap_m", 2000)
	maxSeconds, secondsOK := anchorLimit(limits, "max_gap_seconds", 600)
	stops, stopsOK := etaRecords(vehicle["upcoming_stops"])
	if !distanceOK || !secondsOK || !stopsOK || len(stops) == 0 {
		return vehicle
	}
	cl, _ := etaInteger(vehicle["sptrans_line_id"])
	anchors, ok := collectETAAnchors(stops, snapshot, cl, int(direction), prefix, now)
	if !ok {
		return vehicle
	}
	for i := 1; i < len(anchors); i++ {
		if anchors[i].Distance <= anchors[i-1].Distance || anchors[i].Seconds <= anchors[i-1].Seconds {
			return vehicle
		}
	}

	stops = slices.Clone(stops)
	for i := 1; i < len(anchors); i++ {
		a, b := anchors[i-1], anchors[i]
		span, duration := b.Distance-a.Distance, float64(b.Seconds-a.Seconds)
		if span > maxDistance || duration > maxSeconds {
			continue
		}
		for j := a.Index + 1; j < b.Index; j++ {
			distance, _ := etaNumber(stops[j]["distance_remaining_m"], true)
			if canEstimateStop(stops[j]) && distance > a.Distance && distance < b.Distance {
				seconds := int64(math.Ceil(float64(a.Seconds) + duration*(distance-a.Distance)/span))
				stops[j] = anchoredStop(stops[j], seconds, now, []etaAnchor{a, b}, "linear_between_official_anchors")
			}
		}
	}
	if limits["before_first_enabled"] == true && len(anchors) > 0 {
		estimateBeforeFirst(stops, vehicle, anchors[0], now, limits)
	}

	out := maps.Clone(vehicle)
	out["upcoming_stops"] = stops
	first, next := stops[0], etaMap(vehicle["next_stop"])
	if next != nil && sameETAIdentity(next["gtfs_stop_id"], first["stop_id"]) &&
		sameETAIdentity(next["pattern_sequence"], first["stop_sequence"]) && first["eta_status"] == "estimated" {
		next = maps.Clone(next)
		next["eta"], next["eta_minutes"] = first["eta"], first["eta_minutes"]
		out["eta"], out["eta_minutes"], out["next_stop"] = first["eta"], first["eta_minutes"], next
	}
	return out
}

func collectETAAnchors(stops []map[string]any, snapshot json.RawMessage, cl int64, direction int, prefix string, now time.Time) ([]etaAnchor, bool) {
	var anchors []etaAnchor
	ids := make(map[string]bool)
	codes := make(map[int64]bool)
	var lastSequence int64
	lastDistance := -1.0
	for i, stop := range stops {
		distance, distanceOK := etaNumber(stop["distance_remaining_m"], true)
		sequence, sequenceOK := etaInteger(stop["stop_sequence"])
		id := etaText(stop["stop_id"])
		if id == "" || ids[id] || !sequenceOK || (i > 0 && sequence <= lastSequence) ||
			!distanceOK || distance < 0 || distance < lastDistance {
			return nil, false
		}
		ids[id], lastSequence, lastDistance = true, sequence, distance
		if stop["eta_status"] != "available" {
			continue
		}
		eta := etaMap(stop["eta"])
		cp, ok := etaInteger(eta["reference_stop_code"])
		if eta["status"] != "available" || eta["source"] != "sptrans" || !ok || cp <= 0 || codes[cp] {
			return nil, false
		}
		checked := (OfficialPredictionETA{}).ForStop(snapshot, cl, direction, prefix, cp, now)
		if checked.Status != "available" || !sameETAIdentity(eta["eta_seconds"], *checked.ETASeconds) ||
			etaText(eta["predicted_arrival_at"]) != *checked.PredictedArrivalAt || etaText(eta["observed_at"]) != *checked.ObservedAt {
			return nil, false
		}
		codes[cp] = true
		anchors = append(anchors, etaAnchor{i, distance, *checked.ETASeconds, id, sequence, cp, *checked.ObservedAt})
	}
	return anchors, true
}

func estimateBeforeFirst(stops []map[string]any, vehicle map[string]any, a etaAnchor, now time.Time, limits map[string]any) {
	ageLimit, ageOK := anchorLimit(limits, "before_first_max_gps_age_seconds", 20)
	minSpeed, minOK := anchorLimit(limits, "before_first_min_speed_mps", 1)
	maxSpeed, maxOK := anchorLimit(limits, "before_first_max_speed_mps", 15)
	distanceLimit, distanceOK := anchorLimit(limits, "before_first_max_distance_m", 1500)
	timeLimit, timeOK := anchorLimit(limits, "before_first_max_seconds", 300)
	gps, gpsOK := providerTimestamp(etaText(vehicle["observed_at"]))
	anchorObserved, anchorOK := providerTimestamp(a.Observed)
	if !ageOK || !minOK || !maxOK || !distanceOK || !timeOK || !gpsOK || !anchorOK ||
		maxSpeed <= minSpeed || a.Seconds <= 0 || float64(a.Seconds) > timeLimit || a.Distance <= 0 || a.Distance > distanceLimit {
		return
	}
	age := now.Unix() - gps.Unix()
	skew := math.Abs(float64(anchorObserved.Unix() - gps.Unix()))
	speed := a.Distance / float64(a.Seconds)
	if age < 0 || float64(age) > ageLimit || skew > ageLimit || speed < minSpeed || speed > maxSpeed {
		return
	}
	for i := 0; i < a.Index; i++ {
		distance, _ := etaNumber(stops[i]["distance_remaining_m"], true)
		if canEstimateStop(stops[i]) && distance > 0 && distance < a.Distance {
			seconds := int64(math.Ceil(float64(a.Seconds) * distance / a.Distance))
			stops[i] = anchoredStop(stops[i], seconds, now, []etaAnchor{a}, "bounded_before_first_official_anchor")
		}
	}
}

func anchorLimit(limits map[string]any, key string, fallback float64) (float64, bool) {
	if limits[key] == nil {
		return fallback, true
	}
	value, ok := etaNumber(limits[key], true)
	return value, ok && value > 0
}

func canEstimateStop(stop map[string]any) bool {
	status := etaMap(stop["eta"])["status"]
	return stop["eta_status"] == "unavailable" && stop["eta_minutes"] == nil && (status == nil || status == "unavailable")
}

func anchoredStop(stop map[string]any, seconds int64, now time.Time, anchors []etaAnchor, method string) map[string]any {
	minutes := (seconds + 59) / 60
	estimate := maps.Clone(stop)
	estimate["eta_status"], estimate["eta_minutes"] = "estimated", minutes
	estimate["eta"] = map[string]any{
		"status": "estimated", "source": "sptrans_anchored_distance", "reason": nil,
		"reference_stop_code": nil, "eta_seconds": seconds, "eta_minutes": minutes, "observed_at": nil,
		"predicted_arrival_at": now.Add(time.Duration(seconds) * time.Second).In(saoPaulo).Format(providerISO8601),
		"estimated_at":         now.Format(providerISO8601), "method": method, "anchors": anchors,
	}
	return estimate
}
