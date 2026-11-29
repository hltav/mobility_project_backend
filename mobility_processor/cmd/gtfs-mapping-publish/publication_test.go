package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPublicationApprovalBindsFilterAndLimit(t *testing.T) {
	p := plan{Database: "fixture", Feed: 1, Batch: []decision{}}
	// The deployed pilot manifest used this JSON layout before selection existed.
	legacy := sha256.Sum256([]byte(`{"database":"fixture","feed_version_id":1,"evidence_sha256":null,"batch":[]}`))
	if digest(p) != fmt.Sprintf("%x", legacy) {
		t.Fatal("legacy manifest digest changed")
	}
	ids := map[int64]bool{17: true, 18: true}
	p.Selection = selectionFor(ids, 100)
	approved := digest(p)
	p.Selection = selectionFor(map[int64]bool{18: true, 17: true}, 100)
	if digest(p) != approved {
		t.Fatal("equivalent filter produced a different plan")
	}
	for _, changed := range []*selection{selectionFor(ids, 99), selectionFor(nil, 100), selectionFor(map[int64]bool{17: true}, 100)} {
		p.Selection = changed
		if digest(p) == approved {
			t.Fatal("different limit or filter accepted the same approval")
		}
	}
}

func TestPublicationEvidenceRequiresTwoVehicles(t *testing.T) {
	const left = `{"line_id":17,"cl":831,"sl":1,"code":"1016-10","feed_version_id":1,"provider":"sptrans","reciprocity":"reciproca","reciprocal_line_id":18,"proposed_pattern":{"route_id":5,"pattern_id":5,"gtfs_direction_id":1},"candidates":[{"route_id":5,"pattern_id":6,"gtfs_direction_id":0,"opposite_match":true}]}`
	const right = `{"line_id":18,"cl":33599,"sl":2,"code":"1016-10","feed_version_id":1,"provider":"sptrans","reciprocity":"reciproca","reciprocal_line_id":17,"proposed_pattern":{"route_id":5,"pattern_id":6,"gtfs_direction_id":0},"candidates":[{"route_id":5,"pattern_id":5,"gtfs_direction_id":1,"opposite_match":true}]}`
	var a, b textRow
	if err := json.Unmarshal([]byte(left), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(right), &b); err != nil {
		t.Fatal(err)
	}
	g := geoRow{candidate: candidate{identity: a.identity, pattern: *a.Proposed}, Feed: 1, Active: 1,
		Ready: "ready", Status: "ready_for_gps_validation", Structure: true, Geometry: true, Stops: true}
	line := &temporalRow{Status: "favorable"}
	line.Evidence.Windows = map[string]int{"favorable": 40}
	e := &temporalEvidence{line: line, vehicles: map[string]bool{"001": true}}
	if got := evidenceDecision(a, b, g, e, 1).Status; got != "fewer_than_two_favorable_vehicles" {
		t.Fatal(got)
	}
	e.vehicles["002"] = true
	if got := evidenceDecision(a, b, g, e, 1).Status; got != "eligible_in_evidence" {
		t.Fatal(got)
	}
	e.contradictory = true
	if got := evidenceDecision(a, b, g, e, 1).Status; got != "contradictory_temporal_evidence" {
		t.Fatal(got)
	}
	g.Confirmed = true
	if got := evidenceDecision(a, b, g, e, 1).Status; got != "already_confirmed_in_evidence" {
		t.Fatal(got)
	}
}

func TestPublicationManifestRejectsUnrelatedRows(t *testing.T) {
	direction := 0
	p := plan{Database: "fixture", Feed: 1, Evidence: map[string]string{"fixture": "hash"}, Batch: []decision{{
		candidate: candidate{identity: identity{Line: 17}, pattern: pattern{Route: 5, Pattern: 5, Direction: &direction}},
		Status:    "eligible",
	}}}
	m := manifest{Version: 1, RunID: "0123456789abcdef0123456789abcdef", Plan: p, PlanSHA: digest(p),
		Rows: []insertedRow{{ID: 71, Snapshot: json.RawMessage(`{"id":71,"line_id":17,"feed_version_id":1,"route_id":5,"pattern_id":5,"gtfs_direction_id":0,"status":"confirmed","matching_method":"ope39_text_geo_gps_review_v1:0123456789abcdef0123456789abcdef"}`)}}}
	path := filepath.Join(t.TempDir(), "rollback.json")
	if err := saveManifest(path, m); err != nil {
		t.Fatal(err)
	}
	if _, err := readManifest(path); err != nil {
		t.Fatal(err)
	}
	if err := saveManifest(path, m); !os.IsExist(err) {
		t.Fatalf("expected exclusive manifest creation, got %v", err)
	}
	m.Rows[0].ID = 72
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = readManifest(path); err == nil {
		t.Fatal("unrelated mapping unexpectedly qualified for rollback")
	}
}
