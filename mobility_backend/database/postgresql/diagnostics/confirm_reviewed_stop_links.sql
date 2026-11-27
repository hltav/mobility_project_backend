-- MANUAL ONLY. Does not discover/confirm candidates automatically.
-- Required psql variables: line_id, feed_id, pattern_id, snapshot_cl,
-- actor, evidence, reviewed_pairs (JSON array), review_approved=yes.
-- Requires existing confirmed SPTrans canonical references. See docs/OPE-39-ETA.md.
-- Default: ROLLBACK. Set apply=true explicitly only after independent review.
\set ON_ERROR_STOP on
\if :{?apply}
\else
  \set apply false
\endif
BEGIN ISOLATION LEVEL SERIALIZABLE;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '20s';
CREATE TEMP TABLE review_context ON COMMIT DROP AS
SELECT :line_id::bigint AS line_id, :feed_id::bigint AS feed_id,
       :pattern_id::bigint AS pattern_id, :snapshot_cl::bigint AS snapshot_cl,
       :'actor'::text AS actor, :'evidence'::text AS evidence,
       :'review_approved'::text AS approved;
CREATE TEMP TABLE reviewed_pairs ON COMMIT DROP AS
SELECT * FROM jsonb_to_recordset(:'reviewed_pairs'::jsonb)
    AS x(cp bigint, gtfs_stop_id text, pattern_sequence integer);
CREATE TEMP TABLE inserted_links(kind text, id bigint, row_snapshot jsonb) ON COMMIT DROP;

DO $review$
DECLARE
 c record; pair record; operational record; pattern record; gtfs_stop record;
 cp_ref record; existing record; new_row record; source_provider text;
