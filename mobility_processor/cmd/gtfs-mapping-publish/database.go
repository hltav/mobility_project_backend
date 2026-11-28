package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

const methodPrefix = "ope39_text_geo_gps_review_v1:"
const maxBatch = 100

func startTx(ctx context.Context, db *sql.DB, apply bool) (*sql.Tx, error) {
	opts := sql.TxOptions{ReadOnly: !apply, Isolation: sql.LevelReadCommitted}
	if !apply {
		opts.Isolation = sql.LevelRepeatableRead
	}
	tx, err := db.BeginTx(ctx, &opts)
	if err != nil {
		return nil, err
	}
	for _, q := range []string{"SET LOCAL lock_timeout = '5s'", "SET LOCAL statement_timeout = '30s'"} {
		if _, err = tx.ExecContext(ctx, q); err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	if apply {
		// Serialize with all writers, including the existing matcher and operators.
		if _, err = tx.ExecContext(ctx, "LOCK TABLE public.line_route_mappings IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	return tx, nil
}

func revalidate(ctx context.Context, tx *sql.Tx, feed int64, entries []decision, apply bool) (map[int64]string, error) {
	data, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	if apply {
		if _, err = tx.ExecContext(ctx, "LOCK TABLE ingest.feed_publications IN SHARE MODE"); err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, `SELECT l.id FROM public.lines l
			JOIN jsonb_to_recordset($1::jsonb) AS x(line_id bigint) ON x.line_id=l.id
			ORDER BY l.id FOR SHARE OF l`, string(data)); err != nil {
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, `
WITH wanted AS (
 SELECT * FROM jsonb_to_recordset($2::jsonb) AS x(line_id bigint,cl bigint,sl smallint,code text,
   route_id bigint,pattern_id bigint,gtfs_direction_id smallint)
), active AS (
 SELECT v.id FROM ingest.feed_versions v
 JOIN ingest.feed_sources s ON s.id=v.feed_source_id
 JOIN ingest.feed_publications pub ON pub.feed_source_id=s.id AND pub.active_feed_version_id=v.id
 WHERE v.id=$1 AND v.state='ready' AND s.provider='sptrans' AND s.source_kind='gtfs_schedule'
)
SELECT x.line_id, CASE
 WHEN NOT EXISTS(SELECT 1 FROM active) THEN 'feed_not_active_and_ready'
 WHEN l.id IS NULL OR l.provider<>'sptrans' OR l.sptrans_line_id IS DISTINCT FROM x.cl
      OR l.sptrans_direction IS DISTINCT FROM x.sl OR l.display_code IS DISTINCT FROM x.code
      OR coalesce(l.is_circular,false) THEN 'live_line_identity_mismatch'
 WHEN p.id IS NULL OR r.id IS NULL OR r.short_name IS DISTINCT FROM x.code
      OR p.gtfs_direction_id IS DISTINCT FROM x.gtfs_direction_id THEN 'live_pattern_identity_mismatch'
 WHEN s.id IS NULL OR s.geometry_status <> 'valid' OR s.path_geom IS NULL
      OR NOT EXISTS(SELECT 1 FROM gtfs.journey_pattern_stops ps WHERE ps.feed_version_id=$1 AND ps.pattern_id=x.pattern_id)
      THEN 'live_geometry_or_stops_missing'
 WHEN EXISTS (
   SELECT 1 FROM public.line_route_mappings m
   WHERE m.line_id=x.line_id AND m.feed_version_id=$1 AND m.status='rejected'
     AND (m.pattern_id=x.pattern_id OR (m.pattern_id IS NULL AND m.route_id=x.route_id
          AND (m.gtfs_direction_id IS NULL OR m.gtfs_direction_id=x.gtfs_direction_id)))
 ) THEN 'live_prior_rejection'
 WHEN EXISTS (
   SELECT 1 FROM public.line_route_mappings m
   WHERE m.status='confirmed'
     AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
     AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)
     AND (
       (m.feed_version_id=$1 AND m.pattern_id=x.pattern_id AND m.line_id<>x.line_id)
       OR (m.line_id=x.line_id AND (
         (m.feed_version_id=$1 AND (m.route_id<>x.route_id OR
          (m.pattern_id IS NOT NULL AND m.pattern_id<>x.pattern_id) OR
          (m.gtfs_direction_id IS NOT NULL AND m.gtfs_direction_id IS DISTINCT FROM x.gtfs_direction_id) OR
          (m.pattern_id=x.pattern_id AND m.gtfs_direction_id IS DISTINCT FROM x.gtfs_direction_id)))
         OR (m.feed_version_id<>$1 AND EXISTS (
           SELECT 1 FROM gtfs.active_journey_patterns ap
           WHERE ap.feed_version_id=m.feed_version_id AND ap.id=m.pattern_id AND ap.route_id=m.route_id
             AND ap.gtfs_direction_id IS NOT DISTINCT FROM m.gtfs_direction_id
         ))
       ))
     )
 ) THEN 'live_mapping_conflict'
 WHEN EXISTS (
   SELECT 1 FROM public.line_route_mappings m WHERE m.feed_version_id=$1 AND m.line_id=x.line_id
     AND m.route_id=x.route_id AND m.pattern_id=x.pattern_id
     AND m.gtfs_direction_id IS NOT DISTINCT FROM x.gtfs_direction_id AND m.status='confirmed'
     AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
     AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)
 ) THEN 'already_confirmed_live'
 WHEN EXISTS (
   SELECT 1 FROM public.line_route_mappings m WHERE m.feed_version_id=$1 AND m.line_id=x.line_id
     AND m.route_id=x.route_id AND m.pattern_id=x.pattern_id
     AND m.gtfs_direction_id IS NOT DISTINCT FROM x.gtfs_direction_id
 ) THEN 'existing_exact_row_requires_review'
 ELSE 'eligible' END
FROM wanted x
LEFT JOIN public.lines l ON l.id=x.line_id
LEFT JOIN gtfs.routes r ON r.feed_version_id=$1 AND r.id=x.route_id
LEFT JOIN gtfs.journey_patterns p ON p.feed_version_id=$1 AND p.route_id=r.id AND p.id=x.pattern_id
LEFT JOIN gtfs.shapes s ON s.feed_version_id=$1 AND s.id=p.shape_id
ORDER BY x.line_id`, feed, string(data))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var status string
		if err = rows.Scan(&id, &status); err != nil {
			return nil, err
		}
		out[id] = status
	}
	return out, rows.Err()
}

func insertMapping(ctx context.Context, tx *sql.Tx, feed int64, d decision, method string) (insertedRow, error) {
	var row insertedRow
	// Zero is a sentinel for "no numerical score assessed". The method and
	// manifest carry the evidence and explicit review decision.
	err := tx.QueryRowContext(ctx, `INSERT INTO public.line_route_mappings AS m
		(feed_version_id,line_id,route_id,pattern_id,gtfs_direction_id,confidence_score,matching_method,status,
		 valid_from,created_at,updated_at)
		VALUES ($1,$2,$3,$4,$5,0,$6,'confirmed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)
		RETURNING m.id,to_jsonb(m)`, feed, d.Line, d.Route, d.Pattern, *d.Direction, method).Scan(&row.ID, &row.Snapshot)
	if err != nil {
		return row, fmt.Errorf("insert line %d: %w", d.Line, err)
	}
	return row, nil
}
