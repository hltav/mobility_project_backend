package api

import (
	"net/http"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/repositories"
	"app/services"
)

func previewEnabled(r *web.Request) bool {
	env := config.From(r).App.Env
	return services.From(r).GTFSPreviewEnabled && (env == "local" || env == "testing")
}

func rawPreviewAccess(r *web.Request) *web.Response {
	allowed, err := (repositories.JourneyPattern{}).CanReadRawPreview(r)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return message(http.StatusServiceUnavailable, "Prévia indisponível para o papel PostgreSQL atual.")
	}
	return nil
}

func prohibitQuery(r *web.Request, fields ...string) *web.Response {
	q := r.URL.Query()
	invalid := map[string][]string{}
	var first string
	for _, field := range fields {
		for name, values := range q {
			if name != field && !strings.HasPrefix(name, field+"[") {
				continue
			}
			if name == field && len(values) == 1 && strings.TrimSpace(values[0]) == "" {
				continue
			}
			text := "The " + strings.ReplaceAll(field, "_", " ") + " field is prohibited."
			invalid[field] = []string{text}
			if first == "" {
				first = text
			}
		}
	}
	if first == "" {
		return nil
	}
	return web.JSON(map[string]any{"message": first, "errors": invalid}).WithStatus(http.StatusUnprocessableEntity)
}

type journeyLine struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	CL        *int64 `json:"sptrans_line_id"`
	Direction *int16 `json:"sptrans_direction"`
	*models.LinePresentation
}

func JourneyPatterns(r *web.Request) *web.Response {
	if invalid := prohibitQuery(r, "direction", "feed_version_id"); invalid != nil {
		return invalid
	}
	var query struct {
		Preview *string `json:"preview"`
	}
	if err := r.QueryInto(&query, rule.Field(&query.Preview, rule.In("0", "1"))); err != nil {
		return queryFailure(err)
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
		return message(http.StatusNotFound, "Linha não encontrada.")
	}

	repo := repositories.JourneyPattern{}
	patterns, err := repo.OfficialForLine(r, id)
	if err != nil {
		return web.Fail(err)
	}
	result := map[string]any{"contract_version": 1, "line": journeyLine{line.ID, line.Code, line.SPTransID, line.SPTransDirection, line.Presentation()}}
	status := http.StatusOK
	reason := "no_active_confirmed_pattern"
	if len(patterns) == 0 && query.Preview != nil && *query.Preview == "1" {
		if !previewEnabled(r) {
			return web.Abort(http.StatusNotFound)
		}
		result["mode"], result["preview_only"], result["operational_mapping_confirmed"], result["official"] = "preview", true, false, false
		patterns, err = repo.DerivedPreviewsForLine(r, id)
		ambiguity := "ambiguous_gtfs_derivation"
		if err == nil && len(patterns) == 0 {
			patterns, err = repo.OriginalPreviewsForLine(r, id)
			ambiguity = "ambiguous_gtfs_preview_candidate"
		}
		if err != nil {
			return web.Fail(err)
		}
		reason = "no_gtfs_preview_candidate"
		if len(patterns) > 1 {
			patterns, reason, status = []map[string]any{}, ambiguity, http.StatusConflict
		}
	}
	setPatternAvailability(result, patterns, reason)
	return noStore(data(result).WithStatus(status))
}

func JourneyPreview(r *web.Request) *web.Response {
	if !previewEnabled(r) {
		return web.Abort(http.StatusNotFound)
	}
	if denied := rawPreviewAccess(r); denied != nil {
		return denied
	}
	feed, err := r.PathInt("feedId")
	if err != nil {
		return web.Fail(err)
	}
	route, err := r.PathInt("routeId")
	if err != nil {
		return web.Fail(err)
	}
	patterns, err := (repositories.JourneyPattern{}).Preview(r, feed, route)
	if err != nil {
		return web.Fail(err)
	}
	result := map[string]any{"contract_version": 1, "mode": "preview", "operational_line_id": nil,
		"sptrans_direction": nil, "feed_version_id": feed, "route_id": route}
	setPatternAvailability(result, patterns, "ready_feed_route_not_found")
	return data(result)
}

