package main

import (
	"context"
	"encoding/json"
	"fmt"
	"mobility_processor/internal/gtfs/parser"
	"os"
	"sort"
)

type target struct {
	Route     int64  `json:"route_id"`
	Pattern   int64  `json:"pattern_id"`
	Direction *int   `json:"gtfs_direction_id"`
	Headsign  string `json:"gtfs_headsign"`
}
type assessment struct {
	Feed        int64    `json:"feed_version_id"`
	Line        int64    `json:"line_id"`
	CL          int64    `json:"cl"`
	SL          int      `json:"sl"`
	Code        string   `json:"code"`
	Expected    string   `json:"expected_headsign"`
	Opposite    string   `json:"opposite_headsign"`
	Candidates  []target `json:"candidates"`
	Reciprocity string   `json:"reciprocity"`
	Evidence    string   `json:"category"`
}
type mapping struct {
	Feed    int64  `json:"feed_version_id"`
	Line    int64  `json:"line_id"`
	Pattern int64  `json:"pattern_id"`
	Route   int64  `json:"route_id"`
	Status  string `json:"status"`
}
type occurrence struct {
	Sequence int    `json:"sequence"`
	Stop     string `json:"stop_id"`
}
type journey struct {
	Trip        string       `json:"trip_id"`
	Route       string       `json:"gtfs_route_id"`
	Shape       string       `json:"gtfs_shape_id"`
	Fingerprint string       `json:"pattern_fingerprint"`
	Stops       []occurrence `json:"occurrences"`
	Origin      string       `json:"origin_stop_id"`
	Destination string       `json:"destination_stop_id"`
	Closed      bool         `json:"closed"`
}
type classification struct {
	assessment
	PublicationEvidence string    `json:"publication_evidence,omitempty"`
	TripCount           int       `json:"trip_count"`
	Class               string    `json:"classification"`
	Trips               []journey `json:"trips"`
	Patterns            int       `json:"pattern_count"`
	Mappings            []mapping `json:"confirmed_mappings"`
}

func loadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
func classify(ctx context.Context, p *parser.PreparedFeed, catalog, confirmed string) ([]classification, error) {
	var shadow struct {
		Assessments []assessment `json:"assessments"`
	}
	if err := loadJSON(catalog, &shadow); err != nil {
		return nil, err
	}
	if len(shadow.Assessments) == 0 {
		return nil, fmt.Errorf("empty operational catalog")
	}
	feed := shadow.Assessments[0].Feed
	var bindings []mapping
	if err := loadJSON(confirmed, &bindings); err != nil {
		return nil, err
	}
	if bindings == nil {
		return nil, fmt.Errorf("expected confirmed mapping array")
	}
	perLine := map[int64][]mapping{}
	for _, m := range bindings {
		if m.Status != "confirmed" || m.Line <= 0 || m.Feed != feed {
			return nil, fmt.Errorf("invalid confirmed mapping snapshot")
		}
		perLine[m.Line] = append(perLine[m.Line], m)
	}
	codes := map[string]string{}
	for _, r := range p.Metadata.Routes {
		codes[r.GTFSRouteID] = r.ShortName
	}
	trips := map[string][]journey{}
	patterns := map[string]map[string]bool{}
	err := p.Groups(ctx, "stop_times.txt", func(g *parser.Dataset) error {
		ss := g.StopTimes
		t := p.Index.Trips[ss[0].GTFSTripID]
		code := codes[t.GTFSRouteID]
		j := journey{Trip: t.GTFSTripID, Route: t.GTFSRouteID, Shape: t.ShapeID, Fingerprint: parser.PatternFingerprint(t, ss), Origin: ss[0].GTFSStopID, Destination: ss[len(ss)-1].GTFSStopID}
		j.Closed = j.Origin == j.Destination
		for _, s := range ss {
			j.Stops = append(j.Stops, occurrence{s.StopSequence, s.GTFSStopID})
		}
		trips[code] = append(trips[code], j)
		if patterns[code] == nil {
			patterns[code] = map[string]bool{}
		}
		patterns[code][j.Fingerprint] = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	groups := map[string][]assessment{}
	seen := map[int64]bool{}
	for _, a := range shadow.Assessments {
		if a.Feed != feed || feed <= 0 || a.Line <= 0 || a.CL <= 0 || a.Code == "" || seen[a.Line] {
			return nil, fmt.Errorf("invalid or duplicate catalog identity")
		}
		seen[a.Line] = true
		groups[a.Code] = append(groups[a.Code], a)
	}
	for line := range perLine {
		if !seen[line] {
			return nil, fmt.Errorf("mapped line %d missing from catalog", line)
		}
	}
	var out []classification
	for _, a := range shadow.Assessments {
		js := trips[a.Code]
		n := len(patterns[a.Code])
		cl := "ambiguous_operational_structure"
		switch {
		case len(perLine[a.Line]) > 0:
			cl = "existing_confirmed_mapping"
		case n == 0 && len(a.Candidates) == 0:
			cl = "no_gtfs_candidate"
		case n == 1 && len(groups[a.Code]) == 1 && len(a.Candidates) == 1 && a.Candidates[0].Pattern > 0:
			cl = "conventional_matching"
		case n >= 2 && a.Reciprocity == "reciproca":
			cl = "independent_pattern_pending_validation"
		case n == 1 && js[0].Closed && sharedEvidence(groups[a.Code], js[0]):
			cl = "shared_pattern_segmentation_candidate"
		}
		out = append(out, classification{assessment: a, Class: cl, Trips: js, Patterns: n, TripCount: len(js), Mappings: perLine[a.Line]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out, nil
}
func sharedEvidence(group []assessment, j journey) bool {
	if len(group) < 2 || len(j.Stops) < 3 {
		return false
	}
	var interior bool
	for _, s := range j.Stops[1 : len(j.Stops)-1] {
		if s.Stop != j.Origin {
			interior = true
			break
		}
	}
	destinations := map[string]bool{}
	cls := map[int64]bool{}
	dirs := map[int]bool{}
	for _, a := range group {
		if len(a.Candidates) != 1 || a.Candidates[0].Pattern <= 0 || a.Candidates[0].Pattern != group[0].Candidates[0].Pattern {
			return false
		}
		if a.Expected != "" {
			destinations[a.Expected] = true
		}
		cls[a.CL] = true
		dirs[a.SL] = true
	}
	return interior && len(cls) > 1 && len(dirs) > 1 && len(destinations) > 1
}
func checkCatalog(c config, lines []classification, p *parser.PreparedFeed) error {
	byID := map[int64]classification{}
	protected := map[int64]bool{}
	protectedRoutes := map[int64]bool{}
	for _, a := range lines {
		byID[a.Line] = a
		for _, m := range a.Mappings {
			if m.Pattern == 0 {
				protectedRoutes[m.Route] = true
			} else {
				protected[m.Pattern] = true
			}
		}
	}
	for _, r := range c.Rules {
		t, ok := p.Index.Trips[r.Trip]
		if !ok || protected[r.Parent] {
			return fmt.Errorf("missing trip or protected parent %d", r.Parent)
		}
		for _, s := range r.Segments {
			a, ok := byID[s.Line]
			if !ok || a.Feed != c.Feed || a.CL != s.CL || a.SL != s.SL || len(a.Mappings) != 0 {
				return fmt.Errorf("unknown, mismatched or protected operational line %d", s.Line)
			}
			tripFound := false
			for _, j := range a.Trips {
				if j.Trip == r.Trip && j.Shape == r.Shape && j.Route == r.Route {
					tripFound = true
				}
			}
			matchedLabels := 0
			candidate := false
			for _, v := range a.Candidates {
				if v.Headsign == t.Headsign && ((v.Direction == nil && t.DirectionID == nil) || (v.Direction != nil && t.DirectionID != nil && *v.Direction == *t.DirectionID)) {
					matchedLabels++
					candidate = candidate || (v.Pattern == r.Parent && !protectedRoutes[v.Route])
				}
			}
			if !tripFound || !candidate || matchedLabels != 1 {
				return fmt.Errorf("catalog/GTFS mismatch for line %d", s.Line)
			}
		}
	}
	return nil
}

// Publication decisions are historical evidence only. They never authorize a split.
func attachDecisions(path string, lines []classification) error {
	var report struct {
		Plan struct {
			Feed int64 `json:"feed_version_id"`
		} `json:"plan"`
		Decisions []struct {
			Line   int64  `json:"line_id"`
			CL     int64  `json:"cl"`
			SL     int    `json:"sl"`
			Status string `json:"status"`
		} `json:"decisions"`
	}
	if err := loadJSON(path, &report); err != nil {
		return err
	}
	indices := map[int64]int{}
	for i, a := range lines {
		indices[a.Line] = i
	}
	for _, d := range report.Decisions {
		i, ok := indices[d.Line]
		if !ok || lines[i].Feed != report.Plan.Feed || lines[i].CL != d.CL || lines[i].SL != d.SL {
			return fmt.Errorf("publication evidence identity mismatch for %d", d.Line)
		}
		lines[i].PublicationEvidence = d.Status
	}
	return nil
}
