// Package gpshistory maintains a bounded, isolated window of trusted projected
// observations. It has no runtime integration, network, cache or ETA side effects.
package gpshistory

import (
	"errors"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrOptions    = errors.New("gps history: invalid limits")
	ErrIdentity   = errors.New("gps history: identity or journey continuity missing")
	ErrProjection = errors.New("gps history: invalid or ambiguous projection")
	ErrTime       = errors.New("gps history: invalid, future or expired timestamp")
	ErrDuplicate  = errors.New("gps history: duplicate timestamp")
	ErrConflict   = errors.New("gps history: conflicting duplicate observation")
	ErrOrder      = errors.New("gps history: timestamp regressed")
	ErrMovement   = errors.New("gps history: regressive progress or position jump")
)

type Identity struct {
	OperationalLineID int64  `json:"operational_line_id"`
	SptransLineID     int64  `json:"sptrans_line_id"`
	SptransDirection  int    `json:"sptrans_direction"`
	VehiclePrefix     string `json:"vehicle_prefix"`
	FeedVersionID     int64  `json:"feed_version_id"`
	PatternID         int64  `json:"pattern_id"`
	GTFSDirectionID   *int   `json:"gtfs_direction_id"`
	// Supplied by an independently validated producer, never inferred here.
	JourneyInstanceID string `json:"journey_instance_id"`
	LapIndex          int64  `json:"lap_index"`
}

type Observation struct {
	Identity
	ObservedAt          time.Time `json:"observed_at"`
	AlongM              float64   `json:"along_m"`
	ShapeLengthM        float64   `json:"shape_length_m"`
	MatchStatus         string    `json:"match_status"`
	ProjectionAmbiguous bool      `json:"projection_ambiguous"`
	LateralDistanceM    float64   `json:"lateral_distance_m"`
}

type Options struct {
	TTL         time.Duration
	MaxGap      time.Duration
	MaxSpeedMPS float64
	MaxJumpM    float64
	MaxLateralM float64
}

type Snapshot struct {
	Observations []Observation `json:"observations"`
	ExpiresAt    time.Time     `json:"expires_at"`
}

// Window holds at most two observations for one stream, never an unbounded map.
// Its mutex is process-local, not a distributed Valkey lock.
type Window struct {
	mu       sync.Mutex
	options  Options
	values   [2]Observation
	count    int
	latestAt time.Time
}

func New(options Options) (*Window, error) {
	if options.TTL == 0 {
		options.TTL = 90 * time.Second
	}
	if options.MaxGap == 0 {
		options.MaxGap = min(60*time.Second, options.TTL)
	}
	if options.MaxSpeedMPS == 0 {
		options.MaxSpeedMPS = 25
	}
	if options.MaxJumpM == 0 {
		options.MaxJumpM = 1000
	}
	if options.MaxLateralM == 0 {
		options.MaxLateralM = 100
	}
	if options.TTL <= 0 || options.TTL > 5*time.Minute || options.MaxGap <= 0 || options.MaxGap > options.TTL ||
		!positive(options.MaxSpeedMPS) || options.MaxSpeedMPS > 40 ||
		!positive(options.MaxJumpM) || options.MaxJumpM > 3000 ||
		!positive(options.MaxLateralM) || options.MaxLateralM > 100 {
		return nil, ErrOptions
	}
	return &Window{options: options}, nil
}

