package models

import (
	"bytes"
	"encoding/json"
)

// VehicleObservation is the Valkey snapshot written by the Processor. Missing
// fields are kept nullable for the consumer's per-observation validation.
type VehicleObservation struct {
	Prefix     *string      `json:"prefix"`
	Accessible *bool        `json:"accessible"`
	CapturedAt *string      `json:"captured_at"`
	Lat        *json.Number `json:"lat"`
	Lng        *json.Number `json:"lng"`
}

func DecodeVehicleSnapshot(raw []byte) []VehicleObservation {
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil || entries == nil {
		return nil
	}
	observations := make([]VehicleObservation, 0, len(entries))
	for _, entry := range entries {
		trimmed := bytes.TrimSpace(entry)
		switch {
		case len(trimmed) == 0:
			return nil
		case trimmed[0] == '{':
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(trimmed, &fields); err != nil {
				return nil
			}
			observations = append(observations, VehicleObservation{
				Prefix:     observationField[string](fields["prefix"]),
				Accessible: observationField[bool](fields["accessible"]),
				CapturedAt: observationField[string](fields["captured_at"]),
				Lat:        observationField[json.Number](fields["lat"]),
				Lng:        observationField[json.Number](fields["lng"]),
			})
		case trimmed[0] == '[':
			observations = append(observations, VehicleObservation{})
		default:
			return nil
		}
	}
	return observations
}

func observationField[T string | bool | json.Number](raw json.RawMessage) *T {
	var value *T
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}
