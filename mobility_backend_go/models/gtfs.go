package models

import (
	"encoding/json"
	"time"

	"go.laravel.com/numeric"
)

type Route struct {
	ID            int64                 `json:"id"`
	FeedVersionID int64                 `json:"feed_version_id"`
	AgencyID      int64                 `json:"agency_id"`
	GTFSRouteID   string                `json:"gtfs_route_id" db:"gtfs_route_id"`
	ShortName     *string               `json:"short_name"`
	LongName      *string               `json:"long_name"`
	RouteType     int32                 `json:"route_type"`
	Color         *string               `json:"color" db:"color_hex"`
	TextColor     *string               `json:"text_color" db:"text_color_hex"`
	RawAttributes json.RawMessage       `json:"-"`
	CreatedAt     *time.Time            `json:"created_at"`
	UpdatedAt     *time.Time            `json:"updated_at"`
	Trips         []Trip                `json:"trips,omitzero" model:"has_many"`
	Mappings      []RouteSptransMapping `json:"mappings,omitzero" model:"has_many"`
}

func (Route) TableName() string { return "gtfs.routes" }

type RouteSptransMapping struct {
	ID              int64           `json:"id"`
	FeedVersionID   int64           `json:"feed_version_id"`
	RouteID         int64           `json:"route_id"`
	LineID          int64           `json:"line_id"`
	PatternID       *int64          `json:"pattern_id"`
	GTFSDirectionID *int16          `json:"gtfs_direction_id" db:"gtfs_direction_id"`
	Confidence      numeric.Decimal `json:"confidence" db:"confidence_score"`
	MatchingMethod  string          `json:"matching_method"`
	Status          string          `json:"status" db:",default"`
	ValidFrom       *time.Time      `json:"valid_from"`
	ValidUntil      *time.Time      `json:"valid_until"`
	CreatedAt       *time.Time      `json:"created_at"`
	UpdatedAt       *time.Time      `json:"updated_at"`
	Route           *Route          `json:"route,omitzero" model:"belongs_to"`
	Line            *Line           `json:"line,omitzero" model:"belongs_to"`
}

func (RouteSptransMapping) TableName() string { return "public.line_route_mappings" }

type Trip struct {
	ID                   int64           `json:"id"`
	FeedVersionID        int64           `json:"feed_version_id"`
	RouteID              int64           `json:"route_id"`
	ServiceID            int64           `json:"service_id"`
	PatternID            *int64          `json:"pattern_id"`
	ShapeID              *int64          `json:"shape_id"`
	GTFSTripID           string          `json:"gtfs_trip_id" db:"gtfs_trip_id"`
	DirectionID          *int16          `json:"direction_id" db:"gtfs_direction_id"`
	Headsign             *string         `json:"headsign"`
	TripShortName        *string         `json:"trip_short_name"`
	BlockID              *string         `json:"block_id"`
	WheelchairAccessible *int16          `json:"wheelchair_accessible"`
	BikesAllowed         *int16          `json:"bikes_allowed"`
	RawAttributes        json.RawMessage `json:"-"`
	CreatedAt            *time.Time      `json:"created_at"`
	UpdatedAt            *time.Time      `json:"updated_at"`
	Route                *Route          `json:"route,omitzero" model:"belongs_to"`
	TripStops            []TripStop      `json:"trip_stops,omitzero" model:"has_many"`
}

func (Trip) TableName() string { return "gtfs.trips" }

type TripStop struct {
	ID                      int64            `json:"id"`
	FeedVersionID           int64            `json:"feed_version_id"`
	TripID                  int64            `json:"trip_id"`
	GTFSStopPK              int64            `json:"gtfs_stop_pk" db:"gtfs_stop_pk"`
	StopSequence            int32            `json:"stop_sequence"`
	ArrivalServiceSeconds   *int32           `json:"arrival_service_seconds"`
	DepartureServiceSeconds *int32           `json:"departure_service_seconds"`
	ArrivalTime             *string          `json:"arrival_time" db:"raw_arrival_time"`
	DepartureTime           *string          `json:"departure_time" db:"raw_departure_time"`
	StopHeadsign            *string          `json:"stop_headsign"`
	PickupType              *int16           `json:"pickup_type"`
	DropOffType             *int16           `json:"drop_off_type"`
	Timepoint               *int16           `json:"timepoint"`
	SourceShapeDistance     *numeric.Decimal `json:"source_shape_distance"`
	RawAttributes           json.RawMessage  `json:"-"`
	CreatedAt               *time.Time       `json:"created_at"`
	UpdatedAt               *time.Time       `json:"updated_at"`
	Trip                    *Trip            `json:"trip,omitzero" model:"belongs_to"`
}

func (TripStop) TableName() string { return "gtfs.stop_times" }

type Shape struct {
	ID               int64            `json:"id"`
	FeedVersionID    int64            `json:"feed_version_id"`
	ShapeID          int64            `json:"shape_id"`
	Sequence         int32            `json:"sequence" db:"shape_point_sequence"`
	Latitude         float64          `json:"latitude"`
	Longitude        float64          `json:"longitude"`
	DistanceTraveled *numeric.Decimal `json:"distance_traveled" db:"source_shape_distance"`
	DerivedDistanceM *float64         `json:"derived_distance_m"`
	RawAttributes    json.RawMessage  `json:"-"`
}

func (Shape) TableName() string { return "gtfs.shape_points" }

func (shape Shape) MarshalJSON() ([]byte, error) {
	type record Shape
	var distance *float64
	if shape.DistanceTraveled != nil {
		distance = new(shape.DistanceTraveled.Float64())
	}
	return json.Marshal(struct {
		record
		DistanceTraveled *float64 `json:"distance_traveled"`
	}{record(shape), distance})
}

type Frequency struct {
	ID                  int64           `json:"id"`
	FeedVersionID       int64           `json:"feed_version_id"`
	TripID              int64           `json:"trip_id"`
	StartServiceSeconds int32           `json:"start_service_seconds"`
	EndServiceSeconds   int32           `json:"end_service_seconds"`
	HeadwaySecs         int32           `json:"headway_secs" db:"headway_seconds"`
	ExactTimes          int16           `json:"exact_times"`
	RawExactTimes       *string         `json:"raw_exact_times"`
	RawAttributes       json.RawMessage `json:"-"`
	CreatedAt           *time.Time      `json:"created_at"`
	UpdatedAt           *time.Time      `json:"updated_at"`
}

func (Frequency) TableName() string { return "gtfs.frequencies" }
