package gpsvalidation

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
)

type Point struct{ Lat, Lng float64 }

func (p Point) valid() bool {
	return math.Abs(p.Lat) <= 90 && math.Abs(p.Lng) <= 180
}

type Sample struct {
	At  time.Time
	Raw string
	Point
	// Epoch separates successive assignments to CLs for one vehicle.
	Epoch int
}

type Track struct {
	CL       int64
	Prefix   string
	Samples  []Sample
	Excluded map[string]int
}

type trackKey struct {
	cl     int64
	prefix string
}

type gpsRow struct {
	Type         string    `json:"type"`
	Run          string    `json:"run_id"`
	Feed         int64     `json:"feed_version_id"`
	CL           int64     `json:"cl"`
	Line         int64     `json:"line_id"`
	Code         string    `json:"code"`
	SL           int       `json:"sl"`
	ObservedCode string    `json:"observed_code"`
	ObservedSL   int       `json:"observed_sl"`
	Route        int64     `json:"proposed_route_id"`
	Pattern      int64     `json:"proposed_pattern_id"`
	Prefix       string    `json:"vehicle_prefix"`
	Timestamp    string    `json:"gps_timestamp"`
	Received     time.Time `json:"received_at_utc"`
	Lat          *float64  `json:"latitude"`
	Lng          *float64  `json:"longitude"`
	Status       string    `json:"status"`
	Issues       []string  `json:"issues"`
}

type bucket struct {
	coordinates *Point
	conflict    bool
	rows        []gpsRow
}

type assignment struct {
	cl    int64
	epoch int
}

func ReadTracks(r io.Reader, feed int64, targets map[int64]Target, maxAge time.Duration) ([]Track, error) {
	tracks := map[trackKey]*Track{}
	buckets := map[trackKey]map[time.Time]*bucket{}
	assignments := map[string]map[time.Time]assignment{}
	run := ""
	err := readRecords(r, func(row gpsRow) error {
		if row.Type == "run" {
			if run != "" || row.Run == "" || row.Feed != feed {
				return fmt.Errorf("expected a single GPS run for feed %d", feed)
			}
			run = row.Run
		}
		if row.Type != "observation" {
			return nil
		}
		if run == "" || row.Run != run || row.Feed != feed {
			return fmt.Errorf("observation from another feed or run")
		}
		target, selected := targets[row.CL]
		key := trackKey{row.CL, row.Prefix}
		if selected && tracks[key] == nil {
			tracks[key] = &Track{CL: row.CL, Prefix: row.Prefix, Excluded: map[string]int{}}
		}
		stamp, err := time.Parse(time.RFC3339Nano, row.Timestamp)
		_, offset := stamp.Zone()
		if err != nil || offset != 0 || strings.TrimSpace(row.Prefix) == "" || row.CL <= 0 {
			if selected {
				tracks[key].Excluded["invalid_gps_key"]++
			}
			return nil
		}
		at := stamp.UTC()
		if assignments[row.Prefix] == nil {
			assignments[row.Prefix] = map[time.Time]assignment{}
		}
		marks := assignments[row.Prefix]
		if previous, exists := marks[at]; !exists {
			marks[at] = assignment{cl: row.CL}
		} else if previous.cl != row.CL {
			marks[at] = assignment{} // conflicting assignments at the same instant
		}
		if !selected {
			return nil
		}

		if buckets[key] == nil {
			buckets[key] = map[time.Time]*bucket{}
		}
		b := buckets[key][at]
		if b == nil {
			b = &bucket{}
			buckets[key][at] = b
		}
		// Check coordinates even on rows flagged invalid or duplicate by the collector.
		if row.Lat != nil && row.Lng != nil {
			point := Point{*row.Lat, *row.Lng}
			if b.coordinates == nil {
				b.coordinates = &point
			} else if *b.coordinates != point {
				b.conflict = true
			}
		}
		if slices.Contains(row.Issues, "conflicting_coordinates_for_cl_prefix_timestamp") {
			b.conflict = true
		}
		if row.Line != target.Line || row.Code != target.Code || row.SL != target.SL ||
			row.ObservedCode != target.Code || row.ObservedSL != target.SL ||
			row.Route != target.Proposed.Route || row.Pattern != target.Proposed.Pattern {
			row.Status = "catalog_identity_mismatch"
		}
		b.rows = append(b.rows, row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if run == "" {
		return nil, fmt.Errorf("GPS report has no run header")
	}
	for _, marks := range assignments {
		var lastCL int64
		epoch := 0
		for _, at := range sortedTimes(marks) {
			mark := marks[at]
			if mark.cl != lastCL {
				epoch++
				lastCL = mark.cl
			}
			mark.epoch = epoch
			marks[at] = mark
		}
	}
	out := make([]Track, 0, len(tracks))
	for key, track := range tracks {
		for _, at := range sortedTimes(buckets[key]) {
			b := buckets[key][at]
			mark := assignments[key.prefix][at]
			accepted := false
			for _, row := range b.rows {
				reason := exclusionReason(b, mark, row, at, maxAge, accepted)
				if reason != "" {
					track.Excluded[reason]++
					continue
				}
				accepted = true
				track.Samples = append(track.Samples, Sample{At: at, Raw: row.Timestamp, Point: *b.coordinates, Epoch: mark.epoch})
			}
		}
		out = append(out, *track)
	}
	slices.SortFunc(out, func(a, b Track) int {
		if a.CL < b.CL {
			return -1
		}
		if a.CL > b.CL {
			return 1
		}
		return strings.Compare(a.Prefix, b.Prefix)
	})
	return out, nil
}

func exclusionReason(b *bucket, mark assignment, row gpsRow, at time.Time, maxAge time.Duration, accepted bool) string {
	switch {
	case b.conflict:
		return "conflicting_coordinates"
	case mark.cl == 0:
		return "simultaneous_cl_assignments"
	case row.Status == "catalog_identity_mismatch":
		return row.Status
	case row.Status == "duplicate" || accepted:
		return "duplicate"
	case row.Status != "valid" || len(row.Issues) > 0 || row.Lat == nil || row.Lng == nil ||
		!(Point{*row.Lat, *row.Lng}).valid():
		return "invalid_gps"
	case row.Received.IsZero():
		return "missing_received_time"
	case row.Received.Sub(at) > maxAge:
		return "stale_gps"
	case at.Sub(row.Received) > 30*time.Second:
		return "gps_in_future"
	default:
		return ""
	}
}

func sortedTimes[V any](rows map[time.Time]V) []time.Time {
	times := make([]time.Time, 0, len(rows))
	for at := range rows {
		times = append(times, at)
	}
	slices.SortFunc(times, time.Time.Compare)
	return times
}

func readRecords[T any](r io.Reader, accept func(T) error) error {
	decoder := json.NewDecoder(r)
	for n := 1; ; n++ {
		var row T
		err := decoder.Decode(&row)
		if err == io.EOF {
			return nil
		}
		if err == nil {
			err = accept(row)
		}
		if err != nil {
			return fmt.Errorf("record %d: %w", n, err)
		}
	}
}
