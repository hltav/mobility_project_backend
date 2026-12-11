CREATE FUNCTION gtfs.prepare_pattern_geometry(
    p_feed_id bigint,
    p_pattern_id bigint
)
RETURNS text
LANGUAGE plpgsql
SECURITY INVOKER
SET search_path = pg_catalog, public
SET jit = off
AS $function$
DECLARE
    v_version text;
    v_algorithm integer := 1;
    v_path geometry;
    v_total double precision;
    v_segments integer;
    v_expected integer;
    v_projected integer;
BEGIN
    -- Evita preparações concorrentes do mesmo percurso.
    PERFORM pg_advisory_xact_lock(p_pattern_id);

    SELECT
        s.path_geom,
        concat_ws(':', p.feed_version_id, p.id,
            p.shape_id, trim(p.fingerprint_sha256))
    INTO STRICT v_path, v_version
    FROM gtfs.journey_patterns p
    JOIN gtfs.shapes s
      ON (s.feed_version_id, s.id) =
         (p.feed_version_id, p.shape_id)
    JOIN ingest.feed_versions v
      ON v.id = p.feed_version_id
    WHERE p.feed_version_id = p_feed_id
      AND p.id = p_pattern_id
      AND v.state = 'ready'
      AND s.geometry_status = 'valid'
      AND s.path_geom IS NOT NULL;

    -- Reutiliza a preparação existente.
    IF EXISTS (
        SELECT 1
        FROM gtfs.prepared_pattern_geometry g
        WHERE g.feed_version_id = p_feed_id
          AND g.pattern_id = p_pattern_id
          AND g.geometry_version = v_version
          AND g.algorithm_version = v_algorithm
    ) THEN
        RETURN v_version;
    END IF;

    SELECT COUNT(*)::integer,
           SUM(ST_Length(d.geom::geography))
    INTO v_segments, v_total
    FROM ST_DumpSegments(v_path) d
    WHERE ST_Length(d.geom) > 0;

    SELECT COUNT(*)::integer
    INTO v_expected
    FROM gtfs.journey_pattern_stops ps
    WHERE ps.feed_version_id = p_feed_id
      AND ps.pattern_id = p_pattern_id;

    INSERT INTO gtfs.prepared_pattern_geometry (
        feed_version_id, pattern_id,
        geometry_version, algorithm_version,
        total_m, expected_stops,
        segment_count, projected_stop_count
    ) VALUES (
        p_feed_id, p_pattern_id,
        v_version, v_algorithm,
        v_total, v_expected,
        v_segments, 0
    );

    INSERT INTO gtfs.prepared_pattern_segments (
        feed_version_id, pattern_id,
        geometry_version, algorithm_version,
        segment_index, segment_geom,
        length_m, prefix_m
    )
    WITH segments AS MATERIALIZED (
        SELECT
            d.path[1] AS segment_index,
            d.geom AS segment_geom,
            ST_Length(d.geom::geography) AS length_m
        FROM ST_DumpSegments(v_path) d
        WHERE ST_Length(d.geom) > 0
    )
    SELECT
        p_feed_id, p_pattern_id,
        v_version, v_algorithm,
        segment_index, segment_geom, length_m,
        COALESCE(SUM(length_m) OVER (
            ORDER BY segment_index
            ROWS BETWEEN UNBOUNDED PRECEDING
            AND 1 PRECEDING
        ), 0)
    FROM segments;

    INSERT INTO gtfs.prepared_pattern_stops (
        feed_version_id, pattern_id,
        geometry_version, algorithm_version,
        gtfs_stop_pk, gtfs_stop_id, name,
        pattern_sequence, segment_index,
        along_m, lateral_distance_m, ambiguous
    )
    WITH feet AS MATERIALIZED (
        SELECT
            ps.pattern_sequence,
            st.id AS gtfs_stop_pk,
            st.gtfs_stop_id,
            st.name,
            st.position_geom,
            s.segment_index,
            s.segment_geom,
            s.prefix_m,
            ST_LineLocatePoint(
                s.segment_geom,
                st.position_geom
            ) AS fraction
        FROM gtfs.journey_pattern_stops ps
        JOIN gtfs.stops st
          ON (st.feed_version_id, st.id) =
             (ps.feed_version_id, ps.gtfs_stop_pk)
        CROSS JOIN gtfs.prepared_pattern_segments s
        WHERE ps.feed_version_id = p_feed_id
          AND ps.pattern_id = p_pattern_id
          AND s.feed_version_id = p_feed_id
          AND s.pattern_id = p_pattern_id
          AND s.geometry_version = v_version
          AND s.algorithm_version = v_algorithm
          AND st.position_geom IS NOT NULL
    ),
    distances AS MATERIALIZED (
        SELECT *,
            prefix_m + ST_Length(
                ST_LineSubstring(
                    segment_geom, 0, fraction
                )::geography
            ) AS along_m,
            ST_Distance(
                position_geom::geography,
                ST_LineInterpolatePoint(
                    segment_geom, fraction
                )::geography
            ) AS lateral_m
        FROM feet
    ),
    ranked AS MATERIALIZED (
        SELECT *,
            MIN(lateral_m) OVER (
                PARTITION BY gtfs_stop_pk, pattern_sequence
            ) AS best_m
        FROM distances
    ),
    located AS (
        SELECT *,
            MAX(along_m) OVER target
                - MIN(along_m) OVER target > 25 AS ambiguous
        FROM ranked
        WHERE lateral_m <= best_m + 5
        WINDOW target AS (
            PARTITION BY gtfs_stop_pk, pattern_sequence
        )
    )
    SELECT DISTINCT ON (gtfs_stop_pk, pattern_sequence)
        p_feed_id, p_pattern_id,
        v_version, v_algorithm,
        gtfs_stop_pk, gtfs_stop_id, name,
        pattern_sequence, segment_index,
        along_m, lateral_m, ambiguous
    FROM located
    ORDER BY
        gtfs_stop_pk, pattern_sequence,
        lateral_m, segment_index;

    GET DIAGNOSTICS v_projected = ROW_COUNT;

    UPDATE gtfs.prepared_pattern_geometry
    SET projected_stop_count = v_projected
    WHERE feed_version_id = p_feed_id
      AND pattern_id = p_pattern_id
      AND geometry_version = v_version
      AND algorithm_version = v_algorithm;

    RETURN v_version;
END;
$function$;

REVOKE ALL ON FUNCTION
    gtfs.prepare_pattern_geometry(bigint, bigint)
FROM PUBLIC;