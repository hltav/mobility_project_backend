# -n --slurpfile targets targets.json --slurpfile temporal temporal.ndjson
#    --slurpfile reviews boundary-review.json --slurpfile gps gps.ndjson
#    --arg evidence SHA --arg boundary SHA
def matches($t):
  .feed_version_id == $t.feed_version_id
  and .target.line_id == $t.line_id and .target.cl == $t.cl and .target.sl == $t.sl
  and .target.code == $t.code and .target.proposed.route_id == $t.route_id
  and .target.proposed.pattern_id == $t.pattern_id
  and .target.proposed.gtfs_direction_id == $t.gtfs_direction_id;
($targets[0] // error("missing targets")) as $entries
| ($reviews[0] // error("missing boundary review")) as $review
| if ($entries | length) == 0 or ($review | length) != ($entries | length)
  then error("review every selected line exactly once") else $entries end
| map(. as $t
  | [$temporal[] | select(.type == "line" and matches($t))] as $reports
  | [$review[] | select(.line_id == $t.line_id and .cl == $t.cl and .sl == $t.sl
      and .feed_version_id == $t.feed_version_id and .pattern_id == $t.pattern_id and .approved == true
      and (.vehicle_prefix | type == "string" and length > 0)
      and (.gps_start_utc | type == "string" and length > 0)
      and (.gps_end_utc | type == "string" and length > 0)
      and (.boundary_finding | type == "string" and length > 0))] as $r
  | [$temporal[] | select(.type == "vehicle" and matches($t) and .vehicle_prefix == $r[0].vehicle_prefix
      and .result.classification == "favorable")] as $vehicle
  | [$gps[] | select(.type == "observation" and .status == "valid" and .line_id == $t.line_id
      and .cl == $t.cl and .sl == $t.sl and .feed_version_id == $t.feed_version_id
      and .proposed_pattern_id == $t.pattern_id and .vehicle_prefix == $r[0].vehicle_prefix)
      | .gps_timestamp] as $samples
  | if ($reports | length) != 1 or $reports[0].classification != "favorable"
      or ($reports[0].evidence.window_counts.favorable // 0) < 1
      or ($reports[0].evidence.window_counts.contradictory // 0) != 0
      or ($r | length) != 1 or ($vehicle | length) != 1
      or $r[0].gps_start_utc == $r[0].gps_end_utc
      or ($samples | index($r[0].gps_start_utc)) == null
      or ($samples | index($r[0].gps_end_utc)) == null
    then error("GPS evidence or boundary review missing for line \($t.line_id)")
    else del(.opposite,.first_stop,.last_stop) + {
      favorable_windows: $reports[0].evidence.window_counts.favorable,
      contradictory_windows: ($reports[0].evidence.window_counts.contradictory // 0),
      evidence_sha256: $evidence, boundary_review_sha256: $boundary}
    end)
