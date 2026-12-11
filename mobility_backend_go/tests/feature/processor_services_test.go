package feature_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"go.laravel.com/httpclienttest"

	"app/services"
)

func TestServiceBusPositionsSnapshotContract(t *testing.T) {
	app := infrastructureApp(t, map[string]string{"PROCESSOR_URL": "http://processor.invalid:8080"})

	fake := httpclienttest.New(app).PreventStrayRequests().
		Respond("*/buses/30", httpclienttest.JSON(map[string]any{"buses": []any{map[string]string{"prefix": "18"}}})).
		Respond("*/buses/31", httpclienttest.JSON(map[string]any{"buses": []any{}})).
		Respond("*/buses/32", httpclienttest.JSON(map[string]any{"buses": []any{map[string]string{"prefix": "18"}}}).WithStatus(503)).
		Respond("*/buses/33", httpclienttest.FailedConnection()).
		Respond("*/buses/34", httpclienttest.JSON(map[string]string{"message": "missing snapshot"})).
		Respond("*/buses/35", httpclienttest.JSON(map[string]any{"buses": nil})).
		Respond("*/buses/36", httpclienttest.JSON(false))

	ctx := app.Context()
	svc := services.From(ctx)

	got, err := svc.GetBusPositions(ctx, 30)
	if err != nil || len(got) != 1 || string(got[0]) != `{"prefix":"18"}` {
		t.Fatalf("valid snapshot = %v, error = %v", got, err)
	}

	got, err = svc.GetBusPositions(ctx, 31)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty snapshot = %v, error = %v", got, err)
	}

	for _, id := range []int64{32, 33, 34, 35, 36} {
		got, err := svc.GetBusPositions(ctx, id)

		if !errors.Is(err, services.ErrBusPositionsUnavailable) || got != nil {
			t.Errorf("line %d: expected unavailable snapshot, got %v, error = %v", id, got, err)
		}
	}

	fake.AssertSentCount(7)
}

func TestServiceStudioPreservesUpstreamResponseContract(t *testing.T) {
	app := infrastructureApp(t, map[string]string{"PROCESSOR_URL": "http://processor.invalid:8080"})

	fake := httpclienttest.New(app).PreventStrayRequests().
		Respond("*/admin/gtfs/normalizations", httpclienttest.JSON(map[string]string{"reason": "conflict"}).WithStatus(409))

	ctx := app.Context()
	svc := services.From(ctx)

	response, err := svc.GTFSStudioRequest(ctx, http.MethodPost, "/normalizations", "test-token", json.RawMessage(`{"draft":1}`))
	if err != nil || response == nil || response.Status != 409 {
		t.Fatalf("Studio status = %v, error = %v", response, err)
	}

	fake.AssertSent(func(request *httpclienttest.Request) bool {
		return request.URL == "http://processor.invalid:8080/admin/gtfs/normalizations" &&
			request.Method == http.MethodPost &&
			request.Header.Get("Authorization") == "Bearer test-token" &&
			string(request.Body) == `{"draft":1}`
	})

	fake.AssertSentCount(1)
}

func TestServiceNearbyStopsDelegatesCoordinatesWithPHPDefaults(t *testing.T) {
	app := infrastructureApp(t, map[string]string{"PROCESSOR_URL": "http://processor.invalid:8080"})
	fake := httpclienttest.New(app).PreventStrayRequests().
		Respond("*/geocode", httpclienttest.NewSequence(
			httpclienttest.JSON(map[string]any{"coords": map[string]float64{"lat": -23.55, "lng": -46.63}}),
			httpclienttest.JSON(map[string]any{"coords": nil}),
		)).
		Respond("*/stops/nearby", httpclienttest.JSON(map[string]any{"stops": []any{map[string]any{"name": "Terminal"}}}))
	ctx := app.Context()
	svc := services.From(ctx)
	got := svc.NearestStopsFromAddress(ctx, "Terminal", services.NearbyStopOptions{})
	if got.Point == nil || got.Point.Lat != -23.55 || len(got.Stops) != 1 {
		t.Fatalf("nearby stops = %#v", got)
	}
	missing := svc.NearestStopsFromAddress(ctx, "Unknown", services.NearbyStopOptions{})
	if missing.Point != nil || len(missing.Stops) != 0 || missing.Stops == nil {
		t.Fatalf("unknown address = %#v", missing)
	}
	fake.AssertSent(func(request *httpclienttest.Request) bool {
		if request.URL != "http://processor.invalid:8080/stops/nearby" {
			return false
		}
		data := request.Data()
		return data["lat"] == -23.55 && data["lng"] == -46.63 && data["radius_km"] == 2.0 &&
			data["limit"] == 1.0 && data["only_with_lines"] == false
	})
	fake.AssertSentCount(3)
}

func TestServiceNearbyLinesDefaultsRadiusAndPreservesNullFallback(t *testing.T) {
	app := infrastructureApp(t, map[string]string{"PROCESSOR_URL": "http://processor.invalid:8080"})
	fake := httpclienttest.New(app).PreventStrayRequests().
		Respond("*/nearby/spatial", httpclienttest.JSON(false))
	ctx := app.Context()
	response := services.From(ctx).FindNearbyInGo(ctx, "Terminal", nil)
	if string(response) != `{"origin":null,"lines":[]}` {
		t.Fatalf("unexpected nearby fallback: %s", response)
	}
	fake.AssertSent(func(request *httpclienttest.Request) bool {
		data := request.Data()
		return request.URL == "http://processor.invalid:8080/nearby/spatial" &&
			data["address"] == "Terminal" && data["radius_km"] == 1.0
	})
}
