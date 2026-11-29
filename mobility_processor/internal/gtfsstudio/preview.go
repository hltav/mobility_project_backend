package gtfsstudio

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"

	"mobility_processor/internal/haversine"
	"mobility_processor/internal/normalizer"
)

var publicCode = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,31}$`)
var invalidPlan = errors.New("invalid segmentation plan")

type Segment struct {
	Line  int64 `json:"operational_line_id"`
	Start int   `json:"source_start_sequence"`
	End   int   `json:"source_end_sequence"`
	First *int  `json:"geometry_start_anchor,omitempty"`
	Last  *int  `json:"geometry_end_anchor,omitempty"`
}
type Input struct {
	Code     string    `json:"code"`
	Feed     int64     `json:"source_feed_version_id"`
	Parent   int64     `json:"parent_pattern_id"`
	Segments []Segment `json:"segments"`
	Evidence string    `json:"evidence_reference,omitempty"`
}
type vertex struct {
	Sequence int     `json:"sequence"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
}
type occurrence struct {
	vertex
	ID   string `json:"gtfs_stop_id"`
	Name string `json:"name"`
}
type parent struct {
	route, trip, shape, checksum string
	vertices                     []vertex
	stops                        []occurrence
	lines                        []lineIdentity
}
type option struct {
	Sequence int     `json:"anchor"`
	Score    float64 `json:"score_m"`
	Position vertex  `json:"position"`
}

func loadParent(ctx context.Context, db *sql.DB, in Input) (parent, error) {
	var p parent
	var points, stops, lines []byte
	err := db.QueryRowContext(ctx, `
 SELECT r.gtfs_route_id,t.gtfs_trip_id,s.gtfs_shape_id,v.checksum_sha256,
 (SELECT jsonb_agg(jsonb_build_object('sequence',q.shape_point_sequence,'lat',q.latitude,'lng',q.longitude)
  ORDER BY q.shape_point_sequence) FROM gtfs.shape_points q WHERE (q.feed_version_id,q.shape_id)=(v.id,s.id)),
 (SELECT jsonb_agg(jsonb_build_object('sequence',o.pattern_sequence,'gtfs_stop_id',st.gtfs_stop_id,
 'name',st.name,'lat',public.ST_Y(st.position_geom),'lng',public.ST_X(st.position_geom)) ORDER BY o.pattern_sequence)
 FROM gtfs.journey_pattern_stops o JOIN gtfs.stops st ON (st.feed_version_id,st.id)=(o.feed_version_id,o.gtfs_stop_pk)
 WHERE (o.feed_version_id,o.pattern_id)=(v.id,p.id)),
 (SELECT jsonb_agg(jsonb_build_object('id',l.id,'cl',l.sptrans_line_id,'sl',l.sptrans_direction,
 'code',l.display_code,'tp',l.headsign_primary_to_secondary,'ts',l.headsign_secondary_to_primary,
 'is_circular',l.is_circular) ORDER BY l.id)
 FROM public.lines l WHERE l.provider=src.provider AND l.display_code=r.short_name AND l.sptrans_line_id IS NOT NULL
 AND l.sptrans_direction IN (1,2))
 FROM ingest.feed_versions v JOIN ingest.feed_publications pub ON pub.feed_source_id=v.feed_source_id AND pub.active_feed_version_id=v.id
 JOIN ingest.feed_sources src ON src.id=pub.feed_source_id AND src.provider='sptrans' AND src.source_kind='gtfs_schedule'
 JOIN gtfs.journey_patterns p ON p.feed_version_id=v.id AND p.id=$2
 JOIN gtfs.routes r ON (r.feed_version_id,r.id)=(v.id,p.route_id) AND r.short_name=$3
 JOIN gtfs.shapes s ON (s.feed_version_id,s.id)=(v.id,p.shape_id) AND s.geometry_status='valid'
 JOIN LATERAL (SELECT gtfs_trip_id FROM gtfs.trips t WHERE (t.feed_version_id,t.pattern_id,t.shape_id)=(v.id,p.id,s.id)
 ORDER BY gtfs_trip_id LIMIT 1) t ON true
 WHERE v.id=$1 AND v.state='ready'`, in.Feed, in.Parent, in.Code).Scan(&p.route, &p.trip, &p.shape, &p.checksum, &points, &stops, &lines)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(points, &p.vertices); err != nil {
		return p, err
	}
	if err = json.Unmarshal(stops, &p.stops); err != nil {
		return p, err
	}
	if err = json.Unmarshal(lines, &p.lines); err != nil {
		return p, err
	}
	return p, nil
}

func distance(a, b vertex) float64 { return haversine.DistanceKm(a.Lat, a.Lng, b.Lat, b.Lng) * 1000 }

// Reserve at least one vertex on each side for the adjacent stop. Score the
// ordered triple against the complete path, allowing spatially repeated visits.
func anchors(path []vertex, prev, stop, next vertex, after int) []option {
	suffix := make([]float64, len(path))
	suffix[len(path)-1] = distance(path[len(path)-1], next)
	for i := len(path) - 2; i >= 0; i-- {
		suffix[i] = math.Min(suffix[i+1], distance(path[i], next))
	}
	prefix := distance(path[0], prev)
	var choices []option
	for i := 1; i < len(path)-1; i++ {
		if path[i].Sequence > after {
			score := distance(path[i], stop) + 0.5*(prefix+suffix[i+1])
			choices = append(choices, option{path[i].Sequence, score, path[i]})
		}
		prefix = math.Min(prefix, distance(path[i], prev))
	}
	sort.SliceStable(choices, func(i, j int) bool { return choices[i].Score < choices[j].Score })
	var distinct []option
	for _, choice := range choices {
		near := false
		for _, picked := range distinct {
			if math.Abs(float64(picked.Sequence-choice.Sequence)) <= 8 {
				near = true
				break
			}
		}
		if !near {
			distinct = append(distinct, choice)
		}
		if len(distinct) == 5 {
			break
		}
	}
	return distinct
}

