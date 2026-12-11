package api

import (
	"net/http"

	"go.laravel.com/web"

	"app/repositories"
	"app/services"
	"app/support/stopprofile"
)

func VehicleProgress(r *web.Request) *web.Response {
	if invalid := prohibitQuery(r, "feed_version_id", "pattern_id", "direction"); invalid != nil {
		return invalid
	}

	var query struct {
		VehiclePrefix *string `json:"vehicle_prefix"`
	}

	if err := r.QueryInto(&query); err != nil {
		return queryFailure(err)
	}

	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(err)
	}

	profile := stopprofile.From(r)

	finishLine := profile.Time("line_and_eligibility")
	line, mappings, err := (repositories.Line{}).FindForStopProgress(r, id)
	finishLine()

	if err != nil {
		return web.Fail(err)
	}

	if line == nil {
		return web.Abort(http.StatusNotFound)
	}

	out, err := (services.VehicleProgressService{}).ForOperationalLine(r, *line, mappings, query.VehiclePrefix)

	if err != nil {
		return web.Fail(err)
	}

	finishJSON := profile.Time("serialization")
	response := data(out)
	finishJSON()

	return noStore(response)
}

func VehicleProgressPreview(r *web.Request) *web.Response {
	if !previewEnabled(r) {
		return web.Abort(http.StatusNotFound)
	}
	finishAccess := stopprofile.From(r).Time("preview_access")
	denied := rawPreviewAccess(r)
	finishAccess()
	if denied != nil {
		return denied
	}
	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(err)
	}
	profile := stopprofile.From(r)
	finishLine := profile.Time("line_lookup")
	line, err := (repositories.Line{}).FindByID(r, id)
	finishLine()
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
	finishEligibility := profile.Time("eligibility")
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
	finishEligibility()
	out, err := (services.VehicleProgressService{}).ForLine(r, *line, selected, true, nil)
	if err != nil {
		return web.Fail(err)
	}
	finishJSON := profile.Time("serialization")
	defer finishJSON()
	return data(out)
}
