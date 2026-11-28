package gpsvalidation

import (
	"encoding/json"
	"fmt"
	"io"
)

type Candidate struct {
	Pattern   int64 `json:"pattern_id"`
	Route     int64 `json:"route_id"`
	Direction *int  `json:"gtfs_direction_id"`
	Opposite  bool  `json:"opposite_match"`
}

type Target struct {
	Line       int64       `json:"line_id"`
	CL         int64       `json:"cl"`
	SL         int         `json:"sl"`
	Code       string      `json:"code"`
	Proposed   Candidate   `json:"proposed"`
	Candidates []Candidate `json:"candidates"`
}

func ReadTargets(text, geo io.Reader, feed int64, filter map[int64]bool) (map[int64]Target, error) {
	var report struct {
		Mode string `json:"mode"`
		Feed int64  `json:"feed_version_id"`
		Rows []struct {
			Target
			Feed     int64      `json:"feed_version_id"`
			Proposal *Candidate `json:"proposed_pattern"`
		} `json:"assessments"`
	}
	if err := json.NewDecoder(text).Decode(&report); err != nil {
		return nil, err
	}
	if report.Mode != "text_shadow" || report.Feed != feed || report.Rows == nil {
		return nil, fmt.Errorf("TextShadow report does not match feed %d", feed)
	}
	byLine := map[int64]Target{}
	for _, row := range report.Rows {
		if row.Proposal == nil {
			continue
		}
		if row.Feed != feed || byLine[row.Line].Line != 0 {
			return nil, fmt.Errorf("inconsistent TextShadow row for line %d", row.Line)
		}
		t := row.Target
		t.Proposed = *row.Proposal
		byLine[t.Line] = t
	}
	targets := map[int64]Target{}
	selected := map[int64]bool{}
	err := readRecords(geo, func(row struct {
		Target
		Candidate
		Type   string `json:"type"`
		Status string `json:"status"`
		Feed   int64  `json:"feed_version_id"`
	}) error {
		if row.Type != "proposal" || row.Status != "ready_for_gps_validation" ||
			(len(filter) > 0 && !filter[row.Line]) {
			return nil
		}
		t, found := byLine[row.Line]
		if !found || row.Feed != feed || row.CL != t.CL || row.SL != t.SL || row.Code != t.Code ||
			!sameCandidate(row.Candidate, t.Proposed) || selected[row.Line] || targets[row.CL].CL != 0 ||
			row.CL <= 0 || row.Line <= 0 || (row.SL != 1 && row.SL != 2) || row.Code == "" {
			return fmt.Errorf("geography and TextShadow disagree on line %d", row.Line)
		}
		patterns := map[int64]bool{}
		proposed, opposites := false, 0
		for _, c := range t.Candidates {
			if c.Pattern <= 0 || c.Route <= 0 || patterns[c.Pattern] {
				return fmt.Errorf("invalid candidate for line %d", t.Line)
			}
			patterns[c.Pattern] = true
			if sameCandidate(c, t.Proposed) && !c.Opposite {
				proposed = true
			}
			if c.Opposite && c.Pattern != t.Proposed.Pattern {
				opposites++
			}
		}
		if !proposed || opposites != 1 {
			return fmt.Errorf("proposal or unique opposite missing on line %d", t.Line)
		}
		targets[t.CL], selected[t.Line] = t, true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 || len(selected) < len(filter) {
		return nil, fmt.Errorf("one or more requested lines are missing or geographically ineligible")
	}
	return targets, nil
}

func sameCandidate(a, b Candidate) bool {
	return a.Pattern == b.Pattern && a.Route == b.Route &&
		((a.Direction == nil && b.Direction == nil) ||
			(a.Direction != nil && b.Direction != nil && *a.Direction == *b.Direction))
}
