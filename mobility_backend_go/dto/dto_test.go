package dto_test

import (
	"encoding/json"
	"testing"

	"app/dto"
	"app/models"
)

func TestBusDefaultsAndWireFields(t *testing.T) {
	bus, err := dto.BusFromProcessor([]byte(`{"prefix":null,"latitude":null,"longitude":-46.62,"ignored":true}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(bus)
	if err != nil || string(got) != `{"prefix":"","accessible":false,"latitude":0,"longitude":-46.62}` {
		t.Fatalf("bus JSON = %s, %v", got, err)
	}
}

func TestLinePresentationAndCoordinates(t *testing.T) {
	line := models.Line{
		ID: 12, Provider: "sptrans", Name: "Fallback", Code: "123",
		SPTransID: new(int64(8)), SPTransDirection: new(int16(1)),
		HeadsignPrimaryToSecondary: new(" Terminal A "), HeadsignSecondaryToPrimary: new("Terminal B"),
		OriginLat: new(-23.5123456), OriginLng: new(-46.6123456),
	}
	d, err := dto.LineFromModel(line)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{d, line} {
		fields := jsonFields(t, value)
		if string(fields["origin"]) != `"Terminal B"` || string(fields["name"]) != `"Terminal B - Terminal A"` ||
			string(fields["tp"]) != `" Terminal A "` || string(fields["origin_lat"]) != "null" ||
			string(fields["oriented_description"]) != `"Terminal B — Terminal A"` {
			t.Fatalf("unexpected SL 1 presentation: %s", fields)
		}
	}
	if _, ok := jsonFields(t, d)["id"]; ok {
		t.Fatal("line DTO must omit its internal ID")
	}
	line.SPTransDirection = new(int16(2))
	if got := string(jsonFields(t, line)["origin_lat"]); got != "-23.5123456" {
		t.Fatalf("SL 2 origin latitude = %s", got)
	}
	line.Provider = "other"
	d, err = dto.LineFromModel(line)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := jsonFields(t, d)["tp"]; ok {
		t.Fatal("expected absent presentation keys for a non-SPTrans line")
	}
	unknown := jsonFields(t, dto.LineFromSPTrans(dto.SPTransLine{TP: new("A")}))
	if string(unknown["semantic_status"]) != `"unknown_direction"` || string(unknown["expected_destination"]) != "null" {
		t.Fatalf("unexpected unknown-direction presentation: %s", unknown)
	}
}

func jsonFields(t *testing.T, value any) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}
