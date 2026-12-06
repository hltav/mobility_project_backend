-- The referenced derivation is immutable once ready. Source, line, CL/SL,
-- route, direction and parent are recovered through the derivation and pattern.
CREATE TABLE ingest.operational_pattern_approval_events (
 mapping_id bigint NOT NULL REFERENCES public.line_route_mappings(id),
 revision bigint NOT NULL CHECK (revision > 0),
 feed_version_id bigint NOT NULL,
 pattern_id bigint NOT NULL,
 decision text NOT NULL CHECK (decision IN ('approved', 'revoked')),
 actor_reference text NOT NULL CHECK (btrim(actor_reference) <> ''),
 reason text NOT NULL CHECK (btrim(reason) <> '' AND char_length(reason) <= 500),
 evidence_reference text NOT NULL CHECK (btrim(evidence_reference) <> ''),
 valid_from timestamptz(6),
 valid_until timestamptz(6),
 recorded_at timestamptz(6) NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY (mapping_id, revision),
 FOREIGN KEY (feed_version_id, pattern_id) REFERENCES gtfs.pattern_derivations(feed_version_id, pattern_id),
 CHECK (
  (decision = 'approved' AND valid_from IS NOT NULL AND isfinite(valid_from)
   AND (valid_until IS NULL OR (isfinite(valid_until) AND valid_until > valid_from)))
  OR (decision = 'revoked' AND valid_from IS NULL AND valid_until IS NULL)
 )
);
CREATE INDEX operational_pattern_approval_derivation_idx
 ON ingest.operational_pattern_approval_events(feed_version_id, pattern_id);

-- Private identity check shared by the approval guard and operational view.
-- Publication is checked separately so a stale approval can still be revoked.
CREATE VIEW ingest.operational_derived_mapping_identities AS
SELECT m.id AS mapping_id,d.feed_version_id,d.pattern_id,v.feed_source_id,
 d.source_feed_version_id,d.parent_pattern_id,d.derived_pattern_code
FROM public.line_route_mappings m
JOIN gtfs.pattern_derivations d
 ON (d.feed_version_id,d.route_id,d.pattern_id,d.line_id)=(m.feed_version_id,m.route_id,m.pattern_id,m.line_id)
JOIN ingest.feed_versions v ON v.id=d.feed_version_id AND v.state='ready'
JOIN ingest.feed_sources src ON src.id=v.feed_source_id AND src.source_kind='gtfs_schedule'
JOIN ingest.feed_versions parent_version
 ON (parent_version.feed_source_id,parent_version.id)=(v.feed_source_id,d.source_feed_version_id)
 AND parent_version.state='ready'
JOIN public.lines l ON l.id=d.line_id AND l.provider='sptrans' AND l.provider=src.provider
 AND (l.sptrans_line_id,l.sptrans_direction)=(d.operational_cl,d.operational_sl)
JOIN gtfs.journey_patterns p ON (p.feed_version_id,p.route_id,p.id)=(d.feed_version_id,d.route_id,d.pattern_id)
 AND p.gtfs_direction_id IS NOT DISTINCT FROM m.gtfs_direction_id
JOIN gtfs.journey_patterns parent ON (parent.feed_version_id,parent.id)=(d.source_feed_version_id,d.parent_pattern_id)
 AND parent.gtfs_direction_id IS NOT DISTINCT FROM p.gtfs_direction_id
JOIN gtfs.routes r ON (r.feed_version_id,r.id)=(p.feed_version_id,p.route_id) AND r.short_name=l.display_code
JOIN gtfs.routes parent_route ON (parent_route.feed_version_id,parent_route.id)=(parent.feed_version_id,parent.route_id)
 AND parent_route.gtfs_route_id=r.gtfs_route_id
JOIN gtfs.shapes sh ON (sh.feed_version_id,sh.id)=(p.feed_version_id,p.shape_id)
 AND sh.geometry_status='valid' AND sh.path_geom IS NOT NULL
WHERE EXISTS (
 SELECT 1 FROM gtfs.journey_pattern_stops ps
 WHERE (ps.feed_version_id,ps.pattern_id)=(p.feed_version_id,p.id)
 OFFSET 1
);

CREATE FUNCTION ingest.guard_operational_pattern_approval() RETURNS trigger
 LANGUAGE plpgsql SET search_path = pg_catalog AS $$
DECLARE
 prior ingest.operational_pattern_approval_events%ROWTYPE;
 mapping_status text;
