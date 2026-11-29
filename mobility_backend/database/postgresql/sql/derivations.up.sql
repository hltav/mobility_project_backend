CREATE TABLE ingest.derivation_manifests (
 feed_version_id bigint PRIMARY KEY REFERENCES ingest.feed_versions(id),
 source_feed_version_id bigint NOT NULL REFERENCES ingest.feed_versions(id),
 manifest jsonb NOT NULL,
 UNIQUE(feed_version_id,source_feed_version_id),
 CHECK (feed_version_id <> source_feed_version_id)
);
CREATE TABLE gtfs.pattern_derivations (
 feed_version_id bigint NOT NULL, source_feed_version_id bigint NOT NULL,
 derived_pattern_code text NOT NULL, parent_pattern_id bigint NOT NULL,
 pattern_id bigint NOT NULL, route_id bigint NOT NULL, line_id bigint NOT NULL REFERENCES public.lines(id),
 operational_cl bigint NOT NULL, operational_sl smallint NOT NULL,
 length_m double precision NOT NULL CHECK(length_m > 0 AND length_m < 'Infinity'::float8),
 PRIMARY KEY(feed_version_id,derived_pattern_code), UNIQUE(feed_version_id,pattern_id),
 FOREIGN KEY(feed_version_id,source_feed_version_id) REFERENCES ingest.derivation_manifests(feed_version_id,source_feed_version_id),
 FOREIGN KEY(feed_version_id,route_id,pattern_id) REFERENCES gtfs.journey_patterns(feed_version_id,route_id,id),
 FOREIGN KEY(source_feed_version_id,parent_pattern_id) REFERENCES gtfs.journey_patterns(feed_version_id,id)
);
CREATE TRIGGER snapshot_write_guard BEFORE INSERT OR UPDATE OR DELETE ON ingest.derivation_manifests
 FOR EACH ROW EXECUTE FUNCTION ingest.guard_snapshot_write();
CREATE TRIGGER snapshot_write_guard BEFORE INSERT OR UPDATE OR DELETE ON gtfs.pattern_derivations
 FOR EACH ROW EXECUTE FUNCTION ingest.guard_snapshot_write();
GRANT SELECT,INSERT ON ingest.derivation_manifests,gtfs.pattern_derivations TO mobility_importer;
CREATE VIEW ingest.derivation_line_identities AS
 SELECT id,provider,display_code,sptrans_line_id,sptrans_direction FROM public.lines WHERE provider='sptrans';
GRANT SELECT ON ingest.derivation_line_identities TO mobility_importer;

-- Expose only ready, manifest-associated patterns, with a matching live operational identity.
CREATE VIEW gtfs.derived_pattern_preview AS
 SELECT d.line_id,d.operational_cl,d.operational_sl,d.derived_pattern_code,d.source_feed_version_id,
 d.parent_pattern_id,d.length_m,p.id AS pattern_id,p.feed_version_id,p.route_id,p.gtfs_direction_id,
 p.headsign,p.shape_id,s.gtfs_shape_id,r.gtfs_route_id,v.feed_source_id,s.geometry_status,
 CASE WHEN s.geometry_status='valid' THEN public.ST_AsGeoJSON(s.path_geom,7,1) END AS geojson,
 (SELECT jsonb_agg(jsonb_build_object('id',st.id,'gtfs_stop_id',st.gtfs_stop_id,'name',st.name,
   'lat',public.ST_Y(st.position_geom),'lng',public.ST_X(st.position_geom),'pattern_sequence',ps.pattern_sequence)
   ORDER BY ps.pattern_sequence)
  FROM gtfs.journey_pattern_stops ps JOIN gtfs.stops st ON (st.feed_version_id,st.id)=(ps.feed_version_id,ps.gtfs_stop_pk)
  WHERE (ps.feed_version_id,ps.pattern_id)=(p.feed_version_id,p.id)) AS stops
 FROM gtfs.pattern_derivations d JOIN ingest.feed_versions v ON v.id=d.feed_version_id AND v.state='ready'
 JOIN gtfs.journey_patterns p ON (p.feed_version_id,p.id)=(d.feed_version_id,d.pattern_id)
 JOIN gtfs.routes r ON (r.feed_version_id,r.id)=(p.feed_version_id,p.route_id)
 JOIN gtfs.shapes s ON (s.feed_version_id,s.id)=(p.feed_version_id,p.shape_id)
 JOIN public.lines l ON l.id=d.line_id AND l.provider='sptrans' AND l.sptrans_line_id=d.operational_cl
  AND l.sptrans_direction=d.operational_sl AND l.display_code=r.short_name;
GRANT SELECT ON gtfs.derived_pattern_preview TO mobility_app;
