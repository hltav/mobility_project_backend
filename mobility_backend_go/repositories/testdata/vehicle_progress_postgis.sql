-- Only the relations needed by the canonical operational views and projection.
-- Identity constraints mirror existing production key columns.
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS pg_stat_statements;
CREATE SCHEMA gtfs;
CREATE SCHEMA ingest;
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'mobility_app') THEN
        CREATE ROLE mobility_app NOLOGIN;
    END IF;
END;
$$;
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'mobility_importer') THEN
        CREATE ROLE mobility_importer NOLOGIN;
    END IF;
END;
$$;
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'ope68_progress_denied') THEN
        CREATE ROLE ope68_progress_denied NOLOGIN;
    END IF;
END;
$$;

CREATE TABLE public.line_route_mappings (
  id bigint PRIMARY KEY, line_id bigint, feed_version_id bigint, route_id bigint, pattern_id bigint,
  gtfs_direction_id smallint, status text, valid_from timestamptz, valid_until timestamptz
);
CREATE TABLE gtfs.journey_patterns (
  feed_version_id bigint, route_id bigint, id bigint, gtfs_direction_id smallint,
  headsign text, shape_id bigint,
  UNIQUE(feed_version_id,route_id,id),
  UNIQUE(feed_version_id,id)
);
ALTER TABLE gtfs.journey_patterns
ADD COLUMN fingerprint_sha256 char(64)
GENERATED ALWAYS AS (
    md5(feed_version_id::text || ':' || id::text) ||
    md5(id::text || ':' || feed_version_id::text)
) STORED;

CREATE TABLE gtfs.routes (feed_version_id bigint, id bigint, gtfs_route_id text, UNIQUE(feed_version_id,id));
CREATE TABLE gtfs.shapes (
  feed_version_id bigint, id bigint, gtfs_shape_id text, geometry_status text,
  path_geom public.geometry(LineString,4326), UNIQUE(feed_version_id,id)
);
CREATE TABLE gtfs.journey_pattern_stops (
  feed_version_id bigint, pattern_id bigint, gtfs_stop_pk bigint, pattern_sequence integer, UNIQUE(feed_version_id,pattern_id,pattern_sequence)
);
CREATE TABLE gtfs.stops (
  feed_version_id bigint, id bigint, gtfs_stop_id text, name text,
  position_geom public.geometry(Point,4326), UNIQUE(feed_version_id,id)
);
CREATE TABLE ingest.feed_sources (id bigint PRIMARY KEY, provider text, source_kind text);
CREATE TABLE ingest.feed_versions (id bigint PRIMARY KEY, feed_source_id bigint, state text);
CREATE TABLE ingest.feed_publications (feed_source_id bigint PRIMARY KEY, active_feed_version_id bigint, generation bigint);
CREATE TABLE gtfs.pattern_derivations (feed_version_id bigint, pattern_id bigint, PRIMARY KEY(feed_version_id,pattern_id));
CREATE TABLE ingest.operational_pattern_approval_events (
  mapping_id bigint, revision bigint, feed_version_id bigint, pattern_id bigint,
  decision text, valid_from timestamptz, valid_until timestamptz, PRIMARY KEY(mapping_id,revision)
);
CREATE TABLE ingest.operational_derived_mapping_identities (
  mapping_id bigint, feed_version_id bigint, pattern_id bigint, source_feed_version_id bigint,
  parent_pattern_id bigint, derived_pattern_code text
);

INSERT INTO ingest.feed_sources VALUES (65,'fixture','gtfs');
INSERT INTO ingest.feed_versions VALUES (1,65,'ready'), (2,65,'ready'), (3,65,'loading');
INSERT INTO ingest.feed_publications VALUES (65,1,1);
INSERT INTO gtfs.routes VALUES (1,31,'published'), (2,42,'derived'), (3,51,'loading');
INSERT INTO gtfs.shapes VALUES
 (1,1,'straight','valid',ST_GeomFromText('LINESTRING(0 0,0.001 0,0.002 0,0.003 0)',4326)),
 (2,2,'out-and-back','valid',ST_GeomFromText('LINESTRING(0 0,0.003 0,0 0)',4326)),
 (3,3,'loading','valid',ST_GeomFromText('LINESTRING(0 0,0.003 0)',4326));
