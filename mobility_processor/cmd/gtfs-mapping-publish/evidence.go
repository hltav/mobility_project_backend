package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	textName     = "ope39-text-shadow-feed1.json"
	geoName      = "ope39-text-shadow-geography-feed1.ndjson"
	gpsName      = "ope39-gps-feed1-20261128T001528Z.ndjson"
	temporalName = "ope39-gps-validation-20261128T004415Z.ndjson"
)

type identity struct {
	Line int64  `json:"line_id"`
	CL   int64  `json:"cl"`
	SL   int    `json:"sl"`
	Code string `json:"code"`
}

type pattern struct {
	Route     int64 `json:"route_id"`
	Pattern   int64 `json:"pattern_id"`
	Direction *int  `json:"gtfs_direction_id"`
}

type candidate struct {
	identity
	pattern
}

type decision struct {
	candidate
	FavorableVehicles []string `json:"favorable_vehicles,omitempty"`
	Status            string   `json:"status"`
}

type textRow struct {
	identity
	Feed        int64    `json:"feed_version_id"`
	Provider    string   `json:"provider"`
	Circular    bool     `json:"is_circular"`
	Reciprocity string   `json:"reciprocity"`
	Peer        int64    `json:"reciprocal_line_id"`
	Proposed    *pattern `json:"proposed_pattern"`
	Candidates  []struct {
		pattern
		Opposite bool `json:"opposite_match"`
	} `json:"candidates"`
}

type geoRow struct {
	candidate
	Type            string   `json:"type"`
	Status          string   `json:"status"`
	Feed            int64    `json:"feed_version_id"`
	Ready           string   `json:"feed_state"`
	Active          int64    `json:"active_feed_version_id"`
	Structure       bool     `json:"structurally_valid"`
	Geometry        bool     `json:"geometry_valid"`
	Stops           bool     `json:"stops_usable_before_gps"`
	Conflict        bool     `json:"conflicting_confirmed"`
	Rejected        bool     `json:"exact_rejected"`
	Confirmed       bool     `json:"already_confirmed_runtime"`
	IdentityReasons []string `json:"identity_reasons"`
}

type temporalRow struct {
	Type   string `json:"type"`
	Feed   int64  `json:"feed_version_id"`
	Prefix string `json:"vehicle_prefix"`
	Status string `json:"classification"`
	Target struct {
		identity
		Proposed pattern `json:"proposed"`
	} `json:"target"`
	Result struct {
		Status  string         `json:"classification"`
		Windows map[string]int `json:"window_counts"`
	} `json:"result"`
	Evidence struct {
		Windows map[string]int `json:"window_counts"`
	} `json:"evidence"`
}

type temporalEvidence struct {
	line          *temporalRow
	vehicles      map[string]bool
	contradictory bool
}

func samePattern(a, b pattern) bool {
	return a.Route == b.Route && a.Pattern == b.Pattern &&
		a.Direction != nil && b.Direction != nil && *a.Direction == *b.Direction
}

func opposite(a textRow, peer pattern) bool {
	count, matches := 0, false
	for _, c := range a.Candidates {
		if c.Opposite {
			count++
			matches = matches || samePattern(c.pattern, peer)
		}
	}
	return count == 1 && matches
}

func evidenceDecision(a textRow, peer textRow, g geoRow, t *temporalEvidence, feed int64) decision {
	d := decision{candidate: candidate{identity: a.identity}}
	if a.Proposed == nil {
		d.Status = "no_text_proposal"
		return d
	}
	d.pattern = *a.Proposed
	switch {
	case a.Feed != feed || a.Provider != "sptrans" || a.Line <= 0 || a.CL <= 0 ||
		(a.SL != 1 && a.SL != 2) || a.Code == "" || a.Circular ||
		d.Route <= 0 || d.Pattern <= 0 || d.Direction == nil || (*d.Direction != 0 && *d.Direction != 1):
		d.Status = "invalid_text_proposal"
	case a.Reciprocity != "reciproca" || peer.Reciprocity != "reciproca" || peer.Feed != feed ||
		peer.Provider != a.Provider || peer.Line != a.Peer || peer.Peer != a.Line ||
		peer.Code != a.Code || peer.Line == a.Line || peer.CL == a.CL ||
		peer.SL != 3-a.SL || peer.Circular || peer.Proposed == nil ||
		peer.Proposed.Pattern == d.Pattern || !opposite(a, *peer.Proposed) || !opposite(peer, d.pattern):
		d.Status = "text_reciprocity_unverified"
	case g.Feed != feed || g.identity != a.identity || !samePattern(g.pattern, d.pattern):
		d.Status = "geography_identity_mismatch"
	case g.Confirmed:
		d.Status = "already_confirmed_in_evidence"
	case g.Status != "ready_for_gps_validation" || g.Ready != "ready" || g.Active != feed ||
		!g.Structure || !g.Geometry || !g.Stops || g.Conflict || g.Rejected || len(g.IdentityReasons) != 0:
		d.Status = "geography_not_eligible"
	case t == nil || t.line == nil:
		d.Status = "no_temporal_evidence"
	case t.contradictory || t.line.Status == "contradictory" || t.line.Evidence.Windows["contradictory"] > 0:
		d.Status = "contradictory_temporal_evidence"
	case t.line.Status != "favorable" || t.line.Evidence.Windows["favorable"] == 0:
		d.Status = "temporal_" + t.line.Status
	default:
		for prefix := range t.vehicles {
			d.FavorableVehicles = append(d.FavorableVehicles, prefix)
		}
		slices.Sort(d.FavorableVehicles)
		d.Status = "eligible_in_evidence"
		if len(d.FavorableVehicles) < 2 {
			d.Status = "fewer_than_two_favorable_vehicles"
		}
	}
	return d
}

