-- The Processor can read the latest decision and append through this boundary.
-- The application role and direct writes to the approval table remain excluded.
CREATE FUNCTION ingest.latest_operational_pattern_decision(p_mapping bigint)
RETURNS TABLE(revision bigint,decision text,actor_reference text,reason text,evidence_reference text,
 valid_from timestamptz,valid_until timestamptz,recorded_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT a.revision,a.decision,a.actor_reference,a.reason,a.evidence_reference,a.valid_from,a.valid_until,a.recorded_at
 FROM ingest.operational_pattern_approval_events a
 WHERE a.mapping_id=p_mapping ORDER BY a.revision DESC LIMIT 1
$$;

CREATE FUNCTION ingest.append_operational_pattern_decision(
 p_mapping bigint,p_expected_revision bigint,p_decision text,p_actor text,p_reason text,p_evidence text,p_valid_until timestamptz
) RETURNS bigint[] LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE
 target public.line_route_mappings%ROWTYPE;
 prior ingest.operational_pattern_approval_events%ROWTYPE;
 target_line bigint;
 conflicts bigint[];
BEGIN
 IF p_expected_revision IS NULL OR p_expected_revision<0 OR p_expected_revision=9223372036854775807
  OR p_decision IS NULL OR p_decision NOT IN ('approved','revoked')
  OR p_actor IS NULL OR p_actor !~ '^[0-9]+$' OR length(p_actor)>19 OR btrim(p_actor,'0')=''
  OR nullif(btrim(p_reason),'') IS NULL OR char_length(p_reason)>500
  OR nullif(btrim(p_evidence),'') IS NULL OR char_length(p_evidence)>2000
  OR (p_decision='revoked' AND p_valid_until IS NOT NULL)
  OR (p_valid_until IS NOT NULL AND NOT isfinite(p_valid_until)) THEN
  RAISE EXCEPTION 'Invalid operational pattern decision' USING ERRCODE='23514';
 END IF;
 SELECT m.line_id INTO STRICT target_line FROM public.line_route_mappings m WHERE m.id=p_mapping;
 PERFORM ingest.lock_gtfs_studio_mapping(target_line);
 SELECT m.* INTO STRICT target FROM public.line_route_mappings m WHERE m.id=p_mapping AND m.line_id=target_line;
 SELECT * INTO prior FROM ingest.operational_pattern_approval_events
  WHERE mapping_id=p_mapping ORDER BY revision DESC LIMIT 1;
 IF p_expected_revision<>coalesce(prior.revision,0) THEN
  RAISE EXCEPTION 'Operational approval revision conflict' USING ERRCODE='40001';
 END IF;

 IF p_decision='revoked' THEN
  IF prior.decision IS DISTINCT FROM 'approved' THEN
   RAISE EXCEPTION 'Revocation requires an approval' USING ERRCODE='23514';
  END IF;
  INSERT INTO ingest.operational_pattern_approval_events(mapping_id,revision,feed_version_id,pattern_id,
   decision,actor_reference,reason,evidence_reference)
  VALUES(p_mapping,p_expected_revision+1,prior.feed_version_id,prior.pattern_id,p_decision,p_actor,p_reason,p_evidence);
  RETURN ARRAY[]::bigint[];
 END IF;

 -- The transaction timestamp remains the eligibility snapshot. Reject deadlines
 -- that have already passed while waiting for the writer/publication locks.
 IF p_valid_until IS NOT NULL AND p_valid_until<=clock_timestamp() THEN
  RAISE EXCEPTION 'Invalid operational approval deadline' USING ERRCODE='23514';
 END IF;
 IF target.status<>'confirmed' OR target.pattern_id IS NULL
  OR (target.valid_from IS NOT NULL AND target.valid_from>CURRENT_TIMESTAMP)
  OR (target.valid_until IS NOT NULL AND target.valid_until<=clock_timestamp()) THEN
  RAISE EXCEPTION 'Operational approval requires a currently confirmed pattern mapping' USING ERRCODE='23514';
 END IF;

 -- Preserve incumbent original mappings. A competing live derivation on the same
 -- line, another line's claim to the exact pattern or a rejection requires review.
 SELECT array_agg(m.id ORDER BY m.id) INTO conflicts
 FROM public.line_route_mappings m WHERE m.id<>p_mapping AND (
  (m.status='confirmed' AND m.feed_version_id=target.feed_version_id AND m.pattern_id=target.pattern_id
   AND m.line_id<>target.line_id AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)
   AND (p_valid_until IS NULL OR m.valid_from IS NULL OR m.valid_from<p_valid_until))
  OR (m.line_id=target.line_id AND EXISTS (
   SELECT 1 FROM gtfs.operational_journey_pattern_mappings o WHERE o.mapping_id=m.id AND o.eligibility_basis='approved_derivation'
  ))
  OR (m.status='rejected' AND m.feed_version_id=target.feed_version_id AND m.line_id=target.line_id
   AND (m.pattern_id=target.pattern_id OR (m.pattern_id IS NULL AND m.route_id=target.route_id
    AND (m.gtfs_direction_id IS NULL OR m.gtfs_direction_id=target.gtfs_direction_id))))
 );
 IF conflicts IS NOT NULL THEN RETURN conflicts; END IF;
 INSERT INTO ingest.operational_pattern_approval_events(mapping_id,revision,feed_version_id,pattern_id,
  decision,actor_reference,reason,evidence_reference,valid_from,valid_until)
 VALUES(p_mapping,p_expected_revision+1,target.feed_version_id,target.pattern_id,
  p_decision,p_actor,p_reason,p_evidence,CURRENT_TIMESTAMP,p_valid_until);
 RETURN ARRAY[]::bigint[];
END $$;

REVOKE ALL ON FUNCTION ingest.latest_operational_pattern_decision(bigint) FROM PUBLIC;
REVOKE ALL ON FUNCTION ingest.append_operational_pattern_decision(bigint,bigint,text,text,text,text,timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION ingest.latest_operational_pattern_decision(bigint) TO mobility_importer;
GRANT EXECUTE ON FUNCTION ingest.append_operational_pattern_decision(bigint,bigint,text,text,text,text,timestamptz) TO mobility_importer;
