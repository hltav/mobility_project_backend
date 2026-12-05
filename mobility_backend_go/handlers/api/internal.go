package api

import (
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/services"
)

func LinesWithoutCoordinates(r *web.Request) *web.Response {
	type record struct {
		ID     int64   `json:"id"`
		Origin *string `json:"origin"`
	}
	rows, err := db.From(r).Select[record](r, "SELECT id, origin FROM public.lines WHERE origin_lat IS NULL ORDER BY id")
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(rows)
}

type lineCoordinates struct {
	ID  *int64   `json:"id"`
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
}

func (c *lineCoordinates) Rules() validation.Rules {
	return validation.For(c, rule.Field(&c.ID, rule.Required), rule.Field(&c.Lat, rule.Required), rule.Field(&c.Lng, rule.Required))
}

func UpdateLineCoordinates(r *web.Request) *web.Response {
	var form struct {
		Results []lineCoordinates `json:"results"`
	}
	if err := r.ValidateInto(&form, rule.Field(&form.Results, rule.Required)); err != nil {
		return web.Fail(err)
	}
	var updated int64
	for _, item := range form.Results {
		count, err := model.Query[models.Line]().WhereEq("id", *item.ID).Update(r, db.Values{
			"origin_lat": *item.Lat, "origin_lng": *item.Lng,
		})
		if err != nil {
			return web.Fail(err)
		}
		updated += count
	}
	return web.JSON(map[string]int64{"updated": updated})
}

func SyncValkey(r *web.Request) *web.Response {
	if err := services.From(r).StartValkeySync(r); err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]string{"status": "started"})
}