INSERT INTO gtfs.journey_patterns VALUES
 (1,31,101,0,'Published',1), (2,42,202,1,'Approved',2), (2,42,203,1,'Revoked',2),
 (2,42,204,1,'Expired approval',2), (2,42,205,1,'Unpublished original',2), (3,51,301,0,'Loading',3);
INSERT INTO gtfs.pattern_derivations VALUES (2,202), (2,203), (2,204);
INSERT INTO public.line_route_mappings VALUES
 (1,9,1,31,101,0,'confirmed',NULL,NULL), (2,10,2,42,202,1,'confirmed',NULL,NULL),
 (3,11,2,42,203,1,'confirmed',NULL,NULL), (4,12,2,42,204,1,'confirmed',NULL,NULL),
 (5,13,2,42,205,1,'confirmed',NULL,NULL), (6,14,3,51,301,0,'confirmed',NULL,NULL);
INSERT INTO ingest.operational_derived_mapping_identities VALUES
 (2,2,202,1,101,'101.1'), (3,2,203,1,101,'101.2'), (4,2,204,1,101,'101.3');
INSERT INTO ingest.operational_pattern_approval_events VALUES
 (2,1,2,202,'approved','2000-01-01',NULL),
 (3,1,2,203,'approved','2000-01-01',NULL),
 (3,2,2,203,'revoked','2000-01-01',NULL),
 (4,1,2,204,'approved','2000-01-01','2001-01-01');
INSERT INTO gtfs.stops
 SELECT f, id, 'stop-'||id, 'Fixture '||id, ST_SetSRID(ST_MakePoint(lng,0),4326)
 FROM (VALUES (1),(2),(3)) feed(f)
 CROSS JOIN (VALUES(10,0.0005),(11,0.0025)) location(id,lng);
INSERT INTO gtfs.journey_pattern_stops
 SELECT feed_version_id,id,stop_id,seq FROM gtfs.journey_patterns
 CROSS JOIN (VALUES (10,10),(11,20),(10,30)) occurrence(stop_id,seq);

CREATE FUNCTION pg_temp.add_progress_catalog(first_id integer, last_id integer) RETURNS void LANGUAGE sql AS $$
 INSERT INTO gtfs.journey_patterns
 SELECT 1+n%2, CASE WHEN n%2=0 THEN 31 ELSE 42 END, 1000+n, n%2, 'Unrelated', 1+n%2
 FROM generate_series(first_id,last_id) n;
 INSERT INTO public.line_route_mappings
 SELECT 1000+n,10000+n,1+n%2,CASE WHEN n%2=0 THEN 31 ELSE 42 END,1000+n,n%2,'confirmed',NULL,NULL
 FROM generate_series(first_id,last_id) n;
 INSERT INTO gtfs.pattern_derivations
 SELECT 2,1000+n FROM generate_series(first_id,last_id) n WHERE n%2=1;
 INSERT INTO ingest.operational_derived_mapping_identities
 SELECT 1000+n,2,1000+n,1,101,'101.'||n FROM generate_series(first_id,last_id) n WHERE n%2=1;
 INSERT INTO ingest.operational_pattern_approval_events
 SELECT 1000+n,1,2,1000+n,'approved','2000-01-01',NULL
 FROM generate_series(first_id,last_id) n WHERE n%2=1;
 INSERT INTO gtfs.journey_pattern_stops
 SELECT 1+n%2,1000+n,10+seq%2,seq
 FROM generate_series(first_id,last_id) n CROSS JOIN generate_series(1,23) seq;
$$;
