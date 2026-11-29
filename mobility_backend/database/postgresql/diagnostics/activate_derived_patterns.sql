-- Parameters: target_feed, generation (before promotion), expected_mappings,
-- expected_routes, actor, reason, approvals (JSON), apply (0 by default).
\set ON_ERROR_STOP on
\if :{?apply}
\else
 \set apply 0
\endif

BEGIN ISOLATION LEVEL REPEATABLE READ;
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '90s';
\if :apply
 LOCK TABLE public.line_route_mappings, public.stop_source_references, public.line_stop_sources IN SHARE ROW EXCLUSIVE MODE;
 LOCK TABLE public.lines IN SHARE MODE;
\endif

CREATE TEMP TABLE cutover AS
SELECT m.source_feed_version_id AS src, v.id AS dst, v.feed_source_id AS source,
 pub.active_feed_version_id AS active, pub.generation,
 :'generation'::bigint AS expected_generation, :'expected_mappings'::bigint AS expected_mappings,
 :'expected_routes'::bigint AS expected_routes, :'actor'::text AS actor, :'reason'::text AS reason
FROM ingest.derivation_manifests m
JOIN ingest.feed_versions v ON v.id=m.feed_version_id AND v.state='ready'
JOIN ingest.feed_versions original ON original.id=m.source_feed_version_id AND original.state='ready'
 AND original.feed_source_id=v.feed_source_id
JOIN ingest.feed_sources source ON source.id=v.feed_source_id AND source.provider='sptrans'
 AND source.source_kind='gtfs_schedule'
JOIN ingest.feed_publications pub ON pub.feed_source_id=v.feed_source_id
WHERE v.id=:'target_feed'::bigint;

DO $$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM cutover c WHERE btrim(c.actor)<>'' AND btrim(c.reason)<>''
  AND c.expected_mappings>0 AND c.expected_routes>0 AND (
   (c.active=c.src AND c.generation=c.expected_generation) OR
   (c.active=c.dst AND c.generation=c.expected_generation+1 AND EXISTS (
    SELECT 1 FROM ingest.feed_promotion_events e WHERE e.feed_source_id=c.source AND e.generation=c.generation
      AND e.previous_version_id=c.src AND e.new_version_id=c.dst AND e.actor_reference=c.actor AND e.reason=c.reason
   ))
  )) THEN RAISE EXCEPTION 'Source, ready destination, actor or publication generation mismatch'; END IF;
END $$;

-- Use the stable route and pattern identities from derived_mapping_transfer.sql.
CREATE TEMP TABLE transfer AS
SELECT m.id AS old_id,m.line_id,m.route_id AS old_route,m.pattern_id AS old_pattern,
 m.gtfs_direction_id,m.confidence_score,m.matching_method,m.valid_from,m.valid_until,m.created_at,m.updated_at,
 r.id AS route_id,p.id AS pattern_id,
 r.id IS NOT NULL AND (old_route.short_name,old_route.route_type) IS NOT DISTINCT FROM (r.short_name,r.route_type)
 AND (m.pattern_id IS NULL OR (
  p.id IS NOT NULL AND p.gtfs_direction_id IS NOT DISTINCT FROM m.gtfs_direction_id
  AND (original_shape.geometry_status,public.ST_AsBinary(original_shape.path_geom))
      IS NOT DISTINCT FROM (shape.geometry_status,public.ST_AsBinary(shape.path_geom))
 )) AS valid
FROM cutover c JOIN public.line_route_mappings m ON m.feed_version_id=c.src AND m.status='confirmed'
JOIN gtfs.routes old_route ON (old_route.feed_version_id,old_route.id)=(c.src,m.route_id)
LEFT JOIN gtfs.journey_patterns original ON (original.feed_version_id,original.id)=(c.src,m.pattern_id)
LEFT JOIN gtfs.shapes original_shape ON (original_shape.feed_version_id,original_shape.id)=(c.src,original.shape_id)
LEFT JOIN gtfs.routes r ON r.feed_version_id=c.dst AND r.gtfs_route_id=old_route.gtfs_route_id
LEFT JOIN gtfs.journey_patterns p ON p.feed_version_id=c.dst AND p.route_id=r.id
 AND p.fingerprint_sha256=original.fingerprint_sha256
