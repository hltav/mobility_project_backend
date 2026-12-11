GRANT EXECUTE ON FUNCTION
    gtfs.prepare_pattern_geometry(bigint, bigint)
TO mobility_importer;

GRANT SELECT, INSERT
ON gtfs.prepared_pattern_geometry,
   gtfs.prepared_pattern_segments,
   gtfs.prepared_pattern_stops
TO mobility_importer;

GRANT UPDATE (projected_stop_count)
ON gtfs.prepared_pattern_geometry
TO mobility_importer;