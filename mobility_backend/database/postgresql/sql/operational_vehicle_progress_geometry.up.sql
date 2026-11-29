-- Reuse the passenger geometry identity; metric projection needs the original
-- PostGIS geometry rather than the rounded GeoJSON representation.
CREATE VIEW gtfs.operational_journey_pattern_paths AS
SELECT p.mapping_id,p.line_id,p.feed_version_id,p.pattern_id,p.gtfs_direction_id,s.path_geom
FROM gtfs.operational_journey_patterns p
JOIN gtfs.shapes s ON (s.feed_version_id,s.id)=(p.feed_version_id,p.shape_id)
 AND s.geometry_status='valid' AND s.path_geom IS NOT NULL;

CREATE VIEW gtfs.operational_journey_pattern_occurrences AS
SELECT e.mapping_id,e.line_id,e.feed_version_id,e.pattern_id,src.provider AS feed_provider,src.source_kind,
 ps.pattern_sequence,st.id AS gtfs_stop_pk,st.gtfs_stop_id,st.name,st.position_geom
FROM gtfs.operational_journey_pattern_mappings e
JOIN ingest.feed_sources src ON src.id=e.feed_source_id
JOIN gtfs.journey_pattern_stops ps ON (ps.feed_version_id,ps.pattern_id)=(e.feed_version_id,e.pattern_id)
JOIN gtfs.stops st ON (st.feed_version_id,st.id)=(ps.feed_version_id,ps.gtfs_stop_pk);

GRANT SELECT ON gtfs.operational_journey_pattern_paths,gtfs.operational_journey_pattern_occurrences TO mobility_app;
