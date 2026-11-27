package gpshistory

import (
	"errors"
	"math"
	"sync"
	"testing"
	"time"
)

func instant() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) }

func observation(at time.Time, along float64) Observation {
	direction := 0
	return Observation{Identity: Identity{OperationalLineID: 7, SptransLineID: 99, SptransDirection: 2,
		VehiclePrefix: "000bus-A", FeedVersionID: 10, PatternID: 20, GTFSDirectionID: &direction,
		JourneyInstanceID: "synthetic-run-A", LapIndex: 0}, ObservedAt: at, AlongM: along,
		ShapeLengthM: 5000, MatchStatus: "matched", LateralDistanceM: 3}
}

func window(t *testing.T, options Options) *Window {
	t.Helper()
	w, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func appendOK(t *testing.T, w *Window, value Observation, now time.Time) {
	t.Helper()
	if err := w.Append(value, now); err != nil {
		t.Fatal(err)
	}
}

func TestFirstSecondAndBoundedWindow(t *testing.T) {
	now := instant()
	w := window(t, Options{})
	appendOK(t, w, observation(now.Add(-20*time.Second), 100), now)
	if len(w.Snapshot(now).Observations) != 1 {
		t.Fatal("first observation missing")
	}
	appendOK(t, w, observation(now.Add(-10*time.Second), 200), now)
	appendOK(t, w, observation(now, 300), now)
	s := w.Snapshot(now)
	if len(s.Observations) != 2 || s.Observations[0].AlongM != 200 || s.Observations[1].AlongM != 300 {
		t.Fatal("window did not rotate", s)
	}
	if !s.ExpiresAt.Equal(now.Add(80 * time.Second)) {
		t.Fatal("pair expiry must respect oldest included observation")
	}
}

func TestExpiryUsesSourceTimestampAndDuplicateDoesNotRenew(t *testing.T) {
	now := instant()
	w := window(t, Options{TTL: 30 * time.Second})
	a := observation(now, 100)
	b := observation(now.Add(10*time.Second), 200)
	appendOK(t, w, a, now)
	appendOK(t, w, b, b.ObservedAt)
	if err := w.Append(b, now.Add(25*time.Second)); !errors.Is(err, ErrDuplicate) {
		t.Fatal(err)
	}
	if len(w.Snapshot(now.Add(29*time.Second)).Observations) != 2 ||
		len(w.Snapshot(now.Add(30*time.Second)).Observations) != 1 ||
		len(w.Snapshot(now.Add(40*time.Second)).Observations) != 0 {
		t.Fatal("reads or duplicate extended observation lifetime")
	}
	if err := w.Append(a, now.Add(40*time.Second)); !errors.Is(err, ErrTime) {
		t.Fatal("expired observation accepted", err)
	}
}

func TestNewContextStartsSingleObservationWithoutMixing(t *testing.T) {
	changes := map[string]func(*Observation){
		"line":           func(o *Observation) { o.OperationalLineID++ },
		"cl":             func(o *Observation) { o.SptransLineID++ },
		"direction":      func(o *Observation) { o.SptransDirection = 1 },
		"vehicle":        func(o *Observation) { o.VehiclePrefix = "other-bus" },
		"feed":           func(o *Observation) { o.FeedVersionID++ },
		"pattern":        func(o *Observation) { o.PatternID++ },
		"gtfs_direction": func(o *Observation) { *o.GTFSDirectionID = 1 },
		"trip":           func(o *Observation) { o.JourneyInstanceID = "synthetic-run-B" },
		"lap":            func(o *Observation) { o.LapIndex++ },
		"shape":          func(o *Observation) { o.ShapeLengthM++ },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			now := instant()
			w := window(t, Options{})
			appendOK(t, w, observation(now.Add(-10*time.Second), 100), now)
			next := observation(now, 200)
			change(&next)
			appendOK(t, w, next, now)
			s := w.Snapshot(now)
			if len(s.Observations) != 1 || !sameIdentity(s.Observations[0].Identity, next.Identity) {
				t.Fatal("mixed contexts", s)
			}
		})
	}
}

func TestDuplicateOldAndConflictingTimestamps(t *testing.T) {
	now := instant()
	w := window(t, Options{})
	old := observation(now.Add(-10*time.Second), 100)
	latest := observation(now, 200)
	appendOK(t, w, old, now)
	appendOK(t, w, latest, now)
	if err := w.Append(old, now); !errors.Is(err, ErrOrder) {
		t.Fatal(err)
	}
	if len(w.Snapshot(now).Observations) != 2 {
		t.Fatal("old response replaced newer data")
	}
	latest.AlongM++
	if err := w.Append(latest, now); !errors.Is(err, ErrConflict) || len(w.Snapshot(now).Observations) != 0 {
		t.Fatal("conflicting duplicate must invalidate pair", err)
	}
}

