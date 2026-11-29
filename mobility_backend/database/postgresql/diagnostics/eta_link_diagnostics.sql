-- SELECT only. psql variables: line_id, feed_id, pattern_id.
-- Run on the database used by Laravel, with diagnostic SELECT privileges.
\set ON_ERROR_STOP on
BEGIN READ ONLY;
SET LOCAL statement_timeout = '10s';
SELECT current_database() AS database_name, current_user AS database_role, CURRENT_TIMESTAMP AS checked_at;

-- All operational mappings are shown, including pending, expired and other feeds.
SELECT l.id AS line_id,l.sptrans_line_id AS cl,l.sptrans_direction AS sl,
       m.feed_version_id,m.route_id,m.pattern_id,m.gtfs_direction_id,m.status,
       m.matching_method,m.valid_from,m.valid_until,
       pub.active_feed_version_id,
       p.route_id=m.route_id AS route_matches,
       p.gtfs_direction_id IS NOT DISTINCT FROM m.gtfs_direction_id AS direction_matches,
       (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
         AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP) AS time_valid
FROM public.lines l
LEFT JOIN public.line_route_mappings m ON m.line_id=l.id
LEFT JOIN ingest.feed_versions v ON v.id=m.feed_version_id
LEFT JOIN ingest.feed_publications pub ON pub.feed_source_id=v.feed_source_id
LEFT JOIN gtfs.journey_patterns p ON p.feed_version_id=m.feed_version_id AND p.id=m.pattern_id
WHERE l.id=:line_id ORDER BY m.feed_version_id,m.pattern_id;

WITH args AS (
 SELECT :line_id::bigint AS line_id,:feed_id::bigint AS feed_id,:pattern_id::bigint AS pattern_id
), context AS (
 SELECT a.*,l.provider,l.sptrans_line_id AS cl,l.sptrans_direction AS sl,
   p.route_id,p.gtfs_direction_id,v.state,src.provider AS gtfs_provider,src.source_kind,
   EXISTS(SELECT 1 FROM ingest.feed_publications pub
     WHERE pub.active_feed_version_id=a.feed_id) AS published,
   EXISTS(SELECT 1 FROM public.line_route_mappings m
     WHERE m.line_id=a.line_id AND m.feed_version_id=a.feed_id AND m.route_id=p.route_id
       AND m.pattern_id=p.id AND m.gtfs_direction_id IS NOT DISTINCT FROM p.gtfs_direction_id
       AND m.status='confirmed' AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
       AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)) AS mapping_confirmed,
   (SELECT count(*) FROM public.line_route_mappings m
     JOIN gtfs.active_journey_patterns ap ON ap.feed_version_id=m.feed_version_id
       AND ap.id=m.pattern_id AND ap.route_id=m.route_id
       AND ap.gtfs_direction_id IS NOT DISTINCT FROM m.gtfs_direction_id
     JOIN gtfs.active_routes ar ON ar.feed_version_id=ap.feed_version_id AND ar.id=ap.route_id
     WHERE m.line_id=a.line_id AND m.status='confirmed'
       AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
       AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)) AS operational_pattern_count
 FROM args a LEFT JOIN public.lines l ON l.id=a.line_id
 LEFT JOIN gtfs.journey_patterns p ON p.feed_version_id=a.feed_id AND p.id=a.pattern_id
 LEFT JOIN ingest.feed_versions v ON v.id=a.feed_id
 LEFT JOIN ingest.feed_sources src ON src.id=v.feed_source_id
), links AS (
 SELECT c.*,ps.pattern_sequence,s.id AS gtfs_stop_pk,s.gtfs_stop_id,
   g.id AS gtfs_reference_id,g.status AS gtfs_reference_status,
   g.provider AS gtfs_reference_provider,g.external_stop_id AS gtfs_reference_external_id,
   g.stop_id AS canonical_stop_id,cp.id AS cp_reference_id,
   cp.sptrans_stop_code AS cp,cp.status AS cp_reference_status,
   cp.external_stop_id AS cp_external_id,ls.id AS line_stop_id,ls.status AS line_stop_status,
   (g.status='confirmed' AND g.provider=c.gtfs_provider AND g.external_stop_id=s.gtfs_stop_id
     AND cp.status='confirmed' AND ls.status='confirmed') AS linked
 FROM context c LEFT JOIN gtfs.journey_pattern_stops ps
   ON ps.feed_version_id=c.feed_id AND ps.pattern_id=c.pattern_id
 LEFT JOIN gtfs.stops s ON s.feed_version_id=ps.feed_version_id AND s.id=ps.gtfs_stop_pk
 LEFT JOIN public.stop_source_references g ON g.source_kind='gtfs'
   AND g.feed_version_id=s.feed_version_id AND g.gtfs_stop_pk=s.id
 LEFT JOIN public.stop_source_references cp ON cp.source_kind='sptrans'
   AND cp.provider='sptrans' AND cp.stop_id=g.stop_id
 LEFT JOIN public.line_stop_sources ls ON ls.line_id=c.line_id AND ls.stop_id=cp.stop_id
   AND ls.source='sptrans' AND ls.feed_version_id IS NULL
   AND ls.external_line_id=c.cl::text AND ls.external_stop_id=cp.external_stop_id
), counted AS (
 SELECT *,count(*) FILTER(WHERE linked) OVER(PARTITION BY pattern_sequence) AS eligible_codes,
          count(*) FILTER(WHERE linked) OVER(PARTITION BY cp) AS eligible_occurrences
 FROM links
)
SELECT line_id,cl,sl,feed_id,pattern_id,route_id,gtfs_direction_id,state,published,
 mapping_confirmed,operational_pattern_count,pattern_sequence,gtfs_stop_pk,gtfs_stop_id,
 gtfs_reference_id,gtfs_reference_status,canonical_stop_id,cp_reference_id,cp,
 cp_reference_status,line_stop_id,line_stop_status,eligible_codes,eligible_occurrences,
 CASE
   WHEN provider IS DISTINCT FROM 'sptrans' OR cl IS NULL OR sl IS NULL OR sl NOT IN (1,2)
     THEN 'operational_identity_missing'
   WHEN route_id IS NULL OR state IS DISTINCT FROM 'ready' OR source_kind IS DISTINCT FROM 'gtfs_schedule'
     THEN 'ready_pattern_source_missing'
   WHEN NOT published THEN 'feed_not_published'
   WHEN NOT mapping_confirmed THEN 'confirmed_pattern_mapping_missing_or_invalid'
   WHEN operational_pattern_count<>1 THEN 'multiple_or_no_operational_patterns'
   WHEN pattern_sequence IS NULL THEN 'pattern_stops_missing'
   WHEN gtfs_reference_id IS NULL THEN 'gtfs_reference_missing'
   WHEN gtfs_reference_status IS DISTINCT FROM 'confirmed' THEN 'gtfs_reference_not_confirmed'
   WHEN gtfs_reference_provider IS DISTINCT FROM gtfs_provider
     OR gtfs_reference_external_id IS DISTINCT FROM gtfs_stop_id THEN 'gtfs_reference_identity_mismatch'
   WHEN cp_reference_id IS NULL THEN 'canonical_sptrans_cp_reference_missing'
   WHEN cp_reference_status IS DISTINCT FROM 'confirmed' THEN 'cp_reference_not_confirmed'
   WHEN line_stop_id IS NULL THEN 'confirmed_cl_cp_association_missing'
   WHEN line_stop_status IS DISTINCT FROM 'confirmed' THEN 'cl_cp_association_not_confirmed'
   WHEN eligible_codes<>1 OR eligible_occurrences<>1 THEN 'cp_or_occurrence_ambiguous'
   ELSE 'eligible_for_cached_forecast'
 END AS diagnosis
