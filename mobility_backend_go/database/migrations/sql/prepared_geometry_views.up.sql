CREATE VIEW gtfs.operational_prepared_geometry AS
SELECT
    p.mapping_id,
    p.line_id,
    p.gtfs_direction_id,
    g.*
FROM gtfs.operational_journey_pattern_paths p
JOIN gtfs.journey_patterns jp
    ON (jp.feed_version_id, jp.id) =
       (p.feed_version_id, p.pattern_id)
JOIN gtfs.prepared_pattern_geometry g
    ON (g.feed_version_id, g.pattern_id) =
       (p.feed_version_id, p.pattern_id)
   AND g.algorithm_version = 1
   AND g.geometry_version = concat_ws(
       ':',
       jp.feed_version_id,
       jp.id,
       jp.shape_id,
       trim(jp.fingerprint_sha256)
   );

CREATE VIEW gtfs.operational_prepared_segments AS
SELECT
    g.mapping_id,
    g.line_id,
    s.*
FROM gtfs.operational_prepared_geometry g
JOIN gtfs.prepared_pattern_segments s
    USING (
        feed_version_id,
        pattern_id,
        geometry_version,
        algorithm_version
    );

CREATE VIEW gtfs.operational_prepared_stops AS
SELECT
    g.mapping_id,
    g.line_id,
    s.*
FROM gtfs.operational_prepared_geometry g
JOIN gtfs.prepared_pattern_stops s
    USING (
        feed_version_id,
        pattern_id,
        geometry_version,
        algorithm_version
    );

GRANT SELECT ON
    gtfs.operational_prepared_geometry,
    gtfs.operational_prepared_segments,
    gtfs.operational_prepared_stops
TO mobility_app;