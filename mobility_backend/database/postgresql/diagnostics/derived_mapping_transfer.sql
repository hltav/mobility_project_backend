-- psql -X -v ON_ERROR_STOP=1 -v target_feed=... -f derived_mapping_transfer.sql
-- One row per confirmed source mapping, including route-only and historical validity.
WITH versions AS (
 SELECT d.source_feed_version_id AS src,d.feed_version_id AS dst
 FROM ingest.derivation_manifests d
 JOIN ingest.feed_versions v ON v.id=d.feed_version_id AND v.state='ready'
 JOIN ingest.feed_publications pub ON pub.feed_source_id=v.feed_source_id
  AND pub.active_feed_version_id=d.source_feed_version_id
 WHERE d.feed_version_id=:'target_feed'::bigint
), candidates AS (
 SELECT m.id AS mapping_id,m.line_id,m.gtfs_direction_id,m.matching_method,m.valid_from,m.valid_until,
 m.route_id AS old_route_id,m.pattern_id AS old_pattern_id,
 r.gtfs_route_id,p.fingerprint_sha256,nr.id AS new_route_id,np.id AS new_pattern_id,
 CASE WHEN nr.id IS NULL THEN 'route_missing'
      WHEN m.pattern_id IS NULL THEN 'review_route_only'
      WHEN np.id IS NULL THEN 'pattern_missing'
      WHEN np.gtfs_direction_id IS DISTINCT FROM m.gtfs_direction_id THEN 'direction_mismatch'
      WHEN (sh.geometry_status,public.ST_AsBinary(sh.path_geom)) IS DISTINCT FROM
           (ns.geometry_status,public.ST_AsBinary(ns.path_geom)) THEN 'shape_changed'
      WHEN EXISTS(SELECT 1 FROM public.line_route_mappings twin
        WHERE twin.feed_version_id=v.dst AND twin.line_id=m.line_id) THEN 'review_existing_target'
      ELSE 'candidate_for_review' END AS decision
 FROM versions v JOIN public.line_route_mappings m ON m.feed_version_id=v.src AND m.status='confirmed'
 JOIN gtfs.routes r ON (r.feed_version_id,r.id)=(v.src,m.route_id)
 LEFT JOIN gtfs.journey_patterns p ON (p.feed_version_id,p.id)=(v.src,m.pattern_id)
 LEFT JOIN gtfs.routes nr ON nr.feed_version_id=v.dst AND nr.gtfs_route_id=r.gtfs_route_id
 LEFT JOIN gtfs.journey_patterns np ON np.feed_version_id=v.dst AND np.route_id=nr.id
  AND np.fingerprint_sha256=p.fingerprint_sha256
 LEFT JOIN gtfs.shapes sh ON (sh.feed_version_id,sh.id)=(v.src,p.shape_id)
 LEFT JOIN gtfs.shapes ns ON (ns.feed_version_id,ns.id)=(v.dst,np.shape_id)
)
SELECT *,count(*) OVER() AS total_mappings FROM candidates ORDER BY mapping_id;

-- Reuse canonical physical stops. Every confirmed provider reference scoped to
-- the old feed must retain a compatible destination before ETA cutover.
SELECT ref.id AS old_reference,ref.stop_id AS canonical_stop,ref.external_stop_id,
 ns.id AS new_gtfs_stop_pk,target.id AS target_reference,
 CASE WHEN ns.id IS NULL THEN 'stop_missing'
      WHEN (ns.name,ns.location_type,public.ST_AsBinary(ns.position_geom)) IS DISTINCT FROM
           (s.name,s.location_type,public.ST_AsBinary(s.position_geom)) THEN 'review_stop_change'
      WHEN target.id IS NULL THEN 'needs_reviewed_reference'
      WHEN target.status='confirmed' AND target.stop_id=ref.stop_id THEN 'compatible'
      ELSE 'reference_conflict' END AS decision
FROM ingest.derivation_manifests d
JOIN public.stop_source_references ref ON ref.feed_version_id=d.source_feed_version_id
 AND ref.source_kind='gtfs' AND ref.status='confirmed'
JOIN gtfs.stops s ON (s.feed_version_id,s.id)=(ref.feed_version_id,ref.gtfs_stop_pk)
LEFT JOIN gtfs.stops ns ON ns.feed_version_id=d.feed_version_id AND ns.gtfs_stop_id=s.gtfs_stop_id
LEFT JOIN public.stop_source_references target ON target.source_kind='gtfs'
 AND (target.feed_version_id,target.gtfs_stop_pk)=(ns.feed_version_id,ns.id)
WHERE d.feed_version_id=:'target_feed'::bigint
ORDER BY ref.id;
