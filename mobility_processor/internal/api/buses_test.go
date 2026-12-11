package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mobility_processor/internal/sptrans"
	cache "mobility_processor/internal/valkey_cache"
)

type busTransportFunc func(*http.Request) (*http.Response, error)

func (f busTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type demandRecorderStub struct {
	cls      []int
	accepted bool
}

func (s *demandRecorderStub) RecordDemand(cl int) bool {
	s.cls = append(s.cls, cl)
	return s.accepted
}

type positionsSnapshotStub struct {
	snapshot []cache.CachedBusPosition
	found    bool
	err      error
	keys     []string
}

func (s *positionsSnapshotStub) GetJSON(ctx context.Context, key string, dst any) (bool, error) {
	s.keys = append(s.keys, key)

	if s.err != nil || !s.found {
		return s.found, s.err
	}

	payload, err := json.Marshal(s.snapshot)
	if err != nil {
		return false, err
	}

	return true, json.Unmarshal(payload, dst)
}

func TestBusPositionsDemandNeverQueriesPredictionsOrChangesGPSResponse(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })

	requests := 0

	http.DefaultTransport = busTransportFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		return nil, errors.New("unexpected external request")
	})

	client, err := sptrans.NewClient("synthetic-test-token")
	if err != nil {
		t.Fatal(err)
	}

	h := NewHandler(client, nil, nil, nil)

	predictionDemand := &demandRecorderStub{accepted: true}
	positionDemand := &demandRecorderStub{accepted: true}

	h.SetPredictionDemandRecorder(predictionDemand)
	h.SetPositionDemandRecorder(positionDemand)

	snapshots := &positionsSnapshotStub{found: true, snapshot: []cache.CachedBusPosition{{Prefix: "00017", Accessible: true, CapturedAt: "2026-12-10T19:00:00Z", Lat: -23.55, Lng: -46.63}}}

	h.positionSnapshots = snapshots

	r := httptest.NewRequest(http.MethodGet, "/buses/2506", nil)
	r.SetPathValue("sptrans_id", "2506")

	w := httptest.NewRecorder()
	h.BusPositions(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", w.Code, w.Body.String())
	}

	var response struct {
		Buses []sptrans.BusPosition `json:"buses"`
	}

	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}

	if len(response.Buses) != 1 {
		t.Fatalf("unexpected buses: %+v", response.Buses)
	}

	bus := response.Buses[0]

	if bus.Prefix != "00017" || !bus.Accessible || bus.CapturedAt != "2026-12-10T19:00:00Z" || bus.Latitude != -23.55 || bus.Longitude != -46.63 {
		t.Fatalf("GPS observation changed: %+v", bus)
	}

	if requests != 0 {
		t.Fatalf("unexpected external requests: %d", requests)
	}

	if len(predictionDemand.cls) != 1 || predictionDemand.cls[0] != 2506 {
		t.Fatal("prediction demand changed", predictionDemand.cls)
	}

	if len(positionDemand.cls) != 1 || positionDemand.cls[0] != 2506 {
		t.Fatal("position demand changed", positionDemand.cls)
	}

	if len(snapshots.keys) != 1 || snapshots.keys[0] != cache.KeyBusesForLine(2506) {
		t.Fatal("unexpected cache keys", snapshots.keys)
	}
}

func TestBusPositionsSnapshotStates(t *testing.T) {
	tests := []struct {
		name     string
		snapshot []cache.CachedBusPosition
		found    bool
		err      error
		accepted bool
		status   int
	}{
		{
			name: "valid empty snapshot", snapshot: []cache.CachedBusPosition{}, found: true, accepted: true, status: http.StatusOK,
		},
		{
			name: "cache miss", accepted: true, status: http.StatusServiceUnavailable,
		},
		{
			name: "null snapshot", found: true, accepted: true, status: http.StatusServiceUnavailable,
		},
		{
			name: "cache failure", err: errors.New("cache unavailable"), accepted: true, status: http.StatusServiceUnavailable,
		},
		{
			name: "demand capacity exceeded", status: http.StatusServiceUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHandler(nil, nil, nil, nil)
			h.SetPositionDemandRecorder(&demandRecorderStub{accepted: tt.accepted})

			h.positionSnapshots = &positionsSnapshotStub{snapshot: tt.snapshot, found: tt.found, err: tt.err}

			r := httptest.NewRequest(http.MethodGet, "/buses/2506", nil)
			r.SetPathValue("sptrans_id", "2506")

			w := httptest.NewRecorder()
			h.BusPositions(w, r)

			if w.Code != tt.status {
				t.Fatalf("expected %d, got %d: %s", tt.status, w.Code, w.Body.String())
			}

			if tt.status == http.StatusOK && !strings.Contains(w.Body.String(), `"buses":[]`) {
				t.Fatalf("empty snapshot contract changed: %s", w.Body.String())
			}

			if tt.name == "cache miss" && w.Header().Get("Retry-After") != "2" {
				t.Fatal("missing retry header")
			}
		})
	}
}

func TestBusPositionsInvalidCLNeverRecordsDemand(t *testing.T) {
	h := NewHandler(nil, nil, nil, nil)

	predictionDemand := &demandRecorderStub{}
	positionDemand := &demandRecorderStub{}

	h.SetPredictionDemandRecorder(predictionDemand)
	h.SetPositionDemandRecorder(positionDemand)

	r := httptest.NewRequest(http.MethodGet, "/buses/0", nil)
	r.SetPathValue("sptrans_id", "0")

	w := httptest.NewRecorder()
	h.BusPositions(w, r)

	if w.Code != http.StatusBadRequest || len(predictionDemand.cls) != 0 || len(positionDemand.cls) != 0 {
		t.Fatal("invalid CL reached demand/GPS")
	}
}

func TestBusSnapshotPreservesProviderObservationAndCoordinates(t *testing.T) {
	positions := []sptrans.BusPosition{{Prefix: "fixture-01", CapturedAt: "2026-11-18T12:00:00Z", Latitude: -23.55, Longitude: -46.63}}

	snapshot := busSnapshot(positions)

	if len(snapshot) != 1 || snapshot[0].CapturedAt != positions[0].CapturedAt || snapshot[0].Prefix != "fixture-01" || snapshot[0].Lat != -23.55 || snapshot[0].Lng != -46.63 {
		t.Fatal(snapshot)
	}

	if snapshot := busSnapshot(nil); snapshot == nil || len(snapshot) != 0 {
		t.Fatal("empty observation must remain an empty snapshot")
	}

	positions[0].CapturedAt = ""

	if busSnapshot(positions)[0].CapturedAt != "" {
		t.Fatal("invented observation time")
	}
}
