package repositories

import (
	"context"
	"errors"

	"go.laravel.com/db"
)

func (JourneyPattern) CanReadRawPreview(ctx context.Context) (bool, error) {
	const query = `SELECT bool_and(has_table_privilege(current_user,t,'SELECT')) AS allowed
		FROM unnest(ARRAY['gtfs.journey_patterns','gtfs.journey_pattern_stops','gtfs.routes',
		'gtfs.stops','gtfs.shapes','ingest.feed_versions']) AS t`
	return db.From(ctx).SelectOne[bool](ctx, query)
}

func (JourneyPattern) ReadyPatternRouteID(ctx context.Context, feedID, patternID int64) (*int64, error) {
	const query = `SELECT p.route_id FROM gtfs.journey_patterns p
		JOIN ingest.feed_versions v ON v.id=p.feed_version_id
		WHERE v.state='ready' AND p.feed_version_id=? AND p.id=? LIMIT 1`
	id, err := db.From(ctx).SelectOne[int64](ctx, query, feedID, patternID)
	if _, missing := errors.AsType[*db.NotFoundError](err); missing {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}
