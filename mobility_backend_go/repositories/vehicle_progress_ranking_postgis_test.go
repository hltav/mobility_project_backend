package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/db"
)

const stageTwoProjectionRanking = `), ranked AS (
            SELECT *,min(lateral_m) OVER (PARTITION BY feed_version_id,pattern_id,kind,target_id,pattern_sequence) AS best_m
            FROM distances
        ), alternatives AS MATERIALIZED (
            SELECT feed_version_id,pattern_id,kind,target_id,pattern_sequence,
                max(along_m)-min(along_m)>25 AS ambiguous
            FROM ranked WHERE lateral_m<=best_m+5
            GROUP BY feed_version_id,pattern_id,kind,target_id,pattern_sequence
        ), located AS (
            SELECT DISTINCT ON (r.feed_version_id,r.pattern_id,r.kind,r.target_id,r.pattern_sequence) r.*,a.ambiguous
            FROM ranked r JOIN alternatives a ON a.feed_version_id=r.feed_version_id AND a.pattern_id=r.pattern_id
                AND a.kind=r.kind AND a.target_id=r.target_id AND a.pattern_sequence IS NOT DISTINCT FROM r.pattern_sequence
            ORDER BY r.feed_version_id,r.pattern_id,r.kind,r.target_id,r.pattern_sequence,r.lateral_m,r.segment_index`

func projectionRankingBlock(query string) string {
	start := strings.Index(query, "), ranked AS (")
	end := strings.Index(query, "\n        )\n        SELECT l.target_id")
	return query[start:end]
}

