package predictions

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mobility_processor/internal/sptrans"
	cache "mobility_processor/internal/valkey_cache"
)

// Synthetic provider/cache and a coordinator model. No network, server or
// production activation. These tests do not execute the Valkey Lua scripts.
type providerFunc func(context.Context, int) (*sptrans.LinePredictions, error)

func (f providerFunc) GetLinePredictions(ctx context.Context, cl int) (*sptrans.LinePredictions, error) {
	return f(ctx, cl)
}

type snapshotStub struct {
	readErr    error
	saveErr    error
	fresh      bool
	snapshot   *cache.PredictionSnapshot
	freshFor   time.Duration
	superseded bool
	reads      atomic.Int32
	saves      atomic.Int32
	save       func(int, int, time.Time, time.Time, *sptrans.LinePredictions, error)
}

func (s *snapshotStub) FreshFor() time.Duration {
	if s.freshFor != 0 {
		return s.freshFor
	}
	return 20 * time.Second
}

func (s *snapshotStub) Read(context.Context, int, int) (cache.PredictionCacheRead, error) {
	s.reads.Add(1)
	if s.readErr != nil {
		return cache.PredictionCacheRead{State: "unavailable"}, s.readErr
	}
	if s.snapshot != nil {
		return cache.PredictionCacheRead{State: "fresh", Snapshot: s.snapshot}, nil
	}
	if s.fresh {
		return cache.PredictionCacheRead{State: "fresh", Snapshot: &cache.PredictionSnapshot{Status: "available"}}, nil
	}
	return cache.PredictionCacheRead{State: "missing"}, nil
}
func (s *snapshotStub) Save(_ context.Context, cl, sl int, start, end time.Time, data *sptrans.LinePredictions, providerErr error) (bool, error) {
	s.saves.Add(1)
	if s.save != nil {
		s.save(cl, sl, start, end, data, providerErr)
	}
	return !s.superseded, s.saveErr
}

type coordinatorStub struct {
	mu              sync.Mutex
	held            map[int]string
	blocked         bool
	failure         bool
	lost            bool
	acquireErr      error
	finishErr       error
	acquisitions    int
	finishes        int
	acquireInterval time.Duration
	backoffBase     time.Duration
	backoffCap      time.Duration
	successInterval time.Duration
}

