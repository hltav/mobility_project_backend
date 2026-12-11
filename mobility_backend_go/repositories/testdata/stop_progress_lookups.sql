-- Adds the relations read by the published incumbent and CP lookups to the
-- disposable PostGIS fixture.
CREATE VIEW gtfs.active_journey_patterns AS
SELECT p.* FROM gtfs.journey_patterns p
JOIN ingest.feed_publications pub ON pub.active_feed_version_id=p.feed_version_id;

CREATE TABLE public.lines (
 id bigint PRIMARY KEY, provider text, sptrans_line_id bigint, sptrans_direction smallint
);
CREATE TABLE public.stop_source_references (
 stop_id bigint, feed_version_id bigint, gtfs_stop_pk bigint, external_stop_id text,
 source_kind text, status text, provider text, sptrans_stop_code bigint
);
CREATE TABLE public.line_stop_sources (
 line_id bigint, stop_id bigint, source text, status text, feed_version_id bigint,
 external_line_id text, external_stop_id text
);
UPDATE ingest.feed_sources SET provider='sptrans', source_kind='gtfs_schedule';
INSERT INTO public.lines VALUES (9,'sptrans',900,1), (10,'sptrans',901,2), (11,'sptrans',902,2);
INSERT INTO public.stop_source_references VALUES
 (110,1,10,'stop-10','gtfs','confirmed','sptrans',NULL),
 (111,1,11,'stop-11','gtfs','confirmed','sptrans',NULL),
 (110,2,10,'stop-10','gtfs','confirmed','sptrans',NULL),
 (111,2,11,'stop-11','gtfs','confirmed','sptrans',NULL),
 (110,NULL,NULL,'5001','sptrans','confirmed','sptrans',5001),
 (111,NULL,NULL,'5002','sptrans','confirmed','sptrans',5002),
 (111,NULL,NULL,'5003','sptrans','candidate','sptrans',5003);
INSERT INTO public.line_stop_sources
 SELECT id,stop_id,'sptrans','confirmed',NULL,sptrans_line_id::text,external_stop_id
 FROM public.lines CROSS JOIN public.stop_source_references
 WHERE source_kind='sptrans';

-- Line 9 keeps its published incumbent despite an approved derivation.
-- Line 15 has two approved derivations and no unique published incumbent.
INSERT INTO gtfs.journey_patterns VALUES (2,42,206,1,'Also approved',2);
INSERT INTO gtfs.pattern_derivations VALUES (2,206);
INSERT INTO public.line_route_mappings VALUES
 (7,9,2,42,202,1,'confirmed',NULL,NULL),
 (8,15,2,42,202,1,'confirmed',NULL,NULL),
 (9,15,2,42,206,1,'confirmed',NULL,NULL);
INSERT INTO ingest.operational_derived_mapping_identities VALUES
 (7,2,202,1,101,'101.1'), (8,2,202,1,101,'101.1'), (9,2,206,1,101,'101.4');
INSERT INTO ingest.operational_pattern_approval_events VALUES
 (7,1,2,202,'approved','2000-01-01',NULL), (8,1,2,202,'approved','2000-01-01',NULL),
 (9,1,2,206,'approved','2000-01-01',NULL);
