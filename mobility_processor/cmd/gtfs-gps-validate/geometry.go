package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"mobility_processor/internal/gpsvalidation"
)

func loadPaths(ctx context.Context, db *sql.DB, feed int64, targets map[int64]gpsvalidation.Target) (map[int64]gpsvalidation.Path, error) {
	wanted := map[int64]gpsvalidation.Candidate{}
	for _, target := range targets {
		for _, candidate := range target.Candidates {
			if other, exists := wanted[candidate.Pattern]; exists &&
				(other.Route != candidate.Route || !sameDirection(other.Direction, candidate.Direction)) {
				return nil, fmt.Errorf("conflicting references to pattern %d", candidate.Pattern)
			}
			wanted[candidate.Pattern] = candidate
		}
	}
	ids := make([]int64, 0, len(wanted))
	for id := range wanted {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	requested, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT p.id, p.route_id, p.gtfs_direction_id,
		CASE WHEN s.geometry_status = 'valid' THEN public.ST_AsGeoJSON(s.path_geom, 15) END
		FROM gtfs.journey_patterns p
		JOIN ingest.feed_versions v ON v.id = p.feed_version_id AND v.state = 'ready'
		LEFT JOIN gtfs.shapes s ON s.feed_version_id = p.feed_version_id AND s.id = p.shape_id
		WHERE p.feed_version_id = $1 AND p.id IN (
			SELECT value::bigint FROM jsonb_array_elements_text($2::jsonb)
		)`, feed, string(requested))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	paths := map[int64]gpsvalidation.Path{}
	for rows.Next() {
		var id, route int64
		var direction *int
		var geo sql.NullString
		if err := rows.Scan(&id, &route, &direction, &geo); err != nil {
			return nil, err
		}
		c := wanted[id]
		if route != c.Route || !sameDirection(direction, c.Direction) {
			return nil, fmt.Errorf("database candidate identity mismatch for pattern %d", id)
		}
		if !geo.Valid {
			continue
		}
		var shape struct {
			Type        string      `json:"type"`
			Coordinates [][]float64 `json:"coordinates"`
		}
		if err := json.Unmarshal([]byte(geo.String), &shape); err != nil || shape.Type != "LineString" {
			return nil, fmt.Errorf("invalid geometry for pattern %d", id)
		}
		points := make([]gpsvalidation.Point, 0, len(shape.Coordinates))
		for _, xy := range shape.Coordinates {
			if len(xy) != 2 {
				return nil, fmt.Errorf("invalid shape coordinates for pattern %d", id)
			}
			points = append(points, gpsvalidation.Point{Lng: xy[0], Lat: xy[1]})
		}
		paths[id] = gpsvalidation.NewPath(points)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return paths, tx.Commit()
}

func sameDirection(a, b *int) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
