package gpsvalidation

import (
	"math"
	"time"
)

const (
	Favorable      = "favorable"
	Contradictory  = "contradictory"
	Inconclusive   = "inconclusive"
	NoObservations = "no_observations"
)

type Options struct {
	MinObservations int
	MinMovementM    float64
	JitterM         float64
	MaxGap          time.Duration
	MaxSpeedMPS     float64
	MaxStepM        float64
	TerminalBufferM float64
	MaxAge          time.Duration
}

func DefaultOptions() Options {
	return Options{MinObservations: 3, MinMovementM: 75, JitterM: 10, MaxGap: 60 * time.Second,
		MaxSpeedMPS: 25, MaxStepM: 1000, TerminalBufferM: 100, MaxAge: 120 * time.Second}
}

type CandidateEvidence struct {
	Candidate
	State       string   `json:"state"`
	DeltaAlongM *float64 `json:"delta_along_m,omitempty"`
	MaxLateralM *float64 `json:"max_lateral_m,omitempty"`
}

type WindowEvidence struct {
	StartGPS   string              `json:"start_gps"`
	EndGPS     string              `json:"end_gps"`
	Seconds    float64             `json:"seconds"`
	RawTravelM float64             `json:"raw_travel_m"`
	Candidates []CandidateEvidence `json:"candidates"`
}

type Result struct {
	Classification string                    `json:"classification"`
	Valid          int                       `json:"valid_observations"`
	Excluded       int                       `json:"excluded_observations"`
	Exclusions     map[string]int            `json:"exclusions,omitempty"`
	Reasons        map[string]int            `json:"reasons,omitempty"`
	Windows        map[string]int            `json:"window_counts,omitempty"`
	Examples       map[string]WindowEvidence `json:"window_examples,omitempty"`
}

func Evaluate(target Target, track Track, paths map[int64]Path, options Options) Result {
	result := Result{Valid: len(track.Samples), Exclusions: track.Excluded,
		Reasons: map[string]int{}, Windows: map[string]int{}, Examples: map[string]WindowEvidence{}}
	for _, count := range track.Excluded {
		result.Excluded += count
	}
	if result.Valid == 0 && result.Excluded == 0 {
		result.Classification = NoObservations
		return result
	}
	if options.MinObservations < 3 {
		result.Classification = Inconclusive
		result.Reasons["invalid_minimum_window_size"]++
		return result
	}
	if result.Valid < options.MinObservations {
		result.Classification = Inconclusive
		result.Reasons["insufficient_valid_observations"]++
		return result
	}

	samples := track.Samples
	from := 0
	for i := 1; i <= len(samples); i++ {
		if i < len(samples) {
			reason := discontinuity(samples[i-1], samples[i], options)
			if reason == "" {
				continue
			}
			result.Reasons[reason]++
		}
		if i-from >= options.MinObservations {
			evaluateSegment(&result, target, samples[from:i], paths, options)
		} else {
			result.Reasons["short_contiguous_segment"]++
		}
		from = i
	}
	result.Classification = ClassifyEvidence(result.Windows)
	if result.Windows[Favorable] > 0 && result.Windows[Contradictory] > 0 {
		result.Reasons["conflicting_temporal_evidence"]++
	}
	return result
}

func ClassifyEvidence(counts map[string]int) string {
	favorable, contradictory := counts[Favorable] > 0, counts[Contradictory] > 0
	switch {
	case favorable && !contradictory:
		return Favorable
	case contradictory && !favorable:
		return Contradictory
	default:
		return Inconclusive
	}
}

func discontinuity(a, b Sample, opt Options) string {
	dt := b.At.Sub(a.At)
	switch {
	case a.Epoch != b.Epoch:
		return "operational_cl_changed"
	case dt <= 0 || dt > opt.MaxGap:
		return "observation_gap"
	default:
		if d := distance(a.Point, b.Point); d > opt.MaxStepM || d/dt.Seconds() > opt.MaxSpeedMPS {
			return "implausible_gps_jump"
		}
		return ""
	}
}

