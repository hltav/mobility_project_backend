package migrations

import (
	"context"
	_ "embed"
	"fmt"

	"go.laravel.com/db"
)

//go:embed sql/prepare_pattern_geometry.up.sql
var preparePatternGeometrySQL string

func createPreparePatternGeometryFunction(ctx context.Context) error {
	if _, err := db.Unprepared(ctx, preparePatternGeometrySQL); err != nil {
		return fmt.Errorf("create prepare pattern geometry function: %w", err)
	}

	return nil
}
