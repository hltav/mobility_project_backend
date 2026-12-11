REVOKE UPDATE (projected_stop_count)
ON gtfs.prepared_pattern_geometry
FROM mobility_importer;

REVOKE SELECT, INSERT
ON gtfs.prepared_pattern_geometry,
   gtfs.prepared_pattern_segments,
   gtfs.prepared_pattern_stops
FROM mobility_importer;

REVOKE EXECUTE ON FUNCTION
    gtfs.prepare_pattern_geometry(bigint, bigint)
FROM mobility_importer;