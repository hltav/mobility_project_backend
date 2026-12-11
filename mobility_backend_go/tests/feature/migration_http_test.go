package feature_test

import (
	"net/http"
	"testing"

	"go.laravel.com/httpclienttest"
)

func TestMigrationPublicGeocodingValidationAndProcessorContract(t *testing.T) {
	client := infrastructureApp(t, map[string]string{"PROCESSOR_URL": "http://processor.invalid:8080"})
	processor := httpclienttest.New(client).PreventStrayRequests().
		Respond("*/geocode", httpclienttest.JSON(map[string]any{"coords": map[string]float64{"lat": -23.55, "lng": -46.63}})).
		Respond("*/reverse", httpclienttest.JSON(map[string]any{"address": nil}))
	client.PostJSON("/api/geocode", map[string]any{}).AssertStatus(422)
	client.GetJSON("/api/geocode/reverse?lat=91&lng=-46.63").AssertStatus(422)
	client.GetJSON("/api/geocode/reverse?lat=0&lng=0").AssertStatus(404).
		AssertJSON(map[string]string{"message": "Endereço não encontrado."})
	client.PostJSON("/api/geocode", map[string]string{"address": "Terminal"}).AssertOK().
		AssertJSON(map[string]any{"data": map[string]float64{"lat": -23.55, "lng": -46.63}})
	processor.AssertSentCount(2)
	processor.AssertSent(func(r *httpclienttest.Request) bool {
		return r.Method == http.MethodPost && r.URL == "http://processor.invalid:8080/geocode" && r.Data()["address"] == "Terminal"
	})
}

func TestMigrationPublicLoginStillValidatesWithoutDatabase(t *testing.T) {
	client := infrastructureApp(t, nil)
	client.PostJSON("/api/auth/login", map[string]string{"email": "invalid", "password": "123"}).
		AssertStatus(422)
}

func TestMigrationProtectedRoutesFailClosed(t *testing.T) {
	client := infrastructureApp(t, map[string]string{
		"GTFS_STUDIO_ENABLED": "true", "GTFS_PREVIEW_ENABLED": "true", "GTFS_STUDIO_ADMIN_IDS": "1",
	})
	gets := []string{
		"/api/v1/lines/1/vehicles/stop-progress",
		"/api/v1/gtfs/preview/feeds/1/patterns/2/lines/3/vehicles/stop-progress",
		"/api/v1/lines/1/journey-patterns",
		"/api/v1/gtfs/preview/feeds/1/routes/2/journey-patterns",
		"/api/v1/gtfs/preview/feeds/1/lines/2/derived-patterns/8.1",
		"/api/v1/gtfs/preview/published/feeds/1/routes/2/journey-patterns",
		"/api/v1/admin/gtfs/routes/8-10", "/api/v1/admin/gtfs/operational-mapping-approvals/1",
		"/api/v1/admin/gtfs/normalizations", "/api/v1/admin/gtfs/normalizations/1",
		"/api/lines", "/api/lines/nearby", "/api/lines/search", "/api/lines/1/stops",
		"/api/lines/1/buses", "/api/lines/1", "/api/stops/nearest", "/api/stops/trip-nearest", "/api/favorites",
	}
	posts := []string{
		"/api/v1/admin/gtfs/line-route-mappings", "/api/v1/admin/gtfs/operational-mapping-approvals",
		"/api/v1/admin/gtfs/operational-mapping-approvals/1/revoke", "/api/v1/admin/gtfs/normalizations/preview",
		"/api/v1/admin/gtfs/normalizations", "/api/auth/logout", "/api/v1/stops/select", "/api/favorites",
	}
	for _, path := range gets {
		client.GetJSON(path).AssertStatus(http.StatusUnauthorized)
	}
	for _, path := range posts {
		client.PostJSON(path, map[string]any{}).AssertStatus(http.StatusUnauthorized)
	}
	client.DeleteJSON("/api/favorites/1", nil).AssertStatus(http.StatusUnauthorized)
}

func TestMigrationRouteConstraintsRejectInvalidPathsBeforeAuthorization(t *testing.T) {
	client := infrastructureApp(t, nil)
	for _, path := range []string{
		"/api/v1/lines/no/journey-patterns", "/api/v1/gtfs/preview/feeds/1/lines/2/derived-patterns/8.0",
		"/api/v1/admin/gtfs/routes/_invalid", "/api/v1/admin/gtfs/normalizations/no",
	} {
		client.GetJSON(path).AssertStatus(http.StatusNotFound)
	}
}
