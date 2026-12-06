-- Serve only eligible journeys to mobility_app without granting raw GTFS access.
CREATE VIEW gtfs.operational_journey_patterns AS
SELECT e.mapping_id,e.line_id,e.feed_source_id,e.feed_version_id,e.route_id,e.pattern_id,e.gtfs_direction_id,
 e.publication_status,e.source_feed_version_id,e.parent_pattern_id,e.derived_pattern_code,
 p.headsign,p.shape_id,s.gtfs_shape_id,r.gtfs_route_id,
 COALESCE(s.geometry_status,'unavailable') AS geometry_status,
 CASE WHEN s.geometry_status='valid' THEN public.ST_AsGeoJSON(s.path_geom,7,1) END AS geojson,
 COALESCE((SELECT jsonb_agg(jsonb_build_object(
  'id',st.id,'gtfs_stop_id',st.gtfs_stop_id,'name',st.name,
  'lat',public.ST_Y(st.position_geom),'lng',public.ST_X(st.position_geom),
  'pattern_sequence',ps.pattern_sequence) ORDER BY ps.pattern_sequence)
 FROM gtfs.journey_pattern_stops ps
 JOIN gtfs.stops st ON (st.feed_version_id,st.id)=(ps.feed_version_id,ps.gtfs_stop_pk)
 WHERE (ps.feed_version_id,ps.pattern_id)=(e.feed_version_id,e.pattern_id)),'[]'::jsonb) AS stops
FROM gtfs.operational_journey_pattern_mappings e
JOIN gtfs.journey_patterns p ON (p.feed_version_id,p.route_id,p.id)=(e.feed_version_id,e.route_id,e.pattern_id)
 AND p.gtfs_direction_id IS NOT DISTINCT FROM e.gtfs_direction_id
JOIN gtfs.routes r ON (r.feed_version_id,r.id)=(p.feed_version_id,p.route_id)
LEFT JOIN gtfs.shapes s ON (s.feed_version_id,s.id)=(p.feed_version_id,p.shape_id);

GRANT SELECT ON gtfs.operational_journey_patterns TO mobility_app;