func DerivedJourneyPreview(r *web.Request) *web.Response {
	if !previewEnabled(r) {
		return web.Abort(http.StatusNotFound)
	}
	feed, err := r.PathInt("feedId")
	if err != nil {
		return web.Fail(err)
	}
	line, err := r.PathInt("lineId")
	if err != nil {
		return web.Fail(err)
	}
	pattern, err := (repositories.JourneyPattern{}).DerivedPreview(r, feed, line, r.PathValue("code"))
	if err != nil {
		return web.Fail(err)
	}
	if pattern == nil {
		return web.Abort(http.StatusNotFound)
	}
	return noStore(data(map[string]any{
		"contract_version": 1, "mode": "preview", "preview_only": true,
		"operational_mapping_confirmed": pattern["matching_status"] == "confirmed",
		"operational_line_id":           line, "feed_version_id": pattern["feed_version_id"],
		"route_id": pattern["route_id"], "pattern_id": pattern["pattern_id"],
		"derived_pattern_code": pattern["derived_pattern_code"], "parent_pattern_id": pattern["parent_pattern_id"],
		"is_derived": true, "status": "available", "reason": nil, "patterns": []map[string]any{pattern},
	}))
}

func PublishedJourneyPreview(r *web.Request) *web.Response {
	if !previewEnabled(r) {
		return web.Abort(http.StatusNotFound)
	}
	var selection struct {
		PatternID       *int64  `json:"pattern_id"`
		Shape           string  `json:"gtfs_shape_id"`
		LineID          *int64  `json:"operational_line_id"`
		PreviewOriginal *string `json:"preview_original"`
	}
	if err := r.QueryInto(&selection, rule.Field(&selection.PatternID, rule.Required, rule.Min(1)),
		rule.Field(&selection.Shape, rule.Required), rule.Field(&selection.LineID, rule.Required, rule.Min(1)),
		rule.Field(&selection.PreviewOriginal, rule.In("0", "1"))); err != nil {
		return queryFailure(err)
	}
	feed, err := r.PathInt("feedId")
	if err != nil {
		return web.Fail(err)
	}
	route, err := r.PathInt("routeId")
	if err != nil {
		return web.Fail(err)
	}
	line, err := (repositories.Line{}).FindByID(r, *selection.LineID)
	if err != nil {
		return web.Fail(err)
	}
	if line == nil {
		return web.Abort(http.StatusNotFound)
	}
	repo := repositories.JourneyPattern{}
	var patterns []map[string]any
	if selection.PreviewOriginal == nil || *selection.PreviewOriginal != "1" {
		patterns, err = repo.DerivedPreviewsForPublishedSelection(r, feed, route, *selection.PatternID, selection.Shape, line.ID)
		if err != nil {
			return web.Fail(err)
		}
	}
	status, reason := http.StatusOK, "active_gtfs_selection_not_found"
	switch {
	case len(patterns) > 1:
		patterns, status, reason = []map[string]any{}, http.StatusConflict, "ambiguous_gtfs_derivation"
	case len(patterns) == 0:
		patterns, err = repo.PublishedPreview(r, feed, route, *selection.PatternID, selection.Shape, line.ID)
		if err != nil {
			return web.Fail(err)
		}
	}
	result := map[string]any{
		"contract_version": 1, "mode": "preview", "preview_only": true, "operational_mapping_confirmed": false,
		"operational_line_id": line.ID, "sptrans_line_id": line.SPTransID, "sptrans_direction": line.SPTransDirection,
		"feed_version_id": feed, "route_id": route, "pattern_id": *selection.PatternID, "gtfs_shape_id": selection.Shape,
		"derived_pattern_code": nil, "parent_pattern_id": nil, "is_derived": false,
	}
	if len(patterns) > 0 {
		pattern := patterns[0]
		result["operational_mapping_confirmed"] = pattern["matching_status"] == "confirmed"
		for _, key := range []string{"feed_version_id", "route_id", "pattern_id", "derived_pattern_code", "parent_pattern_id", "is_derived"} {
			if pattern[key] != nil {
				result[key] = pattern[key]
			}
		}
		if shape, ok := pattern["gtfs_shape_id"].(*string); ok && shape != nil {
			result["gtfs_shape_id"] = *shape
		}
	}
	setPatternAvailability(result, patterns, reason)
	return noStore(data(result).WithStatus(status))
}

func setPatternAvailability(result map[string]any, patterns []map[string]any, reason string) {
	result["status"], result["reason"], result["patterns"] = "unavailable", reason, patterns
	if len(patterns) > 0 {
		result["status"], result["reason"] = "available", nil
	}
}
