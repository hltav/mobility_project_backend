-- Minimal relations for the canonical eligibility and geometry views.
-- The fixture uses PostgreSQL point and text because PostGIS is not required
-- to test eligibility, planner settings, or prepared-plan reuse.
CREATE SCHEMA gtfs;
CREATE SCHEMA ingest;
CREATE ROLE mobility_app NOLOGIN;
CREATE ROLE mobility_importer NOLOGIN;
CREATE ROLE ope68_journey_denied NOLOGIN;

CREATE TABLE public.line_route_mappings (
  id bigint, line_id bigint, feed_version_id bigint, route_id bigint, pattern_id bigint,
  gtfs_direction_id smallint, status text, valid_from timestamptz, valid_until timestamptz
);
CREATE TABLE gtfs.journey_patterns (
  feed_version_id bigint, route_id bigint, id bigint, gtfs_direction_id smallint,
  headsign text, shape_id bigint
);
CREATE TABLE gtfs.routes (feed_version_id bigint, id bigint, gtfs_route_id text);
CREATE TABLE gtfs.shapes (
  feed_version_id bigint, id bigint, gtfs_shape_id text, geometry_status text, path_geom text
);
CREATE TABLE gtfs.journey_pattern_stops (
  feed_version_id bigint, pattern_id bigint, gtfs_stop_pk bigint, pattern_sequence integer
);
CREATE TABLE gtfs.stops (
  feed_version_id bigint, id bigint, gtfs_stop_id text, name text, position_geom point
);
CREATE TABLE ingest.feed_versions (id bigint, feed_source_id bigint, state text);
CREATE TABLE ingest.feed_publications (feed_source_id bigint, active_feed_version_id bigint, generation bigint);
CREATE TABLE gtfs.pattern_derivations (feed_version_id bigint, pattern_id bigint);
CREATE TABLE ingest.operational_pattern_approval_events (
  mapping_id bigint, revision bigint, feed_version_id bigint, pattern_id bigint,
  decision text, valid_from timestamptz, valid_until timestamptz
);
CREATE TABLE ingest.operational_derived_mapping_identities (
  mapping_id bigint, feed_version_id bigint, pattern_id bigint, source_feed_version_id bigint,
  parent_pattern_id bigint, derived_pattern_code text
);

CREATE FUNCTION public.ST_AsGeoJSON(text, integer, integer) RETURNS text
LANGUAGE sql IMMUTABLE RETURN $1;
CREATE FUNCTION public.ST_X(point) RETURNS double precision LANGUAGE sql IMMUTABLE RETURN $1[0];
CREATE FUNCTION public.ST_Y(point) RETURNS double precision LANGUAGE sql IMMUTABLE RETURN $1[1];

INSERT INTO ingest.feed_versions VALUES (1,65,'ready'), (2,65,'ready');
INSERT INTO ingest.feed_publications VALUES (65,1,1);
INSERT INTO gtfs.routes VALUES (1,31,'published'), (2,42,'derived');
INSERT INTO gtfs.journey_patterns VALUES
 (2,42,203,NULL,'Not approved',NULL), (2,42,202,NULL,'Approved',NULL),
 (1,31,102,1,'Expired',NULL), (1,31,101,NULL,'Published',1);
INSERT INTO gtfs.pattern_derivations VALUES (2,202), (2,203);
INSERT INTO public.line_route_mappings VALUES
 (1,9,2,42,203,NULL,'confirmed',NULL,NULL),
 (2,9,2,42,202,NULL,'confirmed',NULL,NULL),
 (3,9,1,31,101,NULL,'confirmed',NULL,NULL),
 (4,9,1,31,102,1,'confirmed',NULL,'2000-01-01'),
 (5,10,2,42,202,NULL,'confirmed',NULL,NULL);
INSERT INTO ingest.operational_derived_mapping_identities VALUES
 (2,2,202,1,101,'8.1'), (5,2,202,1,101,'8.1'), (1,2,203,1,101,'8.2');
INSERT INTO ingest.operational_pattern_approval_events VALUES
 (2,1,2,202,'approved','2000-01-01',NULL),
 (5,1,2,202,'approved','2000-01-01',NULL),
 (1,1,2,203,'approved','2000-01-01',NULL),
 (1,2,2,203,'revoked','2000-01-01',NULL);
INSERT INTO gtfs.shapes VALUES
 (1,1,'shape-1','valid','{"type":"LineString","coordinates":[[-46.63,-23.55],[-46.64,-23.54]],"bbox":[-46.64,-23.55,-46.63,-23.54]}');
INSERT INTO gtfs.stops VALUES (1,1,'start','Start','(-46.63,-23.55)'), (1,2,'end','End','(-46.64,-23.54)');
INSERT INTO gtfs.journey_pattern_stops VALUES (1,101,2,2), (1,101,1,1);
