package models

import (
	"encoding/json"
	"time"
)

func laravelTimestamp(value *time.Time) *string {
	if value == nil {
		return nil
	}
	return new(value.UTC().Format("2006-01-02T15:04:05.000000Z"))
}

func (user User) MarshalJSON() ([]byte, error) {
	type record User
	return json.Marshal(struct {
		record
		EmailVerifiedAt *string `json:"email_verified_at"`
		CreatedAt       *string `json:"created_at"`
		UpdatedAt       *string `json:"updated_at"`
	}{record(user), laravelTimestamp(user.EmailVerifiedAt), laravelTimestamp(user.CreatedAt), laravelTimestamp(user.UpdatedAt)})
}

func (favorite Favorite) MarshalJSON() ([]byte, error) {
	type record Favorite
	return json.Marshal(struct {
		record
		CreatedAt *string `json:"created_at"`
		UpdatedAt *string `json:"updated_at"`
	}{record(favorite), laravelTimestamp(favorite.CreatedAt), laravelTimestamp(favorite.UpdatedAt)})
}

func (stop BusStop) MarshalJSON() ([]byte, error) {
	type record BusStop
	return json.Marshal(struct {
		record
		CreatedAt *string `json:"created_at"`
		UpdatedAt *string `json:"updated_at"`
	}{record(stop), laravelTimestamp(stop.CreatedAt), laravelTimestamp(stop.UpdatedAt)})
}
