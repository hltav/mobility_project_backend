<?php

namespace App\Services;

use Carbon\CarbonImmutable;

/** Experimental pure fallback. Deliberately NOT connected to any controller/service. */
class ObservedTravelEtaEstimator
{
    private const DEFAULTS = [
        'max_observation_age_seconds' => 90,
        'max_velocity_age_seconds' => 15,
        'min_interval_seconds' => 5,
        'max_interval_seconds' => 60,
        'min_progress_m' => 10,
        'max_jump_m' => 1000,
        'min_speed_mps' => 0.5,
        'max_speed_mps' => 25,
        'max_lateral_distance_m' => 100,
        'max_eta_seconds' => 1800,
    ];

    public function estimate(array $observations, mixed $remainingDistanceM, CarbonImmutable $now,
        array $limits = [], ?array $existingEta = null): array
    {
        // This component cannot downgrade an official or anchored estimate.
        if (in_array($existingEta['status'] ?? null, ['available', 'estimated'], true)
            && ($existingEta['source'] ?? null) !== 'observed_gps_along_shape') {
            return $existingEta;
        }
        $config = array_replace(self::DEFAULTS, $limits);
        foreach (self::DEFAULTS as $key => $_) {
            if (!$this->finite($config[$key]) || $config[$key] <= 0) {
                return $this->unavailable('invalid_estimator_configuration');
            }
        }
        if ($config['min_interval_seconds'] > $config['max_interval_seconds']
            || $config['min_speed_mps'] > $config['max_speed_mps']
            || $config['min_progress_m'] > $config['max_jump_m']
            || $config['max_velocity_age_seconds'] < 1
            || $config['max_velocity_age_seconds'] > $config['max_observation_age_seconds']
            || $config['max_velocity_age_seconds'] > 60 || $config['max_observation_age_seconds'] > 300
            || $config['max_interval_seconds'] > 120 || $config['max_eta_seconds'] > 3600
            || $config['max_speed_mps'] > 40 || $config['max_jump_m'] > 3000
            || $config['max_lateral_distance_m'] > 100) {
            return $this->unavailable('invalid_estimator_configuration');
        }
        if (!array_is_list($observations) || count($observations) !== 2) {
            return $this->unavailable('two_consecutive_observations_required');
        }
        [$previous, $current] = $observations;
        if (!is_array($previous) || !is_array($current)) {
            return $this->unavailable('invalid_observation');
        }
        foreach ([$previous, $current] as $observation) {
            foreach (['operational_line_id', 'sptrans_line_id', 'feed_version_id', 'pattern_id'] as $key) {
                if (!is_int($observation[$key] ?? null) || $observation[$key] <= 0) {
                    return $this->unavailable('operational_identity_missing');
                }
            }
            if (!is_string($observation['vehicle_prefix'] ?? null) || trim($observation['vehicle_prefix']) === ''
                || !in_array($observation['sptrans_direction'] ?? null, [1, 2], true)
                || !array_key_exists('gtfs_direction_id', $observation)
                || !in_array($observation['gtfs_direction_id'], [null, 0, 1], true)) {
                return $this->unavailable('operational_identity_missing');
            }
            // Producer must establish continuity independently; CL/prefix alone is not a trip ID.
            if (!is_string($observation['journey_instance_id'] ?? null)
                || trim($observation['journey_instance_id']) === ''
                || !is_int($observation['lap_index'] ?? null) || $observation['lap_index'] < 0) {
                return $this->unavailable('journey_continuity_unproved');
            }
            if (($observation['match_status'] ?? null) !== 'matched'
                || ($observation['projection_ambiguous'] ?? null) !== false
                || !$this->finite($observation['lateral_distance_m'] ?? null)
                || $observation['lateral_distance_m'] < 0
                || $observation['lateral_distance_m'] > $config['max_lateral_distance_m']) {
                return $this->unavailable('projection_not_reliable');
            }
            if (!$this->finite($observation['along_m'] ?? null) || $observation['along_m'] < 0
                || !$this->finite($observation['shape_length_m'] ?? null) || $observation['shape_length_m'] <= 0
                || $observation['along_m'] > $observation['shape_length_m']) {
                return $this->unavailable('invalid_projected_distance');
            }
        }
        foreach (['operational_line_id', 'sptrans_line_id', 'sptrans_direction', 'vehicle_prefix',
            'feed_version_id', 'pattern_id', 'gtfs_direction_id', 'journey_instance_id', 'lap_index'] as $key) {
            if ($previous[$key] !== $current[$key]) {
                return $this->unavailable('observation_context_changed');
            }
        }
        if (abs((float) $previous['shape_length_m'] - (float) $current['shape_length_m']) > 0.000001) {
            return $this->unavailable('shape_context_changed');
        }
        try {
            $from = $this->stamp($previous['observed_at'] ?? null);
            $to = $this->stamp($current['observed_at'] ?? null);
        } catch (\Throwable $e) {
            return $this->unavailable('invalid_observation_time');
        }
        $nowSeconds = (float) $now->format('U.u');
        $fromSeconds = (float) $from->format('U.u');
        $toSeconds = (float) $to->format('U.u');
        $interval = $toSeconds - $fromSeconds;
        if ($interval <= 0) {
            return $this->unavailable('observation_times_not_increasing');
        }
        if ($fromSeconds > $nowSeconds || $toSeconds > $nowSeconds) {
            return $this->unavailable('observation_in_future');
        }
        if ($nowSeconds - $fromSeconds >= $config['max_observation_age_seconds']
            || $nowSeconds - $toSeconds >= $config['max_velocity_age_seconds']) {
            return $this->unavailable('observation_or_velocity_expired');
        }
        if ($interval < $config['min_interval_seconds'] || $interval > $config['max_interval_seconds']) {
            return $this->unavailable('observation_interval_outside_limits');
        }
        $progress = (float) $current['along_m'] - (float) $previous['along_m'];
        if ($progress < 0) {
            return $this->unavailable('progress_regressed_or_lap_reset');
        }
        if ($progress == 0) {
            return $this->unavailable('vehicle_stationary');
        }
        if ($progress < $config['min_progress_m'] || $progress > $config['max_jump_m']) {
            return $this->unavailable('movement_noise_or_position_jump');
        }
        $speed = $progress / $interval;
        if (!is_finite($speed) || $speed < $config['min_speed_mps'] || $speed > $config['max_speed_mps']) {
            return $this->unavailable('observed_speed_outside_limits');
        }
        if (!$this->finite($remainingDistanceM) || $remainingDistanceM <= 0
            || $remainingDistanceM > (float) $current['shape_length_m'] - (float) $current['along_m']) {
            return $this->unavailable('invalid_remaining_distance');
        }
        $travelSeconds = (float) $remainingDistanceM / $speed;
        $remainingSeconds = $travelSeconds - ($nowSeconds - $toSeconds);
        if ($remainingSeconds <= 0 || $travelSeconds > $config['max_eta_seconds']) {
            return $this->unavailable('prediction_elapsed_or_horizon_exceeded');
        }
        $seconds = (int) ceil($remainingSeconds);
        return [
            'status' => 'estimated', 'source' => 'observed_gps_along_shape', 'reason' => null,
            'reference_stop_code' => null, 'eta_seconds' => $seconds, 'eta_minutes' => (int) ceil($seconds / 60),
            'predicted_arrival_at' => $now->addSeconds($seconds)->setTimezone('America/Sao_Paulo')->toIso8601String(),
            'observed_at' => $to->toIso8601String(), 'estimated_at' => $now->toIso8601String(),
            'valid_until' => $to->addMicroseconds((int) floor($config['max_velocity_age_seconds'] * 1000000))
                ->format('Y-m-d\TH:i:s.uP'),
            'speed_mps' => $speed, 'observation_interval_seconds' => $interval,
            'method' => 'observed_along_shape_displacement', 'experimental' => true,
        ];
    }

    private function finite(mixed $value): bool
    {
        return (is_int($value) || is_float($value)) && is_finite((float) $value);
    }

    private function stamp(mixed $value): CarbonImmutable
    {
        if (!is_string($value) || !preg_match('/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?(?:Z|[+-](?:0\d|1[0-3]):[0-5]\d|[+-]14:00)$/', $value)) {
            throw new \InvalidArgumentException;
        }
        $stamp = CarbonImmutable::parse($value);
        if ($stamp->format('Y-m-d\TH:i:s') !== substr($value, 0, 19)) {
            throw new \InvalidArgumentException;
        }
        return $stamp;
    }

    private function unavailable(string $reason): array
    {
        return ['status' => 'unavailable', 'source' => 'observed_gps_along_shape', 'reason' => $reason,
            'reference_stop_code' => null, 'predicted_arrival_at' => null, 'eta_seconds' => null,
            'eta_minutes' => null, 'observed_at' => null, 'valid_until' => null, 'speed_mps' => null];
    }
}
