package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/httpclient"
)

type Coordinates struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

func (s *Services) GTFSStudioRequest(ctx context.Context, method, path, token string, body json.RawMessage) (*httpclient.Response, error) {
	client := s.Processor.Token(token).ConnectTimeout(3 * time.Second).Timeout(35 * time.Second)
	if method == http.MethodPost {
		if len(body) == 0 {
			body = json.RawMessage("[]")
		}
		client = client.Body(body, "application/json")
	}
	return processorResponse(client.Send(ctx, method, "/admin/gtfs"+path))
}

var ErrBusPositionsUnavailable = errors.New(
	"bus positions temporarily unavailable",
)

func (s *Services) GetBusPositions(ctx context.Context, sptransID int64) ([]json.RawMessage, error) {
	path := "/buses/" + strconv.FormatInt(sptransID, 10)
	response, err := processorResponse(
		s.Processor.ConnectTimeout(1*time.Second).Timeout(3*time.Second).Send(ctx, http.MethodGet, path),
	)

	if err != nil {
		return nil, fmt.Errorf("%w: processor request failed: %v", ErrBusPositionsUnavailable, err)
	}

	if response == nil {
		return nil, ErrBusPositionsUnavailable
	}

	if response.Status != http.StatusOK {
		return nil, fmt.Errorf("%w: processor HTTP %d", ErrBusPositionsUnavailable, response.Status)
	}

	var result struct {
		Buses []json.RawMessage `json:"buses"`
	}

	if err := json.Unmarshal(response.Body, &result); err != nil {
		return nil, fmt.Errorf("%w: invalid processor response", ErrBusPositionsUnavailable)
	}

	if result.Buses == nil {
		return nil, fmt.Errorf("%w: missing buses snapshot", ErrBusPositionsUnavailable)
	}

	return result.Buses, nil
}

func (s *Services) Geocode(ctx context.Context, address string) *Coordinates {
	client := s.Processor.Timeout(6 * time.Second).JSON(map[string]string{"address": address})
	result := processorJSON[struct {
		Coords struct {
			Lat *float64 `json:"lat"`
			Lng *float64 `json:"lng"`
		} `json:"coords"`
	}](ctx, client, http.MethodPost, "/geocode")
	if result.Coords.Lat == nil || result.Coords.Lng == nil {
		return nil
	}
	return &Coordinates{Lat: *result.Coords.Lat, Lng: *result.Coords.Lng}
}

func (s *Services) Reverse(ctx context.Context, lat, lng float64) *string {
	client := s.Processor.Timeout(6 * time.Second).JSON(Coordinates{Lat: lat, Lng: lng})
	return processorJSON[struct {
		Address *string `json:"address"`
	}](ctx, client, http.MethodPost, "/reverse").Address
}

func (s *Services) SyncLines(ctx context.Context, terms []string) []json.RawMessage {
	client := s.Processor.Timeout(60 * time.Second).JSON(map[string][]string{"terms": processorList(terms)})
	result := processorJSON[struct {
		Lines []json.RawMessage `json:"lines"`
	}](ctx, client, http.MethodPost, "/sync")
	return processorList(result.Lines)
}

func (s *Services) FindNearbyInGo(ctx context.Context, address string, radiusKM *float64) json.RawMessage {
	client := s.Processor.Timeout(15 * time.Second).JSON(map[string]any{
		"address": address, "radius_km": defaultValue(radiusKM, 1.0),
	})
	result := bytes.TrimSpace(processorJSON[json.RawMessage](ctx, client, http.MethodPost, "/nearby/spatial"))
	if len(result) == 0 || (result[0] != '{' && result[0] != '[') {
		return json.RawMessage(`{"origin":null,"lines":[]}`)
	}
	return result
}

func (s *Services) GetNearestStops(ctx context.Context, lat, lng, radiusKM float64, limit int, onlyWithLines bool) []json.RawMessage {
	client := s.Processor.Timeout(10 * time.Second).JSON(map[string]any{
		"lat": lat, "lng": lng, "radius_km": radiusKM, "limit": limit, "only_with_lines": onlyWithLines,
	})
	result := processorJSON[struct {
		Stops []json.RawMessage `json:"stops"`
	}](ctx, client, http.MethodPost, "/stops/nearby")
	return processorList(result.Stops)
}

func processorJSON[T any](ctx context.Context, client *httpclient.Client, method, path string) T {
	response, err := processorResponse(client.Send(ctx, method, path))
	var result T
	if err != nil {
		slog.ErrorContext(ctx, "Processor request failed", "method", method, "path", path)
		return result
	}
	if response.Status >= 400 {
		slog.ErrorContext(ctx, "Processor returned an error status", "method", method, "path", path, "status", response.Status)
	}
	if err := json.Unmarshal(response.Body, &result); err != nil {
		var fallback T
		return fallback
	}
	return result
}

// The PHP proxy reads the upstream response even when it has an HTTP error
// status. Convert only the client's status error back to its response.
func processorResponse(response *httpclient.Response, err error) (*httpclient.Response, error) {
	if failed, ok := errors.AsType[*httpclient.StatusError](err); ok {
		return failed.Response, nil
	}
	return response, err
}

func processorList[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func (s *Services) StartValkeySync(ctx context.Context) error {
	_, err := processorResponse(s.Processor.Timeout(5*time.Second).JSON([]any{}).Post(ctx, "/admin/sync/valkey"))
	return err
}