FROM counted ORDER BY pattern_sequence,cp;

-- Optional explicitly reviewed input: show prerequisites even when GTFS references
-- do not exist yet. Does not infer CP from GTFS numeric/string equality.
\if :{?reviewed_pairs}
WITH pairs AS (
 SELECT * FROM jsonb_to_recordset(:'reviewed_pairs'::jsonb)
   AS x(cp bigint,gtfs_stop_id text,pattern_sequence integer)
)
SELECT pair.*,ps.pattern_sequence AS actual_sequence,s.id AS gtfs_stop_pk,
 s.name AS gtfs_name,s.location_type,cp.id AS cp_reference_id,cp.status AS cp_status,
 cp.method AS cp_method,cp.stop_id AS cp_canonical_stop_id,b.name AS canonical_name,
 public.ST_Distance(b.position_geog,s.position_geog) AS distance_m,
 g.id AS existing_gtfs_reference_id,g.status AS existing_gtfs_reference_status,
 g.stop_id AS existing_gtfs_canonical_stop_id,
 g.stop_id=cp.stop_id AS same_canonical_stop,
 ls.id AS existing_line_stop_id,ls.status AS existing_line_stop_status
FROM pairs pair
LEFT JOIN gtfs.stops s ON s.feed_version_id=:feed_id AND s.gtfs_stop_id=pair.gtfs_stop_id
LEFT JOIN gtfs.journey_pattern_stops ps ON ps.feed_version_id=s.feed_version_id
 AND ps.gtfs_stop_pk=s.id AND ps.pattern_id=:pattern_id AND ps.pattern_sequence=pair.pattern_sequence
LEFT JOIN public.stop_source_references cp ON cp.provider='sptrans'
 AND cp.source_kind='sptrans' AND cp.sptrans_stop_code=pair.cp
LEFT JOIN public.bus_stops b ON b.id=cp.stop_id
LEFT JOIN public.stop_source_references g ON g.source_kind='gtfs'
 AND g.feed_version_id=s.feed_version_id AND g.gtfs_stop_pk=s.id
LEFT JOIN public.lines l ON l.id=:line_id
LEFT JOIN public.line_stop_sources ls ON ls.line_id=l.id AND ls.stop_id=cp.stop_id
 AND ls.source='sptrans' AND ls.feed_version_id IS NULL
 AND ls.external_line_id=l.sptrans_line_id::text AND ls.external_stop_id=cp.external_stop_id
ORDER BY pair.pattern_sequence;
\endif
ROLLBACK;
