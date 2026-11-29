CREATE TABLE ingest.gtfs_studio_jobs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 plan_hash text NOT NULL UNIQUE CHECK(plan_hash ~ '^[a-f0-9]{64}$'),
 actor text NOT NULL,
 plan jsonb NOT NULL,
 state text NOT NULL CHECK(state IN ('running','succeeded','failed')),
 feed_version_id bigint REFERENCES ingest.feed_versions(id),
 patterns jsonb,
 error_code text,
 attempts integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
 started_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
 finished_at timestamptz
);
CREATE UNIQUE INDEX gtfs_studio_single_running ON ingest.gtfs_studio_jobs (state) WHERE state='running';
GRANT SELECT,INSERT,UPDATE ON ingest.gtfs_studio_jobs TO mobility_importer;
GRANT USAGE,SELECT ON SEQUENCE ingest.gtfs_studio_jobs_id_seq TO mobility_importer;
GRANT SELECT ON gtfs.active_routes,gtfs.derived_pattern_preview TO mobility_importer;
GRANT SELECT ON public.lines,public.line_route_mappings TO mobility_importer;