func (s *coordinatorStub) AcquirePredictionLease(ctx context.Context, cl, sl int, token string, lease, interval time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acquisitions++
	s.acquireInterval = interval
	if s.acquireErr != nil {
		return false, s.acquireErr
	}
	if s.blocked || s.held[cl] != "" {
		return false, nil
	}
	if s.held == nil {
		s.held = map[int]string{}
	}
	s.held[cl] = token
	return true, nil
}
func (s *coordinatorStub) FinishPredictionLease(ctx context.Context, cl, sl int, token string, failed bool, interval, maxBackoff time.Duration, successOverride ...time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finishes++
	s.backoffBase, s.backoffCap = interval, maxBackoff
	s.successInterval = interval
	if len(successOverride) != 0 {
		s.successInterval = successOverride[0]
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if s.finishErr != nil {
		return false, s.finishErr
	}
	if s.lost || s.held[cl] != token {
		return false, nil
	}
	delete(s.held, cl)
	s.blocked = true
	s.failure = failed
	return true, nil
}
func syntheticPrediction() *sptrans.LinePredictions {
	captured := "2026-11-19T23:57:00-03:00"
	return &sptrans.LinePredictions{SptransLineID: 2506, ReferenceTimeRaw: "23:58", Stops: []sptrans.StopPrediction{{StopCode: 880001,
		Vehicles: []sptrans.VehiclePrediction{{Prefix: "00017", ArrivalTimeRaw: "00:03", CapturedAtRaw: &captured}}}}}
}
func collectorFixture(t *testing.T, provider Provider, snapshots *snapshotStub, coordinator *coordinatorStub, options Options) *Collector {
	t.Helper()
	c, err := NewCollector(provider, snapshots, coordinator, options)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCollectorRefreshOptions(t *testing.T) {
	for _, tt := range []struct {
		name, ahead, interval string
		freshFor              time.Duration
		valid                 bool
	}{
		{name: "default", valid: true},
		{name: "explicit off", ahead: "0s", valid: true},
		{name: "opt in", ahead: "5s", interval: "14s", valid: true},
		{name: "invalid duration", ahead: "5", interval: "14s"},
		{name: "negative lead", ahead: "-1s", interval: "14s"},
		{name: "missing interval", ahead: "5s"},
		{name: "missing lead", interval: "14s"},
		{name: "before worker floor", ahead: "5s", interval: "4999ms"},
		{name: "submillisecond interval", ahead: "5s", interval: "5s1us"},
		{name: "interval outside freshness", ahead: "5s", interval: "20s"},
		{name: "lead outside freshness", ahead: "20s", interval: "14s"},
		{name: "incompatible custom cache", ahead: "5s", interval: "14s", freshFor: 12 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			options, err := ParseRefreshOptions(tt.ahead, tt.interval)
			if err == nil {
				_, err = NewCollector(providerFunc(nil), &snapshotStub{freshFor: tt.freshFor}, &coordinatorStub{}, options)
			}
			if (tt.valid && err != nil) || (!tt.valid && !errors.Is(err, ErrConfiguration)) {
				t.Fatalf("valid = %v, err = %v", tt.valid, err)
			}
		})
	}
}

func TestCollectorEarlyRefreshEligibility(t *testing.T) {
	fetched := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	optIn := Options{RefreshAhead: 5 * time.Second, RefreshInterval: 14 * time.Second}
	for _, tt := range []struct {
		name, status, outcome string
		options               Options
		age                   time.Duration
		blocked               bool
	}{
		{"default keeps fresh", "available", "cached", Options{}, 19 * time.Second, false},
		{"before window", "available", "cached", optIn, 15*time.Second - time.Nanosecond, false},
		{"at boundary but throttled", "available", "throttled", optIn, 15 * time.Second, true},
		{"at boundary and allowed", "available", "collected", optIn, 15 * time.Second, false},
		{"empty can renew", "empty", "collected", optIn, 16 * time.Second, false},
		{"provider error stays cached", "provider_error", "cached", optIn, 19 * time.Second, false},
		{"future fetched_at stays cached", "available", "cached", optIn, -time.Nanosecond, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := &cache.PredictionSnapshot{Status: tt.status, FetchedAt: fetched, ValidUntil: fetched.Add(20 * time.Second)}
			snapshots := &snapshotStub{snapshot: snapshot}
			coordinator := &coordinatorStub{blocked: tt.blocked}
			calls := 0
			c := collectorFixture(t, providerFunc(func(context.Context, int) (*sptrans.LinePredictions, error) {
				calls++
				if snapshots.saves.Load() != 0 || snapshot.ValidUntil != fetched.Add(20*time.Second) {
					t.Fatal("previous snapshot changed before collection finished")
				}
				return syntheticPrediction(), nil
			}), snapshots, coordinator, tt.options)
			c.now = func() time.Time { return fetched.Add(tt.age) }
			got, err := c.Collect(context.Background(), 2506, 1)
			if err != nil || got.Outcome != tt.outcome {
				t.Fatalf("outcome = %s, err = %v", got.Outcome, err)
			}
			if tt.outcome == "cached" && coordinator.acquisitions != 0 {
				t.Fatal("fresh snapshot outside the renewal policy acquired a lease")
			}
			if tt.outcome == "throttled" && (coordinator.acquisitions != 1 || calls != 0) {
				t.Fatal("lease guard was bypassed")
			}
			if tt.outcome == "collected" && (calls != 1 || snapshots.saves.Load() != 1 || !got.Saved ||
				coordinator.acquireInterval != 20*time.Second || coordinator.successInterval != 14*time.Second) {
				t.Fatal("early renewal did not preserve acquisition guard or use the configured success interval")
			}
		})
	}
}

func TestCollectorRefreshCooldownRequiresPublishedSuccess(t *testing.T) {
	optIn := Options{RefreshAhead: 5 * time.Second, RefreshInterval: 14 * time.Second}
	for _, tt := range []struct {
		name, outcome string
		options       Options
		superseded    bool
		wantErr       error
	}{
		{name: "default success", outcome: "collected"},
		{name: "superseded write", outcome: "superseded", options: optIn, superseded: true},
		{name: "provider failure", outcome: "provider_error", options: optIn, wantErr: ErrProvider},
	} {
		t.Run(tt.name, func(t *testing.T) {
			snapshots, coordinator := &snapshotStub{superseded: tt.superseded}, &coordinatorStub{}
			c := collectorFixture(t, providerFunc(func(context.Context, int) (*sptrans.LinePredictions, error) {
				if tt.wantErr != nil {
					return nil, errors.New("synthetic provider failure")
				}
				return syntheticPrediction(), nil
			}), snapshots, coordinator, tt.options)
			got, err := c.Collect(context.Background(), 2506, 1)
			if !errors.Is(err, tt.wantErr) || got.Outcome != tt.outcome || coordinator.failure != (tt.wantErr != nil) ||
				coordinator.successInterval != 20*time.Second || coordinator.backoffBase != 20*time.Second || coordinator.backoffCap != 5*time.Minute {
				t.Fatalf("outcome = %s, err = %v, cooldown = %s, base = %s, cap = %s",
					got.Outcome, err, coordinator.successInterval, coordinator.backoffBase, coordinator.backoffCap)
			}
		})
	}
}

