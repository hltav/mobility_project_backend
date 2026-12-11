package repositories

import (
	"context"
	"strconv"

	"go.laravel.com/db"
)

type OperationalStop struct{}

type PatternCode struct {
	StopID string `json:"stop_id"`
	CP     int64  `json:"cp"`
}

type confirmedPatternRow struct {
	PatternSequence int    `db:"pattern_sequence"`
	GTFSStopPK      int64  `db:"gtfs_stop_pk"`
	GTFSStopID      string `db:"gtfs_stop_id"`
	CP              int64  `db:"cp"`
	Codes           int64  `db:"codes"`
	Occurrences     int64  `db:"occurrences"`
}

const confirmedPatternCodesQuery = `WITH linked AS (
    SELECT DISTINCT
        o.pattern_sequence,
        o.gtfs_stop_pk,
        o.gtfs_stop_id,
        cp.sptrans_stop_code AS cp
    FROM public.lines l
    JOIN gtfs.operational_journey_pattern_occurrences o
      ON o.line_id = l.id
     AND o.source_kind = 'gtfs_schedule'
    JOIN public.stop_source_references g
      ON (g.feed_version_id, g.gtfs_stop_pk) =
         (o.feed_version_id, o.gtfs_stop_pk)
     AND g.external_stop_id = o.gtfs_stop_id
     AND g.source_kind = 'gtfs'
     AND g.status = 'confirmed'
     AND g.provider = o.feed_provider
    JOIN public.stop_source_references cp
      ON cp.stop_id = g.stop_id
     AND cp.source_kind = 'sptrans'
     AND cp.provider = 'sptrans'
     AND cp.status = 'confirmed'
    WHERE l.id = ?
      AND l.provider = 'sptrans'
      AND l.sptrans_line_id = ?
      AND l.sptrans_direction = ?
      AND o.feed_version_id = ?
      AND o.pattern_id = ?
      AND EXISTS (
          SELECT 1
          FROM public.line_stop_sources ls
          WHERE ls.line_id = l.id
            AND ls.stop_id = cp.stop_id
            AND ls.source = 'sptrans'
            AND ls.status = 'confirmed'
            AND ls.feed_version_id IS NULL
            AND ls.external_line_id = l.sptrans_line_id::text
            AND ls.external_stop_id = cp.external_stop_id
      )
)
SELECT *,
    count(*) OVER (PARTITION BY pattern_sequence) AS codes,
    count(*) OVER (PARTITION BY cp) AS occurrences
FROM linked`

func (OperationalStop) ConfirmedPatternCodes(ctx context.Context, lineID, cl int64, direction int, feed, pattern int64) (map[int]PatternCode, error) {
	rows, err := selectStopProgressLookup[confirmedPatternRow](ctx, confirmedPatternCodesQuery, lineID, cl, direction, feed, pattern)
	if err != nil {
		return nil, err
	}
	return uniquePatternCodes(rows), nil
}

func uniquePatternCodes(rows []confirmedPatternRow) map[int]PatternCode {
	result := make(map[int]PatternCode)
	for _, row := range rows {
		if row.Codes == 1 && row.Occurrences == 1 {
			result[row.PatternSequence] = PatternCode{StopID: row.GTFSStopID, CP: row.CP}
		}
	}
	return result
}

type SelectedStop struct {
	StopID             int64    `json:"stop_id"`
	SPTransStopCode    int64    `json:"sptrans_stop_code" db:"sptrans_stop_code"`
	StopName           string   `json:"stop_name"`
	Lat                float64  `json:"lat"`
	Lng                float64  `json:"lng"`
	PassengerDistanceM *float64 `json:"passenger_distance_m"`
}

type StopSelection struct {
	Status string         `json:"status"`
	Reason *string        `json:"reason"`
	Stops  []SelectedStop `json:"stops"`
}

const confirmedStopAssociation = ` FROM public.bus_stops AS b
JOIN public.stop_source_references AS s ON s.stop_id=b.id
WHERE s.provider='sptrans' AND s.source_kind='sptrans' AND s.status='confirmed'
  AND b.position_geom IS NOT NULL
  AND EXISTS (
    SELECT 1 FROM public.line_stop_sources AS ls
    WHERE ls.stop_id=b.id AND ls.line_id=? AND ls.source='sptrans'
      AND ls.status='confirmed' AND ls.external_line_id=? AND ls.external_stop_id=s.external_stop_id
  )`

func (OperationalStop) Select(ctx context.Context, lineID, cl int64, lat, lng *float64, stopID *int64, radiusKM float64, limit int) (StopSelection, error) {
	connection := db.From(ctx)
	externalLineID := strconv.FormatInt(cl, 10)
	exists, err := connection.SelectOne[bool](ctx, "SELECT EXISTS (SELECT 1"+confirmedStopAssociation+")", lineID, externalLineID)
	if err != nil {
		return StopSelection{}, err
	}
	if !exists {
		return StopSelection{Status: "unavailable", Reason: new("no_confirmed_stop_association"), Stops: []SelectedStop{}}, nil
	}

	const point = `public.ST_SetSRID(public.ST_MakePoint(?::float8,?::float8),4326)::public.geography`
	query := `SELECT b.id AS stop_id,s.sptrans_stop_code,b.name AS stop_name,
        public.ST_Y(b.position_geom) AS lat,public.ST_X(b.position_geom) AS lng,`
	distance, order := "NULL::float8", "b.id,s.sptrans_stop_code"
	var args []any
	if lat != nil && lng != nil {
		distance = "public.ST_Distance(b.position_geog," + point + ")"
		order = "passenger_distance_m," + order
		args = append(args, *lng, *lat)
	}
	query += distance + " AS passenger_distance_m" + confirmedStopAssociation
	args = append(args, lineID, externalLineID)
	if stopID != nil {
		query += " AND b.id=?"
		args = append(args, *stopID)
	} else if lat != nil && lng != nil {
		query += " AND public.ST_DWithin(b.position_geog," + point + ",?)"
		args = append(args, *lng, *lat, radiusKM*1000)
	}
	query += " ORDER BY " + order + " LIMIT ?"
	stops, err := connection.Select[SelectedStop](ctx, query, append(args, limit)...)
	if err != nil {
		return StopSelection{}, err
	}
	if len(stops) > 0 {
		return StopSelection{Status: "available", Stops: stops}, nil
	}
	reason := "no_stops_in_radius"
	if stopID != nil {
		reason = "stop_not_confirmed_for_line"
	}
	return StopSelection{Status: "unavailable", Reason: &reason, Stops: stops}, nil
}
