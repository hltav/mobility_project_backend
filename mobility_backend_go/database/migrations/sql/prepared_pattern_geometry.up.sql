CREATE TABLE gtfs.prepared_pattern_geometry (
    feed_version_id bigint NOT NULL,
    pattern_id bigint NOT NULL,
    geometry_version text NOT NULL,
    algorithm_version integer NOT NULL,
    total_m double precision NOT NULL CHECK (total_m > 0),
    expected_stops integer NOT NULL CHECK (expected_stops >= 0),
    segment_count integer NOT NULL CHECK (segment_count > 0),
    projected_stop_count integer NOT NULL CHECK (
        projected_stop_count >= 0
        AND projected_stop_count <= expected_stops
    ),
    prepared_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,

    PRIMARY KEY (
        feed_version_id,
        pattern_id,
        geometry_version,
        algorithm_version
    ),

    FOREIGN KEY (feed_version_id, pattern_id)
        REFERENCES gtfs.journey_patterns (feed_version_id, id)
);

CREATE TABLE gtfs.prepared_pattern_segments (
    feed_version_id bigint NOT NULL,
    pattern_id bigint NOT NULL,
    geometry_version text NOT NULL,
    algorithm_version integer NOT NULL,
    segment_index integer NOT NULL,
    segment_geom public.geometry(LineString, 4326) NOT NULL,
    length_m double precision NOT NULL CHECK (length_m > 0),
    prefix_m double precision NOT NULL CHECK (prefix_m >= 0),

    PRIMARY KEY (
        feed_version_id,
        pattern_id,
        geometry_version,
        algorithm_version,
        segment_index
    ),

    FOREIGN KEY (
        feed_version_id,
        pattern_id,
        geometry_version,
        algorithm_version
    )
    REFERENCES gtfs.prepared_pattern_geometry (
        feed_version_id,
        pattern_id,
        geometry_version,
        algorithm_version
    ) ON DELETE CASCADE
);

CREATE TABLE gtfs.prepared_pattern_stops (
    feed_version_id bigint NOT NULL,
    pattern_id bigint NOT NULL,
    geometry_version text NOT NULL,
    algorithm_version integer NOT NULL,
    gtfs_stop_pk bigint NOT NULL,
    gtfs_stop_id text NOT NULL,
    name text,
    pattern_sequence integer NOT NULL,
    segment_index integer NOT NULL,
    along_m double precision NOT NULL CHECK (along_m >= 0),
    lateral_distance_m double precision NOT NULL
        CHECK (lateral_distance_m >= 0),
    ambiguous boolean NOT NULL,

    PRIMARY KEY (
        feed_version_id,
        pattern_id,
        geometry_version,
        algorithm_version,
        pattern_sequence
    ),

    FOREIGN KEY (
        feed_version_id,
        pattern_id,
        geometry_version,
        algorithm_version,
        segment_index
    )
    REFERENCES gtfs.prepared_pattern_segments (
        feed_version_id,
        pattern_id,
        geometry_version,
        algorithm_version,
        segment_index
    ),

    FOREIGN KEY (
        feed_version_id,
        pattern_id,
        pattern_sequence
    )
    REFERENCES gtfs.journey_pattern_stops (
        feed_version_id,
        pattern_id,
        pattern_sequence
    ),

    FOREIGN KEY (feed_version_id, gtfs_stop_pk)
        REFERENCES gtfs.stops (feed_version_id, id)
);
