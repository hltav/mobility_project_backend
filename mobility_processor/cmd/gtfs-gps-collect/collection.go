package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"mobility_processor/internal/sptrans"
)

type collectionOptions struct {
	duration, interval time.Duration
	maxRequests        int
}

type collectionSummary struct {
	Type              string  `json:"type"`
	RunID             string  `json:"run_id"`
	FeedVersionID     int64   `json:"feed_version_id"`
	StopReason        string  `json:"stop_reason"`
	Requests          int     `json:"requests"`
	Snapshots         int     `json:"snapshots_received"`
	Errors            int     `json:"request_errors"`
	EligibleCLs       int     `json:"eligible_cls"`
	ObservedCLs       int     `json:"observed_cls"`
	DistinctVehicles  int     `json:"distinct_vehicles"`
	Observations      int     `json:"observations_received"`
	Valid             int     `json:"valid_observations"`
	Duplicate         int     `json:"duplicate_observations"`
	Invalid           int     `json:"invalid_observations"`
	CLsWithoutRecords []int64 `json:"cls_without_observations"`
}

type snapshotContext struct {
	RunID         string    `json:"run_id"`
	SnapshotID    int       `json:"snapshot_id"`
	ReceivedAt    time.Time `json:"received_at_utc"`
	ReferenceTime string    `json:"reference_time"`
}

type observation struct {
	Type string `json:"type"`
	snapshotContext
	FeedVersionID     int64  `json:"feed_version_id"`
	LineID            int64  `json:"line_id"`
	CL                int64  `json:"cl"`
	Code              string `json:"code"`
	SL                int    `json:"sl"`
	ObservedCode      string `json:"observed_code"`
	ObservedSL        int    `json:"observed_sl"`
	Origin            string `json:"operational_origin"`
	Destination       string `json:"operational_destination"`
	ProposedPatternID int64  `json:"proposed_pattern_id"`
	ProposedRouteID   int64  `json:"proposed_route_id"`
	Status            string `json:"status"`
	sptrans.GlobalVehiclePosition
}

type observationKey struct {
	cl       int64
	prefix   string
	captured time.Time
}

type coordinates struct{ lat, lng float64 }

type collectionStats struct {
	summary  collectionSummary
	observed map[int64]bool
	vehicles map[string]bool
	seen     map[observationKey]coordinates
}

