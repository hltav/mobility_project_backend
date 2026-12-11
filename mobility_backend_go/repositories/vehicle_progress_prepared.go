package repositories

const preparedProjectionSQL = `
WITH requested AS (
    SELECT *
    FROM jsonb_to_recordset(?::jsonb) AS x(
        mapping_id bigint,
        line_id bigint,
        feed_version_id bigint,
        pattern_id bigint
    )
),
paths AS MATERIALIZED (
    SELECT g.*
    FROM requested r
    CROSS JOIN LATERAL (
        SELECT g.*
        FROM gtfs.operational_prepared_geometry g
        WHERE (
            g.mapping_id,
            g.line_id,
            g.feed_version_id,
            g.pattern_id
        ) = (
            r.mapping_id,
            r.line_id,
            r.feed_version_id,
            r.pattern_id
        )
        OFFSET 0
    ) g
),
segments AS MATERIALIZED (
    SELECT
        p.mapping_id,
        p.line_id,
        p.feed_version_id,
        p.pattern_id,
        s.segment_index,
        s.segment_geom AS segment,
        s.prefix_m
    FROM paths p
    CROSS JOIN LATERAL (
        SELECT
            s.segment_index,
            s.segment_geom,
            s.prefix_m
        FROM gtfs.operational_prepared_segments s
        WHERE (
            s.mapping_id,
            s.line_id,
            s.feed_version_id,
            s.pattern_id,
            s.geometry_version,
            s.algorithm_version
        ) = (
            p.mapping_id,
            p.line_id,
            p.feed_version_id,
            p.pattern_id,
            p.geometry_version,
            p.algorithm_version
        )
        OFFSET 0
    ) s
),
points AS (
    SELECT
        n,
        public.ST_SetSRID(
            public.ST_MakePoint(lng, lat), 4326
        ) AS point
    FROM jsonb_to_recordset(?::jsonb) AS x(
        n integer,
        lat float8,
        lng float8
    )
),
feet AS MATERIALIZED (
    SELECT
        s.*,
        o.n,
        o.point,
        public.ST_LineLocatePoint(
            s.segment, o.point
        ) AS local_fraction
    FROM segments s
    CROSS JOIN points o
),
projected_points AS MATERIALIZED (
    SELECT *,
        public.ST_LineInterpolatePoint(
            segment, local_fraction
        ) AS projected
    FROM feet
),
distances AS MATERIALIZED (
    SELECT *,
        public.ST_Distance(
            point::public.geography,
            projected::public.geography
        ) AS lateral_m
    FROM projected_points
),
ranked AS MATERIALIZED (
    SELECT *,
        MIN(lateral_m) OVER (
            PARTITION BY
                mapping_id, line_id,
                feed_version_id, pattern_id, n
        ) AS best_m
    FROM distances
),
candidates AS MATERIALIZED (
    SELECT *,
        prefix_m + public.ST_Length(
            public.ST_LineSubstring(
                segment, 0, local_fraction
            )::public.geography
        ) AS along_m
    FROM ranked
    WHERE lateral_m <= best_m + 5
),
located AS (
    SELECT DISTINCT ON (
        mapping_id, line_id,
        feed_version_id, pattern_id, n
    ) *,
        MAX(along_m) OVER target
            - MIN(along_m) OVER target > 25 AS ambiguous
    FROM candidates
    WINDOW target AS (
        PARTITION BY
            mapping_id, line_id,
            feed_version_id, pattern_id, n
    )
    ORDER BY
        mapping_id, line_id,
        feed_version_id, pattern_id, n,
        lateral_m, segment_index
),
prepared_stops AS MATERIALIZED (
    SELECT
        p.mapping_id,
        p.line_id,
        p.feed_version_id,
        p.pattern_id,
        COALESCE((
            SELECT jsonb_agg(
                jsonb_build_object(
                    'id', s.gtfs_stop_pk,
                    'gtfs_stop_id', s.gtfs_stop_id,
                    'name', s.name,
                    'pattern_sequence', s.pattern_sequence,
                    'along_m', s.along_m,
                    'lateral_distance_m', s.lateral_distance_m,
                    'ambiguous', s.ambiguous
                )
                ORDER BY s.pattern_sequence
            )
            FROM gtfs.operational_prepared_stops s
            WHERE (
                s.mapping_id,
                s.line_id,
                s.feed_version_id,
                s.pattern_id,
                s.geometry_version,
                s.algorithm_version
            ) = (
                p.mapping_id,
                p.line_id,
                p.feed_version_id,
                p.pattern_id,
                p.geometry_version,
                p.algorithm_version
            )
        ), '[]'::jsonb) AS stops
    FROM paths p
)
SELECT
    l.n,
    l.feed_version_id,
    l.pattern_id,
    p.gtfs_direction_id,
    l.along_m,
    l.lateral_m,
    l.ambiguous,
    l.segment_index,
    public.ST_Y(l.projected) AS projected_lat,
    public.ST_X(l.projected) AS projected_lng,
    p.total_m,
    p.expected_stops,
    s.stops
FROM located l
JOIN paths p USING (
    mapping_id, line_id, feed_version_id, pattern_id
)
JOIN prepared_stops s USING (
    mapping_id, line_id, feed_version_id, pattern_id
)
ORDER BY l.n, l.feed_version_id, l.pattern_id
`
