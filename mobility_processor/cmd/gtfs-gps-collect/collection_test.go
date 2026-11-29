package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"mobility_processor/internal/sptrans"
)

// No mapping field is supplied. Eligibility comes solely from the geography report.
const syntheticGeography = `{"type":"summary"}
{"type":"proposal","status":"ready_for_gps_validation","provider":"sptrans","line_id":1,"feed_version_id":1,"cl":2506,"sl":1,"code":"8000-1","route_id":971,"pattern_id":1655}
{"type":"proposal","status":"ready_for_gps_validation","provider":"sptrans","line_id":2,"feed_version_id":1,"cl":35274,"sl":2,"code":"8000-1","route_id":971,"pattern_id":1656}
{"type":"proposal","status":"stop_projection_failure","provider":"sptrans","line_id":3,"feed_version_id":1,"cl":5,"sl":1,"code":"5000-1","route_id":1,"pattern_id":2}
`

func TestGPSCollectEligibleFilter(t *testing.T) {
	catalog, err := readEligible(strings.NewReader(syntheticGeography), "2")
	if err != nil || len(catalog.byCL) != 1 || catalog.byCL[35274].LineID != 2 {
		t.Fatalf("got %+v, %v", catalog, err)
	}
	if _, err := readEligible(strings.NewReader(syntheticGeography), "1,3"); err == nil {
		t.Fatal("ineligible requested line was silently ignored")
	}
}

func TestGPSCollectRequestLimitAndDuplicateObservations(t *testing.T) {
	catalog, err := readEligible(strings.NewReader(syntheticGeography), "")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	raw := "2026-11-27T13:16:05.120Z"
	lat, lng, accessible := -23.51, -46.70, true
	gps := sptrans.GlobalVehiclePosition{
		Prefix: "00017", CapturedAt: &raw, Latitude: &lat, Longitude: &lng, Accessible: &accessible,
	}
	count := 0
	fetch := func(context.Context) (*sptrans.GlobalPositionSnapshot, error) {
		count++
		return &sptrans.GlobalPositionSnapshot{ReferenceTime: "10:17", ReceivedAt: time.Now().UTC(),
			Lines: []sptrans.GlobalPositionLine{
				{CL: 2506, SL: 1, Code: "8000-1", Origin: "Lapa", Destination: "Centro",
					Vehicles: []sptrans.GlobalVehiclePosition{gps}},
				{CL: 5, SL: 1, Code: "5000-1", Vehicles: []sptrans.GlobalVehiclePosition{gps}},
			}}, nil
	}
	err = collect(context.Background(), collectionOptions{time.Second, time.Nanosecond, 2}, catalog, "run", &out, fetch)
	if err != nil || count != 2 {
		t.Fatalf("calls=%d err=%v", count, err)
	}
	var statuses []string
	var summary collectionSummary
	decoder := json.NewDecoder(&out)
	for {
		var data json.RawMessage
		if err := decoder.Decode(&data); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		var row observation
		if err := json.Unmarshal(data, &row); err != nil {
			t.Fatal(err)
		}
		switch row.Type {
		case "observation":
			statuses = append(statuses, row.Status)
			if row.CapturedAt == nil || *row.CapturedAt != raw || row.ProposedPatternID != 1655 ||
				row.LineID != 1 || row.Origin != "Lapa" || row.Destination != "Centro" ||
				row.SnapshotID != len(statuses) || row.ReceivedAt.IsZero() {
				t.Fatalf("observation identity lost: %+v", row)
			}
		case "summary":
			if err := json.Unmarshal(data, &summary); err != nil {
				t.Fatal(err)
			}
		}
	}
	if strings.Join(statuses, ",") != "valid,duplicate" || summary.StopReason != "request_limit" ||
		summary.Valid != 1 || summary.Duplicate != 1 || summary.ObservedCLs != 1 ||
		len(summary.CLsWithoutRecords) != 1 || summary.CLsWithoutRecords[0] != 35274 {
		t.Fatalf("statuses=%v summary=%+v", statuses, summary)
	}
}

func TestGPSCollectStopsAtRateLimitAndInterrupt(t *testing.T) {
	catalog, err := readEligible(strings.NewReader(syntheticGeography), "1")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, reason string
		fetch        func(context.CancelFunc) error
	}{
		{"rate limit", "rate_limited", func(context.CancelFunc) error {
			return &sptrans.APIError{Kind: sptrans.ErrHTTPStatus, StatusCode: http.StatusTooManyRequests}
		}},
		{"cancelled", "interrupted", func(cancel context.CancelFunc) error {
			cancel()
			return context.Canceled
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var out bytes.Buffer
			calls := 0
			err := collect(ctx, collectionOptions{time.Second, time.Nanosecond, 10}, catalog, "run", &out,
				func(context.Context) (*sptrans.GlobalPositionSnapshot, error) {
					calls++
					return nil, tc.fetch(cancel)
				})
			if err != nil || calls != 1 || !strings.Contains(out.String(), `"stop_reason":"`+tc.reason+`"`) {
				t.Fatalf("calls=%d err=%v output=%s", calls, err, &out)
			}
		})
	}
}

func TestGPSCollectExpiredWindowDoesNotFetch(t *testing.T) {
	catalog, err := readEligible(strings.NewReader(syntheticGeography), "1")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	var out bytes.Buffer
	err = collect(ctx, collectionOptions{time.Second, time.Second, 10}, catalog, "run", &out,
		func(context.Context) (*sptrans.GlobalPositionSnapshot, error) {
			t.Fatal("started a request after the deadline")
			return nil, nil
		})
	if err != nil || !strings.Contains(out.String(), `"requests":0`) {
		t.Fatalf("err=%v output=%s", err, &out)
	}
}