LEFT JOIN gtfs.shapes shape ON (shape.feed_version_id,shape.id)=(c.dst,p.shape_id);

-- Validate ordered occurrences and their coordinates independently of the fingerprint.
CREATE TEMP TABLE occurrences AS
SELECT ps.feed_version_id,ps.pattern_id,jsonb_agg(jsonb_build_array(ps.pattern_sequence,st.gtfs_stop_id,
 public.ST_AsBinary(st.position_geom),ps.pickup_type,ps.drop_off_type) ORDER BY ps.pattern_sequence) AS signature
FROM gtfs.journey_pattern_stops ps JOIN gtfs.stops st ON (st.feed_version_id,st.id)=(ps.feed_version_id,ps.gtfs_stop_pk)
JOIN (
 SELECT c.src AS feed_version_id,t.old_pattern AS pattern_id FROM cutover c CROSS JOIN transfer t
 UNION
 SELECT c.dst,t.pattern_id FROM cutover c CROSS JOIN transfer t
) requested ON (requested.feed_version_id,requested.pattern_id)=(ps.feed_version_id,ps.pattern_id)
GROUP BY ps.feed_version_id,ps.pattern_id;

CREATE TEMP TABLE stop_refs AS
SELECT ref.*, ns.id AS target_stop,
 (os.name,os.location_type,public.ST_AsBinary(os.position_geom))
 IS NOT DISTINCT FROM (ns.name,ns.location_type,public.ST_AsBinary(ns.position_geom)) AS same_stop
FROM cutover c JOIN public.stop_source_references ref ON ref.feed_version_id=c.src
 AND ref.source_kind='gtfs' AND ref.status='confirmed'
JOIN gtfs.stops os ON (os.feed_version_id,os.id)=(c.src,ref.gtfs_stop_pk)
LEFT JOIN gtfs.stops ns ON ns.feed_version_id=c.dst AND ns.gtfs_stop_id=os.gtfs_stop_id;

CREATE TEMP TABLE line_refs AS
SELECT ls.*,nr.id AS target_route,ns.id AS target_stop
FROM cutover c JOIN public.line_stop_sources ls ON ls.feed_version_id=c.src
 AND ls.source='gtfs' AND ls.status='confirmed'
LEFT JOIN gtfs.routes nr ON nr.feed_version_id=c.dst AND nr.gtfs_route_id=ls.external_line_id
LEFT JOIN gtfs.stops ns ON ns.feed_version_id=c.dst AND ns.gtfs_stop_id=ls.external_stop_id;

-- The operator approves exact live identities and attests a GPS boundary review.
CREATE TEMP TABLE approvals AS
SELECT * FROM jsonb_to_recordset(:'approvals'::jsonb) AS a(line_id bigint,cl bigint,sl smallint,code text,
 feed_version_id bigint, route_id bigint,pattern_id bigint,parent_pattern_id bigint,derived_pattern_code text,
 gtfs_direction_id smallint,stop_count int,favorable_windows int,contradictory_windows int,
 evidence_sha256 text,boundary_review_sha256 text);
CREATE TEMP TABLE approved_patterns AS
SELECT d.*,a.evidence_sha256,a.boundary_review_sha256, a.stop_count
FROM cutover c JOIN gtfs.derived_pattern_preview d ON (d.feed_version_id,d.source_feed_version_id,d.feed_source_id)=(c.dst,c.src,c.source)
JOIN approvals a ON (a.line_id,a.cl,a.sl,a.feed_version_id,a.route_id,a.pattern_id,a.parent_pattern_id,a.derived_pattern_code)
 =(d.line_id,d.operational_cl,d.operational_sl,d.feed_version_id,d.route_id,d.pattern_id,d.parent_pattern_id,d.derived_pattern_code)
