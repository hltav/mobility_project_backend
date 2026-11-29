package integration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"mobility_processor/internal/gtfsstudio"
)

func TestStudioOperationalApprovalLifecycle(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	line, otherLine, original, derived, competing, incumbent := studioApprovalFixture(t, db)
	var incumbentBefore string
	if err := db.QueryRowContext(ctx, `SELECT to_jsonb(m)::text FROM public.line_route_mappings m WHERE id=$1`, incumbent).Scan(&incumbentBefore); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	gtfsstudio.New(ctx, db, "").Register(mux, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") == "Bearer fixture-only" {
			return true
		}
		w.WriteHeader(http.StatusUnauthorized)
		return false
	})
	type reply struct {
		Error    string  `json:"error"`
		Existing []int64 `json:"existing_mapping_ids"`
		Current  int64   `json:"current_revision"`
		Data     struct {
			ID          int64  `json:"mapping_id"`
			Revision    int64  `json:"revision"`
			Decision    string `json:"decision"`
			Available   bool   `json:"operationally_available"`
			Publication string `json:"publication_status"`
			ValidFrom   string `json:"valid_from"`
			ValidUntil  string `json:"valid_until"`
		} `json:"data"`
	}
	call := func(method, path string, body map[string]any, want int) reply {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(method, path, bytes.NewReader(raw))
		request.Header.Set("Authorization", "Bearer fixture-only")
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		var result reply
		if response.Code != want || json.Unmarshal(response.Body.Bytes(), &result) != nil {
			t.Fatalf("%s: want %d, got %d: %s", path, want, response.Code, response.Body.String())
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: decision response must not be cached", path)
		}
		return result
	}
	post := func(path string, body map[string]any, want int) reply {
		t.Helper()
		return call(http.MethodPost, path, body, want)
	}
	approvalPath := "/admin/gtfs/operational-mapping-approvals"
	assertError := func(got reply, want string) {
		t.Helper()
		if got.Error != want {
			t.Fatalf("expected %s, got %+v", want, got)
		}
	}
	anonymous := httptest.NewRecorder()
	mux.ServeHTTP(anonymous, httptest.NewRequest(http.MethodPost, approvalPath, nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("authorization gate returned %d", anonymous.Code)
	}

	incumbentPath := approvalPath + "/" + strconv.FormatInt(incumbent, 10)
	anonymous = httptest.NewRecorder()
	mux.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, incumbentPath, nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("status authorization gate returned %d", anonymous.Code)
	}
	current := call(http.MethodGet, incumbentPath, nil, 200).Data
	if current.ID != incumbent || current.Revision != 0 || current.Decision != "" ||
		current.ValidFrom != "" || current.ValidUntil != "" || !current.Available || current.Publication != "active" {
		t.Fatalf("unexpected status for original without an approval event: %+v", current)
	}
	assertError(call(http.MethodGet, approvalPath+"/0", nil, 422), "invalid_operational_mapping_id")
	assertError(call(http.MethodGet, approvalPath+"/9223372036854775807", nil, 404), "operational_mapping_not_found")

	legacy := map[string]any{"operational_line_id": line, "feed_version_id": derived.feed, "route_id": derived.route,
		"pattern_id": derived.pattern, "actor": "17", "reason": "fixture", "confirm": true}
	assertError(post("/admin/gtfs/line-route-mappings", legacy, 422), "operational_approval_required")

	approval := map[string]any{"operational_line_id": otherLine, "feed_version_id": derived.feed, "route_id": derived.route,
		"pattern_id": derived.pattern, "actor": "17", "reason": "fixture approval", "evidence_reference": "fixture:evidence", "expected_revision": 0}
	assertError(post(approvalPath, approval, 422), "incompatible_pattern_derivation")
	approval["operational_line_id"] = line
	approval["valid_until"] = "2000-01-01T00:00:00Z"
	assertError(post(approvalPath, approval, 422), "invalid_approval_valid_until")
	delete(approval, "valid_until")
	approved := post(approvalPath, approval, 201).Data
	if approved.ID == 0 || approved.Revision != 1 || !approved.Available || approved.Publication != "inactive" {
		t.Fatalf("unexpected approval result: %+v", approved)
	}
	statusPath := approvalPath + "/" + strconv.FormatInt(approved.ID, 10)
	if current := call(http.MethodGet, statusPath, nil, 200).Data; current != approved || current.ValidFrom == "" {
		t.Fatalf("approval was not visible on the next status read: %+v", current)
	}
	if replay := post(approvalPath, approval, 200).Data; replay != approved {
		t.Fatalf("approval replay changed the result: %+v", replay)
	}
	approval["reason"] = "different request"
	stale := post(approvalPath, approval, 409)
	assertError(stale, "operational_approval_revision_conflict")
	if stale.Current != 1 {
		t.Fatalf("expected current revision 1, got %+v", stale)
	}
	approval["feed_version_id"], approval["route_id"], approval["pattern_id"] = competing.feed, competing.route, competing.pattern
	conflicted := post(approvalPath, approval, 409)
	assertError(conflicted, "operational_approval_conflict")
	if len(conflicted.Existing) != 1 || conflicted.Existing[0] != approved.ID {
		t.Fatalf("unexpected conflict: %+v", conflicted)
	}
	var mappings int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM public.line_route_mappings WHERE feed_version_id=$1 AND line_id=$2`,
		competing.feed, line).Scan(&mappings); err != nil || mappings != 0 {
		t.Fatalf("tentative confirmation survived rollback: count=%d err=%v", mappings, err)
	}
	revokePath := approvalPath + "/" + strconv.FormatInt(approved.ID, 10) + "/revoke"
	revoke := map[string]any{"actor": "17", "reason": "fixture revocation", "evidence_reference": "fixture:revoked", "expected_revision": 1}
	revoked := post(revokePath, revoke, 200).Data
	if revoked.ID != approved.ID || revoked.Available || revoked.Revision != 2 || revoked.Decision != "revoked" {
		t.Fatalf("unexpected revocation: %+v", revoked)
	}
	if current := call(http.MethodGet, statusPath, nil, 200).Data; current != revoked || current.ValidFrom != "" {
		t.Fatalf("revocation was not visible on the next status read: %+v", current)
	}
	if replay := post(revokePath, revoke, 200).Data; replay != revoked {
		t.Fatalf("revocation replay changed the result: %+v", replay)
	}
	approval["feed_version_id"], approval["route_id"], approval["pattern_id"] = derived.feed, derived.route, derived.pattern
	approval["expected_revision"] = 2
	if renewed := post(approvalPath, approval, 201).Data; renewed.ID != approved.ID || renewed.Revision != 3 || !renewed.Available {
		t.Fatalf("reapproval lost mapping identity: %+v", renewed)
	}
	var originalStillEligible, unchangedPublication, unchangedIncumbent bool
	var derivedState string
	err := db.QueryRowContext(ctx, `SELECT EXISTS(
  SELECT 1 FROM gtfs.operational_journey_pattern_mappings WHERE mapping_id=$1 AND eligibility_basis='published_mapping'
 ), EXISTS(SELECT 1 FROM ingest.feed_publications WHERE active_feed_version_id=$2 AND generation=1),
 (SELECT state FROM ingest.feed_versions WHERE id=$3),
 (SELECT to_jsonb(m)::text=$4 FROM public.line_route_mappings m WHERE id=$1)`,
		incumbent, original.feed, derived.feed, incumbentBefore).Scan(&originalStillEligible, &unchangedPublication, &derivedState, &unchangedIncumbent)
	if err != nil || !originalStillEligible || !unchangedPublication || !unchangedIncumbent || derivedState != "ready" {
		t.Fatalf("mapping or publication changed: eligible=%v publication=%v incumbent=%v derived=%s err=%v", originalStillEligible, unchangedPublication, unchangedIncumbent, derivedState, err)
	}
}

type studioPattern struct{ feed, route, pattern int64 }

func studioApprovalFixture(t *testing.T, db *sql.DB) (line int64, otherLine int64, original, derived, competing studioPattern, incumbent int64) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	tag := "ope45-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if _, err := tx.ExecContext(ctx, `SELECT set_config('ope45.fixture_tag',$1,true)`, tag); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, studioApprovalFixtureSQL); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT id FROM public.lines WHERE display_code=$1 AND sptrans_direction=1`, tag).Scan(&line); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT id FROM public.lines WHERE display_code=$1 AND sptrans_direction=2`, tag).Scan(&otherLine); err != nil {
		t.Fatal(err)
	}
	for index, pattern := range []*studioPattern{&original, &derived, &competing} {
		if err := tx.QueryRowContext(ctx, `SELECT v.id,p.route_id,p.id FROM ingest.feed_versions v
   JOIN ingest.feed_sources s ON s.id=v.feed_source_id JOIN gtfs.journey_patterns p ON p.feed_version_id=v.id
   WHERE s.provider='sptrans' AND s.name=$1 AND v.normalizer_version=$2`, tag, strconv.Itoa(index+1)).
			Scan(&pattern.feed, &pattern.route, &pattern.pattern); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.QueryRowContext(ctx, `SELECT id FROM public.line_route_mappings WHERE line_id=$1 AND pattern_id=$2`, line, original.pattern).Scan(&incumbent); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return
}

const studioApprovalFixtureSQL = `DO $$
DECLARE
 tag text := current_setting('ope45.fixture_tag');
 src bigint;
 line bigint;
 cl bigint := (extract(epoch FROM clock_timestamp())*1000000)::bigint;
 feed bigint; agency bigint; route bigint; svc bigint; shape bigint; pattern bigint; trip bigint;
 parent_feed bigint; parent_pattern bigint; stop_pk bigint;
 i integer; j integer;
