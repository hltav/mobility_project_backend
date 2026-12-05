package models

import (
	"strings"
	"unicode"
)

type LinePresentationFields struct {
	TP                  *string `json:"tp"`
	TS                  *string `json:"ts"`
	ExpectedOrigin      *string `json:"expected_origin"`
	ExpectedDestination *string `json:"expected_destination"`
	OrientedDescription *string `json:"oriented_description"`
	SemanticStatus      string  `json:"semantic_status"`
	SemanticProvenance  string  `json:"semantic_provenance"`
}

type LinePresentation struct {
	Name        string `json:"name"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	LinePresentationFields
}

func (line Line) Presentation() *LinePresentation {
	if line.Provider != "sptrans" {
		return nil
	}
	var direction int16
	if line.SPTransDirection != nil {
		direction = *line.SPTransDirection
	}
	return new(PresentLineLabels(line.HeadsignPrimaryToSecondary, line.HeadsignSecondaryToPrimary, int(direction), line.Name))
}

func (line Line) PresentedOriginCoordinates() (*float64, *float64) {
	if line.Provider != "sptrans" || (line.SPTransDirection != nil && *line.SPTransDirection == 2 && transitLabel(line.HeadsignPrimaryToSecondary) != nil) {
		return line.OriginLat, line.OriginLng
	}
	return nil, nil
}

func PresentLineLabels(tp, ts *string, direction int, fallback string) LinePresentation {
	result := LinePresentation{
		Name: fallback,
		LinePresentationFields: LinePresentationFields{
			TP: tp, TS: ts, SemanticProvenance: "sptrans_tp_ts_sl_v1",
		},
	}
	var origin, destination *string
	switch direction {
	case 1:
		origin, destination = transitLabel(ts), transitLabel(tp)
	case 2:
		origin, destination = transitLabel(tp), transitLabel(ts)
	default:
		result.SemanticStatus = "unknown_direction"
		return result
	}
	result.ExpectedOrigin, result.ExpectedDestination = origin, destination
	if destination != nil {
		result.Destination, result.Name = *destination, *destination
	}
	if origin != nil {
		result.Origin, result.Name = *origin, *origin
	}
	if origin == nil || destination == nil {
		result.SemanticStatus = "missing_labels"
		return result
	}
	result.Name = *origin + " - " + *destination
	result.OrientedDescription = new(*origin + " — " + *destination)
	result.SemanticStatus = "expected"
	if strings.ToLower(strings.Join(strings.Fields(*origin), " ")) == strings.ToLower(strings.Join(strings.Fields(*destination), " ")) {
		result.SemanticStatus = "coincident_labels"
	}
	return result
}

func transitLabel(label *string) *string {
	if label == nil {
		return nil
	}
	trimmed := strings.TrimFunc(*label, unicode.IsSpace)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}