func TestCollectorExplicitOnlyValidatesBeforeAnyIO(t *testing.T) {
	snapshots, coordinator := &snapshotStub{}, &coordinatorStub{}
	var calls atomic.Int32
	provider := providerFunc(func(context.Context, int) (*sptrans.LinePredictions, error) {
		calls.Add(1)
		return syntheticPrediction(), nil
	})
	c := collectorFixture(t, provider, snapshots, coordinator, Options{})
	if calls.Load() != 0 || snapshots.reads.Load() != 0 || coordinator.acquisitions != 0 {
		t.Fatal("construction activated collection")
	}
	for _, identity := range [][2]int{{0, 1}, {2506, 0}, {2506, 3}} {
		if _, err := c.Collect(context.Background(), identity[0], identity[1]); !errors.Is(err, cache.ErrPredictionIdentity) {
			t.Fatal(err)
		}
	}
	if calls.Load() != 0 || snapshots.reads.Load() != 0 {
		t.Fatal("invalid identity reached provider/cache")
	}
}

func TestCollectorRejectsUnsafeLeaseAndEnforcesLocalConcurrencyLimit(t *testing.T) {
	snapshots, coordinator := &snapshotStub{}, &coordinatorStub{}
	provider := providerFunc(func(context.Context, int) (*sptrans.LinePredictions, error) {
		t.Fatal("busy collector called provider")
		return nil, nil
	})
	if _, err := NewCollector(provider, snapshots, coordinator, Options{Timeout: time.Second, LeaseTTL: time.Millisecond}); !errors.Is(err, ErrConfiguration) {
		t.Fatal(err)
	}
	c := collectorFixture(t, provider, snapshots, coordinator, Options{MaxConcurrent: 1})
	c.slots <- struct{}{}
	result, err := c.Collect(context.Background(), 2506, 1)
	<-c.slots
	if err != nil || result.Outcome != "busy" || snapshots.reads.Load() != 0 {
		t.Fatal(result, err)
	}
}

func TestCollectorPreservesRawForecastAndAttemptTimes(t *testing.T) {
	snapshots, coordinator := &snapshotStub{}, &coordinatorStub{}
	snapshots.save = func(cl, sl int, start, end time.Time, data *sptrans.LinePredictions, err error) {
		if cl != 2506 || sl != 1 || err != nil || start.IsZero() || end.Before(start) || data.ReferenceTimeRaw != "23:58" ||
			data.Stops[0].StopCode != 880001 || data.Stops[0].Vehicles[0].Prefix != "00017" || data.Stops[0].Vehicles[0].ArrivalTimeRaw != "00:03" {
			t.Fatal("lost source identity/clocks")
		}
	}
	c := collectorFixture(t, providerFunc(func(context.Context, int) (*sptrans.LinePredictions, error) { return syntheticPrediction(), nil }), snapshots, coordinator, Options{})
	result, err := c.Collect(context.Background(), 2506, 1)
	if err != nil || !result.Saved || result.Outcome != "collected" || result.SnapshotStatus != "available" || coordinator.failure || coordinator.finishes != 1 {
		t.Fatal(result, err)
	}
}

func TestCollectorEmptyAndProviderErrorsAreDistinct(t *testing.T) {
	for _, providerErr := range []error{nil, sptrans.ErrAuthentication, sptrans.ErrTransport} {
		snapshots, coordinator := &snapshotStub{}, &coordinatorStub{}
		snapshots.save = func(_, _ int, _, _ time.Time, data *sptrans.LinePredictions, err error) {
			if providerErr != nil && (data != nil || !errors.Is(err, providerErr)) {
				t.Fatal("provider failure became an empty success")
			}
		}
		c := collectorFixture(t, providerFunc(func(context.Context, int) (*sptrans.LinePredictions, error) {
			if providerErr != nil {
				return nil, providerErr
			}
			return &sptrans.LinePredictions{SptransLineID: 2506, ReferenceTimeRaw: "12:00", Stops: []sptrans.StopPrediction{}}, nil
		}), snapshots, coordinator, Options{})
		result, err := c.Collect(context.Background(), 2506, 1)
		if providerErr == nil {
			if err != nil || result.SnapshotStatus != "empty" || coordinator.failure {
				t.Fatal(result, err)
			}
		} else {
			if !errors.Is(err, providerErr) || !coordinator.failure || result.Outcome != "provider_error" {
				t.Fatal(result, err)
			}
		}
	}
}

