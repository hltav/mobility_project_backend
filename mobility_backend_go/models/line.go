package models

import (
	"encoding/json"
	"time"

	"go.laravel.com/numeric"
)

type Line struct {
	ID                         int64            `json:"id"`
	Provider                   string           `json:"-" db:",default"`
	SPTransLineID              *int64           `json:"-" db:"sptrans_line_id"`
	CodePrefix                 *string          `json:"-"`
	CodeSuffix                 *int32           `json:"-"`
	DisplayCode                string           `json:"-"`
	DisplayName                string           `json:"-"`
	SPTransDirection           *int16           `json:"-" db:"sptrans_direction"`
	IsCircular                 *bool            `json:"-"`
	HeadsignPrimaryToSecondary *string          `json:"-"`
	HeadsignSecondaryToPrimary *string          `json:"-"`
	Headsign                   *string          `json:"-"`
	OriginStopID               *int64           `json:"-"`
	DestinationStopID          *int64           `json:"-"`
	OriginLat                  *float64         `json:"origin_lat"`
	OriginLng                  *float64         `json:"origin_lng"`
	DestinationLat             *numeric.Decimal `json:"destination_lat"`
	DestinationLng             *numeric.Decimal `json:"destination_lng"`
	Code                       string           `json:"code"`
	Name                       string           `json:"name"`
	SPTransID                  *int64           `json:"sptrans_id" db:"sptrans_id"`
	Circular                   *bool            `json:"circular"`
	Origin                     *string          `json:"origin"`
	Destination                *string          `json:"destination"`
	CreatedAt                  *time.Time       `json:"-"`
	UpdatedAt                  *time.Time       `json:"-"`
	Favorites                  []Favorite       `json:"favorites,omitzero" model:"has_many"`
	BusStops                   []BusStop        `json:"bus_stops,omitzero" model:"belongs_to_many,table=bus_stop_line,parent_column=line_id,related_column=bus_stop_id,scope=Published"`
}

func (line Line) MarshalJSON() ([]byte, error) {
	type record Line
	if line.Provider != "sptrans" {
		return json.Marshal(record(line))
	}
	presentation := line.Presentation()
	line.Name, line.Origin, line.Destination = presentation.Name, &presentation.Origin, &presentation.Destination
	line.OriginLat, line.OriginLng = line.PresentedOriginCoordinates()
	return json.Marshal(struct {
		record
		LinePresentationFields
	}{record(line), presentation.LinePresentationFields})
}
