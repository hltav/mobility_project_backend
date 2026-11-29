package api

import (
	"encoding/json"
	"testing"
	"time"

	"mobility_processor/internal/sptrans"
	cache "mobility_processor/internal/valkey_cache"
)

func TestSyncLinePreservesRawFieldsAndVersionsPresentationCache(t *testing.T) {
	raw := sptrans.RawLine{CL: 1091, LT: "373T", TL: 10, SL: 1, TP: "METRÔ BRESSER", TS: "JD. ITÁPOLIS"}
	cached := cache.NewCachedLine(raw, time.Unix(0, 0).UTC())
	body, err := json.Marshal(syncedLine{
		RawLine: raw, LinePresentation: cached.LinePresentation, Code: cached.Code, SptransID: cached.SptransID,
	})
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err = json.Unmarshal(body, &record); err != nil {
		t.Fatal(err)
	}
	if record["tp"] != raw.TP || record["ts"] != raw.TS || record["sl"] != float64(1) ||
		record["cl"] != float64(1091) || record["code"] != "373T-10" ||
		record["name"] != "JD. ITÁPOLIS - METRÔ BRESSER" || record["origin"] != raw.TS ||
		record["destination"] != raw.TP || record["oriented_description"] != "JD. ITÁPOLIS — METRÔ BRESSER" {
		t.Fatalf("unexpected search response: %s", body)
	}
	if cache.KeyLineByID(raw.CL) != "lines:id:1091:v2" ||
		cache.KeyNearbyLines(-23.5, -46.6, 1) != "nearby:lines:v2:-23.5000:-46.6000:1.00" {
		t.Fatal("old metadata cache keys could still supply unoriented labels")
	}
}
