package normalizer

import (
	"context"
	"fmt"
	"maps"
	"mobility_processor/internal/gtfs/parser"
	"mobility_processor/internal/haversine"
	"sort"
	"strconv"
)

type segment struct {
	Line        int64 `json:"operational_line_id"`
	CL          int64 `json:"operational_cl"`
	SL          int   `json:"operational_sl"`
	Start       int   `json:"source_start_sequence"`
	End         int   `json:"source_end_sequence"`
	FirstVertex int   `json:"geometry_start_anchor"`
	LastVertex  int   `json:"geometry_end_anchor"`
}
type rule struct {
	Parent   int64     `json:"parent_pattern_id"`
	Route    string    `json:"source_route_id"`
	Trip     string    `json:"source_trip_id"`
	Shape    string    `json:"source_shape_id"`
	Evidence string    `json:"evidence_reference"`
	Segments []segment `json:"segments"`
}
type config struct {
	Experimental bool   `json:"experimental"`
	Feed         int64  `json:"source_feed_version_id"`
	Checksum     string `json:"source_checksum_sha256"`
	Rules        []rule `json:"rules"`
}
type derivation struct {
	segment
	Code              string  `json:"derived_pattern_code"`
	Index             int     `json:"segment_index"`
	Trip              string  `json:"derived_trip_id"`
	Shape             string  `json:"derived_shape_id"`
	Origin            string  `json:"origin_stop_id"`
	Destination       string  `json:"destination_stop_id"`
	Length            float64 `json:"length_m"`
	Sequences         []int   `json:"original_sequences_in_local_order"`
	Offset            int     `json:"frequency_offset_seconds"`
	ParentFingerprint string  `json:"source_pattern_fingerprint"`
	Parent            int64   `json:"parent_pattern_id"`
	SourceTrip        string  `json:"source_trip_id"`
	SourceShape       string  `json:"source_shape_id"`
	Evidence          string  `json:"evidence_reference"`
}
type edits struct {
	rows    map[string][]parser.Raw
	removed map[string]bool
	derived []derivation
}

func bounds[T any](items []T, first, last int, sequence func(T) int) ([]T, error) {
	i := sort.Search(len(items), func(i int) bool { return sequence(items[i]) >= first })
	j := sort.Search(len(items), func(i int) bool { return sequence(items[i]) >= last })
	if i >= j || j >= len(items) || sequence(items[i]) != first || sequence(items[j]) != last {
		return nil, fmt.Errorf("invalid inclusive bounds %d..%d", first, last)
	}
	return items[i : j+1], nil
}

