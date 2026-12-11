package gtfsstudio

import (
	"context"
	"database/sql"
	"fmt"
)

func prepareFeedGeometry(
	ctx context.Context,
	conn *sql.Conn,
	feedID int64,
) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT pattern_id
		FROM gtfs.derived_pattern_preview
		WHERE feed_version_id = $1
		ORDER BY pattern_id
	`, feedID)
	if err != nil {
		return err
	}

	var patterns []int64

	for rows.Next() {
		var patternID int64

		if err := rows.Scan(&patternID); err != nil {
			rows.Close()
			return err
		}

		patterns = append(patterns, patternID)
	}

	err = rows.Err()
	rows.Close()

	if err != nil {
		return err
	}

	if len(patterns) == 0 {
		return fmt.Errorf(
			"no derived patterns found for feed %d",
			feedID,
		)
	}

	for _, patternID := range patterns {
		var version string

		err := tx.QueryRowContext(ctx, `
			SELECT gtfs.prepare_pattern_geometry($1, $2)
		`, feedID, patternID).Scan(&version)

		if err != nil {
			return fmt.Errorf(
				"prepare geometry feed=%d pattern=%d: %w",
				feedID, patternID, err,
			)
		}
	}

	return tx.Commit()
}
