package sptrans

import "strings"

// ExpectedTerminals orients source labels using the TextShadow convention.
// These labels describe expectations for review. They identify neither physical
// stops nor a GTFS direction. Preserve the source text for callers such as TextShadow.
func ExpectedTerminals(tp, ts string, sl int64) (origin, destination string, knownDirection bool) {
	switch sl {
	case 1:
		return ts, tp, true
	case 2:
		return tp, ts, true
	default:
		return "", "", false
	}
}

type LineLabels struct {
	ExpectedOrigin      *string `json:"expected_origin"`
	ExpectedDestination *string `json:"expected_destination"`
	Description         *string `json:"oriented_description"`
	Status              string  `json:"semantic_status"`
	Provenance          string  `json:"semantic_provenance"`
}

func DescribeLine(tp, ts string, sl int64) LineLabels {
	labels := LineLabels{Status: "unknown_direction", Provenance: "sptrans_tp_ts_sl_v1"}
	origin, destination, known := ExpectedTerminals(tp, ts, sl)
	if !known {
		return labels
	}
	origin, destination = strings.TrimSpace(origin), strings.TrimSpace(destination)
	if origin != "" {
		labels.ExpectedOrigin = &origin
	}
	if destination != "" {
		labels.ExpectedDestination = &destination
	}
	if origin == "" || destination == "" {
		labels.Status = "missing_labels"
		return labels
	}
	description := origin + " — " + destination
	labels.Description = &description
	labels.Status = "expected"
	if strings.EqualFold(strings.Join(strings.Fields(origin), " "), strings.Join(strings.Fields(destination), " ")) {
		labels.Status = "coincident_labels"
	}
	return labels
}

type LinePresentation struct {
	LineLabels
	Name        string `json:"name"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
}

func PresentLine(tp, ts string, sl int64, fallbackName string) LinePresentation {
	labels := DescribeLine(tp, ts, sl)
	result := LinePresentation{LineLabels: labels, Name: fallbackName}
	if labels.ExpectedOrigin != nil {
		result.Origin = *labels.ExpectedOrigin
		result.Name = result.Origin
	}
	if labels.ExpectedDestination != nil {
		result.Destination = *labels.ExpectedDestination
		result.Name = result.Destination
	}
	if labels.Description != nil {
		result.Name = result.Origin + " - " + result.Destination
	}
	return result
}
