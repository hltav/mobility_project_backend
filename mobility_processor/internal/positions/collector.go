package positions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"time"

	"mobility_processor/internal/sptrans"
	cache "mobility_processor/internal/valkey_cache"
)

type Provider interface {
	GetBusPositionsByLineContext(
		context.Context,
		int,
	) ([]sptrans.BusPosition, error)
}

type SnapshotStore interface {
	AcquirePositionsLease(
		context.Context,
		int,
		string,
		time.Duration,
	) (bool, error)

	FinishPositionsLease(
		context.Context,
		int,
		string,
		bool,
		[]cache.CachedBusPosition,
		time.Duration,
	) (bool, error)
}

type PositionsCollector struct {
	provider Provider
	store    SnapshotStore
}

func NewCollector(provider Provider, store SnapshotStore) (*PositionsCollector, error) {
	if provider == nil || store == nil {
		return nil, errors.New("positions provider and store required")
	}

	return &PositionsCollector{provider: provider, store: store}, nil
}

func (c *PositionsCollector) Collect(ctx context.Context, cl int) (collectErr error) {
	if cl <= 0 {
		return errors.New("invalid line id")
	}

	var tokenBytes [16]byte

	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return err
	}

	token := hex.EncodeToString(tokenBytes[:])

	acquired, err := c.store.AcquirePositionsLease(ctx, cl, token, 20*time.Second)

	if err != nil {
		return err
	}

	if !acquired {
		return nil
	}

	started := time.Now()

	var snapshot []cache.CachedBusPosition
	success := false

	defer func() {
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()

		cooldown := 10 * time.Second

		if !success {
			cooldown = 15 * time.Second
		}

		stored, err := c.store.FinishPositionsLease(finishCtx, cl, token, success, snapshot, cooldown)

		if err != nil || !stored {
			log.Printf("[positions] finish failed cl=%d", cl)
			collectErr = errors.Join(collectErr, errors.New("positions snapshot finalization failed"), err)
			return
		}

		log.Printf(
			"[positions] cl=%d vehicles=%d success=%t duration=%s",
			cl,
			len(snapshot),
			success,
			time.Since(started),
		)
	}()

	positions, err := c.provider.GetBusPositionsByLineContext(ctx, cl)

	if err != nil {
		return err
	}

	if positions == nil {
		return errors.New("incomplete positions response")
	}

	snapshot = make([]cache.CachedBusPosition, 0, len(positions))

	for _, p := range positions {
		snapshot = append(snapshot, cache.CachedBusPosition{
			Prefix: p.Prefix, Accessible: p.Accessible, CapturedAt: p.CapturedAt, Lat: p.Latitude, Lng: p.Longitude,
		},
		)
	}

	success = true

	return nil
}