func TestCollectorFailsClosedOnCacheOrCoordinationErrors(t *testing.T) {
	provider := providerFunc(func(context.Context, int) (*sptrans.LinePredictions, error) {
		t.Fatal("uncoordinated provider call")
		return nil, nil
	})
	for _, setup := range []struct {
		readErr, acquireErr error
		fresh, blocked      bool
	}{
		{readErr: errors.New("synthetic secret")}, {acquireErr: errors.New("synthetic secret")}, {fresh: true}, {blocked: true},
	} {
		snapshots := &snapshotStub{readErr: setup.readErr, fresh: setup.fresh}
		coordinator := &coordinatorStub{acquireErr: setup.acquireErr, blocked: setup.blocked}
		c := collectorFixture(t, provider, snapshots, coordinator, Options{})
		result, err := c.Collect(context.Background(), 2506, 1)
		if setup.readErr != nil && !errors.Is(err, ErrCache) {
			t.Fatal(err)
		}
		if setup.acquireErr != nil && !errors.Is(err, ErrCoordination) {
			t.Fatal(err)
		}
		if setup.fresh && result.Outcome != "cached" {
			t.Fatal(result)
		}
		if setup.blocked && result.Outcome != "throttled" {
			t.Fatal(result)
		}
	}
}

func TestCollectorSharedLeasePreventsConcurrentFetchAcrossInstances(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	provider := providerFunc(func(ctx context.Context, _ int) (*sptrans.LinePredictions, error) {
		calls.Add(1)
		close(entered)
		select {
		case <-release:
			return syntheticPrediction(), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	coordinator := &coordinatorStub{}
	a := collectorFixture(t, provider, &snapshotStub{}, coordinator, Options{})
	b := collectorFixture(t, provider, &snapshotStub{}, coordinator, Options{})
	done := make(chan error, 1)
	go func() { _, err := a.Collect(context.Background(), 2506, 1); done <- err }()
	<-entered
	result, err := b.Collect(context.Background(), 2506, 1)
	if err != nil || result.Outcome != "throttled" || calls.Load() != 1 {
		t.Fatal(result, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	result, err = b.Collect(context.Background(), 2506, 1)
	if err != nil || result.Outcome != "throttled" || calls.Load() != 1 {
		t.Fatal("cooldown ignored", result, err)
	}
}

func TestCollectorCancellationTimeoutAndBoundedCleanup(t *testing.T) {
	snapshots, coordinator := &snapshotStub{}, &coordinatorStub{}
	c := collectorFixture(t, providerFunc(func(ctx context.Context, _ int) (*sptrans.LinePredictions, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}), snapshots, coordinator, Options{Timeout: 50 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Collect(ctx, 2506, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	result, err := c.Collect(context.Background(), 2506, 1)
	if !errors.Is(err, context.DeadlineExceeded) || result.AttemptFinishedAt.IsZero() || snapshots.saves.Load() != 0 || !coordinator.failure || coordinator.finishes != 1 {
		t.Fatal(result, err)
	}
}

func TestCollectorSaveFailureSupersededAndLostLease(t *testing.T) {
	provider := providerFunc(func(context.Context, int) (*sptrans.LinePredictions, error) { return syntheticPrediction(), nil })
	for _, tc := range []struct {
		saveErr          error
		superseded, lost bool
	}{
		{saveErr: cache.ErrPredictionStore}, {superseded: true}, {lost: true},
	} {
		snapshots := &snapshotStub{saveErr: tc.saveErr, superseded: tc.superseded}
		coordinator := &coordinatorStub{lost: tc.lost}
		c := collectorFixture(t, provider, snapshots, coordinator, Options{})
		result, err := c.Collect(context.Background(), 2506, 1)
		if tc.saveErr != nil && (!errors.Is(err, ErrCache) || !coordinator.failure) {
			t.Fatal(result, err)
		}
		if tc.superseded && (err != nil || result.Outcome != "superseded" || result.Saved) {
			t.Fatal(result, err)
		}
		if tc.lost && !errors.Is(err, ErrLeaseLost) {
			t.Fatal(err)
		}
	}
}
