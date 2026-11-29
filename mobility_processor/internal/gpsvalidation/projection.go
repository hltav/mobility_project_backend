package gpsvalidation

import (
	"math"

	"mobility_processor/internal/haversine"
)

type segment struct {
	start, end Point
	prefix     float64
}

type Path struct {
	segments []segment
	length   float64
}

func NewPath(points []Point) Path {
	var path Path
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		if !a.valid() || !b.valid() {
			return Path{}
		}
		if a != b {
			path.segments = append(path.segments, segment{a, b, path.length})
			path.length += distance(a, b)
		}
	}
	return path
}

type projection struct {
	along, lateral float64
	ambiguous      bool
}

func (p Path) project(point Point) projection {
	best := projection{lateral: math.Inf(1)}
	for _, s := range p.segments {
		lateral, along := s.locate(point)
		if lateral < best.lateral {
			best = projection{along: along, lateral: lateral}
		}
	}
	minAlong, maxAlong := best.along, best.along
	for _, s := range p.segments {
		lateral, along := s.locate(point)
		if lateral <= best.lateral+5 {
			minAlong, maxAlong = min(minAlong, along), max(maxAlong, along)
		}
	}
	best.ambiguous = maxAlong-minAlong > 25
	return best
}

func (s segment) locate(p Point) (lateral, along float64) {
	dLat, dLng := s.end.Lat-s.start.Lat, s.end.Lng-s.start.Lng
	// Match PostGIS's planar parameter on each segment. Haversine supplies
	// spherical metres offline instead of PostGIS's spheroidal metres.
	f := ((p.Lat-s.start.Lat)*dLat + (p.Lng-s.start.Lng)*dLng) / (dLat*dLat + dLng*dLng)
	f = max(0, min(1, f))
	foot := Point{s.start.Lat + dLat*f, s.start.Lng + dLng*f}
	return distance(p, foot), s.prefix + distance(s.start, foot)
}

func distance(a, b Point) float64 {
	return 1000 * haversine.DistanceKm(a.Lat, a.Lng, b.Lat, b.Lng)
}