func evaluateSegment(result *Result, target Target, samples []Sample, paths map[int64]Path, opt Options) {
	projected := make([][]projection, len(target.Candidates))
	for i, c := range target.Candidates {
		if path := paths[c.Pattern]; path.length > 0 {
			projected[i] = make([]projection, len(samples))
			for j, sample := range samples {
				projected[i][j] = path.project(sample.Point)
			}
		}
	}
	for first := 0; first+opt.MinObservations <= len(samples); first++ {
		next := first + opt.MinObservations
		points := samples[first:next]
		window := WindowEvidence{StartGPS: points[0].Raw, EndGPS: points[len(points)-1].Raw,
			Seconds: points[len(points)-1].At.Sub(points[0].At).Seconds()}
		for i := 1; i < len(points); i++ {
			window.RawTravelM += distance(points[i-1].Point, points[i].Point)
		}
		for i, c := range target.Candidates {
			evidence := CandidateEvidence{Candidate: c, State: "geometry_unavailable"}
			if projected[i] != nil {
				evidence = candidateEvidence(c, points, projected[i][first:next], paths[c.Pattern].length, opt)
			}
			window.Candidates = append(window.Candidates, evidence)
		}
		category, reason := classifyWindow(target, window, opt)
		result.Windows[category]++
		if reason != "" {
			result.Reasons[reason]++
		}
		if _, exists := result.Examples[category]; !exists {
			result.Examples[category] = window
		}
	}
}

func candidateEvidence(c Candidate, samples []Sample, positions []projection, length float64, opt Options) CandidateEvidence {
	e := CandidateEvidence{Candidate: c}
	delta := positions[len(positions)-1].along - positions[0].along
	maxLateral := 0.0
	off, forward, reverse := 0, 0, 0
	ambiguous, terminal, jump := false, false, false
	for i, p := range positions {
		maxLateral = max(maxLateral, p.lateral)
		if p.lateral > 100 {
			off++
		}
		ambiguous = ambiguous || p.ambiguous
		terminal = terminal || min(p.along, length-p.along) <= opt.TerminalBufferM
		if i == 0 {
			continue
		}
		step := p.along - positions[i-1].along
		if math.Abs(step) > opt.MaxStepM || math.Abs(step)/samples[i].At.Sub(samples[i-1].At).Seconds() > opt.MaxSpeedMPS {
			jump = true
		}
		if step > opt.JitterM {
			forward++
		} else if step < -opt.JitterM {
			reverse++
		}
	}
	e.DeltaAlongM, e.MaxLateralM = &delta, &maxLateral
	switch {
	case off == len(positions):
		e.State = "off_shape"
	case ambiguous:
		e.State = "ambiguous_projection"
	case off > 0:
		e.State = "partial_off_shape"
	case jump:
		e.State = "implausible_longitudinal_jump"
	case delta >= opt.MinMovementM && forward >= 2 && reverse == 0:
		e.State = "forward"
	case delta <= -opt.MinMovementM && reverse >= 2 && forward == 0 && !terminal:
		e.State = "reverse"
	case reverse > 0 && terminal:
		e.State = "possible_terminal_return"
	default:
		e.State = "insufficient_or_mixed_progression"
	}
	return e
}

func classifyWindow(target Target, w WindowEvidence, opt Options) (string, string) {
	if w.RawTravelM < opt.MinMovementM {
		return Inconclusive, "insufficient_gps_displacement"
	}
	proposed, forward := "", 0
	for _, e := range w.Candidates {
		if e.Pattern == target.Proposed.Pattern {
			proposed = e.State
		}
		switch e.State {
		case "forward":
			forward++
		case "off_shape", "reverse":
		default:
			return Inconclusive, e.State
		}
	}
	switch {
	case forward == 1 && proposed == "forward" && len(w.Candidates) > 1:
		return Favorable, ""
	case forward == 1 && proposed == "reverse":
		return Contradictory, ""
	case forward > 1:
		return Inconclusive, "multiple_plausible_candidates"
	default:
		return Inconclusive, "no_discriminating_progression"
	}
}
