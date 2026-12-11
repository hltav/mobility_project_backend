package repositories

import (
	"context"
	"fmt"

	"go.laravel.com/redis"

	"app/models"
)

// Snapshot only reads the shared cache. The live positions endpoint obtains
// fresh observations from the Processor and owns the snapshot refresh.
func (VehicleProgress) Snapshot(ctx context.Context, sptransLineID int64) []models.VehicleObservation {
	key := fmt.Sprintf("buses:line:%d", sptransLineID)
	raw, err := redis.From(ctx).Get(ctx, key).Bytes()
	if err != nil {
		return nil
	}
	return models.DecodeVehicleSnapshot(raw)
}
