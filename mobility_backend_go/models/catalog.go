package models

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

type Favorite struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"user_id"`
	LineID    int64      `json:"line_id"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
	User      *User      `json:"user,omitzero" model:"belongs_to"`
	Line      *Line      `json:"line,omitzero" model:"belongs_to"`
}

type BusStop struct {
	ID                   int64           `json:"id"`
	Name                 string          `json:"name"`
	Description          *string         `json:"description"`
	Address              *string         `json:"address"`
	Latitude             *float64        `json:"latitude"`
	Longitude            *float64        `json:"longitude"`
	LegacyVisible        bool            `json:"-"`
	AttributesProvenance json.RawMessage `json:"-"`
	CreatedAt            *time.Time      `json:"created_at"`
	UpdatedAt            *time.Time      `json:"updated_at"`
}

func (BusStop) Published(query *model.Builder[BusStop]) *model.Builder[BusStop] {
	return query.WhereEq("bus_stops.legacy_visible", true)
}

func (stop BusStop) SPTransCode(ctx context.Context) (*int64, error) {
	var code int64
	err := db.From(ctx).QueryRowContext(ctx, `SELECT sptrans_stop_code FROM public.stop_source_references
WHERE stop_id=$1 AND source_kind='sptrans' AND status='confirmed' LIMIT 1`, stop.ID).Scan(&code)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &code, nil
}