func plan(ctx context.Context, p *parser.PreparedFeed, c config) (*edits, error) {
	if !c.Experimental || c.Feed <= 0 || c.Checksum != p.Checksum || len(c.Rules) == 0 {
		return nil, fmt.Errorf("experimental configuration and matching source checksum required")
	}
	e := &edits{rows: map[string][]parser.Raw{}, removed: map[string]bool{}}
	shapes := map[string][]parser.ShapePoint{}
	stops := map[string][]parser.StopTime{}
	parents := map[int64]bool{}
	for _, r := range c.Rules {
		t, ok := p.Index.Trips[r.Trip]
		if !ok || t.GTFSRouteID != r.Route || r.Shape == "" || t.ShapeID != r.Shape || parents[r.Parent] || r.Parent <= 0 || e.removed[r.Trip] || r.Evidence == "" || len(r.Segments) < 2 {
			return nil, fmt.Errorf("invalid or repeated source for trip %q", r.Trip)
		}
		parents[r.Parent] = true
		e.removed[r.Trip] = true
		shapes[r.Shape] = nil
	}
	if err := p.Groups(ctx, "shapes.txt", func(d *parser.Dataset) error {
		id := d.Shapes[0].ShapeID
		if _, ok := shapes[id]; ok {
			shapes[id] = d.Shapes
		}
		return nil
	}); err != nil {
		return nil, err
	}
	siblings := map[string][]string{}
	if err := p.Groups(ctx, "stop_times.txt", func(d *parser.Dataset) error {
		id := d.StopTimes[0].GTFSTripID
		if _, selectedShape := shapes[p.Index.Trips[id].ShapeID]; selectedShape {
			fp := parser.PatternFingerprint(p.Index.Trips[id], d.StopTimes)
			siblings[fp] = append(siblings[fp], id)
			stops[id] = d.StopTimes
		}
		return nil
	}); err != nil {
		return nil, err
	}
	// The importer's fingerprint excludes trip times and service. Split every
	// sibling timetable so the original operational movement is not duplicated.
	var expanded []rule
	claimed := map[string]bool{}
	for _, r := range c.Rules {
		fp := parser.PatternFingerprint(p.Index.Trips[r.Trip], stops[r.Trip])
		if claimed[fp] || len(siblings[fp]) == 0 {
			return nil, fmt.Errorf("missing or multiply configured source pattern %d", r.Parent)
		}
		claimed[fp] = true
		for _, tripID := range siblings[fp] {
			copyRule := r
			copyRule.Trip = tripID
			expanded = append(expanded, copyRule)
			e.removed[tripID] = true
		}
	}
	generatedShapes := map[string]bool{}
	for _, r := range expanded {
		t := p.Index.Trips[r.Trip]
		ss, vs := stops[r.Trip], shapes[r.Shape]
		fp := parser.PatternFingerprint(t, ss)
		if len(ss) < 2 || len(vs) < 2 {
			return nil, fmt.Errorf("trip %s requires occurrences and ordered geometry", r.Trip)
		}
		start, vertex := ss[0].StopSequence, vs[0].Sequence
		for i, s := range r.Segments {
			if s.Line <= 0 || s.CL <= 0 || s.SL <= 0 || s.Start != start || s.FirstVertex != vertex {
				return nil, fmt.Errorf("invalid identity or discontinuous partition for %s segment %d", r.Trip, i+1)
			}
			occ, err := bounds(ss, s.Start, s.End, func(x parser.StopTime) int { return x.StopSequence })
			if err != nil {
				return nil, err
			}
			path, err := bounds(vs, s.FirstVertex, s.LastVertex, func(x parser.ShapePoint) int { return x.Sequence })
			if err != nil {
				return nil, err
			}
			code := fmt.Sprintf("%d.%d", r.Parent, i+1)
			id := fmt.Sprintf("ope39-%d-%s-%s", c.Feed, c.Checksum, code)
			tripID := id + ":" + r.Trip
			if _, exists := p.Index.Trips[tripID]; exists || p.ShapeIDs[id] {
				return nil, fmt.Errorf("derived ID collision: %s", id)
			}
			d := derivation{segment: s, Code: code, Index: i + 1, Trip: tripID, Shape: id, Origin: occ[0].GTFSStopID, Destination: occ[len(occ)-1].GTFSStopID, ParentFingerprint: fp, Parent: r.Parent, SourceTrip: r.Trip, SourceShape: r.Shape, Evidence: r.Evidence}
			if occ[0].DepartureSeconds == nil || ss[0].DepartureSeconds == nil || occ[len(occ)-1].ArrivalSeconds == nil {
				return nil, fmt.Errorf("untimed boundary in %s", r.Trip)
			}
			d.Offset = *occ[0].DepartureSeconds - *ss[0].DepartureSeconds
			trip := maps.Clone(t.Raw)
			trip["trip_id"] = tripID
			trip["shape_id"] = id
			trip["trip_headsign"] = "" // A split does not establish an advertised headsign.
			e.rows["trips.txt"] = append(e.rows["trips.txt"], trip)
			for j, v := range path {
				row := maps.Clone(v.Raw)
				row["shape_id"] = id
				row["shape_pt_sequence"] = strconv.Itoa(j + 1)
				if j > 0 {
					prev := path[j-1]
					d.Length += 1000 * haversine.DistanceKm(prev.Lat, prev.Lng, v.Lat, v.Lng)
				}
				if err := rebase(row, v.DistanceTraveled, path[0].DistanceTraveled); err != nil {
					return nil, err
				}
				if !generatedShapes[id] {
					e.rows["shapes.txt"] = append(e.rows["shapes.txt"], row)
				}
			}
			generatedShapes[id] = true
			if d.Length <= 0 {
				return nil, fmt.Errorf("empty geometric segment %s", code)
			}
			for j, v := range occ {
				row := maps.Clone(v.Raw)
				row["trip_id"] = tripID
				row["stop_sequence"] = strconv.Itoa(j + 1)
				if err := rebase(row, v.Distance, path[0].DistanceTraveled); err != nil {
					return nil, err
				}
				if v.Distance != nil && path[len(path)-1].DistanceTraveled != nil && *v.Distance > *path[len(path)-1].DistanceTraveled {
					return nil, fmt.Errorf("stop distance outside selected shape")
				}
				d.Sequences = append(d.Sequences, v.StopSequence)
				e.rows["stop_times.txt"] = append(e.rows["stop_times.txt"], row)
			}
			e.derived = append(e.derived, d)
			start, vertex = s.End, s.LastVertex
		}
		if start != ss[len(ss)-1].StopSequence || vertex != vs[len(vs)-1].Sequence {
			return nil, fmt.Errorf("incomplete partition for %s", r.Trip)
		}
	}
	byTrip := map[string][]derivation{}
	for _, d := range e.derived {
		byTrip[d.SourceTrip] = append(byTrip[d.SourceTrip], d)
	}
	err := p.Rows(ctx, "frequencies.txt", func(raw parser.Raw) error {
		for _, d := range byTrip[raw["trip_id"]] {
			row := maps.Clone(raw)
			row["trip_id"] = d.Trip
			for _, k := range []string{"start_time", "end_time"} {
				n, err := parser.ServiceSeconds(raw[k])
				if err != nil || n == nil {
					return fmt.Errorf("invalid frequency %s", k)
				}
				v := *n + d.Offset
				row[k] = fmt.Sprintf("%02d:%02d:%02d", v/3600, v/60%60, v%60)
			}
			e.rows["frequencies.txt"] = append(e.rows["frequencies.txt"], row)
		}
		return nil
	})
	return e, err
}

func rebase(row parser.Raw, value, base *float64) error {
	if value == nil {
		return nil
	}
	if base == nil || *value < *base {
		return fmt.Errorf("source distance has no compatible shape anchor")
	}
	row["shape_dist_traveled"] = strconv.FormatFloat(*value-*base, 'f', -1, 64)
	return nil
}

type Config = config
type Rule = rule
type Segment = segment

// Plan validates the configured partition against every sibling trip.
func Plan(ctx context.Context, p *parser.PreparedFeed, c Config) (*edits, error) {
	return plan(ctx, p, c)
}

func OrderedBounds[T any](items []T, first, last int, sequence func(T) int) ([]T, error) {
	return bounds(items, first, last, sequence)
}
