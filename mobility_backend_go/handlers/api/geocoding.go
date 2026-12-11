package api

import (
	"net/http"

	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/services"
)

func Geocode(r *web.Request) *web.Response {
	var form struct {
		Address string `json:"address"`
	}
	if err := r.ValidateInto(&form, rule.Field(&form.Address, rule.Required)); err != nil {
		return web.Fail(err)
	}
	coords := services.From(r).Geocode(r, form.Address)
	if coords == nil {
		return message(http.StatusNotFound, "Endereço não encontrado.")
	}
	return data(coords)
}

func ReverseGeocode(r *web.Request) *web.Response {
	var q struct {
		Lat *float64 `json:"lat"`
		Lng *float64 `json:"lng"`
	}
	if err := r.QueryInto(&q,
		rule.Field(&q.Lat, rule.Required, rule.Between(-90, 90)),
		rule.Field(&q.Lng, rule.Required, rule.Between(-180, 180)),
	); err != nil {
		return queryFailure(err)
	}
	address := services.From(r).Reverse(r, *q.Lat, *q.Lng)
	if address == nil || !phpNonempty(*address) {
		return message(http.StatusNotFound, "Endereço não encontrado.")
	}
	return data(map[string]string{"address": *address})
}
