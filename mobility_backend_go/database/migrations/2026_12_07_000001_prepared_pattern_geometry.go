package migrations

import (
	"context"
	_ "embed"
	"fmt"

	"go.laravel.com/db"
)

//go:embed sql/prepared_pattern_geometry.up.sql
var preparedPatternGeometrySQL string

func createPreparedPatternGeometry(ctx context.Context) error {
	if _, err := db.Unprepared(ctx, preparedPatternGeometrySQL); err != nil {
		return fmt.Errorf("create prepared pattern geometry: %w", err)
	}

	return nil
}