JOIN gtfs.routes r ON (r.feed_version_id,r.id)=(c.dst,d.route_id) AND r.short_name=a.code
JOIN gtfs.journey_patterns p ON (p.feed_version_id,p.id)=(c.src,d.parent_pattern_id)
JOIN gtfs.routes pr ON (pr.feed_version_id,pr.id)=(c.src,p.route_id) AND pr.gtfs_route_id=r.gtfs_route_id
WHERE a.gtfs_direction_id IS NOT DISTINCT FROM d.gtfs_direction_id
 AND p.gtfs_direction_id IS NOT DISTINCT FROM d.gtfs_direction_id
 AND d.geometry_status='valid' AND d.geojson IS NOT NULL AND jsonb_array_length(d.stops)=a.stop_count AND a.stop_count>=2
 AND a.favorable_windows>0 AND a.contradictory_windows=0
 AND a.evidence_sha256 ~ '^[0-9a-f]{64}$' AND a.boundary_review_sha256 ~ '^[0-9a-f]{64}$';

CREATE TEMP TABLE wanted_mappings AS
SELECT line_id,route_id,pattern_id,gtfs_direction_id,confidence_score,matching_method,valid_from,valid_until,created_at,updated_at
FROM transfer
UNION ALL
SELECT line_id,route_id,pattern_id,gtfs_direction_id,0::numeric,
 'ope39_derived_gps_review:'||evidence_sha256||':'||boundary_review_sha256,
 NULL::timestamptz,NULL::timestamptz,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP
FROM approved_patterns;

DO $$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM cutover WHERE expected_mappings=(SELECT count(*) FROM transfer)
  AND expected_routes=(SELECT count(DISTINCT old_route) FROM transfer)
  AND expected_routes=(SELECT count(DISTINCT route_id) FROM transfer))
  OR EXISTS (SELECT 1 FROM transfer WHERE valid IS NOT TRUE) THEN
  RAISE EXCEPTION 'Coverage or stable route/pattern/geometry/direction reconciliation failed';
 END IF;
 IF EXISTS (SELECT 1 FROM cutover c CROSS JOIN transfer t
  LEFT JOIN occurrences old ON (old.feed_version_id,old.pattern_id)=(c.src,t.old_pattern)
  LEFT JOIN occurrences new ON (new.feed_version_id,new.pattern_id)=(c.dst,t.pattern_id)
  WHERE old.signature IS DISTINCT FROM new.signature) THEN
  RAISE EXCEPTION 'Ordered pattern stops differ between snapshots';
 END IF;
 IF NOT EXISTS (SELECT 1 FROM approvals) OR (SELECT count(*) FROM approvals)<>(SELECT count(*) FROM approved_patterns)
  OR EXISTS (SELECT 1 FROM approved_patterns GROUP BY line_id HAVING count(*)>1)
  OR EXISTS (SELECT 1 FROM wanted_mappings GROUP BY line_id,route_id,pattern_id,gtfs_direction_id HAVING count(*)>1)
  OR EXISTS (SELECT 1 FROM approved_patterns d JOIN transfer t ON t.line_id=d.line_id OR t.pattern_id=d.pattern_id
    WHERE t.valid_until IS NULL OR t.valid_until>CURRENT_TIMESTAMP)
  OR EXISTS (SELECT 1 FROM approved_patterns d JOIN public.line_route_mappings m ON m.line_id=d.line_id
   JOIN ingest.feed_publications p ON p.active_feed_version_id=m.feed_version_id AND p.feed_source_id<>d.feed_source_id
   WHERE m.status='confirmed' AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)) THEN
  RAISE EXCEPTION 'Missing GPS approval, invalid derivation identity or conflicting operational coverage';
 END IF;
 IF EXISTS (SELECT 1 FROM cutover c CROSS JOIN wanted_mappings w JOIN public.line_route_mappings m
   ON (m.line_id,m.route_id)=(w.line_id,w.route_id)
   AND (m.pattern_id,m.gtfs_direction_id) IS NOT DISTINCT FROM (w.pattern_id,w.gtfs_direction_id)
   WHERE m.feed_version_id=c.dst AND (m.status,m.confidence_score,m.matching_method,m.valid_from,m.valid_until)
     IS DISTINCT FROM ('confirmed',w.confidence_score,w.matching_method,w.valid_from,w.valid_until))
  OR EXISTS (SELECT 1 FROM cutover c JOIN public.line_route_mappings m ON m.feed_version_id=c.dst
   WHERE (m.status='confirmed' OR EXISTS(SELECT 1 FROM approved_patterns d WHERE d.line_id=m.line_id OR d.pattern_id=m.pattern_id))
   AND NOT EXISTS(SELECT 1 FROM wanted_mappings w WHERE (w.line_id,w.route_id)=(m.line_id,m.route_id)
    AND (w.pattern_id,w.gtfs_direction_id) IS NOT DISTINCT FROM (m.pattern_id,m.gtfs_direction_id))) THEN
  RAISE EXCEPTION 'Existing destination mappings require explicit reconciliation';
 END IF;
 IF EXISTS (SELECT 1 FROM stop_refs WHERE target_stop IS NULL OR NOT same_stop)
  OR EXISTS (SELECT 1 FROM cutover c CROSS JOIN stop_refs r JOIN public.stop_source_references n
   ON n.source_kind='gtfs' AND n.gtfs_stop_pk=r.target_stop
   WHERE n.feed_version_id=c.dst AND (n.stop_id,n.provider,n.status) IS DISTINCT FROM (r.stop_id,r.provider,'confirmed'))
  OR EXISTS (SELECT 1 FROM line_refs WHERE target_route IS NULL OR target_stop IS NULL)
  OR EXISTS (SELECT 1 FROM cutover c CROSS JOIN line_refs r JOIN public.line_stop_sources n
   ON n.source='gtfs' AND (n.line_id,n.external_line_id,n.external_stop_id)=(r.line_id,r.external_line_id,r.external_stop_id)
   WHERE n.feed_version_id=c.dst AND (n.stop_id,n.status) IS DISTINCT FROM (r.stop_id,'confirmed')) THEN
  RAISE EXCEPTION 'Missing or conflicting operational stop references';
 END IF;
