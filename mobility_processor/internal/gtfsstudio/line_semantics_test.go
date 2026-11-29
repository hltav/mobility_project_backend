package gtfsstudio

import (
	"encoding/json"
	"testing"
)

func TestCatalogUsesOrientedSourceLabels(t *testing.T) {
	// Raw labels and identities from docs/evidence/ope38-batch30-after-stops
	// (9.json, 10.json, 13.json and 14.json).
	input := []byte(`{"lines":[
		{"id":13,"cl":2609,"sl":1,"code":"1014-10","tp":"MORRO DOCE","ts":"CPTM PERUS","is_circular":true},
		{"id":14,"cl":35377,"sl":2,"code":"1014-10","tp":"MORRO DOCE","ts":"CPTM PERUS","is_circular":true},
		{"id":10,"cl":2486,"sl":1,"code":"1012-10","tp":"JD. MONTE BELO","ts":"TERM. JD. BRITANIA","is_circular":true},
		{"id":9,"cl":35254,"sl":2,"code":"1012-10","tp":"JD. MONTE BELO","ts":"TERM. JD. BRITANIA","is_circular":true}
	], "patterns":[{"pattern_id":3,"gtfs_headsign":"Morro Doce","first_stop":{"name":"Pça. Inácia Dias, 5"},"last_stop":{"name":"Pça. Inácia Dias, 5"}}]}`)
	got, err := catalogWithLineSemantics(input)
	if err != nil {
		t.Fatal(err)
	}
	var lines []lineSemantics
	if err = json.Unmarshal(got["lines"], &lines); err != nil {
		t.Fatal(err)
	}
	want := []struct {
		id                          int64
		tp, ts, origin, destination string
	}{
		{13, "MORRO DOCE", "CPTM PERUS", "CPTM PERUS", "MORRO DOCE"},
		{14, "MORRO DOCE", "CPTM PERUS", "MORRO DOCE", "CPTM PERUS"},
		{10, "JD. MONTE BELO", "TERM. JD. BRITANIA", "TERM. JD. BRITANIA", "JD. MONTE BELO"},
		{9, "JD. MONTE BELO", "TERM. JD. BRITANIA", "JD. MONTE BELO", "TERM. JD. BRITANIA"},
	}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d", len(lines), len(want))
	}
	for i, l := range lines {
		w := want[i]
		if l.ID != w.id || l.TP == nil || l.TS == nil || *l.TP != w.tp || *l.TS != w.ts ||
			l.ExpectedOrigin == nil || l.ExpectedDestination == nil || l.Description == nil ||
			*l.ExpectedOrigin != w.origin || *l.ExpectedDestination != w.destination ||
			*l.Description != w.origin+" — "+w.destination ||
			l.Origin == nil || l.Destination == nil || *l.Origin != w.origin || *l.Destination != w.destination ||
			l.Status != "expected" || l.Provenance != "sptrans_tp_ts_sl_admin_preview_v1" ||
			l.Circular == nil || !*l.Circular {
			t.Fatalf("incorrect source semantics for line %d: %+v", w.id, l)
		}
	}
	var original map[string]json.RawMessage
	if err = json.Unmarshal(input, &original); err != nil {
		t.Fatal(err)
	}
	if string(got["patterns"]) != string(original["patterns"]) {
		t.Fatal("orienting the line changed the GTFS pattern")
	}
}

func TestLineSemanticsHandlesIncompleteAndUnknownSourceLabels(t *testing.T) {
	for _, tc := range []struct {
		input, status, origin, destination, description string
	}{
		{`{"sl":2,"tp":"  Terminal  ","ts":" "}`, "missing_labels", "Terminal", "", ""},
		{`{"sl":1,"tp":null,"ts":"Base"}`, "missing_labels", "Base", "", ""},
		{`{"sl":1,"tp":"Terminal Central","ts":" terminal  central ","is_circular":true}`, "coincident_labels", "terminal  central", "Terminal Central", "terminal  central — Terminal Central"},
		{`{"sl":null,"tp":"A","ts":"B"}`, "unknown_direction", "", "", ""},
		{`{"sl":7,"tp":"A","ts":"B"}`, "unknown_direction", "", "", ""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var source lineIdentity
			if err := json.Unmarshal([]byte(tc.input), &source); err != nil {
				t.Fatal(err)
			}
			got := source.semantics()
			value := func(label *string) string {
				if label == nil {
					return ""
				}
				if *label == "" {
					t.Fatal("expected null for absent label")
				}
				return *label
			}
			if got.Status != tc.status || value(got.ExpectedOrigin) != tc.origin ||
				value(got.ExpectedDestination) != tc.destination || value(got.Description) != tc.description {
				t.Fatalf("unexpected semantics: %+v", got)
			}
			if got.TP != source.TP || got.TS != source.TS {
				t.Fatal("raw labels were changed")
			}
		})
	}
}
