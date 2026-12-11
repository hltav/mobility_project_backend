package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/services"
)

type lineQuery struct {
	Term     string   `json:"term"`
	PerPage  *int     `json:"per_page"`
	Address  string   `json:"address"`
	RadiusKM *float64 `json:"radius_km"`
}

func (q *lineQuery) Rules() validation.Rules {
	return validation.For(q,
		rule.Field(&q.Term, rule.Max(100).Message("O termo de busca deve ter no máximo 100 caracteres.")),
		rule.Field(&q.PerPage, rule.Min(1).Message("O número de itens por página deve ser ao menos 1."),
			rule.Max(100).Message("O número de itens por página não pode exceder 100.")),
		rule.Field(&q.Address, rule.Max(200).Message("O endereço de busca deve ter no máximo 200 caracteres.")),
		rule.Field(&q.RadiusKM, rule.Min(0.1).Message("O raio de busca deve ser ao menos 0.1 km."),
			rule.Max(50).Message("O raio de busca não pode exceder 50 km.")),
	)
}

func Lines(r *web.Request) *web.Response {
	query, err := r.Query[lineQuery]()
	if err != nil {
		return queryFailure(err)
	}
	page := r.Page(15)
	if query.PerPage != nil {
		page.Size = *query.PerPage
	}
	lines, err := services.From(r).SearchLines(r, &query.Term, page)
	if err != nil {
		return web.Fail(err)
	}
	return success("Linhas recuperadas com sucesso.", lines)
}

func SearchLines(r *web.Request) *web.Response {
	query, err := r.Query[lineQuery]()
	if err != nil {
		return queryFailure(err)
	}
	return success("Linhas recuperadas com sucesso.", services.From(r).SyncLines(r, []string{query.Term}))
}

func NearbyLines(r *web.Request) *web.Response {
	query, err := r.Query[lineQuery]()
	if err != nil {
		return queryFailure(err)
	}
	if !phpNonempty(query.Address) {
		return message(http.StatusUnprocessableEntity, "O campo address é obrigatório.")
	}
	lines := services.From(r).FindNearbyInGo(r, query.Address, query.RadiusKM)
	var payload struct {
		Origin json.RawMessage `json:"origin"`
	}
	if json.Unmarshal(lines, &payload) != nil || len(payload.Origin) == 0 || string(payload.Origin) == "null" {
		return success("Endereço não encontrado.", json.RawMessage(`{"origin":null,"lines":[]}`)).WithStatus(http.StatusNotFound)
	}
	return success("Linhas próximas recuperadas com sucesso.", lines)
}

func Line(r *web.Request) *web.Response {
	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(err)
	}

	line, err := services.From(r).FindLineWithBuses(r, id)
	if errors.Is(err, services.ErrBusPositionsUnavailable) {
		return message(http.StatusServiceUnavailable, "Posições temporariamente indisponíveis.")
	}

	if err != nil {
		return web.Fail(err)
	}

	if line == nil {
		return message(http.StatusNotFound, "Linha não encontrada.")
	}

	return success("Linha recuperada com sucesso.", line)
}

func LineStops(r *web.Request) *web.Response {
	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(err)
	}
	var query struct {
		Direction *int `json:"direction"`
	}
	if err := r.QueryInto(&query, rule.Field(&query.Direction, rule.In(1, 2))); err != nil {
		return queryFailure(err)
	}
	stops, err := services.From(r).StopsForLine(r, id, query.Direction)
	if err != nil {
		return web.Fail(err)
	}
	if stops == nil {
		return message(http.StatusNotFound, "Linha não encontrada.")
	}
	return success("Paradas da linha recuperadas com sucesso.", stops)
}

func BusPositions(r *web.Request) *web.Response {
	id, err := r.PathInt("lineId")
	if err != nil {
		return web.Fail(err)
	}

	buses, err := services.From(r).BusPositionsForLine(r, id)
	if errors.Is(err, services.ErrBusPositionsUnavailable) {
		return message(http.StatusServiceUnavailable, "Posições temporariamente indisponíveis.")
	}

	if err != nil {
		return web.Fail(err)
	}

	return success("Posições recuperadas com sucesso.", buses)
}
