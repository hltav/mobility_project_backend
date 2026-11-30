-- psql -X -v ON_ERROR_STOP=1 -v cluster_id=... -f operational_pattern_approvals.sql
-- Run as schema owner on the provisioned isolated test cluster only.
\set ON_ERROR_STOP on
BEGIN;
SELECT pg_catalog.set_config('ope45.test_cluster_id', :'cluster_id', true) AS test_setting \gset
DO $$
BEGIN
 IF current_database() NOT IN ('open_transit_test','open_transit_schema_test')
  OR nullif(current_setting('ope45.test_cluster_id'),'') IS NULL
  OR to_regclass('test_control.cluster_identity') IS NULL THEN
  RAISE EXCEPTION 'A provisioned isolated test database is required';
 END IF;
 IF NOT EXISTS (
  SELECT 1 FROM test_control.cluster_identity
  WHERE singleton AND purpose='open-transit-tests'
   AND cluster_id=current_setting('ope45.test_cluster_id')
 ) THEN
  RAISE EXCEPTION 'Isolated test cluster marker mismatch';
 END IF;
END $$;

CREATE FUNCTION pg_temp.require(ok boolean, scenario text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 IF ok IS NOT TRUE THEN RAISE EXCEPTION 'OPE-45: %',scenario; END IF;
END $$;

CREATE FUNCTION pg_temp.snapshot(
 source_id bigint, tag text, operational_line bigint, cl bigint,
 parent_feed bigint DEFAULT NULL, parent_pattern bigint DEFAULT NULL
) RETURNS TABLE (f bigint,r bigint,p bigint) LANGUAGE plpgsql AS $$
DECLARE
 agency bigint;
 service bigint;
 shape bigint;
 trip bigint;
 stop_pk bigint;
 seq integer;
BEGIN
 INSERT INTO ingest.feed_versions(feed_source_id,checksum_sha256,normalizer_version,profile_version)
 VALUES (source_id,lpad(tag,64,'0'),'fixture','fixture') RETURNING id INTO f;
 INSERT INTO gtfs.agencies(feed_version_id,name,timezone)
 VALUES(f,'OPE-45 fixture','America/Sao_Paulo') RETURNING id INTO agency;
 INSERT INTO gtfs.routes(feed_version_id,agency_id,gtfs_route_id,short_name,route_type)
 VALUES(f,agency,'fixture-route','OPE45-fixture',3) RETURNING id INTO r;
 INSERT INTO gtfs.services(feed_version_id,gtfs_service_id,has_weekly_calendar)
 VALUES(f,'WK',false) RETURNING id INTO service;
 INSERT INTO gtfs.service_exceptions(feed_version_id,service_id,service_date,exception_type)
 VALUES(f,service,'2026-11-15',1);
 INSERT INTO gtfs.shapes(feed_version_id,gtfs_shape_id,path_geom,geometry_status)
 VALUES(f,'fixture-shape',public.ST_GeomFromText('LINESTRING(-46.63 -23.55,-46.64 -23.54)',4326),'valid')
 RETURNING id INTO shape;
 -- Deliberately use NULL GTFS direction on both sides. SL=1 belongs to SPTrans.
 INSERT INTO gtfs.journey_patterns(feed_version_id,route_id,shape_id,fingerprint_sha256)
 VALUES(f,r,shape,repeat('0',64)) RETURNING id INTO p;
 INSERT INTO gtfs.trips(feed_version_id,route_id,service_id,pattern_id,shape_id,gtfs_trip_id)
 VALUES(f,r,service,p,shape,'fixture-trip') RETURNING id INTO trip;
 FOR seq IN 1..2 LOOP
  INSERT INTO gtfs.stops(feed_version_id,gtfs_stop_id,name,position_geom)
  VALUES(f,'stop-'||seq,'Fixture stop',public.ST_SetSRID(public.ST_MakePoint(-46.63-(seq-1)*0.01,-23.55+(seq-1)*0.01),4326))
  RETURNING id INTO stop_pk;
  INSERT INTO gtfs.journey_pattern_stops(feed_version_id,pattern_id,pattern_sequence,gtfs_stop_pk)
  VALUES(f,p,seq,stop_pk);
  INSERT INTO gtfs.stop_times(feed_version_id,trip_id,stop_sequence,gtfs_stop_pk)
  VALUES(f,trip,seq,stop_pk);
 END LOOP;
 IF parent_feed IS NOT NULL THEN
  INSERT INTO ingest.derivation_manifests(feed_version_id,source_feed_version_id,manifest)
  VALUES(f,parent_feed,'{}');
  INSERT INTO gtfs.pattern_derivations(feed_version_id,source_feed_version_id,derived_pattern_code,parent_pattern_id,
   pattern_id,route_id,line_id,operational_cl,operational_sl,length_m)
  VALUES(f,parent_feed,'1.1',parent_pattern,p,r,operational_line,cl,1,1500);
 END IF;
 INSERT INTO ingest.import_runs(feed_version_id,state) VALUES(f,'succeeded');
 UPDATE ingest.feed_versions SET state='validating' WHERE id=f;
 INSERT INTO ingest.validation_results(feed_version_id,validator_version,rule_code,severity,passed)
 VALUES(f,'fixture','profile.complete','info',true);
 UPDATE ingest.feed_versions SET state='ready' WHERE id=f;
 RETURN NEXT;
END $$;

CREATE FUNCTION pg_temp.mapping(f bigint,r bigint,p bigint,line bigint,status text,starts timestamptz DEFAULT NULL)
 RETURNS bigint LANGUAGE sql AS $$
 INSERT INTO public.line_route_mappings(feed_version_id,route_id,pattern_id,line_id,status,valid_from,
  confidence_score,matching_method)
 VALUES(f,r,p,line,status,starts,1,'ope45_test_fixture') RETURNING id
$$;

CREATE FUNCTION pg_temp.approve(m bigint,v bigint,f bigint,p bigint,starts timestamptz,ends timestamptz DEFAULT NULL)
 RETURNS void LANGUAGE sql AS $$
 INSERT INTO ingest.operational_pattern_approval_events(mapping_id,revision,feed_version_id,pattern_id,decision,
  actor_reference,reason,evidence_reference,valid_from,valid_until)
 VALUES(m,v,f,p,'approved','fixture','isolated test','fixture:evidence',starts,ends)
$$;

DO $$
DECLARE
 source_id bigint;
 foreign_source bigint;
 line bigint;
 other_line bigint;
 cl bigint := 964501;
 original record;
 derived record;
 foreign_derivation record;
 unrelated record;
 original_mapping bigint;
 derived_mapping bigint;
 wrong_line_mapping bigint;
 foreign_mapping bigint;
 future_mapping bigint;
 original_before jsonb;
 as_of timestamptz := CURRENT_TIMESTAMP;
BEGIN
 INSERT INTO ingest.feed_sources(provider,name,source_kind,profile_version)
 VALUES('sptrans','ope45-test-source','gtfs_schedule','fixture') RETURNING id INTO source_id;
 INSERT INTO ingest.feed_sources(provider,name,source_kind,profile_version)
 VALUES('sptrans','ope45-test-other-source','gtfs_schedule','fixture') RETURNING id INTO foreign_source;
 INSERT INTO public.lines(sptrans_line_id,sptrans_direction,display_code,display_name)
 VALUES(cl,1,'OPE45-fixture','OPE-45 fixture') RETURNING id INTO line;
 INSERT INTO public.lines(sptrans_line_id,sptrans_direction,display_code,display_name)
 VALUES(cl+1,1,'OPE45-fixture','OPE-45 other line') RETURNING id INTO other_line;

 SELECT * INTO original FROM pg_temp.snapshot(source_id,'a',line,cl);
 SELECT * INTO derived FROM pg_temp.snapshot(source_id,'b',line,cl,original.f,original.p);
 SELECT * INTO foreign_derivation FROM pg_temp.snapshot(foreign_source,'c',line,cl,original.f,original.p);
 SELECT * INTO unrelated FROM pg_temp.snapshot(source_id,'d',line,cl);
 PERFORM ingest.promote_feed(source_id,original.f,0,'fixture','isolated fixture');
 original_mapping := pg_temp.mapping(original.f,original.r,original.p,line,'confirmed');
 derived_mapping := pg_temp.mapping(derived.f,derived.r,derived.p,line,'pending');
 wrong_line_mapping := pg_temp.mapping(derived.f,derived.r,derived.p,other_line,'confirmed');
 foreign_mapping := pg_temp.mapping(foreign_derivation.f,foreign_derivation.r,foreign_derivation.p,line,'confirmed');
 future_mapping := pg_temp.mapping(original.f,original.r,original.p,other_line,'confirmed',as_of+interval '1 day');
 SELECT to_jsonb(m) INTO original_before FROM public.line_route_mappings m WHERE id=original_mapping;

 PERFORM pg_temp.require((SELECT count(*)=1 FROM gtfs.operational_journey_pattern_mappings
  WHERE mapping_id=original_mapping AND publication_status='active' AND eligibility_basis='published_mapping'),
  'confirmed original remains eligible');
 PERFORM pg_temp.require(NOT EXISTS (SELECT 1 FROM gtfs.operational_journey_pattern_mappings
  WHERE mapping_id IN (derived_mapping,future_mapping,foreign_mapping)), 'pending, future and foreign mappings are ineligible');
 BEGIN
  PERFORM pg_temp.approve(derived_mapping,1,derived.f,derived.p,as_of);
  RAISE EXCEPTION 'pending approval accepted';
 EXCEPTION WHEN check_violation THEN NULL;
 END;
 UPDATE public.line_route_mappings SET status='confirmed' WHERE id=derived_mapping;

 PERFORM pg_temp.require(EXISTS (SELECT 1 FROM gtfs.derived_pattern_preview WHERE feed_version_id=derived.f AND pattern_id=derived.p),
  'fixture is discoverable in preview');
 PERFORM pg_temp.require(NOT EXISTS (SELECT 1 FROM gtfs.operational_journey_pattern_mappings
  WHERE mapping_id=derived_mapping), 'ready preview and confirmed mapping are insufficient alone');
 BEGIN
  PERFORM pg_temp.approve(wrong_line_mapping,1,derived.f,derived.p,as_of);
  RAISE EXCEPTION 'approval under another line accepted';
 EXCEPTION WHEN check_violation THEN NULL;
 END;
 BEGIN
  PERFORM pg_temp.approve(derived_mapping,1,foreign_derivation.f,foreign_derivation.p,as_of);
  RAISE EXCEPTION 'approval for a different exact derivation accepted';
 EXCEPTION WHEN check_violation THEN NULL;
 END;
 BEGIN
  PERFORM pg_temp.approve(foreign_mapping,1,foreign_derivation.f,foreign_derivation.p,as_of);
  RAISE EXCEPTION 'cross-source lineage accepted';
 EXCEPTION WHEN check_violation THEN NULL;
 END;
 UPDATE public.line_route_mappings SET gtfs_direction_id=0 WHERE id=derived_mapping;
 BEGIN
  PERFORM pg_temp.approve(derived_mapping,1,derived.f,derived.p,as_of);
  RAISE EXCEPTION 'approval with mismatched GTFS direction accepted';
 EXCEPTION WHEN check_violation THEN NULL;
 END;
 UPDATE public.line_route_mappings SET gtfs_direction_id=NULL WHERE id=derived_mapping;

 PERFORM pg_temp.approve(derived_mapping,1,derived.f,derived.p,as_of-interval '2 days',as_of);
 PERFORM pg_temp.require(NOT EXISTS (SELECT 1 FROM gtfs.operational_journey_pattern_mappings
  WHERE mapping_id=derived_mapping), 'approval upper limit is exclusive');
 PERFORM pg_temp.approve(derived_mapping,2,derived.f,derived.p,as_of);
 PERFORM pg_temp.require((SELECT count(*)=1 FROM gtfs.operational_journey_pattern_mappings
  WHERE mapping_id=derived_mapping AND approval_revision=2 AND publication_status='inactive'
   AND eligibility_basis='approved_derivation' AND operationally_eligible AND parent_pattern_id=original.p),
  'approved ready derivation is separately eligible at the inclusive lower bound');
 PERFORM pg_temp.require((SELECT count(*)=2 FROM gtfs.operational_journey_pattern_mappings
  WHERE line_id=line AND mapping_id IN (original_mapping,derived_mapping)), 'original and derivation coexist');
 PERFORM pg_temp.require(NOT EXISTS (SELECT 1 FROM gtfs.active_journey_patterns
  WHERE feed_version_id=derived.f AND id=derived.p), 'approval does not publish a feed or change active views');
 BEGIN
  PERFORM pg_temp.approve(derived_mapping,2,derived.f,derived.p,as_of);
  RAISE EXCEPTION 'stale approval revision accepted';
 EXCEPTION WHEN serialization_failure THEN NULL;
 END;

 UPDATE public.line_route_mappings SET valid_from=as_of+interval '1 day' WHERE id=derived_mapping;
 PERFORM pg_temp.require(NOT EXISTS (SELECT 1 FROM gtfs.operational_journey_pattern_mappings
  WHERE mapping_id=derived_mapping), 'approval does not bypass mapping validity');
 UPDATE public.line_route_mappings SET valid_from=NULL WHERE id=derived_mapping;

 INSERT INTO ingest.operational_pattern_approval_events(mapping_id,revision,feed_version_id,pattern_id,decision,
  actor_reference,reason,evidence_reference)
 VALUES(derived_mapping,3,derived.f,derived.p,'revoked','fixture','isolated revocation','fixture:reversal');
 PERFORM pg_temp.require(NOT EXISTS (SELECT 1 FROM gtfs.operational_journey_pattern_mappings
  WHERE mapping_id=derived_mapping), 'revocation deactivates the exception without reusing an older approval');
 PERFORM pg_temp.require((SELECT count(*)=3 FROM ingest.operational_pattern_approval_events WHERE mapping_id=derived_mapping),
  'approval history is retained');
 PERFORM pg_temp.require((SELECT to_jsonb(m)=original_before FROM public.line_route_mappings m WHERE id=original_mapping),
  'original mapping row and validity were preserved');

 PERFORM pg_temp.approve(derived_mapping,4,derived.f,derived.p,as_of);
 PERFORM ingest.promote_feed(source_id,unrelated.f,1,'fixture','move publication away from the parent');
 PERFORM pg_temp.require(NOT EXISTS (SELECT 1 FROM gtfs.operational_journey_pattern_mappings
  WHERE mapping_id=derived_mapping), 'unrelated published snapshot does not authorize the old exception');
 PERFORM ingest.promote_feed(source_id,derived.f,2,'fixture','verify no duplicate when the mapping is also published');
 PERFORM pg_temp.require((SELECT count(*)=1 FROM gtfs.operational_journey_pattern_mappings
  WHERE mapping_id=derived_mapping AND approval_revision=4 AND publication_status='active'
   AND eligibility_basis='approved_derivation'), 'an approved published derivation appears exactly once');

 INSERT INTO ingest.operational_pattern_approval_events(mapping_id,revision,feed_version_id,pattern_id,decision,
  actor_reference,reason,evidence_reference)
 VALUES(derived_mapping,5,derived.f,derived.p,'revoked','fixture','isolated revocation','fixture:reversal');
 PERFORM pg_temp.require(NOT EXISTS (SELECT 1 FROM gtfs.operational_journey_pattern_mappings
  WHERE mapping_id=derived_mapping), 'publication does not substitute for explicit approval of a derivation');
 PERFORM pg_temp.require(EXISTS (SELECT 1 FROM gtfs.active_journey_patterns WHERE feed_version_id=derived.f AND id=derived.p),
  'revocation does not change the legacy active views');

 PERFORM pg_temp.require(
  has_table_privilege('mobility_app','gtfs.operational_journey_pattern_mappings','SELECT')
  AND has_table_privilege('mobility_importer','gtfs.operational_journey_pattern_mappings','SELECT')
  AND NOT has_table_privilege('mobility_app','ingest.operational_pattern_approval_events','SELECT')
  AND NOT has_table_privilege('mobility_importer','ingest.operational_pattern_approval_events','INSERT'),
  'runtime roles can read the shared relation without accessing private approval history or writing approvals'
 );
END $$;

SET LOCAL ROLE mobility_app;
SELECT mapping_id FROM gtfs.operational_journey_pattern_mappings LIMIT 1;
RESET ROLE;
ROLLBACK;