BEGIN
 SELECT * INTO STRICT c FROM review_context;
 IF c.approved <> 'yes' OR nullif(btrim(c.actor),'') IS NULL
    OR nullif(btrim(c.evidence),'') IS NULL THEN
   RAISE EXCEPTION 'Explicit independent review, actor and evidence are required';
 END IF;
 IF NOT EXISTS(SELECT 1 FROM reviewed_pairs) OR (SELECT count(*) FROM reviewed_pairs)>100 THEN
   RAISE EXCEPTION 'Require 1..100 explicitly reviewed pairs';
 END IF;
 IF EXISTS(SELECT 1 FROM reviewed_pairs WHERE cp IS NULL OR cp<=0
       OR nullif(gtfs_stop_id,'') IS NULL OR pattern_sequence IS NULL)
    OR EXISTS(SELECT 1 FROM reviewed_pairs GROUP BY cp HAVING count(*)>1)
    OR EXISTS(SELECT 1 FROM reviewed_pairs GROUP BY gtfs_stop_id HAVING count(*)>1)
    OR EXISTS(SELECT 1 FROM reviewed_pairs GROUP BY pattern_sequence HAVING count(*)>1) THEN
   RAISE EXCEPTION 'Invalid or repeated CP/GTFS occurrence; resolve ambiguity first';
 END IF;
 SELECT * INTO STRICT operational FROM public.lines WHERE id=c.line_id FOR SHARE;
 IF operational.provider<>'sptrans' OR operational.sptrans_line_id IS DISTINCT FROM c.snapshot_cl
    OR operational.sptrans_direction IS NULL OR operational.sptrans_direction NOT IN (1,2) THEN
   RAISE EXCEPTION 'Operational identity does not match reviewed snapshot CL';
 END IF;
 SELECT p.* INTO STRICT pattern FROM gtfs.journey_patterns p
 JOIN ingest.feed_versions v ON v.id=p.feed_version_id AND v.state='ready'
 JOIN ingest.feed_publications pub ON pub.active_feed_version_id=v.id
 JOIN public.line_route_mappings m ON m.line_id=c.line_id AND m.feed_version_id=p.feed_version_id
   AND m.route_id=p.route_id AND m.pattern_id=p.id AND m.status='confirmed'
   AND m.gtfs_direction_id IS NOT DISTINCT FROM p.gtfs_direction_id
   AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
   AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)
 WHERE p.feed_version_id=c.feed_id AND p.id=c.pattern_id;
 SELECT src.provider INTO STRICT source_provider FROM ingest.feed_versions v
 JOIN ingest.feed_sources src ON src.id=v.feed_source_id AND src.source_kind='gtfs_schedule'
 WHERE v.id=c.feed_id;

 FOR pair IN SELECT * FROM reviewed_pairs ORDER BY cp LOOP
   -- Same CP lock used by the existing Go canonical stop writer.
   PERFORM pg_advisory_xact_lock(hashtextextended('sptrans:stop:'||pair.cp::text,0));
   SELECT s.* INTO STRICT gtfs_stop FROM gtfs.journey_pattern_stops ps
   JOIN gtfs.stops s ON s.feed_version_id=ps.feed_version_id AND s.id=ps.gtfs_stop_pk
   WHERE ps.feed_version_id=c.feed_id AND ps.pattern_id=c.pattern_id
     AND ps.pattern_sequence=pair.pattern_sequence AND s.gtfs_stop_id=pair.gtfs_stop_id;
   IF (SELECT count(*) FROM gtfs.journey_pattern_stops ps
       WHERE ps.feed_version_id=c.feed_id AND ps.pattern_id=c.pattern_id
         AND ps.gtfs_stop_pk=gtfs_stop.id)<>1 THEN
     RAISE EXCEPTION 'Repeated GTFS stop occurrence is not supported for ETA';
   END IF;
   SELECT * INTO STRICT cp_ref FROM public.stop_source_references
   WHERE provider='sptrans' AND source_kind='sptrans' AND sptrans_stop_code=pair.cp
     AND external_stop_id=pair.cp::text AND status='confirmed' FOR SHARE;
   IF gtfs_stop.location_type<>0 OR EXISTS(SELECT 1 FROM public.stop_source_references
       WHERE stop_id=cp_ref.stop_id AND provider='sptrans' AND source_kind='sptrans'
         AND status='confirmed' AND sptrans_stop_code<>pair.cp) THEN
     RAISE EXCEPTION 'Station/platform or canonical CP ambiguity requires separate review';
   END IF;
   -- Geography is a consistency guard, never the evidence authorizing confirmation.
   IF NOT EXISTS(SELECT 1 FROM public.bus_stops b WHERE b.id=cp_ref.stop_id
       AND b.position_geom IS NOT NULL AND gtfs_stop.position_geom IS NOT NULL
       AND public.ST_DWithin(b.position_geog,gtfs_stop.position_geog,5)) THEN
     RAISE EXCEPTION 'Reviewed identity has missing/inconsistent geometry (>5m): CP %',pair.cp;
   END IF;
   SELECT * INTO existing FROM public.stop_source_references
   WHERE source_kind='gtfs' AND feed_version_id=c.feed_id AND gtfs_stop_pk=gtfs_stop.id FOR UPDATE;
   IF FOUND THEN
     IF existing.status<>'confirmed' OR existing.stop_id<>cp_ref.stop_id
        OR existing.provider<>source_provider OR existing.external_stop_id<>pair.gtfs_stop_id THEN
       RAISE EXCEPTION 'Existing GTFS reference conflicts or requires separate review';
     END IF;
   ELSE
     INSERT INTO public.stop_source_references(stop_id,provider,source_kind,feed_version_id,
       gtfs_stop_pk,external_stop_id,status,method,raw_attributes,created_at,updated_at)
     VALUES(cp_ref.stop_id,source_provider,'gtfs',c.feed_id,gtfs_stop.id,pair.gtfs_stop_id,
       'confirmed','manual_review_v1',jsonb_build_object('actor',c.actor,'evidence',c.evidence,
        'reviewed_at',CURRENT_TIMESTAMP,'line_id',c.line_id,'cl',operational.sptrans_line_id,
        'sl',operational.sptrans_direction,'pattern_id',c.pattern_id,
        'pattern_sequence',pair.pattern_sequence,'cp_reference_id',cp_ref.id),now(),now())
     RETURNING * INTO new_row;
     INSERT INTO inserted_links VALUES('gtfs_reference',new_row.id,to_jsonb(new_row));
   END IF;
   -- Refuse a different CP already mapped to this physical stop within the pattern.
   IF EXISTS(SELECT 1 FROM gtfs.journey_pattern_stops ps
     JOIN public.stop_source_references g ON g.source_kind='gtfs' AND g.status='confirmed'
       AND g.feed_version_id=ps.feed_version_id AND g.gtfs_stop_pk=ps.gtfs_stop_pk
     JOIN public.stop_source_references cp ON cp.source_kind='sptrans' AND cp.status='confirmed'
       AND cp.provider='sptrans' AND cp.stop_id=g.stop_id
     WHERE ps.feed_version_id=c.feed_id AND ps.pattern_id=c.pattern_id
       AND cp.sptrans_stop_code=pair.cp AND ps.pattern_sequence<>pair.pattern_sequence) THEN
     RAISE EXCEPTION 'CP appears at multiple pattern occurrences';
   END IF;
   SELECT * INTO existing FROM public.line_stop_sources
   WHERE line_id=c.line_id AND stop_id=cp_ref.stop_id AND source='sptrans'
     AND feed_version_id IS NULL AND external_line_id=c.snapshot_cl::text
     AND external_stop_id=pair.cp::text FOR UPDATE;
   IF FOUND THEN
     IF existing.status<>'confirmed' THEN
       RAISE EXCEPTION 'Existing operational association requires separate review';
     END IF;
   ELSE
     INSERT INTO public.line_stop_sources(line_id,stop_id,source,external_line_id,external_stop_id,
       status,created_at,updated_at)
     VALUES(c.line_id,cp_ref.stop_id,'sptrans',c.snapshot_cl::text,pair.cp::text,'confirmed',now(),now())
     RETURNING * INTO new_row;
     INSERT INTO inserted_links VALUES('line_stop',new_row.id,to_jsonb(new_row));
   END IF;
 END LOOP;
END $review$;

-- Save this exact manifest outside Git for a guarded rollback. No existing row is updated.
SELECT jsonb_build_object('line_id',c.line_id,'feed_id',c.feed_id,'pattern_id',c.pattern_id,
  'actor',c.actor,'evidence',c.evidence,'apply',:apply::boolean,
  'inserted',COALESCE((SELECT jsonb_agg(to_jsonb(i)) FROM inserted_links i),'[]'::jsonb))
FROM review_context c;
\if :apply
COMMIT;
\else
ROLLBACK;
\endif
