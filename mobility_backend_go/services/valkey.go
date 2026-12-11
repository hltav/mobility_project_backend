package services

import (
	"context"
	"encoding/json"
	"fmt"

	"go.laravel.com/redis"

	"app/models"
	"app/repositories"
)

type Valkey struct{}

func (Valkey) GetVehicleSnapshot(ctx context.Context, sptransID int64) []models.VehicleObservation {
	return (repositories.VehicleProgress{}).Snapshot(ctx, sptransID)
}

func (Valkey) GetPredictionSnapshot(ctx context.Context, cl int64, direction int) json.RawMessage {
	key, ok := predictionSnapshotKey(cl, direction)
	if !ok {
		return nil
	}
	raw, err := redis.From(ctx).Get(ctx, key).Bytes()
	if err != nil {
		return nil
	}
	return predictionSnapshotObject(raw)
}

func predictionSnapshotKey(cl int64, direction int) (string, bool) {
	if cl <= 0 || (direction != 1 && direction != 2) {
		return "", false
	}
	return fmt.Sprintf("sptrans:prediction:v1:cl:%d:sl:%d", cl, direction), true
}

func predictionSnapshotObject(raw []byte) json.RawMessage {
	var fields map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
		return nil
	}
	return raw
}