type preview struct {
	Plan         Input            `json:"plan"`
	Hash         string           `json:"plan_hash,omitempty"`
	Status       string           `json:"status"`
	Segments     []map[string]any `json:"segments,omitempty"`
	Alternatives map[int][]option `json:"anchor_alternatives,omitempty"`
	Alerts       []string         `json:"alerts"`
	config       normalizer.Config
}

func (s *Service) simulate(ctx context.Context, in Input) (preview, error) {
	out := preview{Plan: in, Status: "requires_anchor_selection", Alternatives: map[int][]option{},
		Alerts: []string{"experimental_gps_confirmation_required", "all_sibling_timetables_checked_on_persistence"}}
	if !publicCode.MatchString(in.Code) || in.Feed <= 0 || in.Parent <= 0 || len(in.Segments) < 2 || len(in.Segments) > 8 || len(in.Evidence) > 500 {
		return out, invalidPlan
	}
	p, err := loadParent(ctx, s.db, in)
	if err != nil {
		return out, err
	}
	if len(p.vertices) < 3 || len(p.stops) < 3 {
		return out, invalidPlan
	}
	input := append([]Segment(nil), in.Segments...)
	limits := make([]int, len(input)+1)
	limits[0], limits[len(input)] = p.vertices[0].Sequence, p.vertices[len(p.vertices)-1].Sequence
	lineByID := map[int64]lineIdentity{}
	for _, l := range p.lines {
		if l.CL != nil && l.SL != nil {
			lineByID[l.ID] = l
		}
	}
	seen := map[int64]bool{}
	if input[0].Start != p.stops[0].Sequence || input[len(input)-1].End != p.stops[len(p.stops)-1].Sequence {
		return out, invalidPlan
	}
	for i, seg := range input {
		if lineByID[seg.Line].ID == 0 || seen[seg.Line] || seg.End <= seg.Start ||
			(i > 0 && input[i-1].End != seg.Start) {
			return out, invalidPlan
		}
		seen[seg.Line] = true
		if _, err := normalizer.OrderedBounds(p.stops, seg.Start, seg.End, func(v occurrence) int { return v.Sequence }); err != nil {
			return out, invalidPlan
		}
	}
	if input[0].First != nil && *input[0].First != limits[0] || input[len(input)-1].Last != nil && *input[len(input)-1].Last != limits[len(input)] {
		return out, invalidPlan
	}
	for i := 1; i < len(input); i++ {
		a, b := input[i-1].Last, input[i].First
		if a != nil && b != nil && *a != *b {
			return out, invalidPlan
		}
		if a == nil {
			a = b
		}
		if a != nil {
			limits[i] = *a
			continue
		}
		j := sort.Search(len(p.stops), func(j int) bool { return p.stops[j].Sequence >= input[i].Start })
		candidates := anchors(p.vertices, p.stops[j-1].vertex, p.stops[j].vertex, p.stops[j+1].vertex, limits[i-1])
		if len(candidates) == 0 {
			return out, invalidPlan
		}
		if candidates[0].Score > 100 || len(candidates) > 1 && candidates[1].Score-candidates[0].Score <= 25 {
			out.Alternatives[input[i].Start] = candidates
		}
		limits[i] = candidates[0].Sequence
	}
	if len(out.Alternatives) > 0 {
		return out, nil
	}
	r := normalizer.Rule{Parent: in.Parent, Route: p.route, Trip: p.trip, Shape: p.shape, Evidence: in.Evidence}
	if r.Evidence == "" {
		r.Evidence = "GTFS Studio experimental preview"
	}
	for i, seg := range input {
		path, err := normalizer.OrderedBounds(p.vertices, limits[i], limits[i+1], func(v vertex) int { return v.Sequence })
		if err != nil {
			return out, invalidPlan
		}
		stops, _ := normalizer.OrderedBounds(p.stops, seg.Start, seg.End, func(v occurrence) int { return v.Sequence })
		var length float64
		coords := make([][2]float64, len(path))
		for j, v := range path {
			coords[j] = [2]float64{v.Lng, v.Lat}
			if j > 0 {
				length += distance(path[j-1], v)
			}
		}
		if length <= 0 {
			return out, invalidPlan
		}
		l := lineByID[seg.Line]
		r.Segments = append(r.Segments, normalizer.Segment{Line: l.ID, CL: *l.CL, SL: int(*l.SL), Start: seg.Start, End: seg.End, FirstVertex: limits[i], LastVertex: limits[i+1]})
		input[i].First, input[i].Last = &limits[i], &limits[i+1]
		out.Segments = append(out.Segments, map[string]any{"derived_pattern_code": fmt.Sprintf("%d.%d", in.Parent, i+1),
			"line": l.semantics(), "geometry": map[string]any{"type": "LineString", "coordinates": coords}, "length_m": length,
			"stops": stops, "origin": stops[0], "destination": stops[len(stops)-1], "geometry_start_anchor": limits[i], "geometry_end_anchor": limits[i+1]})
	}
	out.Plan.Segments = input
	out.config = normalizer.Config{Experimental: true, Feed: in.Feed, Checksum: p.checksum, Rules: []normalizer.Rule{r}}
	body, err := json.Marshal(out.config)
	if err != nil {
		return out, err
	}
	out.Status, out.Hash = "validated", fmt.Sprintf("%x", sha256.Sum256(body))
	return out, nil
}
