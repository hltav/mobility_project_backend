package migrations

import (
	"context"
	_ "embed"
	"fmt"

	"go.laravel.com/db"
)

//go:embed sql/prepared_geometry_permissions.up.sql
var preparedGeometryPermissionsSQL string

func grantPreparedGeometryPermissions(ctx context.Context) error {
	if _, err := db.Unprepared(ctx, preparedGeometryPermissionsSQL); err != nil {
		return fmt.Errorf("grant prepared geometry permissions: %w", err)
	}

	return nil
}
