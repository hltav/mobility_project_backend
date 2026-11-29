-- Keep the original selectable after cutover, scoped to its registered operational line.
CREATE VIEW gtfs.derived_parent_preview AS
SELECT DISTINCT link.line_id, p.id AS pattern_id, p.feed_version_id, p.route_id, p.gtfs_direction_id,
 p.headsign, p.shape_id, s.gtfs_shape_id, r.gtfs_route_id, pub.feed_source_id, s.geometry_status,
 CASE WHEN s.geometry_status='valid' THEN public.ST_AsGeoJSON(s.path_geom,7,1) END AS geojson,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('id',st.id,'gtfs_stop_id',st.gtfs_stop_id,'name',st.name,
   'lat',public.ST_Y(st.position_geom),'lng',public.ST_X(st.position_geom),'pattern_sequence',ps.pattern_sequence)
   ORDER BY ps.pattern_sequence)
  FROM gtfs.journey_pattern_stops ps JOIN gtfs.stops st ON (st.feed_version_id,st.id)=(ps.feed_version_id,ps.gtfs_stop_pk)
  WHERE (ps.feed_version_id,ps.pattern_id)=(p.feed_version_id,p.id)), '[]'::jsonb) AS stops
FROM (
 SELECT DISTINCT d.line_id,d.source_feed_version_id,d.parent_pattern_id,d.feed_source_id,d.gtfs_route_id
 FROM gtfs.derived_pattern_preview d
 JOIN ingest.feed_publications pub ON pub.feed_source_id=d.feed_source_id
   AND pub.active_feed_version_id IN (d.source_feed_version_id,d.feed_version_id)
) link
JOIN ingest.feed_versions v ON v.id=link.source_feed_version_id AND v.state='ready' AND v.feed_source_id=link.feed_source_id
JOIN ingest.feed_publications pub ON pub.feed_source_id=v.feed_source_id
JOIN gtfs.journey_patterns p ON (p.feed_version_id,p.id)=(v.id,link.parent_pattern_id)
JOIN gtfs.routes r ON (r.feed_version_id,r.id)=(p.feed_version_id,p.route_id) AND r.gtfs_route_id=link.gtfs_route_id
JOIN gtfs.shapes s ON (s.feed_version_id,s.id)=(p.feed_version_id,p.shape_id);
GRANT SELECT ON gtfs.derived_parent_preview TO mobility_app;
