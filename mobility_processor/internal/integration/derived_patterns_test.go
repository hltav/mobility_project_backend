package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"mobility_processor/internal/gtfs"
	"mobility_processor/internal/gtfs/parser"
)

// Runs only with the existing isolated database guard and canonical migrations.
func TestDerivedSnapshotReadyWithoutOperationalPublication(t *testing.T) {
	db := stage3(t)
	ctx := context.Background()
	src := fixture(t)
	opt := streamOptions(t)
	opt.Provider = "sptrans"
	put := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(src, "shapes.txt"), "shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence\nSH-0,-23.55,-46.63,1\nSH-0,-23.551,-46.631,2\nSH-1,-23.551,-46.631,1\nSH-1,-23.55,-46.63,2\nSH-1,-23.551,-46.631,3\n")
	importer := gtfs.NewImporter(db)
	original, err := importer.RunStream(ctx, src, opt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("SELECT ingest.promote_feed($1,$2,0,'integration','fixture')", original.SourceID, original.FeedVersionID); err != nil {
		t.Fatal(err)
	}
	var parent, route int64
	if err = db.QueryRow("SELECT pattern_id,route_id FROM gtfs.trips WHERE feed_version_id=$1 AND gtfs_trip_id='T-B'", original.FeedVersionID).Scan(&parent, &route); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	writeJSON := func(name string, v any) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(work, name)
		put(path, string(b))
		return path
	}
	var assessments, segments []map[string]any
	var lineIDs []int64
	for i := 0; i < 2; i++ {
		cl := time.Now().UnixNano()
		var line int64
		if err = db.QueryRow("INSERT INTO public.lines(sptrans_line_id,sptrans_direction,display_code,display_name) VALUES($1,$2,'8000-10','test') RETURNING id", cl, i+1).Scan(&line); err != nil {
			t.Fatal(err)
		}
		lineIDs = append(lineIDs, line)
		assessments = append(assessments, map[string]any{"feed_version_id": original.FeedVersionID, "line_id": line, "cl": cl, "sl": i + 1, "code": "8000-10", "candidates": []map[string]any{{"route_id": route, "pattern_id": parent, "gtfs_headsign": "Return", "gtfs_direction_id": 1}}})
		bounds := []int{0, 10, 30}
		segments = append(segments, map[string]any{"operational_line_id": line, "operational_cl": cl, "operational_sl": i + 1, "source_start_sequence": bounds[i], "source_end_sequence": bounds[i+1], "geometry_start_anchor": i + 1, "geometry_end_anchor": i + 2})
	}
	sha, err := parser.Checksum(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	cfg := writeJSON("config.json", map[string]any{"experimental": true, "source_feed_version_id": original.FeedVersionID, "source_checksum_sha256": sha, "rules": []map[string]any{{"parent_pattern_id": parent, "source_route_id": "R000", "source_trip_id": "T-B", "source_shape_id": "SH-1", "evidence_reference": "fixture", "segments": segments}}})
	out := filepath.Join(work, "experimental")
	cmd := exec.Command("go", "run", "../../cmd/operational-normalizer", "generate", "--gtfs", src, "--catalog", writeJSON("catalog.json", map[string]any{"assessments": assessments}), "--confirmed", writeJSON("confirmed.json", []any{}), "--config", cfg, "--out", out)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%s: %v", b, e)
	}
	opt.Derivations, err = gtfs.LoadDerivations(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	feed := filepath.Join(out, "gtfs")
	result, err := importer.RunStream(ctx, feed, opt)
	if err != nil {
		t.Fatal(err)
	}
	again, err := importer.RunStream(ctx, feed, opt)
	if err != nil || !again.Reused || again.FeedVersionID != result.FeedVersionID {
		t.Fatal(again, err)
	}
	for i, id := range lineIDs {
		var n int
		if err = db.QueryRow("SELECT jsonb_array_length(stops) FROM gtfs.derived_pattern_preview WHERE feed_version_id=$1 AND line_id=$2 AND derived_pattern_code=$3", result.FeedVersionID, id, fmt.Sprintf("%d.%d", parent, i+1)).Scan(&n); err != nil || n != 2 {
			t.Fatal(n, err)
		}
	}
	if count(t, db, "gtfs.active_routes", result.FeedVersionID) != 0 || count(t, db, "public.line_route_mappings", result.FeedVersionID) != 0 || count(t, db, "gtfs.active_routes", original.FeedVersionID) != 1 {
		t.Fatal("unexpected publication or operational mapping")
	}

	// A structurally valid manifest with a false geometric length must roll
	// back all metadata, even if the failure occurs on the second segment.
	manifestBytes, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var bad map[string]any
	if err = json.Unmarshal(manifestBytes, &bad); err != nil {
		t.Fatal(err)
	}
	bad["derived_patterns"].([]any)[1].(map[string]any)["length_m"] = 1
	opt.Derivations, err = gtfs.LoadDerivations(writeJSON("inconsistent.json", bad))
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := importer.RunStream(ctx, feed, opt)
	if err == nil || rejected.FeedVersionID == 0 || count(t, db, "gtfs.pattern_derivations", rejected.FeedVersionID) != 0 ||
		count(t, db, "ingest.derivation_manifests", rejected.FeedVersionID) != 0 || count(t, db, "gtfs.active_routes", original.FeedVersionID) != 1 {
		t.Fatal("failed derivation exposed or published", rejected, err)
	}
}
