package routes

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/api"
	openmiddleware "app/middleware"
)

func API(route *routing.Router, _ *config.Config) {
	route.Get("/version", version)
	route.Post("/auth/login", api.Login)
	route.Post("/auth/register", api.Register)
	route.Post("/admin/sync/valkey", api.SyncValkey)
	route.Post("/geocode", api.Geocode)
	route.Get("/geocode/reverse", api.ReverseGeocode)
	route.Get("/internal/lines/without-coordinates", api.LinesWithoutCoordinates)
	route.Post("/internal/lines/update-coordinates", api.UpdateLineCoordinates)

	protected := route.Middleware(openmiddleware.Sanctum{})
	stopProgress := route.Middleware(openmiddleware.StopProgressProfile{}, openmiddleware.Sanctum{})
	stopProgress.Get("/v1/lines/{id}/vehicles/stop-progress", api.VehicleProgress).Where("id", routing.Number)
	stopProgress.Get("/v1/gtfs/preview/feeds/{feedId}/patterns/{patternId}/lines/{id}/vehicles/stop-progress", api.VehicleProgressPreview).
		Where("feedId", routing.Number).Where("patternId", routing.Number).Where("id", routing.Number)
	protected.Get("/v1/lines/{id}/journey-patterns", api.JourneyPatterns).Where("id", routing.Number)
	protected.Get("/v1/gtfs/preview/feeds/{feedId}/routes/{routeId}/journey-patterns", api.JourneyPreview).
		Where("feedId", routing.Number).Where("routeId", routing.Number)
	protected.Get("/v1/gtfs/preview/feeds/{feedId}/lines/{lineId}/derived-patterns/{code}", api.DerivedJourneyPreview).
		Where("feedId", routing.Number).Where("lineId", routing.Number).Where("code", routing.Matches(`[1-9][0-9]*\.[1-9][0-9]*`))
	protected.Get("/v1/gtfs/preview/published/feeds/{feedId}/routes/{routeId}/journey-patterns", api.PublishedJourneyPreview).
		Where("feedId", routing.Number).Where("routeId", routing.Number)

	studio := protected.Prefix("/v1/admin/gtfs")
	studio.Get("/catalog/lines", api.StudioLineCatalog)
	throttle := middleware.ThrottlePerMinute(20).WithBucket("gtfs-studio-20")
	studio.Get("/routes/{code}", api.StudioRoute).Where("code", routing.Matches(`[A-Za-z0-9][A-Za-z0-9.-]{0,31}`))
	studio.Post("/line-route-mappings", api.StudioStoreMapping).Middleware(throttle)
	studio.Get("/operational-mapping-approvals/{id}", api.StudioShowApproval).Where("id", routing.Number)
	studio.Post("/operational-mapping-approvals", api.StudioApprove).Middleware(throttle)
	studio.Post("/operational-mapping-approvals/{id}/revoke", api.StudioRevoke).Where("id", routing.Number).Middleware(throttle)
	studio.Post("/normalizations/preview", api.StudioPreview).Middleware(throttle)
	studio.Post("/normalizations", api.StudioStore).Middleware(middleware.ThrottlePerMinute(5).WithBucket("gtfs-studio-5"))
	studio.Get("/normalizations", api.StudioIndex)
	studio.Get("/normalizations/{id}", api.StudioShow).Where("id", routing.Number)

	protected.Post("/auth/logout", api.Logout)
	protected.Get("/lines/nearby", api.NearbyLines)
	protected.Get("/lines/search", api.SearchLines)
	protected.Get("/lines/{id}/stops", api.LineStops)
	protected.Get("/lines/{lineId}/buses", api.BusPositions)
	protected.Get("/lines/{id}", api.Line)
	protected.Get("/lines", api.Lines)
	protected.Post("/v1/stops/select", api.SelectOperationalStop)
	protected.Get("/stops/nearest", api.NearestStops)
	protected.Get("/stops/trip-nearest", api.TripNearestStops)
	protected.Get("/favorites", api.Favorites)
	protected.Post("/favorites", api.StoreFavorite)
	protected.Delete("/favorites/{id}", api.DeleteFavorite)
}

func version(*web.Request) *web.Response {
	return web.JSON(map[string]string{"laravel": laravel.Version})
}