func testStopProgressRanking(t *testing.T, ctx context.Context, pattern ProjectionPattern) {
	t.Helper()
	t.Run("thresholds and partitions", func(t *testing.T) {
		const input = `WITH distances(feed_version_id,pattern_id,kind,target_id,pattern_sequence,segment_index,along_m,lateral_m) AS (
			VALUES (1,1,'vehicle',10,NULL::integer,4,0.0::float8,2.0::float8),(1,1,'vehicle',10,NULL,5,25.0,7.0),
			       (1,1,'vehicle',11,NULL,4,0.0,2.0),(1,1,'vehicle',11,NULL,5,25.0001,7.0),
			       (1,1,'vehicle',12,NULL,4,0.0,2.0),(1,1,'vehicle',12,NULL,5,80.0,7.0001),
			       (1,1,'vehicle',13,NULL,9,0.0,2.0),(1,1,'vehicle',13,NULL,2,40.0,2.0),
			       (1,1,'vehicle',14,NULL,1,0.0,NULL),
			       (1,1,'stop',10,1,7,95.0,2.0),(1,1,'stop',10,2,8,150.0,2.0),
			       (1,2,'vehicle',10,NULL,6,95.0,2.0),(2,1,'vehicle',10,NULL,3,150.0,2.0)
		`
		const result = `) SELECT feed_version_id,pattern_id,kind,target_id,pattern_sequence,segment_index,ambiguous
			FROM located ORDER BY feed_version_id,pattern_id,kind,target_id,pattern_sequence`
		type row struct {
			FeedVersionID, PatternID int
			Kind                     string
			TargetID                 int
			PatternSequence          *int
			SegmentIndex             int
			Ambiguous                bool
		}
		baseline, err := db.Select[row](ctx, input+stageTwoProjectionRanking+result)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := db.Select[row](ctx, input+projectionRankingBlock(projectionSQL)+result)
		if err != nil {
			t.Fatal(err)
		}
		expected := []row{
			{1, 1, "stop", 10, new(1), 7, false}, {1, 1, "stop", 10, new(2), 8, false},
			{1, 1, "vehicle", 10, nil, 4, false}, {1, 1, "vehicle", 11, nil, 4, true},
			{1, 1, "vehicle", 12, nil, 4, false}, {1, 1, "vehicle", 13, nil, 2, true},
			{1, 2, "vehicle", 10, nil, 6, false}, {2, 1, "vehicle", 10, nil, 3, false},
		}
		if !reflect.DeepEqual(actual, baseline) || !reflect.DeepEqual(actual, expected) {
			t.Fatalf("unexpected thresholds, tie-breaking or target partitioning: got %+v", actual)
		}
	})

	for _, size := range []struct{ segments, stops, observations int }{
		{64, 12, 1}, {293, 23, 1}, {293, 23, 8}, {293, 23, 64}, {512, 45, 64},
	} {
		t.Run(fmt.Sprintf("%d segments %d stops %d observations", size.segments, size.stops, size.observations), func(t *testing.T) {
			discard := errors.New("discard temporary projection fixture")
			err := db.Transaction(ctx, func(tx context.Context) error {
				if err := seedRankingGeometry(tx, size.segments, size.stops); err != nil {
					return err
				}
				if _, err := db.From(tx).ExecContext(tx, projectionPlannerSettings); err != nil {
					return err
				}

				patterns := []ProjectionPattern{pattern}
				observations := make([]ProjectionObservation, size.observations)
				for i := range observations {
					observations[i] = ProjectionObservation{N: i, Lat: -23.5501, Lng: -46.63 + float64(i%50)*.0002}
				}
				patternJSON, err := json.Marshal(patterns)
				if err != nil {
					return err
				}
				observationJSON, err := json.Marshal(observations)
				if err != nil {
					return err
				}
				for _, mode := range []struct {
					paths, occurrences string
					preview            bool
				}{
					{operationalPaths, operationalOccurrences, false}, {previewPaths, previewOccurrences, true},
				} {
					query := fmt.Sprintf(projectionSQL, mode.paths, mode.occurrences)
					baseline := strings.Replace(query, projectionRankingBlock(query), stageTwoProjectionRanking, 1)
					if !mode.preview {
						name := fmt.Sprintf("ranking_%d_%d", size.segments, size.observations)
						if err := explainStopProgress(t, tx, name+"_baseline", "stage-two", baseline, patterns, observations, 3); err != nil {
							return err
						}
						if err := explainStopProgress(t, tx, name+"_window", "filtered-window", query, patterns, observations, 3); err != nil {
							return err
						}
					}
					expected, err := db.Select[Projection](tx, baseline, string(patternJSON), string(observationJSON))
					if err != nil {
						return err
					}
					actual, err := (VehicleProgress{}).Project(tx, patterns, observations, mode.preview)
					if err != nil {
						return err
					}
					if !reflect.DeepEqual(actual, expected) || len(actual) != size.observations ||
						actual[0].ExpectedStops != int64(size.stops) {
						return fmt.Errorf("projection mismatch for preview=%t: old rows=%d, new rows=%d", mode.preview, len(expected), len(actual))
					}
				}
				return discard
			})
			if !errors.Is(err, discard) {
				t.Fatal(err)
			}
		})
	}
}

func seedRankingGeometry(ctx context.Context, segments, stops int) error {
	const shape = `UPDATE gtfs.shapes SET path_geom=(
		SELECT ST_MakeLine(ST_SetSRID(ST_MakePoint(
			-46.63+.000055*i, -23.55+.001*sin(i/8.0)),4326) ORDER BY i)
		FROM generate_series(0,?::integer) i)
		WHERE (feed_version_id,id)=(2,2)`
	if _, err := db.Exec(ctx, shape, segments); err != nil {
		return err
	}
	const positions = `INSERT INTO gtfs.stops
		SELECT 2,1000+i,'ranking-stop-'||i,'Ranking stop '||i,
			ST_LineInterpolatePoint(path_geom,(i-1)::float8/?)
		FROM gtfs.shapes CROSS JOIN generate_series(4,?::integer) i
		WHERE (feed_version_id,id)=(2,2)`
	if _, err := db.Exec(ctx, positions, stops, stops); err != nil {
		return err
	}
	const occurrences = `INSERT INTO gtfs.journey_pattern_stops
		SELECT 2,202,1000+i,100+i FROM generate_series(4,?::integer) i`
	_, err := db.Exec(ctx, occurrences, stops)
	return err
}
