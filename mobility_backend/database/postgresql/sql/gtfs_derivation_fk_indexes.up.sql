CREATE INDEX derivation_manifests_source_feed_fk_idx
 ON ingest.derivation_manifests (source_feed_version_id);

CREATE INDEX pattern_derivations_line_fk_idx
 ON gtfs.pattern_derivations (line_id);
CREATE INDEX pattern_derivations_manifest_fk_idx
 ON gtfs.pattern_derivations (feed_version_id, source_feed_version_id);
CREATE INDEX pattern_derivations_pattern_fk_idx
 ON gtfs.pattern_derivations (feed_version_id, route_id, pattern_id);
CREATE INDEX pattern_derivations_parent_fk_idx
 ON gtfs.pattern_derivations (source_feed_version_id, parent_pattern_id);

CREATE INDEX gtfs_studio_jobs_feed_fk_idx
 ON ingest.gtfs_studio_jobs (feed_version_id);
