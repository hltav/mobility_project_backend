package repositories

import (
	"context"
	"fmt"

	"go.laravel.com/db"
)

// ForLine retains the published-only lookup used for comparison with the official lookup.
func (JourneyPattern) ForLine(ctx context.Context, lineID int64) ([]map[string]any, error) {
	const scope = `JOIN public.line_route_mappings m ON ` + confirmedMapping + ` WHERE m.line_id=?`
	patterns, err := queryPatterns(ctx, scope, []any{lineID}, patternQuery{official: true})
	if err != nil || len(patterns) == 0 {
		return patterns, err
	}
	exists, err := hasPatternView(ctx, "gtfs.derived_pattern_preview")
	if err != nil || !exists {
		return patterns, err
	}
	ids := make([]int64, len(patterns))
	for i, pattern := range patterns {
		ids[i] = pattern["pattern_id"].(int64)
	}
	const query = `SELECT pattern_id,derived_pattern_code,parent_pattern_id,source_feed_version_id
		FROM gtfs.derived_pattern_preview WHERE line_id=? AND pattern_id IN (?)`
	rows, err := db.From(ctx).Select[journeyPatternRow](ctx, query, lineID, db.In(ids))
	if err != nil {
		return nil, err
	}
	derived := make(map[int64]journeyPatternRow, len(rows))
	for _, row := range rows {
		derived[row.PatternID] = row
	}
	for i, id := range ids {
		if row, ok := derived[id]; ok {
			addDerivation(patterns[i], row)
		}
	}
	return patterns, nil
}

func (JourneyPattern) Preview(ctx context.Context, feedID, routeID int64) ([]map[string]any, error) {
	const scope = `JOIN ingest.feed_versions v ON v.id=p.feed_version_id AND v.state='ready'
		WHERE p.feed_version_id=? AND p.route_id=?`
	return queryPatterns(ctx, scope, []any{feedID, routeID}, patternQuery{useRawFeed: true})
}

func (JourneyPattern) PublishedPreview(ctx context.Context, feedID, routeID, patternID int64, gtfsShapeID string, lineID int64) ([]map[string]any, error) {
	const scope = `WHERE p.feed_version_id=? AND p.route_id=? AND p.id=? AND s.gtfs_shape_id=?`
	patterns, err := queryPatterns(ctx, scope, []any{feedID, routeID, patternID, gtfsShapeID}, patternQuery{mappingLineID: &lineID})
	if err != nil || len(patterns) > 0 {
		return patterns, err
	}
	exists, err := hasPatternView(ctx, "gtfs.derived_parent_preview")
	if err != nil || !exists {
		return patterns, err
	}
	const query = `SELECT p.* FROM gtfs.derived_parent_preview p
		WHERE p.line_id=? AND p.feed_version_id=? AND p.route_id=? AND p.pattern_id=? AND p.gtfs_shape_id=?`
	rows, err := db.From(ctx).Select[journeyPatternRow](ctx, query, lineID, feedID, routeID, patternID, gtfsShapeID)
	if err != nil {
		return nil, err
	}
	return formatPatterns(rows, "preview", false, false)
}

func (JourneyPattern) DerivedPreviewsForPublishedSelection(ctx context.Context, feedID, routeID, patternID int64, gtfsShapeID string, lineID int64) ([]map[string]any, error) {
	return derivedPreviews(ctx, lineID, []any{feedID, routeID, patternID, gtfsShapeID})
}

func (JourneyPattern) DerivedPreviewsForLine(ctx context.Context, lineID int64) ([]map[string]any, error) {
	return derivedPreviews(ctx, lineID, nil)
}

func (JourneyPattern) OriginalPreviewsForLine(ctx context.Context, lineID int64) ([]map[string]any, error) {
	const scope = `JOIN public.lines l ON l.id=? AND l.provider='sptrans' AND l.sptrans_line_id IS NOT NULL
		AND l.sptrans_direction IN (1,2) AND l.display_code=r.short_name
		WHERE 1=1`
	exists, err := hasPatternView(ctx, "gtfs.derived_pattern_preview")
	if err != nil {
		return nil, err
	}
	exclusion := ""
	if exists {
		exclusion = ` AND NOT EXISTS (
			SELECT 1 FROM gtfs.derived_pattern_preview d
			WHERE d.feed_version_id=p.feed_version_id AND d.pattern_id=p.id)`
	}
	return queryPatterns(ctx, scope+exclusion, []any{lineID}, patternQuery{publicationPreview: true, limit: 2})
}

