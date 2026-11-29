package gpsvalidation

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestTemporalEvidence(t *testing.T) {
	longitudes := []float64{0.003, 0.004, 0.005}
	start := time.Date(2026, 11, 28, 0, 18, 0, 0, time.UTC)
	track := Track{CL: 1, Prefix: "00017"}
	for i, lon := range longitudes {
		at := start.Add(time.Duration(i) * 30 * time.Second)
		track.Samples = append(track.Samples, Sample{At: at, Raw: at.Format(time.RFC3339), Point: Point{0, lon}, Epoch: 1})
	}
	a, b := Candidate{Pattern: 1}, Candidate{Pattern: 2, Opposite: true}
	target := Target{Proposed: a, Candidates: []Candidate{a, b}}
	forward := NewPath([]Point{{0, 0}, {0, 0.01}})
	reverse := NewPath([]Point{{0, 0.01}, {0, 0}})
	ambiguous := NewPath([]Point{{0, 0}, {0, 0.01}, {0, 0}})
	for _, tc := range []struct {
		name   string
		edit   func(*Track)
		first  Path
		second Path
		want   string
		reason string
	}{
		{"forward on overlapping opposite shapes", nil, forward, reverse, Favorable, ""},
		{"reverse on proposed and forward on opposite", nil, reverse, forward, Contradictory, ""},
		{"stationary", func(s *Track) { s.Samples[1].Point = s.Samples[0].Point; s.Samples[2].Point = s.Samples[0].Point }, forward, reverse, Inconclusive, "insufficient_gps_displacement"},
		{"isolated", func(s *Track) { s.Samples = s.Samples[:1] }, forward, reverse, Inconclusive, "insufficient_valid_observations"},
		{"jump", func(s *Track) { s.Samples[1].Lng = 0.5 }, forward, reverse, Inconclusive, "implausible_gps_jump"},
		{"possible return", func(s *Track) { s.Samples[2].Lng = 0.0095; s.Samples[1].Lng = 0.006 }, reverse, forward, Inconclusive, "possible_terminal_return"},
		{"ambiguous", nil, ambiguous, reverse, Inconclusive, "ambiguous_projection"},
		{"equally plausible", nil, forward, forward, Inconclusive, "multiple_plausible_candidates"},
		{"empty", func(s *Track) { s.Samples = nil }, forward, reverse, NoObservations, ""},
		{"off all paths", func(s *Track) {
			for i := range s.Samples {
				s.Samples[i].Lat = 0.5
			}
		}, forward, reverse, Inconclusive, "no_discriminating_progression"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := track
			s.Samples = append([]Sample(nil), track.Samples...)
			if tc.edit != nil {
				tc.edit(&s)
			}
			r := Evaluate(target, s, map[int64]Path{1: tc.first, 2: tc.second}, DefaultOptions())
			if r.Classification != tc.want || (tc.reason != "" && r.Reasons[tc.reason] == 0) {
				t.Fatalf("got %+v, want %s/%s", r, tc.want, tc.reason)
			}
		})
	}
}

func TestReadTracksExcludesEntireConflictAndSplitsCL(t *testing.T) {
	feed := int64(1)
	targets := map[int64]Target{915: {CL: 915, Line: 1, SL: 1, Code: "A", Proposed: Candidate{Route: 10, Pattern: 11}}}
	at := time.Date(2026, 11, 28, 0, 18, 31, 0, time.UTC)
	const prefix = "36175"
	makeRow := func(cl int64, when time.Time, lat float64, status string) gpsRow {
		lng := -46.7
		return gpsRow{Type: "observation", Feed: feed, Run: "example", CL: cl, Line: 1,
			SL: 1, ObservedSL: 1, Code: "A", ObservedCode: "A", Route: 10, Pattern: 11,
			Prefix: prefix, Timestamp: when.Format(time.RFC3339), Received: when.Add(time.Second),
			Lat: &lat, Lng: &lng, Status: status}
	}
	stale := makeRow(915, at.Add(40*time.Second), -23, "valid")
	stale.Received = stale.Received.Add(121 * time.Second)
	var data strings.Builder
	enc := json.NewEncoder(&data)
	for _, row := range []gpsRow{
		{Type: "run", Feed: feed, Run: "example"},
		makeRow(915, at, -23, "valid"),
		makeRow(915, at, -23.001, "invalid"),
		makeRow(915, at.Add(-20*time.Second), -23, "valid"),
		makeRow(915, at.Add(-20*time.Second), -23, "duplicate"),
		makeRow(914, at.Add(-10*time.Second), -23, "valid"),
		makeRow(915, at.Add(10*time.Second), -23, "valid"),
		stale,
	} {
		if err := enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	tracks, err := ReadTracks(strings.NewReader(data.String()), feed, targets, DefaultOptions().MaxAge)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("got %+v, %v", tracks, err)
	}
	got := tracks[0]
	if len(got.Samples) != 2 || got.Excluded["conflicting_coordinates"] != 2 ||
		got.Excluded["duplicate"] != 1 || got.Excluded["stale_gps"] != 1 ||
		got.Samples[0].Epoch == got.Samples[1].Epoch {
		t.Fatalf("unexpected track: %+v", got)
	}
}
