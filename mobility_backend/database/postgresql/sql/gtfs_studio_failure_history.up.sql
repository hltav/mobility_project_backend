ALTER TABLE ingest.gtfs_studio_jobs
 ADD COLUMN failure_history jsonb NOT NULL DEFAULT '[]'::jsonb
 CHECK (jsonb_typeof(failure_history)='array');