func loadEvidence(dir string, feed int64) ([]decision, map[string]string, error) {
	sums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return nil, nil, err
	}
	expected := map[string]string{}
	for _, line := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			expected[strings.TrimPrefix(f[1], "*")] = f[0]
		}
	}
	files := map[string][]byte{}
	hashes := map[string]string{}
	for _, name := range []string{textName, geoName, gpsName, temporalName} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return nil, nil, err
		}
		h := sha256.New()
		if name == gpsName {
			_, err = io.Copy(h, f)
		} else {
			files[name], err = io.ReadAll(io.TeeReader(f, h))
		}
		closeErr := f.Close()
		if err != nil {
			return nil, nil, err
		}
		if closeErr != nil {
			return nil, nil, closeErr
		}
		hashes[name] = hex.EncodeToString(h.Sum(nil))
		if (name != temporalName || expected[name] != "") && hashes[name] != expected[name] {
			return nil, nil, fmt.Errorf("checksum missing or mismatched for %s", name)
		}
	}
	var text struct {
		Mode string    `json:"mode"`
		Feed int64     `json:"feed_version_id"`
		Rows []textRow `json:"assessments"`
	}
	if err := json.Unmarshal(files[textName], &text); err != nil {
		return nil, nil, err
	}
	if text.Mode != "text_shadow" || text.Feed != feed || len(text.Rows) == 0 {
		return nil, nil, fmt.Errorf("invalid TextShadow report for feed %d", feed)
	}
	byLine := map[int64]textRow{}
	for _, row := range text.Rows {
		if _, exists := byLine[row.Line]; exists {
			return nil, nil, fmt.Errorf("duplicate TextShadow line %d", row.Line)
		}
		byLine[row.Line] = row
	}
	geo := map[int64]geoRow{}
	err = records(files[geoName], func(r geoRow) error {
		if r.Type != "proposal" {
			return nil
		}
		if _, exists := geo[r.Line]; exists {
			return fmt.Errorf("duplicate geography line %d", r.Line)
		}
		geo[r.Line] = r
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	temporal := map[int64]*temporalEvidence{}
	err = records(files[temporalName], func(r temporalRow) error {
		if r.Feed != feed {
			return fmt.Errorf("unexpected temporal report feed %d", r.Feed)
		}
		if r.Type != "vehicle" && r.Type != "line" {
			return nil
		}
		a := byLine[r.Target.Line]
		if a.Proposed == nil || a.identity != r.Target.identity || !samePattern(*a.Proposed, r.Target.Proposed) {
			return fmt.Errorf("temporal identity mismatch for line %d", r.Target.Line)
		}
		t := temporal[a.Line]
		if t == nil {
			t = &temporalEvidence{vehicles: map[string]bool{}}
			temporal[a.Line] = t
		}
		if r.Type == "line" {
			if t.line != nil {
				return fmt.Errorf("duplicate temporal line %d", a.Line)
			}
			t.line = &r
		} else {
			t.contradictory = t.contradictory || r.Result.Status == "contradictory" || r.Result.Windows["contradictory"] > 0
			if r.Result.Status == "favorable" && r.Result.Windows["favorable"] > 0 && strings.TrimSpace(r.Prefix) != "" {
				t.vehicles[r.Prefix] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	out := make([]decision, 0, len(text.Rows))
	for _, a := range text.Rows {
		out = append(out, evidenceDecision(a, byLine[a.Peer], geo[a.Line], temporal[a.Line], feed))
	}
	slices.SortFunc(out, func(a, b decision) int {
		if a.Line < b.Line {
			return -1
		}
		if a.Line > b.Line {
			return 1
		}
		return 0
	})
	return out, hashes, nil
}

func records[T any](data []byte, f func(T) error) error {
	r := json.NewDecoder(bufio.NewReader(bytes.NewReader(data)))
	for {
		var row T
		err := r.Decode(&row)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err = f(row); err != nil {
			return err
		}
	}
}
