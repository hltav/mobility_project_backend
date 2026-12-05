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

type stopQuery struct {
	Address            string   `json:"address"`
	Lat                *float64 `json:"lat"`
	Lng                *float64 `json:"lng"`
	OriginAddress      string   `json:"origin_address"`
	OriginLat          *float64 `json:"origin_lat"`
	OriginLng          *float64 `json:"origin_lng"`
	DestinationAddress string   `json:"destination_address"`
	DestinationLat     *float64 `json:"destination_lat"`
	DestinationLng     *float64 `json:"destination_lng"`
	Limit              *int     `json:"limit"`
	RadiusKM           *float64 `json:"radius_km"`
	Mode               *string  `json:"mode"`
}

func (q *stopQuery) options() services.NearbyStopOptions {
	return services.NearbyStopOptions{Limit: q.Limit, RadiusKM: q.RadiusKM, OnlyWithLines: q.Mode != nil && *q.Mode == "with_lines"}
}

func parseStops(r *web.Request, q *stopQuery, trip bool) error {
	fields := []validation.FieldRules{
		rule.Field(&q.Limit, rule.Min(1), rule.Max(20)),
		rule.Field(&q.RadiusKM, rule.Between(0.1, 10)),
		rule.Field(&q.Mode, rule.In("any", "with_lines")),
	}
	if trip {
		fields = append(fields, rule.Field(&q.OriginAddress, rule.Max(200)), rule.Field(&q.OriginLat, rule.Between(-90, 90)),
			rule.Field(&q.OriginLng, rule.Between(-180, 180)), rule.Field(&q.DestinationAddress, rule.Max(200)),
			rule.Field(&q.DestinationLat, rule.Between(-90, 90)), rule.Field(&q.DestinationLng, rule.Between(-180, 180)))
	} else {
		fields = append(fields, rule.Field(&q.Address, rule.Max(200)), rule.Field(&q.Lat, rule.Between(-90, 90)),
			rule.Field(&q.Lng, rule.Between(-180, 180)))
	}
	return r.QueryInto(q, fields...)
}

func NearestStops(r *web.Request) *web.Response {
	var q stopQuery
	if err := parseStops(r, &q, false); err != nil {
		return queryFailure(err)
	}
	if !phpNonempty(q.Address) && (q.Lat == nil || q.Lng == nil) {
		return noStore(message(http.StatusUnprocessableEntity, "Informe address ou lat/lng."))
	}
	return noStore(success("Pontos próximos recuperados com sucesso.", nearbyStops(r, q.Address, q.Lat, q.Lng, q.options())))
}

func TripNearestStops(r *web.Request) *web.Response {
	var q stopQuery
	if err := parseStops(r, &q, true); err != nil {
		return queryFailure(err)
	}
	return noStore(success("Pontos de partida e destino recuperados com sucesso.", map[string]services.NearbyStops{
		"origin":      nearbyStops(r, q.OriginAddress, q.OriginLat, q.OriginLng, q.options()),
		"destination": nearbyStops(r, q.DestinationAddress, q.DestinationLat, q.DestinationLng, q.options()),
	}))
}

func nearbyStops(r *web.Request, address string, lat, lng *float64, options services.NearbyStopOptions) services.NearbyStops {
	svc := services.From(r)
	if phpNonempty(address) {
		return svc.NearestStopsFromAddress(r, address, options)
	}
	if lat == nil || lng == nil {
		return services.NearbyStops{Stops: []json.RawMessage{}}
	}
	return services.NearbyStops{
		Point: &services.Coordinates{Lat: *lat, Lng: *lng},
		Stops: svc.NearestStopsFromCoordinates(r, *lat, *lng, options),
	}
}

type selectStopForm struct {
	LineID    *int64   `json:"operational_line_id"`
	CL        *int64   `json:"sptrans_line_id"`
	Direction *int     `json:"sptrans_direction"`
	StopID    *int64   `json:"stop_id"`
	Lat       *float64 `json:"lat"`
	Lng       *float64 `json:"lng"`
	RadiusKM  *float64 `json:"radius_km"`
	Limit     *int     `json:"limit"`
}

func (f *selectStopForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.LineID, rule.Required, rule.Min(1)),
		rule.Field(&f.CL, rule.Min(1)), rule.Field(&f.Direction, rule.In(1, 2)),
		rule.Field(&f.StopID, rule.Min(1)),
		rule.Field(&f.Lat, rule.When(f.StopID == nil || f.Lng != nil, rule.Required), rule.Between(-90, 90)),
		rule.Field(&f.Lng, rule.When(f.StopID == nil || f.Lat != nil, rule.Required), rule.Between(-180, 180)),
		rule.Field(&f.RadiusKM, rule.Between(0.1, 10)), rule.Field(&f.Limit, rule.Between(1, 20)),
	)
}

func SelectOperationalStop(r *web.Request) *web.Response {
	if r.URL.RawQuery != "" || !isJSON(r) {
		return noStore(message(http.StatusUnprocessableEntity, "Envie os parâmetros somente no corpo JSON."))
	}
	form, err := r.Validate[selectStopForm]()
	if err != nil {
		var invalid *web.InputError
		if errors.As(err, &invalid) {
			return noStore(web.JSON(map[string]any{"message": "Parâmetros inválidos.", "errors": invalid.Fields}).WithStatus(422))
		}
		return noStore(web.Fail(err))
	}
	result, err := services.From(r).SelectOperationalStop(r, services.OperationalStopInput{
		OperationalLineID: *form.LineID, SPTransLineID: form.CL, SPTransDirection: form.Direction,
		StopID: form.StopID, Lat: form.Lat, Lng: form.Lng, RadiusKM: form.RadiusKM, Limit: form.Limit,
	})
	if err != nil {
		return noStore(data(map[string]any{"status": "unavailable", "reason": "stop_selection_failed", "stops": []any{}}).
			WithStatus(http.StatusServiceUnavailable))
	}
	return noStore(data(result))
}
