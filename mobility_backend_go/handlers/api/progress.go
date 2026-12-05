package api

import (
	"net/http"

	"go.laravel.com/web"

	"app/repositories"
	"app/services"
)

func VehicleProgress(r *web.Request) *web.Response {
	if invalid := prohibitQuery(r, "feed_version_id", "pattern_id", "direction"); invalid != nil {
		return invalid
	}
	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(err)
	}
	line, err := (repositories.Line{}).FindByID(r, id)
	if err != nil {
		return web.Fail(err)
	}
	if line == nil {
		return web.Abort(http.StatusNotFound)
	}
	out, err := (services.VehicleProgressService{}).ForOperationalLine(r, *line)
	if err != nil {
		return web.Fail(err)
	}
	return noStore(data(out))
}

func VehicleProgressPreview(r *web.Request) *web.Response {
	if !previewEnabled(r) {
		return web.Abort(http.StatusNotFound)
	}
	if denied := rawPreviewAccess(r); denied != nil {
		return denied
	}
	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(err)
	}
	line, err := (repositories.Line{}).FindByID(r, id)
	if err != nil {
		return web.Fail(err)
	}
	if line == nil {
		return web.Abort(http.StatusNotFound)
	}
	feedID, err := r.PathInt("feedId")
	if err != nil {
		return web.Fail(err)
	}
	patternID, err := r.PathInt("patternId")
	if err != nil {
		return web.Fail(err)
	}
	repo := repositories.JourneyPattern{}
	route, err := repo.ReadyPatternRouteID(r, feedID, patternID)
	if err != nil {
		return web.Fail(err)
	}
	var selected []map[string]any
	if route != nil {
		patterns, err := repo.Preview(r, feedID, *route)
		if err != nil {
			return web.Fail(err)
		}
		for _, pattern := range patterns {
			if pattern["pattern_id"] == patternID {
				selected = append(selected, pattern)
			}
		}
	}
	out, err := (services.VehicleProgressService{}).ForLine(r, *line, selected, true)
	if err != nil {
		return web.Fail(err)
	}
	return data(out)
}
