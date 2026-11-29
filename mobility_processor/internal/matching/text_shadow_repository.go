package matching

import (
	"context"
	"database/sql"
	"errors"
)

// TextShadowSnapshot reads catalog labels and GTFS headsigns in the same snapshot.
// A selected line still loads every peer with the same public code.
func (r *Repository) TextShadowSnapshot(ctx context.Context, lineID int64) ([]LineToMatch, []Candidate, error) {
	if r.feed <= 0 || lineID < 0 {
		return nil, nil, errors.New("invalid feed version or operational line ID")
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM ingest.feed_versions v JOIN ingest.feed_sources s ON s.id = v.feed_source_id
		WHERE v.id = $1 AND v.state = 'ready' AND s.provider = 'sptrans' AND s.source_kind = 'gtfs_schedule'
	)`, r.feed).Scan(&ready)
	if err != nil {
		return nil, nil, err
	}
	if !ready {
		return nil, nil, errors.New("expected a ready SPTrans schedule feed")
	}
	lines, err := r.loadTextShadowLines(ctx, tx, lineID)
	if err != nil {
		return nil, nil, err
	}
	if lineID > 0 && len(lines) == 0 {
		return nil, nil, errors.New("operational SPTrans line not found")
	}
	candidates, err := r.loadTextShadowCandidates(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	return lines, candidates, tx.Commit()
}

func (r *Repository) loadTextShadowLines(ctx context.Context, tx *sql.Tx, lineID int64) ([]LineToMatch, error) {
	rows, err := tx.QueryContext(ctx, `SELECT l.id, l.provider, l.display_code, l.sptrans_line_id,
		l.sptrans_direction, coalesce(l.is_circular, false),
		coalesce(l.headsign_primary_to_secondary, ''), coalesce(l.headsign_secondary_to_primary, '')
		FROM public.lines l
		WHERE l.provider = 'sptrans' AND l.sptrans_line_id IS NOT NULL
		AND ($1::bigint = 0 OR l.display_code = (
			SELECT display_code FROM public.lines WHERE id = $1 AND provider = 'sptrans' AND sptrans_line_id IS NOT NULL
		))
		ORDER BY l.id`, lineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var lines []LineToMatch
	for rows.Next() {
		l := LineToMatch{SelectedFeedVersionID: r.feed}
		if err := rows.Scan(&l.LineID, &l.Provider, &l.Code, &l.SptransLineID,
			&l.Direction, &l.Circular, &l.Origin, &l.SecondaryLabel); err != nil {
			return nil, err
		}
		lines = append(lines, l)
	}
	return lines, rows.Err()
}

func (r *Repository) loadTextShadowCandidates(ctx context.Context, tx *sql.Tx) ([]Candidate, error) {
	// Retain routes without patterns to distinguish those from missing routes.
	rows, err := tx.QueryContext(ctx, `SELECT r.id, r.agency_id, coalesce(r.short_name, ''),
		coalesce(p.id, 0), p.gtfs_direction_id, coalesce(p.headsign, '')
		FROM gtfs.routes r LEFT JOIN gtfs.journey_patterns p
			ON p.feed_version_id = r.feed_version_id AND p.route_id = r.id
		WHERE r.feed_version_id = $1
		ORDER BY r.id, p.id`, r.feed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var candidates []Candidate
	for rows.Next() {
		c := Candidate{FeedVersionID: r.feed, Provider: "sptrans"}
		if err := rows.Scan(&c.RouteID, &c.AgencyID, &c.ShortName, &c.PatternID,
			&c.DirectionID, &c.HeadSign); err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}
