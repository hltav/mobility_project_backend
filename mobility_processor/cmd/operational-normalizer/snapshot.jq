# Read geographic assessment NDJSON followed by audited publication manifests.
[inputs |
  if .type == "proposal" then
    .line_id as $line | .mappings[]? | select(.runtime_eligible) | . + {line_id:$line}
  else .inserted[]?.snapshot end |
  select(.status == "confirmed") |
  {feed_version_id,line_id,route_id,pattern_id,status}
] | unique_by([.feed_version_id,.line_id,.route_id,.pattern_id])