// Append atomically validates and rotates the local pair. Rejected duplicate/old
// observations never renew expiry. A newer incompatible context starts a new pair.
func (w *Window) Append(observation Observation, now time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.expire(now)
	if now.IsZero() || observation.ObservedAt.IsZero() || observation.ObservedAt.Nanosecond()%1000 != 0 || observation.ObservedAt.After(now) ||
		now.Sub(observation.ObservedAt) >= w.options.TTL {
		return ErrTime
	}
	if !w.latestAt.IsZero() {
		if observation.ObservedAt.Equal(w.latestAt) {
			if w.count > 0 {
				last := w.values[w.count-1]
				if !sameIdentity(last.Identity, observation.Identity) || observation.AlongM != last.AlongM ||
					observation.ShapeLengthM != last.ShapeLengthM || observation.MatchStatus != last.MatchStatus ||
					observation.ProjectionAmbiguous != last.ProjectionAmbiguous || observation.LateralDistanceM != last.LateralDistanceM {
					w.clear()
					return ErrConflict
				}
			}
			return ErrDuplicate
		}
		if observation.ObservedAt.Before(w.latestAt) {
			return ErrOrder
		}
	}
	// Keep ordering even after invalidating the pair, preventing late replies from
	// resurrecting observations older than a known context/projection reset.
	w.latestAt = observation.ObservedAt
	if !validIdentity(observation.Identity) {
		w.clear()
		return ErrIdentity
	}
	if observation.MatchStatus != "matched" || observation.ProjectionAmbiguous ||
		!finite(observation.AlongM) || observation.AlongM < 0 ||
		!positive(observation.ShapeLengthM) || observation.AlongM > observation.ShapeLengthM ||
		!finite(observation.LateralDistanceM) || observation.LateralDistanceM < 0 || observation.LateralDistanceM > w.options.MaxLateralM {
		w.clear()
		return ErrProjection
	}
	if w.count > 0 {
		last := w.values[w.count-1]
		gap := observation.ObservedAt.Sub(last.ObservedAt)
		if !sameIdentity(last.Identity, observation.Identity) ||
			math.Abs(last.ShapeLengthM-observation.ShapeLengthM) > 0.000001 || gap > w.options.MaxGap {
			w.clear()
		} else {
			progress := observation.AlongM - last.AlongM
			if progress < 0 || progress > w.options.MaxJumpM || progress/gap.Seconds() > w.options.MaxSpeedMPS {
				// Invalidate the old movement window; never keep its speed after a reset/jump.
				w.clear()
				return ErrMovement
			}
		}
	}
	if w.count == 2 {
		w.values[0] = w.values[1]
		w.count = 1
	}
	w.values[w.count] = clone(observation)
	w.count++
	return nil
}

// Snapshot expires observations against source time, not read/ingestion time.
// Cleanup is lazy. An owner must release inactive Window instances; no timers run.
func (w *Window) Snapshot(now time.Time) Snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.expire(now)
	if now.IsZero() || w.count == 0 || w.values[w.count-1].ObservedAt.After(now) {
		return Snapshot{Observations: []Observation{}}
	}
	result := Snapshot{Observations: make([]Observation, w.count),
		ExpiresAt: w.values[0].ObservedAt.Add(w.options.TTL)}
	for i := 0; i < w.count; i++ {
		result.Observations[i] = clone(w.values[i])
	}
	return result
}

func (w *Window) expire(now time.Time) {
	if !w.latestAt.IsZero() && now.Sub(w.latestAt) >= w.options.TTL {
		w.latestAt = time.Time{}
	}
	for w.count > 0 && now.Sub(w.values[0].ObservedAt) >= w.options.TTL {
		w.values[0] = w.values[1]
		w.values[1] = Observation{}
		w.count--
	}
}

func (w *Window) clear() {
	w.values = [2]Observation{}
	w.count = 0
}

func validIdentity(id Identity) bool {
	validText := func(s string) bool { return len(s) <= 128 && utf8.ValidString(s) && strings.TrimSpace(s) != "" }
	return id.OperationalLineID > 0 && id.SptransLineID > 0 && (id.SptransDirection == 1 || id.SptransDirection == 2) &&
		id.FeedVersionID > 0 && id.PatternID > 0 && id.LapIndex >= 0 &&
		validText(id.VehiclePrefix) && validText(id.JourneyInstanceID) &&
		(id.GTFSDirectionID == nil || *id.GTFSDirectionID == 0 || *id.GTFSDirectionID == 1)
}

func sameIdentity(a, b Identity) bool {
	directionEqual := a.GTFSDirectionID == nil && b.GTFSDirectionID == nil ||
		a.GTFSDirectionID != nil && b.GTFSDirectionID != nil && *a.GTFSDirectionID == *b.GTFSDirectionID
	return a.OperationalLineID == b.OperationalLineID && a.SptransLineID == b.SptransLineID &&
		a.SptransDirection == b.SptransDirection && a.VehiclePrefix == b.VehiclePrefix &&
		a.FeedVersionID == b.FeedVersionID && a.PatternID == b.PatternID && directionEqual &&
		a.JourneyInstanceID == b.JourneyInstanceID && a.LapIndex == b.LapIndex
}

func clone(observation Observation) Observation {
	if observation.GTFSDirectionID != nil {
		direction := *observation.GTFSDirectionID
		observation.GTFSDirectionID = &direction
	}
	return observation
}

func finite(value float64) bool   { return !math.IsNaN(value) && !math.IsInf(value, 0) }
func positive(value float64) bool { return finite(value) && value > 0 }
