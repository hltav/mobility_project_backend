package services

import (
	"context"
	"encoding/json"

	"app/models"
	"app/repositories"
)

type OperationalStopInput struct {
	OperationalLineID int64
	SPTransLineID     *int64
	SPTransDirection  *int
	Lat               *float64
	Lng               *float64
	StopID            *int64
	RadiusKM          *float64
	Limit             *int
}

type OperationalLineIdentity struct {
	OperationalLineID int64 `json:"operational_line_id"`
	SPTransLineID     int64 `json:"sptrans_line_id"`
	SPTransDirection  int   `json:"sptrans_direction"`
}

type OperationalStop struct {
	repositories.SelectedStop
	OperationalLineIdentity
}

type OperationalStopSelection struct {
	ContractVersion int                      `json:"contract_version"`
	Status          string                   `json:"status"`
	Reason          *string                  `json:"reason"`
	SelectionMode   string                   `json:"selection_mode"`
	Line            *OperationalLineIdentity `json:"line"`
	Stops           []OperationalStop        `json:"stops"`
}

type NearbyStopOptions struct {
	Limit         *int
	RadiusKM      *float64
	OnlyWithLines bool
}

type NearbyStops struct {
	Point *Coordinates      `json:"point"`
	Stops []json.RawMessage `json:"stops"`
}

func (s *Services) SelectOperationalStop(ctx context.Context, input OperationalStopInput) (OperationalStopSelection, error) {
	result := OperationalStopSelection{
		ContractVersion: 1, Status: "unavailable", SelectionMode: "gps", Stops: []OperationalStop{},
	}
	if input.StopID != nil {
		result.SelectionMode = "manual"
	}
	line, err := (repositories.Line{}).FindByID(ctx, input.OperationalLineID)
	if err != nil {
		return OperationalStopSelection{}, err
	}
	identity, reason := resolveOperationalStopLine(line, input)
	if identity == nil {
		result.Reason = new(reason)
		return result, nil
	}
	selection, err := (repositories.OperationalStop{}).Select(ctx, identity.OperationalLineID, identity.SPTransLineID,
		input.Lat, input.Lng, input.StopID, defaultValue(input.RadiusKM, 2.0), defaultValue(input.Limit, 5))
	if err != nil {
		return OperationalStopSelection{}, err
	}
	result.Status, result.Reason, result.Line = selection.Status, selection.Reason, identity
	for _, stop := range selection.Stops {
		result.Stops = append(result.Stops, OperationalStop{SelectedStop: stop, OperationalLineIdentity: *identity})
	}
	return result, nil
}

func resolveOperationalStopLine(line *models.Line, input OperationalStopInput) (*OperationalLineIdentity, string) {
	if line == nil {
		return nil, "operational_line_not_found"
	}
	if line.Provider != "sptrans" || line.SPTransID == nil || *line.SPTransID == 0 || line.SPTransDirection == nil ||
		(*line.SPTransDirection != 1 && *line.SPTransDirection != 2) {
		return nil, "operational_identity_unconfirmed"
	}
	cl, direction := *line.SPTransID, int(*line.SPTransDirection)
	if (input.SPTransLineID != nil && *input.SPTransLineID != cl) ||
		(input.SPTransDirection != nil && *input.SPTransDirection != direction) {
		return nil, "operational_identity_mismatch"
	}
	return &OperationalLineIdentity{OperationalLineID: line.ID, SPTransLineID: cl, SPTransDirection: direction}, ""
}

func (s *Services) NearestStopsFromCoordinates(ctx context.Context, lat, lng float64, options NearbyStopOptions) []json.RawMessage {
	return s.GetNearestStops(ctx, lat, lng, defaultValue(options.RadiusKM, 2.0), defaultValue(options.Limit, 1), options.OnlyWithLines)
}

func (s *Services) NearestStopsFromAddress(ctx context.Context, address string, options NearbyStopOptions) NearbyStops {
	coordinates := s.Geocode(ctx, address)
	if coordinates == nil {
		return NearbyStops{Stops: []json.RawMessage{}}
	}
	return NearbyStops{Point: coordinates, Stops: s.NearestStopsFromCoordinates(ctx, coordinates.Lat, coordinates.Lng, options)}
}

func defaultValue[T any](value *T, fallback T) T {
	if value == nil {
		return fallback
	}
	return *value
}
