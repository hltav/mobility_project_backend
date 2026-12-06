package gtfsstudio

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"
)

type Service struct {
	db        *sql.DB
	sourceDir string
	ctx       context.Context
	reads     chan struct{}
}

func New(ctx context.Context, db *sql.DB, sourceDir string) *Service {
	return &Service{db: db, sourceDir: sourceDir, ctx: ctx, reads: make(chan struct{}, 4)}
}

func (s *Service) Register(mux *http.ServeMux, authorize func(http.ResponseWriter, *http.Request) bool) {
	routes := map[string]http.HandlerFunc{
		"GET /admin/gtfs/routes/{code}":                              s.catalog,
		"POST /admin/gtfs/line-route-mappings":                       s.storeMapping,
		"GET /admin/gtfs/operational-mapping-approvals/{id}":         s.showOperationalMappingApproval,
		"POST /admin/gtfs/operational-mapping-approvals":             s.approveMapping,
		"POST /admin/gtfs/operational-mapping-approvals/{id}/revoke": s.revokeMappingApproval,
		"POST /admin/gtfs/normalizations/preview":                    s.preview,
		"POST /admin/gtfs/normalizations":                            s.submit,
		"GET /admin/gtfs/normalizations":                             s.history,
		"GET /admin/gtfs/normalizations/{id}":                        s.history,
	}
	for route, handler := range routes {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			if !authorize(w, r) {
				return
			}
			select {
			case s.reads <- struct{}{}:
				defer func() { <-s.reads }()
			default:
				respond(w, 429, map[string]any{"error": "studio_busy"})
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			defer cancel()
			handler(w, r.WithContext(ctx))
		})
	}
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
func failure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		respond(w, 404, map[string]any{"error": "gtfs_selection_not_found"})
	case errors.Is(err, invalidPlan):
		respond(w, 422, map[string]any{"error": "invalid_segmentation_plan"})
	default:
		log.Printf("[gtfs studio] request failed: %v", err)
		respond(w, 503, map[string]any{"error": "gtfs_studio_unavailable"})
	}
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		respond(w, 400, map[string]any{"error": "invalid_request"})
		return false
	}
	return true
}
func (s *Service) preview(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !decode(w, r, &in) {
		return
	}
	p, err := s.simulate(r.Context(), in)
	if err != nil {
		failure(w, err)
		return
	}
	respond(w, 200, map[string]any{"data": p})
}
func (s *Service) catalog(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if !publicCode.MatchString(code) {
		failure(w, invalidPlan)
		return
	}
	var payload []byte
	if err := s.db.QueryRowContext(r.Context(), catalogSQL, code).Scan(&payload); err != nil {
		failure(w, err)
		return
	}
	catalog, err := catalogWithLineSemantics(payload)
	if err != nil {
		failure(w, err)
		return
	}
	respond(w, 200, map[string]any{"data": catalog})
}
func (s *Service) history(w http.ResponseWriter, r *http.Request) {
	var id int64
	if r.PathValue("id") != "" {
		var err error
		id, err = strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			failure(w, invalidPlan)
			return
		}
	}
	var payload []byte
	if id > 0 {
		err := s.db.QueryRowContext(r.Context(), `SELECT to_jsonb(j) FROM ingest.gtfs_studio_jobs j WHERE id=$1`, id).Scan(&payload)
		if err != nil {
			failure(w, err)
			return
		}
	} else {
		err := s.db.QueryRowContext(r.Context(), `SELECT coalesce(jsonb_agg(to_jsonb(j) ORDER BY j.id DESC),'[]') FROM (
   SELECT id,actor,state,plan_hash,feed_version_id,error_code,created_at,finished_at FROM ingest.gtfs_studio_jobs ORDER BY id DESC LIMIT 50
  ) j`).Scan(&payload)
		if err != nil {
			failure(w, err)
			return
		}
	}
	respond(w, 200, map[string]any{"data": json.RawMessage(payload)})
}

