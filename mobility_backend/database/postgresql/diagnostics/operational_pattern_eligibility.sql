-- Read-only. Use -qAt -v snapshot=1 for a stable baseline, or baseline=1 for mapping rows only.
\set ON_ERROR_STOP on
\if :{?baseline}
\else
 \set baseline 0
\endif
\if :{?snapshot}
\else
 \set snapshot 0
\endif
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL TIME ZONE 'UTC';

\if :snapshot
 SELECT jsonb_build_object(
  'mappings',COALESCE((SELECT jsonb_agg(to_jsonb(m) ORDER BY m.id) FROM public.line_route_mappings m WHERE m.status='confirmed'),'[]'::jsonb),
  'publications',COALESCE((SELECT jsonb_agg(to_jsonb(p) ORDER BY p.feed_source_id) FROM ingest.feed_publications p),'[]'::jsonb),
  'feed5',(SELECT jsonb_build_object('feed_version_id',id,'feed_source_id',feed_source_id,'state',state)
           FROM ingest.feed_versions WHERE id=5)
 );
\elif :baseline
 SELECT to_jsonb(m) FROM public.line_route_mappings m
 WHERE m.status='confirmed' ORDER BY m.id;
\else
 SELECT pub.feed_source_id,pub.active_feed_version_id,pub.generation,pub.updated_at
 FROM ingest.feed_publications pub ORDER BY pub.feed_source_id;

 SELECT v.id AS feed_version_id,v.feed_source_id,v.state,pub.active_feed_version_id,pub.generation
 FROM ingest.feed_versions v LEFT JOIN ingest.feed_publications pub USING(feed_source_id)
 WHERE v.id=5;

 SELECT m.feed_version_id,count(*) AS confirmed,
  count(*) FILTER (WHERE (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
   AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)) AS currently_valid
 FROM public.line_route_mappings m WHERE m.status='confirmed'
 GROUP BY m.feed_version_id ORDER BY m.feed_version_id;

 -- Identify any difference between the legacy published path and the published rows in the new view.
 WITH legacy AS (
  SELECT m.id AS mapping_id,m.line_id,m.feed_version_id,m.route_id,m.pattern_id,m.gtfs_direction_id
  FROM public.line_route_mappings m JOIN gtfs.active_journey_patterns p
   ON (p.feed_version_id,p.route_id,p.id)=(m.feed_version_id,m.route_id,m.pattern_id)
   AND p.gtfs_direction_id IS NOT DISTINCT FROM m.gtfs_direction_id
  WHERE m.status='confirmed'
   AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
   AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)
 ), missing AS (
  SELECT * FROM legacy
  EXCEPT
  SELECT mapping_id,line_id,feed_version_id,route_id,pattern_id,gtfs_direction_id
  FROM gtfs.operational_journey_pattern_mappings WHERE publication_status='active'
 )
 SELECT m.*,d.source_feed_version_id,d.parent_pattern_id,d.derived_pattern_code,
  CASE WHEN d.pattern_id IS NULL THEN 'original_coverage_regression'
       ELSE 'derived_requires_reconciliation' END AS finding
 FROM missing m
 LEFT JOIN gtfs.pattern_derivations d ON (d.feed_version_id,d.pattern_id)=(m.feed_version_id,m.pattern_id)
 ORDER BY m.mapping_id;

 SELECT expected.id AS expected_mapping_id,expected.line_id AS expected_line_id,expected.pattern_id AS expected_pattern_id,
  m.*,e.publication_status,e.eligibility_basis
 FROM (VALUES (903,18,6),(904,1750,1477)) expected(id,line_id,pattern_id)
 LEFT JOIN public.line_route_mappings m ON m.id=expected.id
 LEFT JOIN gtfs.operational_journey_pattern_mappings e ON e.mapping_id=m.id
 ORDER BY expected.id;

 SELECT expected.line_id AS expected_line_id,expected.pattern_id AS expected_pattern_id,
  d.feed_version_id,d.line_id,d.route_id,d.pattern_id,d.derived_pattern_code,d.source_feed_version_id,d.parent_pattern_id,
  m.id AS mapping_id,m.status,m.valid_from,m.valid_until,e.publication_status,e.eligibility_basis,e.approval_revision
 FROM (VALUES (9,6769),(10,6768)) expected(line_id,pattern_id)
 LEFT JOIN gtfs.pattern_derivations d ON (d.feed_version_id,d.line_id,d.pattern_id)=(5,expected.line_id,expected.pattern_id)
 LEFT JOIN public.line_route_mappings m
  ON (m.line_id,m.feed_version_id,m.route_id,m.pattern_id)=(d.line_id,d.feed_version_id,d.route_id,d.pattern_id)
 LEFT JOIN gtfs.operational_journey_pattern_mappings e ON e.mapping_id=m.id
 ORDER BY expected.line_id,m.id;

 SELECT * FROM gtfs.operational_journey_pattern_mappings WHERE line_id IN (9,10) ORDER BY line_id,mapping_id;
\endif
ROLLBACK;
