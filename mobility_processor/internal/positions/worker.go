package positions

import (
	"context"
	"errors"
	"sync"
	"time"
)

type Collector interface {
	Collect(context.Context, int) error
}

type demand struct {
	seen      time.Time
	attempted time.Time
	running   bool
}

type DemandWorker struct {
	collector Collector

	mu    sync.Mutex
	lines map[int]demand

	ttl      time.Duration
	interval time.Duration
	refresh  time.Duration
	limit    int
	workers  int
}

func NewDemandWorker(collector Collector) (*DemandWorker, error) {
	if collector == nil {
		return nil, errors.New("positions collector required")
	}

	return &DemandWorker{
		collector: collector,
		lines:     make(map[int]demand),
		ttl:       2 * time.Minute,
		interval:  time.Second,
		refresh:   10 * time.Second,
		limit:     256,
		workers:   4,
	}, nil
}

func (w *DemandWorker) RecordDemand(cl int) bool {
	if cl <= 0 {
		return false
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	now := time.Now()

	w.prune(now)

	d, exists := w.lines[cl]

	if !exists && len(w.lines) >= w.limit {
		return false
	}

	d.seen = now
	w.lines[cl] = d

	return true
}

func (w *DemandWorker) prune(now time.Time) {
	for cl, d := range w.lines {
		if !d.running && !now.Before(d.seen.Add(w.ttl)) {
			delete(w.lines, cl)
		}
	}
}

func (w *DemandWorker) next() int {
	w.mu.Lock()
	defer w.mu.Unlock()

	now := time.Now()

	w.prune(now)

	chosen := 0
	var oldest time.Time

	for cl, d := range w.lines {
		if d.running || !now.Before(d.seen.Add(w.ttl)) {
			continue
		}

		if !d.attempted.IsZero() &&
			now.Before(d.attempted.Add(w.refresh)) {
			continue
		}

		if chosen == 0 ||
			d.attempted.Before(oldest) ||
			(d.attempted.Equal(oldest) && cl < chosen) {

			chosen = cl
			oldest = d.attempted
		}
	}

	if chosen != 0 {
		d := w.lines[chosen]
		d.attempted = now
		d.running = true
		w.lines[chosen] = d
	}

	return chosen
}

func (w *DemandWorker) finish(cl int) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if d, exists := w.lines[cl]; exists {
		d.running = false
		w.lines[cl] = d
	}
}

func (w *DemandWorker) Run(ctx context.Context) {
	var wg sync.WaitGroup

	for i := 0; i < w.workers; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			ticker := time.NewTicker(w.interval)
			defer ticker.Stop()

			for {
				select {
				case <-ctx.Done():
					return

				case <-ticker.C:
					if ctx.Err() != nil {
						return
					}

					cl := w.next()
					if cl == 0 {
						continue
					}

					func() {
						defer w.finish(cl)

						requestCtx, cancel :=
							context.WithTimeout(
								ctx,
								12*time.Second,
							)

						defer cancel()

						_ = w.collector.Collect(
							requestCtx, cl,
						)
					}()
				}
			}
		}()
	}

	wg.Wait()
}
