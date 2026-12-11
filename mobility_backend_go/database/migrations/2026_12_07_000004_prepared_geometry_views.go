package migrations

import (
	"context"
	_ "embed"
	"fmt"

	"go.laravel.com/db"
)

//go:embed sql/prepared_geometry_views.up.sql
var preparedGeometryViewsSQL string

func createPreparedGeometryViews(ctx context.Context) error {
	if _, err := db.Unprepared(ctx, preparedGeometryViewsSQL); err != nil {
		return fmt.Errorf("create prepared geometry views: %w", err)
	}

	return nil
}
