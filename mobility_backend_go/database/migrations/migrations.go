package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable},
	{Name: "0001_01_01_000001_create_cache_table", Run: createCacheTable},
	{Name: "0001_01_01_000002_create_jobs_table", Run: createJobsTable},
	{Name: "2026_12_07_000001_prepared_pattern_geometry", Run: createPreparedPatternGeometry},
	{Name: "2026_12_07_000002_prepare_pattern_geometry", Run: createPreparePatternGeometryFunction},
	{Name: "2026_12_07_000003_prepared_geometry_permissions", Run: grantPreparedGeometryPermissions},
	{Name: "2026_12_07_000004_prepared_geometry_views", Run: createPreparedGeometryViews},
}