END $$;

SELECT current_database() AS database_name,c.*, (SELECT count(*) FROM transfer WHERE old_pattern IS NULL) AS route_only,
 (SELECT count(*) FROM stop_refs) AS stop_references,(SELECT count(*) FROM line_refs) AS line_stop_references
FROM cutover c;
SELECT line_id,operational_cl,operational_sl,derived_pattern_code,pattern_id,stop_count,evidence_sha256,boundary_review_sha256
FROM approved_patterns ORDER BY line_id;

\if :apply
 INSERT INTO public.line_route_mappings(feed_version_id,line_id,route_id,pattern_id,gtfs_direction_id,
  confidence_score,matching_method,status,valid_from,valid_until,created_at,updated_at)
 SELECT c.dst,w.line_id,w.route_id,w.pattern_id,w.gtfs_direction_id,w.confidence_score,w.matching_method,'confirmed',
  w.valid_from,w.valid_until,w.created_at,w.updated_at
 FROM cutover c CROSS JOIN wanted_mappings w
 ON CONFLICT (feed_version_id,line_id,route_id,pattern_id,gtfs_direction_id) DO NOTHING;

 INSERT INTO public.stop_source_references(stop_id,provider,source_kind,feed_version_id,gtfs_stop_pk,external_stop_id,
  status,method,confidence_score,raw_attributes,created_at,updated_at)
 SELECT r.stop_id,r.provider,r.source_kind,c.dst,r.target_stop,r.external_stop_id,
  r.status,r.method,r.confidence_score,r.raw_attributes,r.created_at,r.updated_at
 FROM cutover c CROSS JOIN stop_refs r
 ON CONFLICT (feed_version_id,gtfs_stop_pk) WHERE source_kind='gtfs' DO NOTHING;

 INSERT INTO public.line_stop_sources(line_id,stop_id,source,feed_version_id,external_line_id,external_stop_id,status,created_at,updated_at)
 SELECT r.line_id,r.stop_id,r.source,c.dst,r.external_line_id,r.external_stop_id,r.status,r.created_at,r.updated_at
 FROM cutover c CROSS JOIN line_refs r
 ON CONFLICT (line_id,stop_id,source,feed_version_id,external_line_id,external_stop_id) DO NOTHING;

 SELECT source,src,dst,ingest.promote_feed(source,dst,generation,actor,reason) AS active_generation FROM cutover;
 COMMIT;
\else
 ROLLBACK;
\endif
