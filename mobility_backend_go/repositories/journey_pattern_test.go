package repositories

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestJourneyPatternPublishedPreviewKeepsBindingOrder(t *testing.T) {
	const scope = "WHERE p.feed_version_id=? AND p.route_id=? AND p.id=? AND s.gtfs_shape_id=?"
	const shape = "shape' with spaces"
	query, args := buildPatternQuery(scope, []any{int64(2), int64(3), int64(4), shape}, patternQuery{
		mappingLineID: new(int64(9)),
		limit:         2,
	})
	if !slices.Equal(args, []any{int64(9), int64(2), int64(3), int64(4), shape, 2}) ||
		strings.Count(query, "?") != len(args) || strings.Contains(query, shape) ||
		!strings.Contains(query, "gtfs.active_journey_patterns") ||
		!strings.Contains(query, "gtfs.operational_journey_pattern_mappings") ||
		!strings.HasSuffix(query, "p.id LIMIT ?") {
		t.Fatalf("unexpected published preview query or bindings: %s, %v", query, args)
	}

	query, args = buildPatternQuery("WHERE p.feed_version_id=?", []any{int64(2)}, patternQuery{useRawFeed: true})
	if len(args) != 1 || !strings.Contains(query, "FROM gtfs.journey_patterns") ||
		!strings.Contains(query, "v.feed_source_id AS feed_source_id") ||
		strings.Contains(query, "gtfs.active_") {
		t.Fatalf("unexpected raw-feed preview query or bindings: %s, %v", query, args)
	}
}

func TestJourneyPatternDerivedSelectionKeepsFeedAndShapeFilters(t *testing.T) {
	selection := []any{int64(2), int64(3), int64(4), "shape A"}
	for _, tc := range []struct {
		historical bool
		parent     string
		condition  string
	}{
		{true, "JOIN gtfs.derived_parent_preview", "p.pattern_id=? AND p.gtfs_shape_id=?"},
		{false, "JOIN gtfs.active_journey_patterns", "p.id=? AND s.gtfs_shape_id=?"},
	} {
		query, args := derivedPreviewQuery(8, selection, tc.historical)
		if !slices.Equal(args, []any{int64(8), int64(2), int64(3), int64(4), "shape A"}) ||
			strings.Count(query, "?") != len(args) ||
			!strings.Contains(query, tc.parent) || !strings.Contains(query, tc.condition) ||
			!strings.Contains(query, "AS mapping_confirmed") ||
			!strings.Contains(query, "o.stop - 'id' ORDER BY o.n") ||
			!strings.HasSuffix(query, "ORDER BY signature,d.feed_version_id DESC LIMIT 2") {
			t.Fatalf("unexpected derived preview query or bindings: %s, %v", query, args)
		}
	}
	query, args := derivedPreviewQuery(8, nil, false)
	if len(args) != 1 || strings.Count(query, "?") != 1 || strings.Contains(query, "mapping_confirmed") {
		t.Fatalf("unexpected unfiltered derived preview query or bindings: %s, %v", query, args)
	}
}

func TestJourneyPatternFormatsApprovalAndDerivationIndependently(t *testing.T) {
	row := journeyPatternRow{
		PatternID: 1, PublicationStatus: new("superseded"), Stops: json.RawMessage(`[{"id":42}]`),
		MappingConfirmed: new(true), DerivedPatternCode: new("8.1"), ParentPatternID: new(int64(7)),
		SourceFeedVersionID: new(int64(6)), LengthM: new(215.125),
	}
	pattern, err := formatDerivedPattern(row)
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]any{
		"official": false, "matching_status": "confirmed", "publication_status": "superseded",
		"is_derived": true, "derived_pattern_code": "8.1", "parent_pattern_id": int64(7),
		"source_feed_version_id": int64(6), "length_m": 215.125,
		"origin": json.RawMessage(`{"id":42}`), "destination": json.RawMessage(`{"id":42}`),
	}
	for field, want := range expected {
		if !reflect.DeepEqual(pattern[field], want) {
			t.Errorf("%s = %#v, want %#v", field, pattern[field], want)
		}
	}
	row.MappingConfirmed, row.PublicationStatus = nil, nil
	pattern, err = formatPattern(row, "active", true)
	if err != nil || pattern["publication_status"] != "active" || pattern["matching_status"] != "confirmed" {
		t.Fatalf("unexpected published result: %v, %v", pattern, err)
	}
	row.MappingConfirmed = new(false)
	pattern, err = formatPattern(row, "preview", true)
	if err != nil || pattern["matching_status"] != "unverified" {
		t.Fatalf("explicit mapping status was lost: %v, %v", pattern, err)
	}
}