func (JourneyPattern) DerivedPreview(ctx context.Context, feedID, lineID int64, code string) (map[string]any, error) {
	const query = `SELECT p.*, EXISTS (
            SELECT 1 FROM gtfs.operational_journey_pattern_mappings m
            WHERE (m.line_id,m.feed_version_id,m.route_id,m.pattern_id)=(p.line_id,p.feed_version_id,p.route_id,p.pattern_id)
              AND m.gtfs_direction_id IS NOT DISTINCT FROM p.gtfs_direction_id
        ) AS mapping_confirmed FROM gtfs.derived_pattern_preview p
        WHERE p.feed_version_id=? AND p.line_id=? AND p.derived_pattern_code=?`
	rows, err := db.From(ctx).Select[journeyPatternRow](ctx, query, feedID, lineID, code)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return formatDerivedPattern(rows[0])
}

func derivedPreviews(ctx context.Context, lineID int64, selection []any) ([]map[string]any, error) {
	exists, err := hasPatternView(ctx, "gtfs.derived_pattern_preview")
	if err != nil {
		return nil, err
	}
	if !exists {
		return []map[string]any{}, nil
	}
	historical, err := hasPatternView(ctx, "gtfs.derived_parent_preview")
	if err != nil {
		return nil, err
	}
	query, args := derivedPreviewQuery(lineID, selection, historical)
	rows, err := db.From(ctx).Select[journeyPatternRow](ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return formatPatterns(rows, "preview", false, true)
}

func derivedPreviewQuery(lineID int64, selection []any, historical bool) (string, []any) {
	const historicalCandidates = `SELECT d.* FROM gtfs.derived_pattern_preview d
                JOIN gtfs.derived_parent_preview p ON p.line_id=d.line_id AND p.pattern_id=d.parent_pattern_id
                    AND p.feed_version_id=d.source_feed_version_id AND p.gtfs_route_id=d.gtfs_route_id
                JOIN ingest.feed_publications pub ON pub.feed_source_id=d.feed_source_id
                    AND pub.active_feed_version_id IN (d.source_feed_version_id,d.feed_version_id)
                WHERE d.line_id=? `
	const activeCandidates = `SELECT d.*
            FROM gtfs.derived_pattern_preview d
            JOIN ingest.feed_publications pub ON pub.feed_source_id=d.feed_source_id
                AND pub.active_feed_version_id=d.source_feed_version_id
            JOIN gtfs.active_journey_patterns p ON p.feed_version_id=d.source_feed_version_id
                AND p.id=d.parent_pattern_id
            JOIN gtfs.active_routes r ON r.feed_version_id=p.feed_version_id AND r.id=p.route_id
                AND r.gtfs_route_id=d.gtfs_route_id
            JOIN gtfs.active_shapes s ON s.feed_version_id=p.feed_version_id AND s.id=p.shape_id
            WHERE d.line_id=? `
	candidates, shapeExpr := activeCandidates, "s.gtfs_shape_id"
	patternExpr := "p.id"
	if historical {
		candidates, shapeExpr, patternExpr = historicalCandidates, "p.gtfs_shape_id", "p.pattern_id"
	}
	mapping := ""
	if len(selection) > 0 {
		candidates += " AND p.feed_version_id=? AND p.route_id=? AND " + patternExpr + "=? AND " + shapeExpr + "=?"
		mapping = `, EXISTS (
			SELECT 1 FROM gtfs.operational_journey_pattern_mappings m
			WHERE (m.line_id,m.feed_version_id,m.route_id,m.pattern_id)=(d.line_id,d.feed_version_id,d.route_id,d.pattern_id)
			  AND m.gtfs_direction_id IS NOT DISTINCT FROM d.gtfs_direction_id
		) AS mapping_confirmed`
	}
	const deduplicate = `SELECT DISTINCT ON (signature) d.*%s FROM (
            SELECT p.*, jsonb_build_array(p.source_feed_version_id,p.parent_pattern_id,p.derived_pattern_code,
                p.gtfs_route_id,p.gtfs_direction_id,p.geojson,p.length_m,
                (SELECT jsonb_agg(o.stop - 'id' ORDER BY o.n)
                 FROM jsonb_array_elements(p.stops) WITH ORDINALITY AS o(stop,n))
            ) AS signature
            FROM (%s) p
        ) d ORDER BY signature,d.feed_version_id DESC LIMIT 2`
	return fmt.Sprintf(deduplicate, mapping, candidates), append([]any{lineID}, selection...)
}

func hasPatternView(ctx context.Context, relation string) (bool, error) {
	return db.From(ctx).SelectOne[bool](ctx, `SELECT to_regclass(?) IS NOT NULL`, relation)
}

type patternQuery struct {
	useRawFeed         bool
	official           bool
	mappingLineID      *int64
	publicationPreview bool
	limit              int
}

func queryPatterns(ctx context.Context, scope string, args []any, options patternQuery) ([]map[string]any, error) {
	query, args := buildPatternQuery(scope, args, options)
	rows, err := db.From(ctx).Select[journeyPatternRow](ctx, query, args...)
	if err != nil {
		return nil, err
	}
	publication := "active"
	if options.useRawFeed || options.publicationPreview {
		publication = "preview"
	}
	return formatPatterns(rows, publication, options.official, false)
}

func buildPatternQuery(scope string, args []any, options patternQuery) (string, []any) {
	prefix, source := "gtfs.active_", "pub.feed_source_id"
	if options.useRawFeed {
		prefix, source = "gtfs.", "v.feed_source_id"
	}
	mapping := ""
	if options.mappingLineID != nil {
		mapping = `, EXISTS (SELECT 1 FROM gtfs.operational_journey_pattern_mappings m
			WHERE m.line_id=? AND (m.feed_version_id,m.route_id,m.pattern_id)=(p.feed_version_id,p.route_id,p.id)
			  AND m.gtfs_direction_id IS NOT DISTINCT FROM p.gtfs_direction_id) AS mapping_confirmed`
		args = append([]any{*options.mappingLineID}, args...)
	}
	limit := ""
	if options.limit > 0 {
		limit = "LIMIT ?"
		args = append(args, options.limit)
	}
	const patterns = `SELECT p.id AS pattern_id,p.route_id,p.feed_version_id,p.gtfs_direction_id,
            p.headsign,p.shape_id,s.gtfs_shape_id,r.gtfs_route_id,
            %[1]s AS feed_source_id%[2]s,
            COALESCE(s.geometry_status,'unavailable') AS geometry_status,
            CASE WHEN s.geometry_status='valid' THEN public.ST_AsGeoJSON(s.path_geom,7,1) END AS geojson,
            COALESCE((SELECT jsonb_agg(jsonb_build_object(
                'id',st.id,'gtfs_stop_id',st.gtfs_stop_id,'name',st.name,
                'lat',public.ST_Y(st.position_geom),'lng',public.ST_X(st.position_geom),
                'pattern_sequence',ps.pattern_sequence) ORDER BY ps.pattern_sequence)
              FROM %[3]sjourney_pattern_stops ps
              JOIN %[3]sstops st ON st.feed_version_id=ps.feed_version_id AND st.id=ps.gtfs_stop_pk
              WHERE ps.feed_version_id=p.feed_version_id AND ps.pattern_id=p.id),'[]'::jsonb) AS stops
            FROM %[3]sjourney_patterns p
            JOIN %[3]sroutes r ON r.feed_version_id=p.feed_version_id AND r.id=p.route_id
            LEFT JOIN %[3]sshapes s ON s.feed_version_id=p.feed_version_id AND s.id=p.shape_id
            LEFT JOIN ingest.feed_publications pub ON pub.active_feed_version_id=p.feed_version_id
            %[4]s ORDER BY p.feed_version_id,p.route_id,p.id %[5]s`
	return fmt.Sprintf(patterns, source, mapping, prefix, scope, limit), args
}

func formatPatterns(rows []journeyPatternRow, publication string, official, derived bool) ([]map[string]any, error) {
	patterns := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		var pattern map[string]any
		var err error
		if derived {
			pattern, err = formatDerivedPattern(row)
		} else {
			pattern, err = formatPattern(row, publication, official)
		}
		if err != nil {
			return nil, err
		}
		patterns = append(patterns, pattern)
	}
	return patterns, nil
}

func formatDerivedPattern(row journeyPatternRow) (map[string]any, error) {
	pattern, err := formatPattern(row, "preview", false)
	if err != nil {
		return nil, err
	}
	addDerivation(pattern, row)
	pattern["length_m"] = valueOrZero(row.LengthM)
	return pattern, nil
}