BEGIN
 INSERT INTO public.lines(sptrans_line_id,sptrans_direction,display_code,display_name)
 VALUES(cl,1,tag,tag) RETURNING id INTO line;
 INSERT INTO public.lines(sptrans_line_id,sptrans_direction,display_code,display_name)
 VALUES(cl+1,2,tag,tag);
 INSERT INTO ingest.feed_sources(provider,name,source_kind,profile_version)
 VALUES('sptrans',tag,'gtfs_schedule','fixture') RETURNING id INTO src;
 FOR i IN 1..3 LOOP
  INSERT INTO ingest.feed_versions(feed_source_id,checksum_sha256,normalizer_version,profile_version)
  VALUES(src,repeat(i::text,64),i::text,'fixture') RETURNING id INTO feed;
  INSERT INTO gtfs.agencies(feed_version_id,name,timezone) VALUES(feed,tag,'America/Sao_Paulo') RETURNING id INTO agency;
  INSERT INTO gtfs.routes(feed_version_id,agency_id,gtfs_route_id,short_name,route_type)
  VALUES(feed,agency,'route',tag,3) RETURNING id INTO route;
  INSERT INTO gtfs.services(feed_version_id,gtfs_service_id,has_weekly_calendar)
  VALUES(feed,'WK',false) RETURNING id INTO svc;
  INSERT INTO gtfs.service_exceptions(feed_version_id,service_id,service_date,exception_type) VALUES(feed,svc,'2026-11-15',1);
  INSERT INTO gtfs.shapes(feed_version_id,gtfs_shape_id,path_geom,geometry_status)
  VALUES(feed,'shape',public.ST_GeomFromText('LINESTRING(-46.63 -23.55,-46.64 -23.54)',4326),'valid') RETURNING id INTO shape;
  INSERT INTO gtfs.journey_patterns(feed_version_id,route_id,shape_id,fingerprint_sha256)
  VALUES(feed,route,shape,repeat('a',64)) RETURNING id INTO pattern;
  INSERT INTO gtfs.trips(feed_version_id,route_id,service_id,pattern_id,shape_id,gtfs_trip_id)
  VALUES(feed,route,svc,pattern,shape,'trip') RETURNING id INTO trip;
  FOR j IN 1..2 LOOP
   INSERT INTO gtfs.stops(feed_version_id,gtfs_stop_id,name,position_geom)
   VALUES(feed,'stop-'||j,'Stop '||j,public.ST_GeomFromText('POINT(-46.63 -23.55)',4326)) RETURNING id INTO stop_pk;
   INSERT INTO gtfs.journey_pattern_stops(feed_version_id,pattern_id,pattern_sequence,gtfs_stop_pk)
   VALUES(feed,pattern,j,stop_pk);
   INSERT INTO gtfs.stop_times(feed_version_id,trip_id,stop_sequence,gtfs_stop_pk) VALUES(feed,trip,j,stop_pk);
  END LOOP;
  IF i>1 THEN
   INSERT INTO ingest.derivation_manifests(feed_version_id,source_feed_version_id,manifest) VALUES(feed,parent_feed,'{}');
   INSERT INTO gtfs.pattern_derivations(feed_version_id,source_feed_version_id,derived_pattern_code,parent_pattern_id,
    pattern_id,route_id,line_id,operational_cl,operational_sl,length_m)
   VALUES(feed,parent_feed,'1.1',parent_pattern,pattern,route,line,cl,1,1000);
  END IF;
  INSERT INTO ingest.import_runs(feed_version_id,state) VALUES(feed,'succeeded');
  UPDATE ingest.feed_versions SET state='validating' WHERE id=feed;
  INSERT INTO ingest.validation_results(feed_version_id,validator_version,rule_code,severity,passed)
  VALUES(feed,'fixture','profile.complete','info',true);
  UPDATE ingest.feed_versions SET state='ready' WHERE id=feed;
  IF i=1 THEN
   parent_feed:=feed;
   parent_pattern:=pattern;
   PERFORM ingest.promote_feed(src,feed,0,'fixture','isolated test setup');
   INSERT INTO public.line_route_mappings(feed_version_id,route_id,pattern_id,line_id,confidence_score,matching_method,status)
   VALUES(feed,route,pattern,line,1,'fixture','confirmed');
  END IF;
 END LOOP;
END $$`
