package sptrans

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	globalPositionBaseURL      = "https://api.olhovivo.sptrans.com.br/v2.1"
	DefaultGlobalPositionBytes = 16 << 20
	MaxGlobalPositionBytes     = 64 << 20
)

var ErrInvalidPositionResponse = errors.New("sptrans: invalid global position response")

// NewGlobalPositionClient uses a separate cookie jar and refuses redirects for
// experimental collection. Its authentication and collection both use HTTPS.
func NewGlobalPositionClient(token string) (*Client, error) {
	c, err := NewClient(token)
	if err != nil {
		return nil, err
	}
	c.httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c, nil
}

type GlobalPositionSnapshot struct {
	ReferenceTime string
	ReceivedAt    time.Time
	Lines         []GlobalPositionLine
}

type GlobalPositionLine struct {
	Code         string
	CL           int64
	SL           int
	Destination  string
	Origin       string
	VehicleCount int
	Vehicles     []GlobalVehiclePosition
}

// Pointers preserve absent observations without inventing coordinates or times.
type GlobalVehiclePosition struct {
	Prefix     string   `json:"vehicle_prefix"`
	Accessible *bool    `json:"accessible"`
	CapturedAt *string  `json:"gps_timestamp"`
	Latitude   *float64 `json:"latitude"`
	Longitude  *float64 `json:"longitude"`
	Issues     []string `json:"issues,omitempty"`
}

func (c *Client) GetGlobalPositions(ctx context.Context, maxBytes int64) (*GlobalPositionSnapshot, error) {
	if maxBytes <= 0 || maxBytes > MaxGlobalPositionBytes {
		return nil, ErrResponseTooLarge
	}
	if err := c.authenticateAt(ctx, false, globalPositionBaseURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, globalPositionBaseURL+"/Posicao", nil)
	if err != nil {
		return nil, apiFailure(ErrTransport, 0, nil)
	}
	body, err := c.responseBodyWithLimit(ctx, req, ErrTransport, maxBytes)
	if err != nil {
		return nil, err
	}
	receivedAt := time.Now().UTC()
	snapshot, err := decodeGlobalPositions(body)
	if err != nil {
		return nil, err
	}
	snapshot.ReceivedAt = receivedAt
	return snapshot, nil
}

func decodeGlobalPositions(body []byte) (*GlobalPositionSnapshot, error) {
	var wire struct {
		HR    *string `json:"hr"`
		Lines *[]struct {
			Code         *string            `json:"c"`
			CL           *int64             `json:"cl"`
			SL           *int               `json:"sl"`
			Destination  *string            `json:"lt0"`
			Origin       *string            `json:"lt1"`
			VehicleCount *int               `json:"qv"`
			Vehicles     *[]json.RawMessage `json:"vs"`
		} `json:"l"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		if unexpectedJSONEnd(body) {
			return nil, apiFailure(ErrIncompleteResponse, 0, nil)
		}
		return nil, apiFailure(ErrInvalidPositionResponse, 0, nil)
	}
	if wire.HR == nil || wire.Lines == nil {
		return nil, apiFailure(ErrIncompleteResponse, 0, nil)
	}
	if _, err := time.Parse("15:04", *wire.HR); err != nil {
		return nil, apiFailure(ErrInvalidPositionResponse, 0, nil)
	}
	snapshot := &GlobalPositionSnapshot{ReferenceTime: *wire.HR}
	for _, line := range *wire.Lines {
		if line.Code == nil || line.CL == nil || line.SL == nil || line.Destination == nil ||
			line.Origin == nil || line.VehicleCount == nil || line.Vehicles == nil {
			return nil, apiFailure(ErrIncompleteResponse, 0, nil)
		}
		if *line.CL <= 0 || (*line.SL != 1 && *line.SL != 2) || strings.TrimSpace(*line.Code) == "" || *line.VehicleCount < 0 {
			return nil, apiFailure(ErrInvalidPositionResponse, 0, nil)
		}
		if *line.VehicleCount != len(*line.Vehicles) {
			return nil, apiFailure(ErrIncompleteResponse, 0, nil)
		}
		out := GlobalPositionLine{
			Code: *line.Code, CL: *line.CL, SL: *line.SL, Destination: *line.Destination,
			Origin: *line.Origin, VehicleCount: *line.VehicleCount,
			Vehicles: make([]GlobalVehiclePosition, 0, *line.VehicleCount),
		}
		for _, raw := range *line.Vehicles {
			out.Vehicles = append(out.Vehicles, decodeGlobalVehicle(raw))
		}
		snapshot.Lines = append(snapshot.Lines, out)
	}
	return snapshot, nil
}

func decodeGlobalVehicle(raw json.RawMessage) GlobalVehiclePosition {
	var wire struct {
		Prefix     json.RawMessage `json:"p"`
		Accessible *bool           `json:"a"`
		CapturedAt *string         `json:"ta"`
		Latitude   *float64        `json:"py"`
		Longitude  *float64        `json:"px"`
	}
	var position GlobalVehiclePosition
	if err := json.Unmarshal(raw, &wire); err != nil {
		position.Issues = append(position.Issues, "invalid_vehicle_fields")
	}
	position.Prefix, _ = predictionPrefix(wire.Prefix)
	if position.Prefix == "" {
		position.Issues = append(position.Issues, "invalid_vehicle_prefix")
	}
	position.Accessible, position.CapturedAt = wire.Accessible, wire.CapturedAt
	position.Latitude, position.Longitude = wire.Latitude, wire.Longitude
	if position.Accessible == nil {
		position.Issues = append(position.Issues, "missing_accessibility")
	}
	if position.CapturedAt == nil {
		position.Issues = append(position.Issues, "missing_gps_timestamp")
	} else if stamp, err := time.Parse(time.RFC3339Nano, *position.CapturedAt); err != nil {
		position.Issues = append(position.Issues, "invalid_gps_timestamp")
	} else if _, offset := stamp.Zone(); offset != 0 {
		position.Issues = append(position.Issues, "gps_timestamp_not_utc")
	}
	if position.Latitude == nil || position.Longitude == nil ||
		*position.Latitude < -90 || *position.Latitude > 90 ||
		*position.Longitude < -180 || *position.Longitude > 180 {
		position.Issues = append(position.Issues, "invalid_coordinates")
	}
	return position
}
