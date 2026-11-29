CREATE TABLE ingest.gtfs_studio_mapping_events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 mapping_id bigint NOT NULL REFERENCES public.line_route_mappings(id),
 actor_reference text NOT NULL CHECK (btrim(actor_reference) <> ''),
 reason text NOT NULL CHECK (btrim(reason) <> '' AND char_length(reason) <= 500),
 status text NOT NULL CHECK (status IN ('pending','confirmed')),
 replaced_mapping_id bigint REFERENCES public.line_route_mappings(id),
 previous_mapping jsonb,
 created_at timestamptz(6) NOT NULL,
 UNIQUE(mapping_id,status),
 CHECK (replaced_mapping_id IS NULL OR (status='confirmed' AND mapping_id<>replaced_mapping_id))
);
CREATE INDEX gtfs_studio_mapping_events_replaced_idx ON ingest.gtfs_studio_mapping_events(replaced_mapping_id);
GRANT SELECT,INSERT ON ingest.gtfs_studio_mapping_events TO mobility_importer;
GRANT USAGE ON SEQUENCE ingest.gtfs_studio_mapping_events_id_seq TO mobility_importer;
GRANT SELECT ON gtfs.active_journey_patterns TO mobility_importer;
GRANT INSERT ON public.line_route_mappings TO mobility_importer;
GRANT UPDATE (status,valid_from,valid_until,updated_at,matching_method,confidence_score) ON public.line_route_mappings TO mobility_importer;
GRANT USAGE ON SEQUENCE public.line_route_mappings_id_seq TO mobility_importer;

-- Take the publisher's locks without granting publication or catalog writes.
CREATE FUNCTION ingest.lock_gtfs_studio_mapping(p_line bigint) RETURNS void
 LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
BEGIN
 LOCK TABLE public.line_route_mappings IN SHARE ROW EXCLUSIVE MODE;
 LOCK TABLE ingest.feed_publications IN SHARE MODE;
 PERFORM 1 FROM public.lines WHERE id=p_line FOR SHARE;
END $$;
REVOKE ALL ON FUNCTION ingest.lock_gtfs_studio_mapping(bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION ingest.lock_gtfs_studio_mapping(bigint) TO mobility_importer;
