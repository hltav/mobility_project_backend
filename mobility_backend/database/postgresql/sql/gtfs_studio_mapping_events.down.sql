DROP FUNCTION ingest.lock_gtfs_studio_mapping(bigint);
REVOKE USAGE ON SEQUENCE public.line_route_mappings_id_seq FROM mobility_importer;
REVOKE UPDATE (status,valid_from,valid_until,updated_at,matching_method,confidence_score) ON public.line_route_mappings FROM mobility_importer;
REVOKE SELECT ON gtfs.active_journey_patterns FROM mobility_importer;
REVOKE INSERT ON public.line_route_mappings FROM mobility_importer;
DROP TABLE ingest.gtfs_studio_mapping_events;
