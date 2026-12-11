package repositories

import (
	"context"
	"encoding/json"

	"go.laravel.com/db"
)

type JourneyPattern struct{}

const confirmedMapping = `m.feed_version_id=p.feed_version_id
        AND m.route_id=p.route_id AND m.pattern_id=p.id
        AND m.gtfs_direction_id IS NOT DISTINCT FROM p.gtfs_direction_id
        AND m.status='confirmed'
        AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
        AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)`

type ProgressMapping struct {
	MappingID             int64  `json:"mapping_id"`
	FeedVersionID         int64  `json:"feed_version_id"`
	PatternID             int64  `json:"pattern_id"`
	GTFSDirectionID       *int16 `json:"gtfs_direction_id" db:"gtfs_direction_id"`
	MatchingStatus        string `json:"matching_status" db:"mapping_status"`
	OperationallyEligible bool   `json:"operationally_eligible" db:"-"`
	PublishedCount        int64  `json:"-"`
	WasPublished          bool   `json:"-"`
}

const stopProgressMappingsQuery = `WITH published AS (
            SELECT m.id FROM gtfs.active_journey_patterns p
            JOIN public.line_route_mappings m ON ` + confirmedMapping + `
            WHERE m.line_id=?
        )
        SELECT e.mapping_id,e.feed_version_id,e.pattern_id,e.gtfs_direction_id,e.mapping_status,
            (SELECT count(*) FROM published) AS published_count,
            EXISTS(SELECT 1 FROM published p WHERE p.id=e.mapping_id) AS was_published
        FROM gtfs.operational_journey_pattern_mappings e WHERE e.line_id=?`

func (JourneyPattern) ForStopProgress(ctx context.Context, lineID int64) ([]ProgressMapping, error) {
	rows, err := selectStopProgressLookup[ProgressMapping](ctx, stopProgressMappingsQuery, lineID, lineID)
	if err != nil {
		return nil, err
	}
	return selectProgressMappings(rows), nil
}

func selectStopProgressLookup[T any](ctx context.Context, query string, args ...any) ([]T, error) {
	nested := db.InTransaction(ctx)
	return db.TransactionValue(ctx, func(txCtx context.Context) ([]T, error) {
		// SET LOCAL would survive releasing a savepoint in the caller's transaction.
		if !nested {
			if _, err := db.From(txCtx).ExecContext(txCtx, officialJourneyPatternsPlanner); err != nil {
				return nil, err
			}
		}
		return db.Select[T](txCtx, query, args...)
	})
}

func selectProgressMappings(rows []ProgressMapping) []ProgressMapping {
	out := make([]ProgressMapping, 0, len(rows))
	preserveIncumbent := len(rows) > 0 && rows[0].PublishedCount == 1
	for _, row := range rows {
		if !preserveIncumbent || row.WasPublished {
			row.OperationallyEligible = true
			out = append(out, row)
		}
	}
	return out
}

type journeyPatternRow struct {
	MappingID           int64
	LineID              int64
	FeedSourceID        *int64
	FeedVersionID       int64
	RouteID             int64
	PatternID           int64
	GTFSDirectionID     *int16 `db:"gtfs_direction_id"`
	PublicationStatus   *string
	SourceFeedVersionID *int64
	ParentPatternID     *int64
	DerivedPatternCode  *string
	Headsign            *string
	ShapeID             *int64
	GTFSShapeID         *string `db:"gtfs_shape_id"`
	GTFSRouteID         string  `db:"gtfs_route_id"`
	GeometryStatus      string
	GeoJSON             *string `db:"geojson"`
	Stops               json.RawMessage
	MappingConfirmed    *bool
	LengthM             *float64
}

const officialJourneyPatternsQuery = `SELECT * FROM gtfs.operational_journey_patterns
            WHERE line_id=? ORDER BY feed_version_id,route_id,pattern_id`

const officialJourneyPatternsPlanner = `SET LOCAL join_collapse_limit = 4;
SET LOCAL from_collapse_limit = 4;
SET LOCAL plan_cache_mode = force_generic_plan`

func (JourneyPattern) OfficialForLine(ctx context.Context, lineID int64) ([]map[string]any, error) {
	nested := db.InTransaction(ctx)
	rows, err := db.TransactionValue(ctx, func(txCtx context.Context) ([]journeyPatternRow, error) {
		// Releasing a savepoint would keep SET LOCAL in effect in the caller's transaction.
		if !nested {
			if _, err := db.From(txCtx).ExecContext(txCtx, officialJourneyPatternsPlanner); err != nil {
				return nil, err
			}
		}
		return db.Select[journeyPatternRow](txCtx, officialJourneyPatternsQuery, lineID)
	})
	if err != nil {
		return nil, err
	}
	patterns := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		pattern, err := formatPattern(row, "preview", true)
		if err != nil {
			return nil, err
		}
		if row.DerivedPatternCode != nil {
			addDerivation(pattern, row)
		}
		patterns = append(patterns, pattern)
	}
	return patterns, nil
}

func formatPattern(row journeyPatternRow, defaultPublication string, official bool) (map[string]any, error) {
	var stops []json.RawMessage
	if err := json.Unmarshal(row.Stops, &stops); err != nil {
		return nil, err
	}
	var geometry map[string]json.RawMessage
	var bbox, origin, destination json.RawMessage
	if row.GeoJSON != nil {
		if err := json.Unmarshal([]byte(*row.GeoJSON), &geometry); err != nil {
			return nil, err
		}
		bbox = geometry["bbox"]
		delete(geometry, "bbox")
	}
	if len(stops) > 0 {
		origin, destination = stops[0], stops[len(stops)-1]
	}
	publication := defaultPublication
	if row.PublicationStatus != nil {
		publication = *row.PublicationStatus
	}
	matching := "unverified"
	if (row.MappingConfirmed == nil && official) || (row.MappingConfirmed != nil && *row.MappingConfirmed) {
		matching = "confirmed"
	}
	return map[string]any{
		"route_id": row.RouteID, "gtfs_route_id": row.GTFSRouteID,
		"pattern_id": row.PatternID, "variant_id": row.PatternID,
		"gtfs_direction_id": row.GTFSDirectionID, "headsign": row.Headsign,
		"origin": origin, "destination": destination, "shape_id": row.ShapeID,
		"gtfs_shape_id": row.GTFSShapeID, "geometry_status": row.GeometryStatus,
		"geometry": geometry, "bbox": bbox, "source": "gtfs",
		"feed_source_id": valueOrZero(row.FeedSourceID), "feed_version_id": row.FeedVersionID,
		"publication_status": publication, "matching_status": matching,
		"official": official, "stops": stops,
	}, nil
}

func addDerivation(pattern map[string]any, row journeyPatternRow) {
	pattern["is_derived"] = true
	pattern["derived_pattern_code"] = nil
	if row.DerivedPatternCode != nil {
		pattern["derived_pattern_code"] = *row.DerivedPatternCode
	}
	pattern["source_feed_version_id"] = valueOrZero(row.SourceFeedVersionID)
	pattern["parent_pattern_id"] = valueOrZero(row.ParentPatternID)
}

func valueOrZero[T int64 | float64](pointer *T) T {
	if pointer != nil {
		return *pointer
	}
	return 0
}
