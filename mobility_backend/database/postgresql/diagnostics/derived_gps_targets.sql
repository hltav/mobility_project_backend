-- Read-only inputs for the existing temporal tools. pairs is a JSON array of
-- {line_id, opposite_line_id}; the competitor is an explicit review choice.
WITH pairs AS (
 SELECT * FROM jsonb_to_recordset(:'pairs'::jsonb) AS x(line_id bigint,opposite_line_id bigint)
), targets AS (
 SELECT d.line_id,d.operational_cl AS cl,d.operational_sl AS sl,r.short_name AS code,
 d.feed_version_id,d.route_id,d.pattern_id,d.gtfs_direction_id,d.parent_pattern_id,d.derived_pattern_code,
 jsonb_array_length(d.stops) AS stop_count,
 d.stops->0 AS first_stop,d.stops->-1 AS last_stop,
 jsonb_build_object('route_id',peer.route_id,'pattern_id',peer.pattern_id,
   'gtfs_direction_id',peer.gtfs_direction_id,'opposite_match',true) AS opposite
 FROM pairs x JOIN gtfs.derived_pattern_preview d ON d.line_id=x.line_id
 JOIN gtfs.derived_pattern_preview peer ON peer.line_id=x.opposite_line_id AND peer.line_id<>d.line_id
   AND peer.feed_version_id=d.feed_version_id AND peer.source_feed_version_id=d.source_feed_version_id
   AND peer.parent_pattern_id=d.parent_pattern_id AND peer.route_id=d.route_id
 JOIN gtfs.routes r ON (r.feed_version_id,r.id)=(d.feed_version_id,d.route_id)
 WHERE d.feed_version_id=:'target_feed'::bigint AND d.geometry_status='valid' AND peer.geometry_status='valid'
   AND jsonb_array_length(d.stops)>=2 AND jsonb_array_length(peer.stops)>=2
)
SELECT jsonb_agg(to_jsonb(t) ORDER BY t.line_id) FROM targets t
HAVING count(*)=(SELECT count(*) FROM pairs) AND count(*)>0
 AND count(*)=count(DISTINCT line_id) AND count(*)=count(DISTINCT cl);