BEGIN
 IF TG_OP <> 'INSERT' THEN
  RAISE EXCEPTION 'Operational pattern approval history is append-only' USING ERRCODE='55000';
 END IF;

 SELECT status INTO mapping_status FROM public.line_route_mappings
  WHERE id=NEW.mapping_id FOR NO KEY UPDATE;
 IF NOT FOUND THEN
  RAISE EXCEPTION 'Operational approval mapping does not exist' USING ERRCODE='23503';
 END IF;

 SELECT * INTO prior FROM ingest.operational_pattern_approval_events
  WHERE mapping_id=NEW.mapping_id ORDER BY revision DESC LIMIT 1;
 IF NEW.revision IS DISTINCT FROM coalesce(prior.revision,0)+1 THEN
  RAISE EXCEPTION 'Operational pattern approval revision conflict' USING ERRCODE='40001';
 END IF;
 IF prior.revision IS NOT NULL
  AND (NEW.feed_version_id,NEW.pattern_id) IS DISTINCT FROM (prior.feed_version_id,prior.pattern_id) THEN
  RAISE EXCEPTION 'Operational pattern approval identity cannot change' USING ERRCODE='23514';
 END IF;

 IF NEW.decision='approved' THEN
  IF mapping_status IS DISTINCT FROM 'confirmed' OR NOT EXISTS (
   SELECT 1 FROM ingest.operational_derived_mapping_identities d
   JOIN ingest.feed_publications pub ON pub.feed_source_id=d.feed_source_id
    AND pub.active_feed_version_id IN (d.source_feed_version_id,d.feed_version_id)
   WHERE (d.mapping_id,d.feed_version_id,d.pattern_id)=(NEW.mapping_id,NEW.feed_version_id,NEW.pattern_id)
  ) THEN
   RAISE EXCEPTION 'Mapping is not a confirmed derivation of the applicable publication' USING ERRCODE='23514';
  END IF;
 ELSIF NEW.decision='revoked' AND prior.decision IS DISTINCT FROM 'approved' THEN
  RAISE EXCEPTION 'Revocation requires a preceding approval' USING ERRCODE='23514';
 END IF;
 NEW.recorded_at := clock_timestamp();
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION ingest.guard_operational_pattern_approval() FROM PUBLIC;

CREATE TRIGGER operational_pattern_approval_guard
 BEFORE INSERT OR UPDATE OR DELETE ON ingest.operational_pattern_approval_events
 FOR EACH ROW EXECUTE FUNCTION ingest.guard_operational_pattern_approval();

-- Publication remains sufficient for original patterns. Derivations always
-- require approval. Filter the latest revision after selecting it.
CREATE VIEW gtfs.operational_journey_pattern_mappings AS
SELECT m.id AS mapping_id,m.line_id,v.feed_source_id,m.feed_version_id,m.route_id,m.pattern_id,m.gtfs_direction_id,
 m.status AS mapping_status,m.valid_from AS mapping_valid_from,m.valid_until AS mapping_valid_until,
 v.state AS feed_state,pub.active_feed_version_id,pub.generation AS publication_generation,
 CASE WHEN pub.active_feed_version_id=m.feed_version_id THEN 'active' ELSE 'inactive' END AS publication_status,
 true AS operationally_eligible,
 CASE WHEN registered.pattern_id IS NULL THEN 'published_mapping' ELSE 'approved_derivation' END AS eligibility_basis,
 approval.revision AS approval_revision,approval.valid_from AS approval_valid_from,approval.valid_until AS approval_valid_until,
 approval.source_feed_version_id,approval.parent_pattern_id,approval.derived_pattern_code
FROM public.line_route_mappings m
JOIN gtfs.journey_patterns p ON (p.feed_version_id,p.route_id,p.id)=(m.feed_version_id,m.route_id,m.pattern_id)
 AND p.gtfs_direction_id IS NOT DISTINCT FROM m.gtfs_direction_id
JOIN ingest.feed_versions v ON v.id=m.feed_version_id AND v.state='ready'
LEFT JOIN ingest.feed_publications pub ON pub.feed_source_id=v.feed_source_id
LEFT JOIN gtfs.pattern_derivations registered
 ON (registered.feed_version_id,registered.pattern_id)=(m.feed_version_id,m.pattern_id)
LEFT JOIN LATERAL (
 SELECT latest.revision,latest.valid_from,latest.valid_until,d.source_feed_version_id,d.parent_pattern_id,d.derived_pattern_code
 FROM (
  SELECT a.revision,a.feed_version_id,a.pattern_id,a.decision,a.valid_from,a.valid_until
  FROM ingest.operational_pattern_approval_events a
  WHERE registered.pattern_id IS NOT NULL AND a.mapping_id=m.id
  ORDER BY a.revision DESC LIMIT 1
 ) latest
 JOIN ingest.operational_derived_mapping_identities d
  ON (d.mapping_id,d.feed_version_id,d.pattern_id)=(m.id,latest.feed_version_id,latest.pattern_id)
 WHERE pub.active_feed_version_id IN (d.source_feed_version_id,d.feed_version_id)
  AND latest.decision='approved'
  AND latest.valid_from<=CURRENT_TIMESTAMP
  AND (latest.valid_until IS NULL OR latest.valid_until>CURRENT_TIMESTAMP)
) approval ON true
WHERE m.status='confirmed'
 AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
 AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)
 AND ((registered.pattern_id IS NULL AND pub.active_feed_version_id=m.feed_version_id)
      OR approval.revision IS NOT NULL);

GRANT SELECT ON gtfs.operational_journey_pattern_mappings TO mobility_app,mobility_importer;
