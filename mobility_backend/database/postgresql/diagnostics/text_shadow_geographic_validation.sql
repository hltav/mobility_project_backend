-- psql: set report_base64 to the base64 bytes of the original TextShadow JSON.
-- Output: one JSON summary followed by one JSON record per proposal.
-- include_stops=false keeps the metrics and omits occurrence-level JSON.
\set ON_ERROR_STOP on
\if :{?include_stops}
\else
  \set include_stops true
\endif
\if :{?timeout}
\else
  \set timeout 5min
\endif
BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = :'timeout';

WITH input AS MATERIALIZED (
    SELECT convert_from(decode(:'report_base64', 'base64'), 'UTF8')::jsonb AS report
), proposals AS MATERIALIZED (
    -- Only consume proposed_pattern. Never repeat the TextShadow selection.
    SELECT a.ordinal, (i.report->>'feed_version_id')::bigint AS report_feed_version_id,
           i.report->>'mode' AS report_mode,
           (a.item->>'feed_version_id')::bigint AS feed_version_id,
           (a.item->>'line_id')::bigint AS line_id, (a.item->>'cl')::bigint AS cl,
           (a.item->>'sl')::smallint AS sl, a.item->>'code' AS code,
           a.item->>'provider' AS provider, a.item->>'category' AS text_category,
           a.item->>'reciprocity' AS reciprocity,
           (a.item->>'reciprocal_line_id')::bigint AS reciprocal_line_id,
           p.route_id, p.pattern_id, p.gtfs_direction_id, p.gtfs_agency_id, p.gtfs_headsign
    FROM input i
    CROSS JOIN LATERAL jsonb_array_elements(i.report->'assessments')
        WITH ORDINALITY AS a(item, ordinal)
    CROSS JOIN LATERAL jsonb_to_record(
        CASE WHEN jsonb_typeof(a.item->'proposed_pattern') = 'object'
             THEN a.item->'proposed_pattern' END
    ) AS p(route_id bigint, pattern_id bigint, gtfs_direction_id smallint,
           gtfs_agency_id bigint, gtfs_headsign text)
    WHERE jsonb_typeof(a.item->'proposed_pattern') = 'object'
), pattern_keys AS (
    SELECT DISTINCT feed_version_id, pattern_id FROM proposals
), patterns AS (
    SELECT k.*, p.id AS found_pattern_id, p.route_id AS actual_route_id,
           p.gtfs_direction_id AS actual_direction_id, p.headsign AS actual_headsign,
           r.id AS found_route_id, r.gtfs_route_id, r.short_name, r.agency_id,
           v.state AS feed_state, src.id AS feed_source_id, src.provider AS feed_provider,
           src.source_kind, pub.active_feed_version_id, pub.generation,
           p.shape_id, s.id AS found_shape_id, s.gtfs_shape_id, s.geometry_status, s.path_geom,
           coalesce(s.geometry_status = 'valid' AND NOT public.ST_IsEmpty(s.path_geom)
                    AND public.ST_IsValid(s.path_geom), false) AS shape_valid
    FROM pattern_keys k
    LEFT JOIN ingest.feed_versions v ON v.id = k.feed_version_id
    LEFT JOIN ingest.feed_sources src ON src.id = v.feed_source_id
    LEFT JOIN ingest.feed_publications pub ON pub.feed_source_id = src.id
    LEFT JOIN gtfs.journey_patterns p ON p.feed_version_id = k.feed_version_id AND p.id = k.pattern_id
    LEFT JOIN gtfs.routes r ON r.feed_version_id = p.feed_version_id AND r.id = p.route_id
    LEFT JOIN gtfs.shapes s ON s.feed_version_id = p.feed_version_id AND s.id = p.shape_id
), per_pattern AS MATERIALIZED (
    SELECT p.feed_version_id, p.pattern_id, p.found_pattern_id, p.actual_route_id,
           p.actual_direction_id, p.actual_headsign, p.found_route_id,
           p.gtfs_route_id, p.short_name, p.agency_id, p.feed_state, p.feed_source_id,
           p.feed_provider, p.source_kind, p.active_feed_version_id, p.generation,
           p.shape_id, p.found_shape_id, p.gtfs_shape_id, p.geometry_status, p.shape_valid,
           g.*, validity.*,
           validity.structurally_valid AND validity.geometry_valid
               AND g.projected_occurrences = g.occurrences AND g.ambiguous_occurrences = 0
               AND g.outside_tolerance_occurrences = 0 AND g.longitudinal_regressions = 0
               AS stops_usable_before_gps
    FROM patterns p
    CROSS JOIN LATERAL (
        -- VehicleProgressRepository::project, restricted to GTFS stop targets.
        -- Materialize segments once per pattern. Bound the distance matrix to one occurrence at a time.
        WITH segments AS MATERIALIZED (
            SELECT d.path[1] AS segment_index, d.geom AS segment,
                   coalesce(sum(public.ST_Length(d.geom::public.geography)) OVER (
                       ORDER BY d.path[1] ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING
                   ), 0) AS prefix_m,
                   public.ST_Length(d.geom::public.geography) AS length_m
            FROM public.ST_DumpSegments(CASE WHEN p.shape_valid THEN p.path_geom END) d
            WHERE public.ST_Length(d.geom) > 0
        ), path_length AS (
            SELECT sum(length_m) AS length_m FROM segments
        ), projections AS (
            SELECT ps.id AS occurrence_id, ps.pattern_sequence, ps.gtfs_stop_pk, st.gtfs_stop_id,
                   st.position_geom IS NULL AS missing_coordinates,
                   public.ST_Y(st.position_geom) AS lat, public.ST_X(st.position_geom) AS lng,
                   loc.segment_index, loc.along_m, loc.lateral_m, loc.ambiguous,
                   count(*) OVER (PARTITION BY ps.gtfs_stop_pk) AS stop_occurrences
            FROM gtfs.journey_pattern_stops ps
            LEFT JOIN gtfs.stops st ON st.feed_version_id = ps.feed_version_id AND st.id = ps.gtfs_stop_pk
            LEFT JOIN LATERAL (
                WITH distances AS MATERIALIZED (
                    SELECT s.segment_index, s.segment, s.prefix_m, f.fraction,
                           public.ST_Distance(st.position_geom::public.geography,
                               public.ST_LineInterpolatePoint(s.segment, f.fraction)::public.geography) AS lateral_m
                    FROM segments s
                    CROSS JOIN LATERAL (
                        SELECT public.ST_LineLocatePoint(s.segment, st.position_geom) AS fraction
                    ) f
                    WHERE st.position_geom IS NOT NULL
                ), best AS (
                    SELECT segment_index, lateral_m
                    FROM distances ORDER BY lateral_m, segment_index LIMIT 1
                ), nearby AS MATERIALIZED (
                    -- The winner and every rival within the runtime's 5 m band.
                    -- Only these segments need a longitudinal distance.
                    SELECT d.segment_index, d.lateral_m,
                           d.prefix_m + public.ST_Length(public.ST_LineSubstring(
                               d.segment, 0, d.fraction)::public.geography) AS along_m
                    FROM distances d CROSS JOIN best b
                    WHERE d.lateral_m <= b.lateral_m + 5
                )
                SELECT n.*, (SELECT max(along_m) - min(along_m) > 25 FROM nearby) AS ambiguous
                FROM best b JOIN nearby n USING (segment_index)
            ) loc ON true
            WHERE ps.feed_version_id = p.feed_version_id AND ps.pattern_id = p.pattern_id
        ), ordered AS (
            SELECT x.*, lag(pattern_sequence) OVER seq AS previous_sequence,
                   lag(along_m) OVER seq AS previous_along_m,
                   max(along_m) OVER (seq ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING)
                       AS earlier_max_along_m
            FROM projections x
            WINDOW seq AS (ORDER BY pattern_sequence, occurrence_id)
        ), checked AS (
            SELECT o.*, o.pattern_sequence <= o.previous_sequence AS invalid_sequence,
                   o.along_m < o.previous_along_m - 1 AS longitudinal_regression,
                   -- interpret() can still reject some vehicle positions after a sub-metre reversal.
                   o.along_m < o.earlier_max_along_m AND o.along_m + 1 < pl.length_m
                       AS vehicle_order_conflict_possible
            FROM ordered o CROSS JOIN path_length pl
        )
        SELECT (SELECT length_m FROM path_length) AS length_m,
               count(*) AS occurrences,
               count(*) - count(DISTINCT gtfs_stop_pk) AS repeated_occurrences,
               count(*) FILTER (WHERE missing_coordinates) AS missing_coordinates,
               count(*) FILTER (WHERE invalid_sequence) AS invalid_sequence,
               count(*) FILTER (WHERE along_m >= 0 AND along_m < 'Infinity'::float8
                                  AND lateral_m >= 0 AND lateral_m < 'Infinity'::float8) AS projected_occurrences,
               count(*) FILTER (WHERE ambiguous) AS ambiguous_occurrences,
               count(*) FILTER (WHERE lateral_m > 100) AS outside_tolerance_occurrences,
               count(*) FILTER (WHERE longitudinal_regression) AS longitudinal_regressions,
               count(*) FILTER (WHERE vehicle_order_conflict_possible) AS vehicle_order_risk_occurrences,
               max(lateral_m) AS max_lateral_m,
               CASE WHEN :'include_stops'::boolean THEN
                   coalesce(jsonb_agg(to_jsonb(c) ORDER BY pattern_sequence, occurrence_id), '[]'::jsonb)
               END AS stops
        FROM checked c
    ) g
    CROSS JOIN LATERAL (
        SELECT p.found_pattern_id IS NOT NULL AND p.found_route_id IS NOT NULL
                   AND p.found_shape_id IS NOT NULL AND g.occurrences > 0
                   AND g.missing_coordinates = 0 AND g.invalid_sequence = 0 AS structurally_valid,
               p.shape_valid AND coalesce(g.length_m > 0 AND g.length_m < 'Infinity'::float8, false)
                   AS geometry_valid
    ) validity
), per_mapping AS (
    SELECT a.ordinal, m.id, m.feed_version_id, m.route_id, m.pattern_id, m.gtfs_direction_id,
           m.status, m.valid_from, m.valid_until,
           (m.valid_from IS NULL OR m.valid_from <= CURRENT_TIMESTAMP)
               AND (m.valid_until IS NULL OR m.valid_until > CURRENT_TIMESTAMP) AS valid_now,
           mp.id IS NOT NULL AND ar.id IS NOT NULL AS published_pattern_matches,
           m.feed_version_id = a.feed_version_id AS same_feed,
           m.route_id = a.route_id AS same_route,
           m.pattern_id IS NOT DISTINCT FROM a.pattern_id AS same_pattern,
           m.gtfs_direction_id IS NOT DISTINCT FROM a.gtfs_direction_id AS same_direction
    FROM proposals a
    JOIN public.line_route_mappings m ON m.line_id = a.line_id
    LEFT JOIN gtfs.active_journey_patterns mp ON mp.feed_version_id = m.feed_version_id
        AND mp.route_id = m.route_id AND mp.id = m.pattern_id
        AND mp.gtfs_direction_id IS NOT DISTINCT FROM m.gtfs_direction_id
    LEFT JOIN gtfs.active_routes ar ON ar.feed_version_id = mp.feed_version_id AND ar.id = mp.route_id
), mapping_flags AS (
    SELECT m.*, same_feed AND same_route AND same_pattern AND same_direction AS exact_mapping,
           status = 'confirmed' AND valid_now AND published_pattern_matches AS runtime_eligible
    FROM per_mapping m
), mapping_counts AS (
    SELECT ordinal, count(*) FILTER (WHERE runtime_eligible) AS runtime_patterns,
           bool_or(exact_mapping AND runtime_eligible) AS exact_runtime_mapping,
           bool_or(exact_mapping AND status = 'rejected') AS exact_rejected,
           bool_or(NOT exact_mapping AND status = 'confirmed' AND valid_now AND
               (runtime_eligible OR (same_feed AND
                   (pattern_id IS NOT NULL OR NOT same_route OR (gtfs_direction_id IS NOT NULL AND NOT same_direction)))))
               AS conflicting_confirmed,
           jsonb_agg(to_jsonb(m) - 'ordinal' ORDER BY feed_version_id, id) AS mappings
    FROM mapping_flags m GROUP BY ordinal
), per_proposal AS (
    SELECT a.*, p.feed_source_id, p.feed_state, p.active_feed_version_id, p.generation,
           p.gtfs_route_id, p.gtfs_shape_id, p.shape_id, p.geometry_status, p.length_m,
           coalesce(p.structurally_valid, false) AS structurally_valid,
           coalesce(p.geometry_valid, false) AS geometry_valid,
           coalesce(p.stops_usable_before_gps, false) AS stops_usable_before_gps,
           coalesce(m.runtime_patterns, 0) AS current_runtime_patterns,
           coalesce(m.exact_runtime_mapping, false) AS already_confirmed_runtime,
           coalesce(m.conflicting_confirmed, false) AS conflicting_confirmed,
           coalesce(m.exact_rejected, false) AS exact_rejected,
           coalesce(m.mappings, '[]'::jsonb) AS mappings,
           p.vehicle_order_risk_occurrences,
           array_remove(ARRAY[
               CASE WHEN a.report_mode IS DISTINCT FROM 'text_shadow'
                       OR a.feed_version_id IS NULL
                       OR a.feed_version_id IS DISTINCT FROM a.report_feed_version_id
                   THEN 'invalid_text_shadow_report_identity' END,
               CASE WHEN l.id IS NULL OR l.provider IS DISTINCT FROM a.provider
                       OR l.sptrans_line_id IS DISTINCT FROM a.cl OR l.sptrans_direction IS DISTINCT FROM a.sl
                       OR l.display_code IS DISTINCT FROM a.code THEN 'operational_line_identity_mismatch' END,
               CASE WHEN p.feed_state IS DISTINCT FROM 'ready' OR p.feed_provider IS DISTINCT FROM a.provider
                       OR p.source_kind IS DISTINCT FROM 'gtfs_schedule'
                       OR p.active_feed_version_id IS DISTINCT FROM a.feed_version_id THEN 'feed_not_active_and_ready' END,
               CASE WHEN p.found_pattern_id IS NULL OR p.found_route_id IS NULL THEN 'route_or_pattern_missing'
                    WHEN p.actual_route_id IS DISTINCT FROM a.route_id
                         OR p.actual_direction_id IS DISTINCT FROM a.gtfs_direction_id
                         OR p.short_name IS DISTINCT FROM a.code OR p.agency_id IS DISTINCT FROM a.gtfs_agency_id
                         OR coalesce(p.actual_headsign, '') IS DISTINCT FROM a.gtfs_headsign
                    THEN 'route_pattern_or_direction_identity_mismatch' END
           ], NULL) AS identity_reasons,
           array_remove(ARRAY[
               CASE WHEN p.found_shape_id IS NULL THEN 'shape_missing'
                    WHEN NOT p.shape_valid THEN 'shape_invalid'
                    WHEN NOT p.geometry_valid THEN 'shape_length_unusable' END,
               CASE WHEN p.occurrences = 0 THEN 'pattern_has_no_stops' END,
               CASE WHEN p.missing_coordinates > 0 THEN 'stop_coordinates_missing' END,
               CASE WHEN p.invalid_sequence > 0 THEN 'stop_sequence_not_strict' END
           ], NULL) AS structural_reasons,
           array_remove(ARRAY[
               CASE WHEN p.geometry_valid AND p.projected_occurrences < p.occurrences
                   THEN 'stop_projection_incomplete' END,
               CASE WHEN p.ambiguous_occurrences > 0 THEN 'stop_projection_ambiguous' END,
               CASE WHEN p.outside_tolerance_occurrences > 0 THEN 'gtfs_stop_outside_shape_tolerance' END,
               CASE WHEN p.longitudinal_regressions > 0 THEN 'longitudinal_stop_order_regression' END
           ], NULL) AS projection_reasons,
           array_remove(ARRAY[
               CASE WHEN m.conflicting_confirmed THEN 'conflicting_current_confirmed_mapping' END,
               CASE WHEN m.exact_rejected THEN 'exact_mapping_already_rejected' END
           ], NULL) AS mapping_reasons,
           jsonb_build_object('occurrences', p.occurrences,
               'repeated_occurrences', p.repeated_occurrences, 'missing_coordinates', p.missing_coordinates,
               'projected_occurrences', p.projected_occurrences, 'invalid_sequence', p.invalid_sequence,
               'ambiguous_occurrences', p.ambiguous_occurrences, 'max_lateral_m', p.max_lateral_m,
               'outside_tolerance_occurrences', p.outside_tolerance_occurrences,
               'longitudinal_regressions', p.longitudinal_regressions, 'stops', p.stops) AS geographic_detail
    FROM proposals a
    LEFT JOIN public.lines l ON l.id = a.line_id
    LEFT JOIN per_pattern p ON p.feed_version_id = a.feed_version_id AND p.pattern_id = a.pattern_id
    LEFT JOIN mapping_counts m ON m.ordinal = a.ordinal
), classified AS MATERIALIZED (
    SELECT a.*,
           identity_reasons || structural_reasons || projection_reasons || mapping_reasons AS abstention_reasons,
           CASE
             WHEN cardinality(identity_reasons) > 0 THEN 'identity_conflict'
             WHEN cardinality(structural_reasons) > 0 THEN 'structural_failure'
             WHEN cardinality(projection_reasons) > 0 THEN 'stop_projection_failure'
             WHEN cardinality(mapping_reasons) > 0 THEN 'mapping_conflict'
             ELSE 'ready_for_gps_validation'
           END AS status
    FROM per_proposal a
), summary AS (
    SELECT jsonb_build_object(
        'type', 'summary', 'database', current_database(), 'checked_at', CURRENT_TIMESTAMP,
        'input_mode', (SELECT report->>'mode' FROM input),
        'report_feed_version_id', (SELECT report->>'feed_version_id' FROM input),
        'input_line_id', (SELECT report->'line_id' FROM input),
        'input_envelope_valid', (SELECT coalesce(report->>'mode' = 'text_shadow'
            AND jsonb_typeof(report->'feed_version_id') = 'number'
            AND jsonb_typeof(report->'assessments') = 'array', false) FROM input),
        'registros_no_relatorio', (SELECT jsonb_array_length(report->'assessments') FROM input),
        'propostas_avaliadas', (SELECT count(*) FROM proposals),
        'patterns_distintos_solicitados', count(*),
        'patterns_estruturalmente_validos', count(*) FILTER (WHERE structurally_valid),
        'patterns_geometria_valida', count(*) FILTER (WHERE geometry_valid),
        'patterns_com_paradas_utilizaveis', count(*) FILTER (WHERE stops_usable_before_gps),
        'patterns_projecao_ambigua', count(*) FILTER (WHERE ambiguous_occurrences > 0),
        'patterns_paradas_fora_tolerancia', count(*) FILTER (WHERE outside_tolerance_occurrences > 0),
        'patterns_com_paradas_repetidas', count(*) FILTER (WHERE repeated_occurrences > 0),
        'propostas_com_conflito_mapping', (SELECT count(*) FROM classified WHERE cardinality(mapping_reasons) > 0),
        'propostas_com_mapping_confirmado_efetivo', (SELECT count(*) FROM classified WHERE already_confirmed_runtime),
        'propostas_aptas_validacao_gps', (SELECT count(*) FROM classified WHERE status = 'ready_for_gps_validation'),
        'propostas_aptas_com_risco_de_ordem_condicional_ao_gps',
            (SELECT count(*) FROM classified WHERE status = 'ready_for_gps_validation' AND vehicle_order_risk_occurrences > 0),
        'status_counts', (SELECT coalesce(jsonb_object_agg(status, n), '{}'::jsonb)
                          FROM (SELECT status, count(*) AS n FROM classified GROUP BY status) counts)
    ) AS data
    FROM per_pattern
)
SELECT data FROM (
    SELECT 0 AS ordinal, data FROM summary
    UNION ALL
    SELECT c.ordinal, jsonb_build_object('type', 'proposal') || (to_jsonb(c) - 'ordinal')
    FROM classified c
) results ORDER BY ordinal;

ROLLBACK;
