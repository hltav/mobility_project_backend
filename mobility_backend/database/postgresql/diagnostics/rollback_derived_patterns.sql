-- Parameters: target_feed, generation (after promotion), expected_mappings,
-- expected_routes, actor and reason. Restores the parent publication only.
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL REPEATABLE READ;
SET LOCAL lock_timeout='5s';
SET LOCAL statement_timeout='30s';
LOCK TABLE public.line_route_mappings IN SHARE MODE;

CREATE TEMP TABLE restore AS
SELECT d.source_feed_version_id AS previous, d.feed_version_id AS derived, p.feed_source_id AS source,
 p.active_feed_version_id AS active, p.generation, :'generation'::bigint AS applied_generation,
 :'actor'::text AS actor, :'reason'::text AS reason
FROM ingest.derivation_manifests d
JOIN ingest.feed_versions v ON v.id=d.feed_version_id
JOIN ingest.feed_versions old ON old.id=d.source_feed_version_id AND old.state='ready' AND old.feed_source_id=v.feed_source_id
JOIN ingest.feed_publications p ON p.feed_source_id=v.feed_source_id
JOIN ingest.feed_promotion_events e ON e.feed_source_id=p.feed_source_id AND e.generation=:'generation'::bigint
 AND e.previous_version_id=d.source_feed_version_id AND e.new_version_id=d.feed_version_id
JOIN LATERAL (
 SELECT count(*) AS mappings,count(DISTINCT route_id) AS routes FROM public.line_route_mappings
 WHERE feed_version_id=old.id AND status='confirmed'
) coverage ON coverage.mappings=:'expected_mappings'::bigint AND coverage.routes=:'expected_routes'::bigint
WHERE d.feed_version_id=:'target_feed'::bigint;

DO $$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM restore r WHERE btrim(r.actor)<>'' AND btrim(r.reason)<>'' AND (
  (r.active=r.derived AND r.generation=r.applied_generation) OR
  (r.active=r.previous AND r.generation=r.applied_generation+1 AND EXISTS (
   SELECT 1 FROM ingest.feed_promotion_events e WHERE e.feed_source_id=r.source AND e.generation=r.generation
   AND e.previous_version_id=r.derived AND e.new_version_id=r.previous AND e.actor_reference=r.actor AND e.reason=r.reason
  ))
 )) THEN RAISE EXCEPTION 'Rollback refused: publication generation, history or original coverage do not match'; END IF;
END $$;

SELECT source, previous, derived, ingest.promote_feed(source,previous,generation,actor,reason) AS active_generation
FROM restore;
COMMIT;
