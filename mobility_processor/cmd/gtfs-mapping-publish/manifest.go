package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type insertedRow struct {
	ID       int64           `json:"mapping_id"`
	Snapshot json.RawMessage `json:"snapshot"`
}

type manifest struct {
	Version int           `json:"version"`
	RunID   string        `json:"run_id"`
	Actor   string        `json:"actor"`
	Reason  string        `json:"reason"`
	Plan    plan          `json:"plan"`
	PlanSHA string        `json:"plan_sha256"`
	Rows    []insertedRow `json:"inserted"`
}

func saveManifest(path string, m manifest) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(m)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func readManifest(path string) (manifest, error) {
	var m manifest
	data, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	if token, decodeErr := hex.DecodeString(m.RunID); decodeErr != nil || len(token) != 16 ||
		m.Version != 1 || m.Plan.Feed <= 0 || len(m.Rows) == 0 || len(m.Rows) > maxBatch || len(m.Rows) != len(m.Plan.Batch) ||
		digest(m.Plan) != m.PlanSHA {
		return m, fmt.Errorf("invalid publication manifest")
	}
	seen := map[int64]bool{}
	for i, row := range m.Rows {
		var snapshot struct {
			pattern
			ID     int64  `json:"id"`
			Line   int64  `json:"line_id"`
			Feed   int64  `json:"feed_version_id"`
			Status string `json:"status"`
			Method string `json:"matching_method"`
		}
		want := m.Plan.Batch[i]
		if err := json.Unmarshal(row.Snapshot, &snapshot); err != nil ||
			row.ID <= 0 || seen[row.ID] || snapshot.ID != row.ID || snapshot.Line != want.Line ||
			snapshot.Feed != m.Plan.Feed || snapshot.Method != methodPrefix+m.RunID ||
			snapshot.Status != "confirmed" || !samePattern(snapshot.pattern, want.pattern) {
			return m, fmt.Errorf("invalid inserted row in publication manifest")
		}
		seen[row.ID] = true
	}
	return m, nil
}

func rollbackRows(ctx context.Context, tx *sql.Tx, m manifest, apply bool) ([]int64, error) {
	ids := make([]int64, 0, len(m.Rows))
	for _, row := range m.Rows {
		var unchanged bool
		err := tx.QueryRowContext(ctx, `SELECT to_jsonb(m)=$2::jsonb FROM public.line_route_mappings m WHERE m.id=$1`,
			row.ID, string(row.Snapshot)).Scan(&unchanged)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !unchanged {
			return nil, fmt.Errorf("mapping %d changed since publication; rollback refused", row.ID)
		}
		if apply {
			result, err := tx.ExecContext(ctx, `DELETE FROM public.line_route_mappings AS m WHERE m.id=$1 AND to_jsonb(m)=$2::jsonb`,
				row.ID, string(row.Snapshot))
			if err != nil {
				return nil, err
			}
			count, err := result.RowsAffected()
			if err != nil || count != 1 {
				return nil, fmt.Errorf("mapping %d was not deleted", row.ID)
			}
		}
		ids = append(ids, row.ID)
	}
	return ids, nil
}
