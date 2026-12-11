package repositories

import (
	"context"

	"app/models"
)

type stopProgressRow struct {
	LineID           int64
	Provider         string
	SPTransID        *int64 `db:"sptrans_id"`
	SPTransDirection *int16 `db:"sptrans_direction"`
	MappingID        *int64
	FeedVersionID    *int64
	PatternID        *int64
	GTFSDirectionID  *int16 `db:"gtfs_direction_id"`
	MatchingStatus   *string
	PublishedCount   int64
	WasPublished     bool
}

const stopProgressLineQuery = `
WITH published AS MATERIALIZED (
	SELECT m.id
	FROM gtfs.active_journey_patterns p
	JOIN public.line_route_mappings m ON ` + confirmedMapping + `
	WHERE m.line_id = ?
)
SELECT
	l.id AS line_id,
	l.provider,
	l.sptrans_id,
	l.sptrans_direction,
	e.mapping_id,
	e.feed_version_id,
	e.pattern_id,
	e.gtfs_direction_id,
	e.mapping_status AS matching_status,
	(SELECT count(*) FROM published) AS published_count,
	EXISTS (
		SELECT 1 FROM published p WHERE p.id = e.mapping_id
	) AS was_published
FROM public.lines l
LEFT JOIN LATERAL (
	SELECT
		e.mapping_id,
		e.feed_version_id,
		e.pattern_id,
		e.gtfs_direction_id,
		e.mapping_status
	FROM gtfs.operational_journey_pattern_mappings e
	WHERE e.line_id = l.id
	OFFSET 0
) e ON true
WHERE l.id = ?`

func (Line) FindForStopProgress(ctx context.Context, id int64) (*models.Line, []ProgressMapping, error) {
	rows, err := selectStopProgressLookup[stopProgressRow](ctx, stopProgressLineQuery, id, id)
	if err != nil || len(rows) == 0 {
		return nil, nil, err
	}

	first := rows[0]
	line := &models.Line{
		ID:               first.LineID,
		Provider:         first.Provider,
		SPTransID:        first.SPTransID,
		SPTransDirection: first.SPTransDirection,
	}

	mappings := make([]ProgressMapping, 0, len(rows))

	for _, row := range rows {
		if row.MappingID == nil || row.FeedVersionID == nil || row.PatternID == nil || row.MatchingStatus == nil {
			continue
		}

		mappings = append(mappings, ProgressMapping{
			MappingID:       *row.MappingID,
			FeedVersionID:   *row.FeedVersionID,
			PatternID:       *row.PatternID,
			GTFSDirectionID: row.GTFSDirectionID,
			MatchingStatus:  *row.MatchingStatus,
			PublishedCount:  row.PublishedCount,
			WasPublished:    row.WasPublished,
		})
	}

	return line, selectProgressMappings(mappings), nil
}