const catalogSQL = `
WITH lines AS (
 SELECT l.id,l.sptrans_line_id AS cl,l.sptrans_direction AS sl,l.display_code AS code,
 l.headsign_primary_to_secondary AS tp,l.headsign_secondary_to_primary AS ts,l.is_circular
 FROM public.lines l WHERE l.provider='sptrans' AND l.display_code=$1
), routes AS (
 SELECT r.id,r.feed_version_id,r.gtfs_route_id,r.short_name
 FROM gtfs.active_routes r JOIN ingest.feed_publications pub ON pub.active_feed_version_id=r.feed_version_id
 JOIN ingest.feed_sources src ON src.id=pub.feed_source_id AND src.provider='sptrans' AND src.source_kind='gtfs_schedule'
 WHERE r.short_name=$1
), candidates AS (
 SELECT p.id AS pattern_id,p.feed_version_id,p.route_id,p.gtfs_direction_id,p.headsign,s.id AS shape_id,s.gtfs_shape_id,
 CASE WHEN s.geometry_status='valid' THEN public.ST_AsGeoJSON(s.path_geom)::jsonb END AS geometry,
 (SELECT coalesce(jsonb_agg(jsonb_build_object('trip_id',t.id,'gtfs_trip_id',t.gtfs_trip_id,'service_id',t.service_id)
 ORDER BY t.gtfs_trip_id),'[]') FROM gtfs.trips t WHERE (t.feed_version_id,t.pattern_id)=(p.feed_version_id,p.id)) AS trips,
 (SELECT coalesce(jsonb_agg(jsonb_build_object('sequence',o.pattern_sequence,'gtfs_stop_id',st.gtfs_stop_id,
  'name',st.name,'lat',public.ST_Y(st.position_geom),'lng',public.ST_X(st.position_geom)) ORDER BY o.pattern_sequence),'[]')
  FROM gtfs.journey_pattern_stops o JOIN gtfs.stops st ON (st.feed_version_id,st.id)=(o.feed_version_id,o.gtfs_stop_pk)
  WHERE (o.feed_version_id,o.pattern_id)=(p.feed_version_id,p.id)) AS stops
 FROM routes r JOIN gtfs.journey_patterns p ON (p.feed_version_id,p.route_id)=(r.feed_version_id,r.id)
 LEFT JOIN gtfs.shapes s ON (s.feed_version_id,s.id)=(p.feed_version_id,p.shape_id)
)
SELECT jsonb_build_object('code',$1::text,
 'lines',coalesce((SELECT jsonb_agg(to_jsonb(l) ORDER BY l.id) FROM lines l),'[]'),
 'routes',coalesce((SELECT jsonb_agg(to_jsonb(r) ORDER BY r.feed_version_id,r.id) FROM routes r),'[]'),
 'patterns',coalesce((SELECT jsonb_agg(to_jsonb(p) || jsonb_build_object(
   'gtfs_headsign',p.headsign,'first_stop',p.stops -> 0,'last_stop',p.stops -> -1)
   ORDER BY p.feed_version_id,p.pattern_id) FROM candidates p),'[]'),
 'mappings',coalesce((SELECT jsonb_agg(to_jsonb(m) ORDER BY m.id) FROM public.line_route_mappings m JOIN lines l ON l.id=m.line_id),'[]'),
 'derivations',coalesce((SELECT jsonb_agg(to_jsonb(d) ORDER BY d.feed_version_id,d.derived_pattern_code) FROM (
  SELECT p.line_id,p.feed_version_id,p.pattern_id,p.source_feed_version_id,p.parent_pattern_id,p.derived_pattern_code
  FROM gtfs.derived_pattern_preview p JOIN lines l ON l.id=p.line_id
 ) d),'[]'))
WHERE EXISTS(SELECT 1 FROM lines) OR EXISTS(SELECT 1 FROM routes)`
