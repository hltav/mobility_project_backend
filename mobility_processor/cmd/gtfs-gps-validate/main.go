package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mobility_processor/internal/database"
	"mobility_processor/internal/gpsvalidation"
)

func main() {
	gps := flag.String("gps", "", "GPS collector NDJSON")
	text := flag.String("text-shadow", "", "TextShadow JSON")
	geo := flag.String("geography-report", "", "geography NDJSON")
	feed := flag.Int64("feed-version", 0, "explicit GTFS feed version")
	lineIDs := flag.String("line-ids", "", "optional comma-separated eligible operational line IDs")
	options := gpsvalidation.DefaultOptions()
	flag.IntVar(&options.MinObservations, "min-observations", options.MinObservations, "minimum samples per window")
	flag.Float64Var(&options.MinMovementM, "min-movement-m", options.MinMovementM, "minimum net progression and observed travel")
	flag.Float64Var(&options.JitterM, "jitter-m", options.JitterM, "per-step longitudinal noise tolerance")
	flag.DurationVar(&options.MaxGap, "max-gap", options.MaxGap, "split at larger gaps")
	flag.Float64Var(&options.MaxSpeedMPS, "max-speed-mps", options.MaxSpeedMPS, "experimental speed limit")
	flag.Float64Var(&options.MaxStepM, "max-step-m", options.MaxStepM, "experimental jump limit")
	flag.Float64Var(&options.TerminalBufferM, "terminal-buffer-m", options.TerminalBufferM, "buffer for possible terminal returns")
	flag.DurationVar(&options.MaxAge, "max-age", options.MaxAge, "maximum GPS age at original receipt")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Stdout, *gps, *text, *geo, *lineIDs, *feed, options); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, output io.Writer, gpsFile, textFile, geoFile, lineIDs string, feed int64, opt gpsvalidation.Options) error {
	if gpsFile == "" || textFile == "" || geoFile == "" || feed <= 0 ||
		opt.MinObservations < 3 || opt.MaxGap <= 0 || opt.MaxAge <= 0 {
		return fmt.Errorf("provide input files, positive feed and valid temporal options")
	}
	for _, value := range []float64{opt.MinMovementM, opt.JitterM, opt.MaxSpeedMPS, opt.MaxStepM, opt.TerminalBufferM} {
		if value <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Errorf("distance and speed options must be positive and finite")
		}
	}
	filter := map[int64]bool{}
	if lineIDs != "" {
		for _, field := range strings.Split(lineIDs, ",") {
			id, err := strconv.ParseInt(strings.TrimSpace(field), 10, 64)
			if err != nil || id <= 0 {
				return fmt.Errorf("invalid internal line ID: %q", field)
			}
			filter[id] = true
		}
	}
	gps, err := os.Open(gpsFile)
	if err != nil {
		return err
	}
	defer gps.Close()
	text, err := os.Open(textFile)
	if err != nil {
		return err
	}
	defer text.Close()
	geo, err := os.Open(geoFile)
	if err != nil {
		return err
	}
	defer geo.Close()

	targets, err := gpsvalidation.ReadTargets(text, geo, feed, filter)
	if err != nil {
		return fmt.Errorf("load candidate identities: %w", err)
	}
	tracks, err := gpsvalidation.ReadTracks(gps, feed, targets, opt.MaxAge)
	if err != nil {
		return fmt.Errorf("prepare GPS tracks: %w", err)
	}

	dbCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	db, err := database.OpenFromEnv(dbCtx)
	if err != nil {
		return err
	}
	defer db.Close()
	paths, err := loadPaths(dbCtx, db, feed, targets)
	if err != nil {
		return fmt.Errorf("read-only geometry batch: %w", err)
	}
	return writeReport(ctx, output, feed, targets, tracks, paths, opt)
}

type lineReport struct {
	Tracks           int            `json:"tracks"`
	Valid            int            `json:"valid_observations"`
	Excluded         int            `json:"excluded_observations"`
	TrackClasses     map[string]int `json:"track_class_counts"`
	Windows          map[string]int `json:"window_counts"`
	ExclusionReasons map[string]int `json:"exclusion_reasons"`
	Abstentions      map[string]int `json:"abstention_reasons"`
}

func writeReport(ctx context.Context, output io.Writer, feed int64, targets map[int64]gpsvalidation.Target,
	tracks []gpsvalidation.Track, paths map[int64]gpsvalidation.Path, opt gpsvalidation.Options) error {
	encoder := json.NewEncoder(output)
	if err := encoder.Encode(map[string]any{"type": "run", "feed_version_id": feed, "options": opt,
		"max_lateral_m": 100, "ambiguity_band_m": 5, "ambiguity_spread_m": 25}); err != nil {
		return err
	}
	lines := map[int64]*lineReport{}
	for _, track := range tracks {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := targets[track.CL]
		r := gpsvalidation.Evaluate(target, track, paths, opt)
		if err := encoder.Encode(map[string]any{"type": "vehicle", "feed_version_id": feed, "target": target,
			"vehicle_prefix": track.Prefix, "result": r}); err != nil {
			return err
		}
		if lines[track.CL] == nil {
			lines[track.CL] = &lineReport{TrackClasses: map[string]int{}, Windows: map[string]int{},
				ExclusionReasons: map[string]int{}, Abstentions: map[string]int{}}
		}
		line := lines[track.CL]
		line.Tracks++
		line.Valid += r.Valid
		line.Excluded += r.Excluded
		line.TrackClasses[r.Classification]++
		addCounts(line.Windows, r.Windows)
		addCounts(line.Abstentions, r.Reasons)
		addCounts(line.ExclusionReasons, r.Exclusions)
	}

	cls := make([]int64, 0, len(targets))
	for cl := range targets {
		cls = append(cls, cl)
	}
	slices.Sort(cls)
	summary := map[string]int{}
	for _, cl := range cls {
		class := gpsvalidation.NoObservations
		line := lines[cl]
		if line != nil {
			class = gpsvalidation.ClassifyEvidence(line.Windows)
			if line.Windows[gpsvalidation.Favorable] > 0 && line.Windows[gpsvalidation.Contradictory] > 0 {
				line.Abstentions["conflicting_line_temporal_evidence"]++
			}
		} else {
			line = &lineReport{}
		}
		summary[class]++
		if err := encoder.Encode(map[string]any{"type": "line", "feed_version_id": feed, "target": targets[cl],
			"classification": class, "evidence": line}); err != nil {
			return err
		}
	}
	return encoder.Encode(map[string]any{"type": "summary", "feed_version_id": feed,
		"line_class_counts": summary, "lines": len(targets), "tracks": len(tracks)})
}

func addCounts(dst, src map[string]int) {
	for key, count := range src {
		dst[key] += count
	}
}
