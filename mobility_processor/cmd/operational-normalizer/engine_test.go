package main

import "testing"

func TestSharedPatternRequiresEvidence(t *testing.T) {
	j := journey{Closed: true, Origin: "A", Stops: []occurrence{{1, "A"}, {2, "B"}, {3, "A"}}}
	a := assessment{CL: 100, SL: 1, Expected: "Alpha", Candidates: []target{{Pattern: 9}}}
	b := a
	b.CL = 200
	b.SL = 2
	b.Expected = "Beta"
	if !sharedEvidence([]assessment{a, b}, j) {
		t.Fatal("shared circuit missed")
	}
	b.Candidates = []target{{Pattern: 10}}
	if sharedEvidence([]assessment{a, b}, j) {
		t.Fatal("independent patterns treated as shared")
	}
}
