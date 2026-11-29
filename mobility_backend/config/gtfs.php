<?php

return [
    // Preview also requires APP_ENV=local/testing and authenticated access.
    'studio_enabled' => env('GTFS_STUDIO_ENABLED', false),
    'studio_admin_ids' => env('GTFS_STUDIO_ADMIN_IDS', ''),
    'preview_enabled' => env('GTFS_PREVIEW_ENABLED', false),
    'vehicle_max_age_seconds' => 120,
    'vehicle_max_lateral_m' => 100,
    // Conservative phase 1: interpolate only strictly between official anchors.
    'eta_interpolation' => [
        'enabled' => true,
        'max_gap_m' => 2000,
        'max_gap_seconds' => 600,
        // Phase 2 requires explicit activation after manual validation.
        'before_first_enabled' => false,
        'before_first_max_gps_age_seconds' => 20,
        'before_first_min_speed_mps' => 1,
        'before_first_max_speed_mps' => 15,
        'before_first_max_distance_m' => 1500,
        'before_first_max_seconds' => 300,
    ],
];
