-- psql -X -v ON_ERROR_STOP=1 -v source_feed=... -f gtfs_studio_source_checksums.sql
BEGIN READ ONLY;

SELECT v.id AS source_feed_version_id, v.state, v.checksum_sha256 AS registered_source_sha256,
       p.active_feed_version_id, p.generation
FROM ingest.feed_versions v
LEFT JOIN ingest.feed_publications p ON p.feed_source_id=v.feed_source_id
WHERE v.id=:'source_feed'::bigint;

SELECT d.feed_version_id AS derived_feed_version_id, v.state,
       d.manifest #>> '{configuration,source_feed_version_id}' AS manifest_source_feed,
       d.manifest #>> '{configuration,source_checksum_sha256}' AS manifest_expected_source_sha256,
       (d.manifest #>> '{configuration,source_feed_version_id}')=s.id::text
       AND (d.manifest #>> '{configuration,source_checksum_sha256}')=s.checksum_sha256::text
         AS matches_registered_source
FROM ingest.derivation_manifests d
JOIN ingest.feed_versions s ON s.id=d.source_feed_version_id
JOIN ingest.feed_versions v ON v.id=d.feed_version_id
WHERE d.source_feed_version_id=:'source_feed'::bigint
ORDER BY d.feed_version_id;

COMMIT;
