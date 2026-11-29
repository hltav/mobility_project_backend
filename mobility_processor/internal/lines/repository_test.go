package lines

import (
	"mobility_processor/internal/sptrans"
	"testing"
)

func TestFromSPTransDoesNotMergeCodesOrDirections(t *testing.T) {
	a := FromSPTrans(sptrans.RawLine{CL: 999, LT: "0008", TL: 21, SL: 2, TP: "Principal", TS: "Secondary"})
	if a.Code != "0008-21" || a.SptransID != 999 || a.Origin != "Principal" || a.Destination != "Secondary" {
		t.Fatal(a)
	}
}

func TestNearbyLineKeepsLegacyTPPointOutOfOppositeOrigin(t *testing.T) {
	tp, ts := "METRÔ BRESSER", "JD. ITÁPOLIS"
	line := NearbyLine{TP: &tp, TS: &ts, LegacyTPLat: -23.5, LegacyTPLng: -46.6, DistanceKm: 1.25}
	line.present("legacy", 2)
	if line.Name != "METRÔ BRESSER - JD. ITÁPOLIS" || line.OriginLat == nil || *line.OriginLat != -23.5 {
		t.Fatalf("unexpected SL 2 presentation: %+v", line)
	}
	line.present("legacy", 1)
	if line.Name != "JD. ITÁPOLIS - METRÔ BRESSER" || line.OriginLat != nil || line.OriginLng != nil ||
		line.DistanceReference != "legacy_tp" || line.DistanceKm != 1.25 || line.LegacyTPLat != -23.5 {
		t.Fatalf("SL 1 mislabeled proximity coordinates: %+v", line)
	}
}
