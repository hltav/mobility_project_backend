-- Manual rollback of ONLY rows recorded by confirm_reviewed_stop_links.sql.
-- Required psql variable: manifest (exact JSON from a successful apply=true run).
-- Default ROLLBACK; apply=true explicitly commits. No canonical stop is deleted.
\set ON_ERROR_STOP on
\if :{?apply}
\else
  \set apply false
\endif
BEGIN ISOLATION LEVEL SERIALIZABLE;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '20s';
CREATE TEMP TABLE rollback_manifest ON COMMIT DROP AS SELECT :'manifest'::jsonb AS data;
DO $undo$
DECLARE manifest jsonb; item jsonb; actual jsonb; stop_id_to_check bigint;
BEGIN
 SELECT data INTO STRICT manifest FROM rollback_manifest;
 IF manifest->>'apply' IS DISTINCT FROM 'true' OR nullif(manifest->>'evidence','') IS NULL
    OR jsonb_typeof(manifest->'inserted') IS DISTINCT FROM 'array' THEN
   RAISE EXCEPTION 'Requires exact manifest from a successful committed application';
 END IF;
 FOR item IN SELECT value FROM jsonb_array_elements(manifest->'inserted')
   ORDER BY CASE value->>'kind' WHEN 'line_stop' THEN 0 ELSE 1 END LOOP
   IF item->>'kind'='line_stop' THEN
     SELECT to_jsonb(t) INTO actual FROM public.line_stop_sources t
     WHERE id=(item->>'id')::bigint FOR UPDATE;
     IF NOT FOUND THEN CONTINUE; END IF;
     IF actual->>'line_id' IS DISTINCT FROM manifest->>'line_id' THEN
       RAISE EXCEPTION 'Manifest line mismatch';
     END IF;
   ELSIF item->>'kind'='gtfs_reference' THEN
     SELECT to_jsonb(t) INTO actual FROM public.stop_source_references t
     WHERE id=(item->>'id')::bigint FOR UPDATE;
     IF NOT FOUND THEN CONTINUE; END IF;
     IF actual->>'source_kind'<>'gtfs' OR actual->>'method'<>'manual_review_v1'
        OR actual->>'feed_version_id' IS DISTINCT FROM manifest->>'feed_id'
        OR actual->'raw_attributes'->>'line_id' IS DISTINCT FROM manifest->>'line_id'
        OR actual->'raw_attributes'->>'pattern_id' IS DISTINCT FROM manifest->>'pattern_id'
        OR actual->'raw_attributes'->>'evidence' IS DISTINCT FROM manifest->>'evidence' THEN
       RAISE EXCEPTION 'Reference is not owned by this review manifest';
     END IF;
     stop_id_to_check=(actual->>'stop_id')::bigint;
     IF EXISTS(SELECT 1 FROM public.line_stop_sources WHERE stop_id=stop_id_to_check
       AND line_id<>(manifest->>'line_id')::bigint) THEN
       RAISE EXCEPTION 'Reference now serves another line; rollback needs separate review';
     END IF;
   ELSE
     RAISE EXCEPTION 'Unknown manifest row kind';
   END IF;
   IF actual IS DISTINCT FROM item->'row_snapshot' THEN
     RAISE EXCEPTION 'Row changed since creation; refuse rollback';
   END IF;
   IF item->>'kind'='line_stop' THEN
     DELETE FROM public.line_stop_sources WHERE id=(item->>'id')::bigint;
   ELSE
     DELETE FROM public.stop_source_references WHERE id=(item->>'id')::bigint;
   END IF;
 END LOOP;
END $undo$;
\if :apply
COMMIT;
\else
ROLLBACK;
\endif