func TestInvalidProjectionContinuityAndMovementInvalidatePair(t *testing.T) {
	changes := map[string]struct {
		change func(*Observation)
		want   error
	}{
		"no_trip":     {func(o *Observation) { o.JourneyInstanceID = "" }, ErrIdentity},
		"ambiguous":   {func(o *Observation) { o.ProjectionAmbiguous = true }, ErrProjection},
		"unconfirmed": {func(o *Observation) { o.MatchStatus = "provisional" }, ErrProjection},
		"off_shape":   {func(o *Observation) { o.LateralDistanceM = 101 }, ErrProjection},
		"nan":         {func(o *Observation) { o.AlongM = math.NaN() }, ErrProjection},
		"infinity":    {func(o *Observation) { o.ShapeLengthM = math.Inf(1) }, ErrProjection},
		"regression":  {func(o *Observation) { o.AlongM = 90 }, ErrMovement},
		"jump":        {func(o *Observation) { o.AlongM = 2000 }, ErrMovement},
		"speed":       {func(o *Observation) { o.AlongM = 400 }, ErrMovement},
	}
	for name, test := range changes {
		t.Run(name, func(t *testing.T) {
			now := instant()
			w := window(t, Options{})
			appendOK(t, w, observation(now.Add(-10*time.Second), 100), now)
			bad := observation(now, 200)
			test.change(&bad)
			if err := w.Append(bad, now); !errors.Is(err, test.want) || len(w.Snapshot(now).Observations) != 0 {
				t.Fatal("unsafe pair survived", err)
			}
			if err := w.Append(observation(now.Add(-time.Second), 100), now); !errors.Is(err, ErrOrder) {
				t.Fatal("late reply resurrected history after invalidation", err)
			}
		})
	}
}

func TestGapResetStationaryFutureAndDefensiveCopies(t *testing.T) {
	now := instant()
	w := window(t, Options{MaxGap: 5 * time.Second})
	appendOK(t, w, observation(now.Add(-10*time.Second), 100), now)
	value := observation(now, 100)
	appendOK(t, w, value, now)
	if len(w.Snapshot(now).Observations) != 1 {
		t.Fatal("long gap did not reset pair")
	}
	*value.GTFSDirectionID = 1
	s := w.Snapshot(now)
	if *s.Observations[0].GTFSDirectionID != 0 {
		t.Fatal("input pointer changed stored identity")
	}
	*s.Observations[0].GTFSDirectionID = 1
	if *w.Snapshot(now).Observations[0].GTFSDirectionID != 0 {
		t.Fatal("reader changed stored identity")
	}
	appendOK(t, w, observation(now.Add(time.Second), 100), now.Add(time.Second))
	if len(w.Snapshot(now.Add(time.Second)).Observations) != 2 {
		t.Fatal("stationary observations should be retained without inventing motion")
	}
	if err := w.Append(observation(now.Add(2*time.Second), 100), now); !errors.Is(err, ErrTime) {
		t.Fatal("future source time accepted", err)
	}
	if err := w.Append(observation(time.Time{}, 100), now); !errors.Is(err, ErrTime) {
		t.Fatal("missing source timestamp accepted", err)
	}
	if err := w.Append(observation(now.Add(time.Nanosecond), 100), now.Add(time.Nanosecond)); !errors.Is(err, ErrTime) {
		t.Fatal("timestamp precision incompatible with PHP accepted", err)
	}
}

func TestConcurrentLocalUpdatesStayBoundedAndKeepNewest(t *testing.T) {
	now := instant()
	w := window(t, Options{})
	var workers sync.WaitGroup
	for i := 0; i < 20; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			value := observation(now.Add(time.Duration(i-20)*100*time.Millisecond), 100+float64(i))
			if err := w.Append(value, now); err != nil && !errors.Is(err, ErrOrder) {
				t.Errorf("unexpected update error: %v", err)
			}
		}(i)
	}
	workers.Wait()
	s := w.Snapshot(now)
	if len(s.Observations) < 1 || len(s.Observations) > 2 || s.Observations[len(s.Observations)-1].AlongM != 119 {
		t.Fatal("unbounded or stale concurrent result", s)
	}
}

func TestInvalidLimitsRejected(t *testing.T) {
	for _, options := range []Options{{TTL: -time.Second}, {TTL: 6 * time.Minute}, {MaxSpeedMPS: math.NaN()},
		{MaxLateralM: 101}, {TTL: time.Second, MaxGap: 2 * time.Second}} {
		if _, err := New(options); !errors.Is(err, ErrOptions) {
			t.Fatal("unsafe options accepted", options, err)
		}
	}
}