func collect(parent context.Context, options collectionOptions, catalog eligibleCatalog, runID string,
	output io.Writer, fetch func(context.Context) (*sptrans.GlobalPositionSnapshot, error)) error {
	buf := bufio.NewWriter(output)
	encoder := json.NewEncoder(buf)
	write := func(row any) error {
		if err := encoder.Encode(row); err != nil {
			return err
		}
		return buf.Flush()
	}

	start := time.Now()
	deadline := start.Add(options.duration)
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	stats := collectionStats{
		summary: collectionSummary{Type: "summary", RunID: runID, FeedVersionID: catalog.feed,
			EligibleCLs: len(catalog.byCL), CLsWithoutRecords: []int64{}},
		observed: make(map[int64]bool), vehicles: make(map[string]bool), seen: make(map[observationKey]coordinates),
	}
	if err := write(map[string]any{"type": "run", "run_id": runID, "feed_version_id": catalog.feed,
		"started_at_utc": start.UTC(), "deadline_utc": deadline.UTC(), "eligible_cls": len(catalog.byCL),
		"interval": options.interval.String(), "max_requests": options.maxRequests}); err != nil {
		return err
	}

	summary := &stats.summary
	for summary.Requests < options.maxRequests && ctx.Err() == nil && time.Now().Before(deadline) {
		summary.Requests++
		snapshot, err := fetch(ctx)
		if err != nil {
			summary.Errors++
			if err := write(map[string]any{"type": "request_error", "run_id": runID, "feed_version_id": catalog.feed,
				"request_id": summary.Requests, "recorded_at_utc": time.Now().UTC(), "error": err.Error()}); err != nil {
				return err
			}
			var apiError *sptrans.APIError
			if errors.As(err, &apiError) && apiError.StatusCode == http.StatusTooManyRequests {
				summary.StopReason = "rate_limited"
				break
			}
			if ctx.Err() == nil && errors.Is(err, sptrans.ErrAuthentication) &&
				!errors.Is(err, context.DeadlineExceeded) {
				summary.StopReason = "authentication_failed"
				break
			}
		} else {
			summary.Snapshots++
			meta := snapshotContext{runID, summary.Requests, snapshot.ReceivedAt, snapshot.ReferenceTime}
			if err := encoder.Encode(struct {
				Type string `json:"type"`
				snapshotContext
				FeedVersionID int64 `json:"feed_version_id"`
				GlobalLines   int   `json:"global_lines"`
			}{"snapshot", meta, catalog.feed, len(snapshot.Lines)}); err != nil {
				return err
			}
			if err := stats.recordSnapshot(encoder, meta, snapshot, catalog); err != nil {
				return err
			}
			if err := buf.Flush(); err != nil {
				return err
			}
		}
		if summary.Requests < options.maxRequests && ctx.Err() == nil {
			timer := time.NewTimer(options.interval)
			select {
			case <-ctx.Done():
			case <-timer.C:
			}
			timer.Stop()
		}
	}
	if summary.StopReason == "" {
		switch {
		case parent.Err() != nil:
			summary.StopReason = "interrupted"
		case summary.Requests == options.maxRequests:
			summary.StopReason = "request_limit"
		default:
			summary.StopReason = "duration_elapsed"
		}
	}
	summary.ObservedCLs, summary.DistinctVehicles = len(stats.observed), len(stats.vehicles)
	for cl := range catalog.byCL {
		if !stats.observed[cl] {
			summary.CLsWithoutRecords = append(summary.CLsWithoutRecords, cl)
		}
	}
	slices.Sort(summary.CLsWithoutRecords)
	return write(summary)
}

func (s *collectionStats) recordSnapshot(encoder *json.Encoder, meta snapshotContext,
	snapshot *sptrans.GlobalPositionSnapshot, catalog eligibleCatalog) error {
	for _, line := range snapshot.Lines {
		target, eligible := catalog.byCL[line.CL]
		if !eligible {
			continue
		}
		for _, position := range line.Vehicles {
			issues := slices.Clone(position.Issues)
			if line.Code != target.Code || line.SL != target.SL {
				issues = append(issues, "catalog_code_or_sl_mismatch")
			}
			position.Issues = issues
			s.summary.Observations++
			s.observed[line.CL] = true
			status := s.classify(line.CL, &position)
			if err := encoder.Encode(observation{
				Type: "observation", snapshotContext: meta, FeedVersionID: target.FeedVersionID,
				LineID: target.LineID, CL: target.CL, Code: target.Code, SL: target.SL,
				ObservedCode: line.Code, ObservedSL: line.SL, Origin: line.Origin, Destination: line.Destination,
				ProposedPatternID: target.PatternID, ProposedRouteID: target.RouteID,
				Status: status, GlobalVehiclePosition: position,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *collectionStats) classify(cl int64, position *sptrans.GlobalVehiclePosition) string {
	if len(position.Issues) > 0 {
		s.summary.Invalid++
		return "invalid"
	}
	// The provider decoder validates these fields before handing off the snapshot.
	captured, _ := time.Parse(time.RFC3339Nano, *position.CapturedAt)
	key := observationKey{cl, position.Prefix, captured.UTC()}
	coords := coordinates{*position.Latitude, *position.Longitude}
	if previous, exists := s.seen[key]; exists {
		if previous == coords {
			s.summary.Duplicate++
			position.Issues = append(position.Issues, "repeated_cl_prefix_timestamp")
			return "duplicate"
		}
		s.summary.Invalid++
		position.Issues = append(position.Issues, "conflicting_coordinates_for_cl_prefix_timestamp")
		return "invalid"
	}
	s.seen[key] = coords
	s.vehicles[position.Prefix] = true
	s.summary.Valid++
	return "valid"
}
