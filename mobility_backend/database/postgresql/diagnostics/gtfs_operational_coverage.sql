-- SELECT only. All counts are live when the operator runs this script.
-- Optional max_codes (default 10, capped at 30) bounds the detailed batch.
\set ON_ERROR_STOP on
\if :{?max_codes}
\else
  \set max_codes 10
\endif
BEGIN READ ONLY;
SET LOCAL statement_timeout = '20s';
SELECT current_database() AS database_name,CURRENT_TIMESTAMP AS checked_at;
SELECT pub.feed_source_id,pub.active_feed_version_id,pub.generation,v.state
FROM ingest.feed_publications pub
LEFT JOIN ingest.feed_versions v ON v.id=pub.active_feed_version_id
ORDER BY pub.feed_source_id;

WITH patterns AS (
 SELECT p.*,s.geometry_status='valid' AND s.path_geom IS NOT NULL AS geometry_valid,
   (SELECT count(*) FROM gtfs.active_journey_pattern_stops ps
     JOIN gtfs.active_stops st ON st.feed_version_id=ps.feed_version_id AND st.id=ps.gtfs_stop_pk
     WHERE ps.feed_version_id=p.feed_version_id AND ps.pattern_id=p.id) AS stop_count
 FROM gtfs.active_journey_patterns p
 JOIN gtfs.active_routes r ON r.feed_version_id=p.feed_version_id AND r.id=p.route_id
 LEFT JOIN gtfs.active_shapes s ON s.feed_version_id=p.feed_version_id AND s.id=p.shape_id
), mappings AS (
 SELECT m.line_id,p.* FROM public.line_route_mappings m JOIN patterns p
 ON p.feed_version_id=m.feed_version_id AND p.route_id=m.route_id AND p.id=m.pattern_id
 AND p.gtfs_direction_id IS NOT DISTINCT FROM m.gtfs_direction_id
 WHERE m.status='confirmed' AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
   AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)
), per_line AS (
 SELECT line_id,count(*) AS patterns,
   count(*) FILTER(WHERE geometry_valid AND stop_count>0) AS usable_patterns
 FROM mappings GROUP BY line_id
), linked AS (
 SELECT m.line_id,m.feed_version_id,m.id AS pattern_id,ps.pattern_sequence,cp.sptrans_stop_code AS cp
 FROM mappings m JOIN public.lines l ON l.id=m.line_id AND l.provider='sptrans'
   AND l.sptrans_line_id IS NOT NULL AND l.sptrans_direction IN (1,2)
 JOIN ingest.feed_versions v ON v.id=m.feed_version_id AND v.state='ready'
 JOIN ingest.feed_sources src ON src.id=v.feed_source_id AND src.source_kind='gtfs_schedule'
 JOIN gtfs.active_journey_pattern_stops ps ON ps.feed_version_id=m.feed_version_id AND ps.pattern_id=m.id
 JOIN gtfs.active_stops st ON st.feed_version_id=ps.feed_version_id AND st.id=ps.gtfs_stop_pk
 JOIN public.stop_source_references g ON g.source_kind='gtfs' AND g.status='confirmed'
   AND g.feed_version_id=st.feed_version_id AND g.gtfs_stop_pk=st.id
   AND g.external_stop_id=st.gtfs_stop_id AND g.provider=src.provider
 JOIN public.stop_source_references cp ON cp.stop_id=g.stop_id AND cp.source_kind='sptrans'
   AND cp.provider='sptrans' AND cp.status='confirmed'
 JOIN public.line_stop_sources ls ON ls.line_id=l.id AND ls.stop_id=cp.stop_id
   AND ls.source='sptrans' AND ls.status='confirmed' AND ls.feed_version_id IS NULL
   AND ls.external_line_id=l.sptrans_line_id::text AND ls.external_stop_id=cp.external_stop_id
), counted AS (
 SELECT *,count(*) OVER(PARTITION BY line_id,feed_version_id,pattern_id,pattern_sequence) AS codes,
   count(*) OVER(PARTITION BY line_id,feed_version_id,pattern_id,cp) AS occurrences FROM linked
), eta_lines AS (
 SELECT DISTINCT line_id FROM counted WHERE codes=1 AND occurrences=1
)
SELECT
 (SELECT count(*) FROM public.lines) AS total_operational_records,
 count(*) AS sptrans_records,
 count(*) FILTER(WHERE l.sptrans_line_id IS NOT NULL) AS sptrans_with_cl,
 count(DISTINCT l.display_code) AS sptrans_distinct_codes,
 count(*) FILTER(WHERE EXISTS(SELECT 1 FROM gtfs.active_routes r
   JOIN ingest.feed_versions v ON v.id=r.feed_version_id
   JOIN ingest.feed_sources src ON src.id=v.feed_source_id AND src.provider=l.provider
   WHERE r.short_name=l.display_code)) AS with_exact_code_candidate_not_proof_of_direction,
 count(*) FILTER(WHERE EXISTS(SELECT 1 FROM public.line_route_mappings m
   JOIN gtfs.active_routes r ON r.feed_version_id=m.feed_version_id AND r.id=m.route_id
   WHERE m.line_id=l.id AND m.status='confirmed'
     AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
     AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP))) AS with_confirmed_published_route,
 count(*) FILTER(WHERE coalesce(p.patterns,0)>0) AS with_confirmed_published_pattern,
 count(*) FILTER(WHERE coalesce(p.usable_patterns,0)>0) AS with_published_geometry_and_stops,
 count(*) FILTER(WHERE p.patterns=1 AND p.usable_patterns=1) AS single_usable_operational_pattern,
 count(*) FILTER(WHERE p.patterns>1) AS multiple_patterns_require_variant_resolution,
 count(*) FILTER(WHERE p.patterns=1 AND p.usable_patterns=1 AND e.line_id IS NOT NULL)
   AS single_usable_pattern_with_at_least_one_eta_stop
FROM public.lines l LEFT JOIN per_line p ON p.line_id=l.id LEFT JOIN eta_lines e ON e.line_id=l.id
WHERE l.provider='sptrans';

-- Discovery batch includes both operational directions of selected full codes.
-- Exact code is NOT orientation evidence and never authorizes confirmation.
WITH codes AS (
 SELECT display_code FROM public.lines WHERE provider='sptrans' AND sptrans_line_id IS NOT NULL
 GROUP BY display_code ORDER BY display_code LIMIT LEAST(GREATEST(:max_codes::int,1),30)
)
SELECT l.id AS line_id,l.display_code,l.sptrans_line_id AS cl,l.sptrans_direction AS sl,
 coalesce((SELECT jsonb_agg(jsonb_build_object('feed_version_id',p.feed_version_id,
   'route_id',p.route_id,'pattern_id',p.id,'gtfs_direction_id',p.gtfs_direction_id,
   'headsign',p.headsign) ORDER BY p.feed_version_id,p.id)
   FROM gtfs.active_routes r
   JOIN ingest.feed_versions v ON v.id=r.feed_version_id
   JOIN ingest.feed_sources src ON src.id=v.feed_source_id AND src.provider=l.provider
   JOIN gtfs.active_journey_patterns p ON p.feed_version_id=r.feed_version_id AND p.route_id=r.id
   WHERE r.short_name=l.display_code),'[]'::jsonb) AS identity_candidates_only
FROM public.lines l JOIN codes c ON c.display_code=l.display_code
WHERE l.provider='sptrans' AND l.sptrans_line_id IS NOT NULL ORDER BY l.display_code,l.sptrans_direction,l.id;
ROLLBACK;
