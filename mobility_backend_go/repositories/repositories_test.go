package repositories

import (
	"encoding/json"
	"math"
	"testing"
)

func TestOperationalStopExcludesSharedCodesAndSequences(t *testing.T) {
	codes := uniquePatternCodes([]confirmedPatternRow{
		{PatternSequence: 1, GTFSStopID: "A", CP: 11, Codes: 1, Occurrences: 1},
		{PatternSequence: 2, GTFSStopID: "B", CP: 12, Codes: 1, Occurrences: 2},
		{PatternSequence: 3, GTFSStopID: "C", CP: 13, Codes: 2, Occurrences: 1},
	})
	if len(codes) != 1 || codes[1] != (PatternCode{StopID: "A", CP: 11}) {
		t.Fatalf("confirmed codes = %#v", codes)
	}
}

func TestVehicleProgressEmptyBatchDoesNotUseDatabase(t *testing.T) {
	for _, preview := range []bool{false, true} {
		for _, batch := range []struct {
			patterns     []ProjectionPattern
			observations []ProjectionObservation
		}{
			{patterns: []ProjectionPattern{{PatternID: 1}}},
			{observations: []ProjectionObservation{{N: 1}}},
		} {
			rows, err := (VehicleProgress{}).Project(t.Context(), batch.patterns, batch.observations, preview)
			if err != nil || rows == nil || len(rows) != 0 {
				t.Fatalf("empty projection (preview=%t) = %v, %v", preview, rows, err)
			}
		}
	}
}

func TestStopReferenceCandidateRequiresExplicitRadiusAndPreservesReviewPrecedence(t *testing.T) {
	for _, radius := range []float64{math.NaN(), math.Inf(1), 0, 201} {
		if _, err := (StopReferenceCandidate{}).Candidates(t.Context(), 1, 2, 3, radius); err == nil {
			t.Fatalf("accepted radius %v", radius)
		}
	}
	review := classifyCandidate(candidateEvidence{
		CanonicalStopID: new(int64(1)), ExistingCanonicalStopID: new(int64(1)),
		ExistingReferenceStatus: new("confirmed"), ExistingProviderMatches: true, EligibleCount: 2,
	})
	if review.Status != "confirmed" || review.Reason != "existing_confirmed_source_reference" {
		t.Fatalf("review = %#v", review)
	}
}

func TestJourneyPatternPreservesPublishedIncumbentAndEmptyStops(t *testing.T) {
	mappings := selectProgressMappings([]ProgressMapping{
		{MappingID: 1, PublishedCount: 1, WasPublished: false},
		{MappingID: 2, PublishedCount: 1, WasPublished: true},
	})
	if len(mappings) != 1 || mappings[0].MappingID != 2 || !mappings[0].OperationallyEligible {
		t.Fatalf("mappings = %#v", mappings)
	}
	pattern, err := formatPattern(journeyPatternRow{
		PatternID: 3, Stops: json.RawMessage(`[]`),
		GeoJSON: new(`{"type":"LineString","coordinates":[[0,0],[1,1]],"bbox":[0,0,1,1]}`),
	}, "preview", true)
	if err != nil {
		t.Fatal(err)
	}
	if pattern["variant_id"] != int64(3) || string(pattern["bbox"].(json.RawMessage)) != "[0,0,1,1]" ||
		len(pattern["stops"].([]json.RawMessage)) != 0 || pattern["stops"].([]json.RawMessage) == nil ||
		pattern["origin"].(json.RawMessage) != nil || pattern["geometry"].(map[string]json.RawMessage)["bbox"] != nil {
		t.Fatalf("official pattern = %#v", pattern)
	}
}
