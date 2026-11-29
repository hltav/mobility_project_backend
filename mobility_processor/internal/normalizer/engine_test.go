package normalizer

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"mobility_processor/internal/gtfs/parser"
)

// Sparse sequences, repeated stop, open path and three independent segments.
func TestExperimentalPartition(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"agency.txt":         "agency_id,agency_name,agency_url,agency_timezone\nX,Agency,https://example.org,UTC\n",
		"routes.txt":         "route_id,agency_id,route_short_name,route_type\nR,X,Route,3\n",
		"stops.txt":          "stop_id,stop_name,stop_lat,stop_lon\nA,Alpha,1,1\nB,Beta,1,2\nC,Gamma,1,3\n",
		"calendar_dates.txt": "service_id,date,exception_type\nW,20260110,1\n",
		"trips.txt":          "trip_id,route_id,service_id,shape_id\nT,R,W,P\n",
		"shapes.txt":         "shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon,shape_dist_traveled\nP,0,1,1,0\nP,2,1,2,10\nP,4,1,1,20\nP,7,1,3,40\n",
		"stop_times.txt":     "trip_id,stop_sequence,stop_id,arrival_time,departure_time,shape_dist_traveled\nT,4,A,23:50:00,23:50:00,0\nT,8,B,24:00:00,24:00:00,10\nT,13,A,24:10:00,24:10:00,20\nT,99,C,24:30:00,24:30:00,40\n",
		"frequencies.txt":    "trip_id,start_time,end_time,headway_secs\nT,23:55:00,24:55:00,600\n",
	}
	for n, data := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	opt := parser.PrepareOptions{MaxRows: 1000, ChunkRows: 10}
	p, err := parser.Prepare(ctx, dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := config{true, 7, p.Checksum, []rule{{9, "R", "T", "P", "synthetic ordered anchors", []segment{
		{1, 100, 1, 4, 8, 0, 2}, {2, 200, 2, 8, 13, 2, 4}, {3, 300, 1, 13, 99, 4, 7},
	}}}}
	e, err := plan(ctx, p, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.derived) != 3 || len(e.rows["stop_times.txt"]) != 6 || e.derived[2].Code != "9.3" || e.rows["frequencies.txt"][1]["start_time"] != "24:05:00" || e.rows["stop_times.txt"][2]["shape_dist_traveled"] != "0" {
		t.Fatal("incorrect segment boundaries, distances or frequency offset")
	}
	out := filepath.Join(t.TempDir(), "result")
	if err = Emit(ctx, dir, out, opt, c, e); err != nil {
		t.Fatal(err)
	}
	feed, err := parser.Load(filepath.Join(out, "gtfs"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(feed.Trips) != 3 || len(feed.StopTimes) != 6 || len(feed.Frequencies) != 3 {
		t.Fatal("unexpected derived dataset counts")
	}
	for _, trip := range feed.Trips {
		if trip.GTFSTripID == "T" || trip.ServiceID != "W" || trip.DirectionID != nil {
			t.Fatal("invalid transformed trip")
		}
	}
	if err = Emit(ctx, dir, out, opt, c, e); err == nil {
		t.Fatal("overwrote output")
	}
	c.Rules[0].Segments[1].Start = 4
	if _, err = plan(ctx, p, c); err == nil {
		t.Fatal("accepted overlapping interiors")
	}
}
