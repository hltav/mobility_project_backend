package models

import (
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/model"
)

func TestDomainModelRelationsAndUserJSON(t *testing.T) {
	model.Query[Favorite]().With("user", "line")
	model.Query[Line]().With("favorites", "bus_stops")
	model.Query[Route]().With("trips", "mappings")
	model.Query[Trip]().With("route", "trip_stops")
	model.Query[TripStop]().With("trip")
	user := User{Password: new("sensitive-value"), RememberToken: new("remember-value")}
	encoded, err := json.Marshal(user)
	if err != nil || strings.Contains(string(encoded), "sensitive-value") ||
		strings.Contains(string(encoded), "remember-value") ||
		!strings.Contains(string(encoded), `"google_id":null`) ||
		strings.Contains(string(encoded), `"favorites"`) {
		t.Fatalf("user serialization does not match its contract: %v", err)
	}
}
