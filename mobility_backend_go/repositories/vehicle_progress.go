package repositories

import (
	"context"
	"encoding/json"
	"fmt"

	"go.laravel.com/db"

	"app/support/stopprofile"
)

type VehicleProgress struct{}

type ProjectionPattern struct {
	MappingID     *int64 `json:"mapping_id"`
	LineID        int64  `json:"line_id"`
	FeedVersionID int64  `json:"feed_version_id"`
	PatternID     int64  `json:"pattern_id"`
}

type ProjectionObservation struct {
	N   int     `json:"n"`
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

type Projection struct {
	N               int64           `json:"n"`
	FeedVersionID   int64           `json:"feed_version_id"`
	PatternID       int64           `json:"pattern_id"`
	GTFSDirectionID *int16          `json:"gtfs_direction_id" db:"gtfs_direction_id"`
	AlongM          float64         `json:"along_m"`
	LateralM        float64         `json:"lateral_m"`
	Ambiguous       bool            `json:"ambiguous"`
	SegmentIndex    int             `json:"segment_index"`
	ProjectedLat    float64         `json:"projected_lat"`
	ProjectedLng    float64         `json:"projected_lng"`
	TotalM          float64         `json:"total_m"`
	ExpectedStops   int64           `json:"expected_stops"`
	Stops           json.RawMessage `json:"stops"`
}

func (VehicleProgress) Project(ctx context.Context, patterns []ProjectionPattern, observations []ProjectionObservation, preview bool) ([]Projection, error) {
	if len(patterns) == 0 || len(observations) == 0 {
		return []Projection{}, nil
	}
	patternJSON, err := json.Marshal(patterns)
	if err != nil {
		return nil, err
	}
	observationJSON, err := json.Marshal(observations)
	if err != nil {
		return nil, err
	}

	paths, occurrences := operationalPaths, operationalOccurrences
	if preview {
		paths, occurrences = previewPaths, previewOccurrences
	}
	query := fmt.Sprintf(projectionSQL, paths, occurrences)
	if !preview {
		query = preparedProjectionSQL
	}
	nested := db.InTransaction(ctx)
	profile := stopprofile.From(ctx)
	finishBegin := profile.Time("project_begin")
	return db.TransactionValue(ctx, func(txCtx context.Context) ([]Projection, error) {
		finishBegin()
		// SET LOCAL would survive a successful savepoint in the caller's transaction.
		if !nested {
			if _, err := db.From(txCtx).ExecContext(txCtx, projectionPlannerSettings); err != nil {
				return nil, err
			}
		}
		finishSQL := profile.Time("project_select")
		defer finishSQL()
		rows, err := db.Select[Projection](
			txCtx,
			query,
			string(patternJSON),
			string(observationJSON),
		)

		if err != nil {
			return nil, err
		}

		// Preserve o comportamento anterior quando a preparação
		// não estiver disponível para todos os percursos solicitados.
		if !preview && len(rows) != len(patterns)*len(observations) {
			profile.Count("prepared_geometry_fallback", 1)

			return db.Select[Projection](
				txCtx,
				fmt.Sprintf(
					projectionSQL,
					operationalPaths,
					operationalOccurrences,
				),
				string(patternJSON),
				string(observationJSON),
			)
		}

		return rows, nil
	})
}

const projectionPlannerSettings = `SET LOCAL jit = off;
SET LOCAL join_collapse_limit = 4;
SET LOCAL from_collapse_limit = 4;
SET LOCAL plan_cache_mode = force_generic_plan`

const previewPaths = `SELECT p.feed_version_id,p.id AS pattern_id,p.gtfs_direction_id,s.path_geom,NULL::bigint AS mapping_id
                FROM requested r JOIN gtfs.journey_patterns p ON (p.feed_version_id,p.id)=(r.feed_version_id,r.pattern_id)
                JOIN gtfs.shapes s ON (s.feed_version_id,s.id)=(p.feed_version_id,p.shape_id) AND s.geometry_status='valid'
                JOIN ingest.feed_versions v ON v.id=p.feed_version_id AND v.state='ready'`

// OFFSET 0 prevents pull-up of the correlated view lookups into catalog-wide joins.
const operationalPaths = `SELECT p.feed_version_id,p.pattern_id,p.gtfs_direction_id,p.path_geom,p.mapping_id,p.line_id
                FROM requested r CROSS JOIN LATERAL (
                    SELECT p.feed_version_id,p.pattern_id,p.gtfs_direction_id,p.path_geom,p.mapping_id,p.line_id
                    FROM gtfs.operational_journey_pattern_paths p
                    WHERE (p.mapping_id,p.line_id,p.feed_version_id,p.pattern_id)=(r.mapping_id,r.line_id,r.feed_version_id,r.pattern_id)
                    OFFSET 0
                ) p`

const previewOccurrences = `SELECT p.feed_version_id,p.pattern_id,st.id AS gtfs_stop_pk,ps.pattern_sequence,st.gtfs_stop_id,st.name,st.position_geom
                FROM paths p JOIN gtfs.journey_pattern_stops ps ON (ps.feed_version_id,ps.pattern_id)=(p.feed_version_id,p.pattern_id)
                JOIN gtfs.stops st ON (st.feed_version_id,st.id)=(ps.feed_version_id,ps.gtfs_stop_pk)`

const operationalOccurrences = `SELECT o.feed_version_id,o.pattern_id,o.gtfs_stop_pk,o.pattern_sequence,o.gtfs_stop_id,o.name,o.position_geom
                FROM paths p CROSS JOIN LATERAL (
                    SELECT o.feed_version_id,o.pattern_id,o.gtfs_stop_pk,o.pattern_sequence,o.gtfs_stop_id,o.name,o.position_geom
                    FROM gtfs.operational_journey_pattern_occurrences o
                    WHERE (o.mapping_id,o.line_id,o.feed_version_id,o.pattern_id)=(p.mapping_id,p.line_id,p.feed_version_id,p.pattern_id)
                    OFFSET 0
                ) o`

const projectionSQL = `WITH requested AS (
            SELECT * FROM jsonb_to_recordset(?::jsonb) AS x(mapping_id bigint,line_id bigint,feed_version_id bigint,pattern_id bigint)
        ), paths AS (
            %s
        ), occurrences AS (
            %s
        ), raw_segments AS (
            SELECT p.*,d.path[1] AS segment_index,d.geom AS segment,
                public.ST_Length(d.geom) AS length_2d,public.ST_Length(d.geom::public.geography) AS length_m
            FROM paths p CROSS JOIN LATERAL public.ST_DumpSegments(p.path_geom) d
            WHERE public.ST_Length(d.geom)>0
        ), segments AS (
            SELECT *,coalesce(sum(length_m) OVER w,0) AS prefix_m
            FROM raw_segments WINDOW w AS (PARTITION BY feed_version_id,pattern_id ORDER BY segment_index
                ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING)
        ), points AS (
            SELECT n,lat,lng FROM jsonb_to_recordset(?::jsonb) AS x(n integer,lat float8,lng float8)
        ), targets AS (
            SELECT p.feed_version_id,p.pattern_id,'vehicle'::text AS kind,o.n::bigint AS target_id,
                null::integer AS pattern_sequence,null::text AS gtfs_stop_id,null::text AS name,
                public.ST_SetSRID(public.ST_MakePoint(o.lng,o.lat),4326) AS point
            FROM paths p CROSS JOIN points o
            UNION ALL
            SELECT o.feed_version_id,o.pattern_id,'stop',o.gtfs_stop_pk,o.pattern_sequence,o.gtfs_stop_id,o.name,o.position_geom
            FROM occurrences o WHERE o.position_geom IS NOT NULL
        ), feet AS (
            SELECT t.*,s.segment_index,s.prefix_m,s.segment,
                public.ST_LineLocatePoint(s.segment,t.point) AS local_fraction
            FROM targets t JOIN segments s USING(feed_version_id,pattern_id)
        ), distances AS (
            SELECT *,public.ST_LineInterpolatePoint(segment,local_fraction) AS projected,
                prefix_m+public.ST_Length(public.ST_LineSubstring(segment,0,local_fraction)::public.geography) AS along_m,
                public.ST_Distance(point::public.geography,
                    public.ST_LineInterpolatePoint(segment,local_fraction)::public.geography) AS lateral_m
            FROM feet
        ), ranked AS (
            SELECT *,min(lateral_m) OVER (PARTITION BY feed_version_id,pattern_id,kind,target_id,pattern_sequence) AS best_m
            FROM distances
        ), located AS (
            SELECT DISTINCT ON (r.feed_version_id,r.pattern_id,r.kind,r.target_id,r.pattern_sequence) r.*,
                max(r.along_m) OVER target-min(r.along_m) OVER target>25 AS ambiguous
            FROM ranked r WHERE r.lateral_m<=r.best_m+5
            WINDOW target AS (PARTITION BY r.feed_version_id,r.pattern_id,r.kind,r.target_id,r.pattern_sequence)
            ORDER BY r.feed_version_id,r.pattern_id,r.kind,r.target_id,r.pattern_sequence,r.lateral_m,r.segment_index
        )
        SELECT l.target_id AS n,l.feed_version_id,l.pattern_id,p.gtfs_direction_id,l.along_m,l.lateral_m,l.ambiguous,l.segment_index,
            public.ST_Y(l.projected) AS projected_lat,public.ST_X(l.projected) AS projected_lng,
            (SELECT sum(length_m) FROM segments s WHERE s.feed_version_id=l.feed_version_id AND s.pattern_id=l.pattern_id) AS total_m,
            (SELECT count(*) FROM occurrences o WHERE (o.feed_version_id,o.pattern_id)=(l.feed_version_id,l.pattern_id)) AS expected_stops,
            coalesce((SELECT jsonb_agg(jsonb_build_object('id',s.target_id,'gtfs_stop_id',s.gtfs_stop_id,'name',s.name,
                'pattern_sequence',s.pattern_sequence,'along_m',s.along_m,'lateral_distance_m',s.lateral_m,'ambiguous',s.ambiguous)
                ORDER BY s.pattern_sequence) FROM located s WHERE s.feed_version_id=l.feed_version_id
                AND s.pattern_id=l.pattern_id AND s.kind='stop'),'[]'::jsonb) AS stops
        FROM located l JOIN paths p USING(feed_version_id,pattern_id) WHERE l.kind='vehicle'
        ORDER BY l.target_id,l.feed_version_id,l.pattern_id`
