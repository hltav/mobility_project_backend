<?php

namespace App\Services;

use Carbon\CarbonImmutable;

/** No I/O, matching, fixed speed or extrapolation beyond the last official anchor. */
class AnchoredEtaEstimator
{
    public function estimate(array $vehicle, array $pattern, ?array $snapshot, CarbonImmutable $now, array $limits = []): array
    {
        $original = $vehicle;
        try {
            if (($limits['enabled'] ?? true) !== true
                || ($vehicle['match_status'] ?? null) !== 'matched'
                || ($pattern['operationally_eligible'] ?? false) !== true
                || ($pattern['matching_status'] ?? null) !== 'confirmed') {
                return $original;
            }
            foreach (['feed_version_id', 'pattern_id', 'gtfs_direction_id'] as $key) {
                if (!array_key_exists($key, $pattern) || !array_key_exists($key, $vehicle)
                    || $pattern[$key] !== $vehicle[$key]) {
                    return $original;
                }
            }
            foreach (['operational_line_id', 'sptrans_line_id', 'feed_version_id', 'pattern_id'] as $key) {
                if (!is_int($vehicle[$key] ?? null) || $vehicle[$key] <= 0) {
                    return $original;
                }
            }
            if (!in_array($vehicle['sptrans_direction'] ?? null, [1, 2], true)
                || !is_string($vehicle['vehicle_prefix'] ?? null) || $vehicle['vehicle_prefix'] === '') {
                return $original;
            }
            $maxDistance = $limits['max_gap_m'] ?? 2000;
            $maxSeconds = $limits['max_gap_seconds'] ?? 600;
            if (!$this->positive($maxDistance) || !$this->positive($maxSeconds)) {
                return $original;
            }
            $stops = $vehicle['upcoming_stops'] ?? null;
            if (!is_array($stops) || !array_is_list($stops) || !$stops) {
                return $original;
            }
            $anchors = []; $ids = []; $codes = []; $lastSequence = null; $lastDistance = -1;
            $official = new OfficialPredictionEta;
            foreach ($stops as $i => $stop) {
                $distance = $stop['distance_remaining_m'] ?? null;
                $sequence = $stop['stop_sequence'] ?? null;
                $id = $stop['stop_id'] ?? null;
                if (!is_string($id) || $id === '' || isset($ids[$id])
                    || !is_int($sequence) || ($lastSequence !== null && $sequence <= $lastSequence)
                    || !is_numeric($distance) || !is_finite((float) $distance)
                    || $distance < 0 || $distance < $lastDistance) {
                    return $original;
                }
                $ids[$id] = true; $lastSequence = $sequence; $lastDistance = (float) $distance;
                if (($stop['eta_status'] ?? null) !== 'available') {
                    continue;
                }
                $eta = $stop['eta'] ?? [];
                $cp = $eta['reference_stop_code'] ?? null;
                if (($eta['status'] ?? null) !== 'available' || ($eta['source'] ?? null) !== 'sptrans'
                    || !is_int($cp) || $cp <= 0 || isset($codes[$cp])) {
                    return $original;
                }
                // Revalidate from this exact CL/SL/prefix snapshot with the existing
                // temporal interpreter: freshness and date/vehicle identity aren't guessed.
                $checked = $official->forStop($snapshot, $vehicle['sptrans_line_id'],
                    $vehicle['sptrans_direction'], $vehicle['vehicle_prefix'], $cp, $now);
                if ($checked['status'] !== 'available'
                    || ($eta['eta_seconds'] ?? null) !== $checked['eta_seconds']
                    || ($eta['predicted_arrival_at'] ?? null) !== $checked['predicted_arrival_at']
                    || ($eta['observed_at'] ?? null) !== $checked['observed_at']) {
                    return $original;
                }
                $codes[$cp] = true;
                $anchors[] = ['index' => $i, 'distance' => (float) $distance,
                    'seconds' => $checked['eta_seconds'], 'stop_id' => $id,
                    'sequence' => $sequence, 'cp' => $cp, 'observed_at' => $checked['observed_at']];
            }
            // Reject inconsistent official ordering globally, without changing officials.
            for ($n = 1; $n < count($anchors); $n++) {
                if ($anchors[$n]['distance'] <= $anchors[$n - 1]['distance']
                    || $anchors[$n]['seconds'] <= $anchors[$n - 1]['seconds']) {
                    return $original;
                }
            }
            for ($n = 1; $n < count($anchors); $n++) {
                $a = $anchors[$n - 1]; $b = $anchors[$n];
                $span = $b['distance'] - $a['distance'];
                $duration = $b['seconds'] - $a['seconds'];
                if ($span > $maxDistance || $duration > $maxSeconds) {
                    continue;
                }
                for ($i = $a['index'] + 1; $i < $b['index']; $i++) {
                    $stop = $stops[$i];
                    if (($stop['eta_status'] ?? null) !== 'unavailable'
                        || ($stop['eta_minutes'] ?? null) !== null
                        || ($stop['eta']['status'] ?? 'unavailable') !== 'unavailable') {
                        continue;
                    }
                    $distance = (float) $stop['distance_remaining_m'];
                    // Equal-distance platforms aren't distinct interpolation locations.
                    if ($distance <= $a['distance'] || $distance >= $b['distance']) {
                        continue;
                    }
                    $seconds = (int) ceil($a['seconds'] + $duration * ($distance - $a['distance']) / $span);
                    $stops[$i] = $this->estimated($stop, $seconds, $now, [$a, $b], 'linear_between_official_anchors');
                }
            }
            if (($limits['before_first_enabled'] ?? false) === true && $anchors) {
                $a = $anchors[0];
                $gps = $vehicle['observed_at'] ?? null;
                $ageLimit = $limits['before_first_max_gps_age_seconds'] ?? 20;
                $minSpeed = $limits['before_first_min_speed_mps'] ?? 1;
                $maxSpeed = $limits['before_first_max_speed_mps'] ?? 15;
                $distanceLimit = $limits['before_first_max_distance_m'] ?? 1500;
                $timeLimit = $limits['before_first_max_seconds'] ?? 300;
                $valid = is_string($gps) && preg_match('/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/', $gps)
                    && $this->positive($ageLimit) && $this->positive($minSpeed) && $this->positive($maxSpeed)
                    && $maxSpeed > $minSpeed && $this->positive($distanceLimit) && $this->positive($timeLimit);
                if ($valid && $a['seconds'] > 0 && $a['seconds'] <= $timeLimit
                    && $a['distance'] > 0 && $a['distance'] <= $distanceLimit) {
                    $observed = CarbonImmutable::parse($gps);
                    $age = $now->getTimestamp() - $observed->getTimestamp();
                    $skew = abs(CarbonImmutable::parse($a['observed_at'])->getTimestamp() - $observed->getTimestamp());
                    $speed = $a['distance'] / $a['seconds'];
                    if ($observed->format('Y-m-d\TH:i:s') === substr($gps, 0, 19)
                        && $age >= 0 && $age <= $ageLimit && $skew <= $ageLimit
                        && $speed >= $minSpeed && $speed <= $maxSpeed) {
                        for ($i = 0; $i < $a['index']; $i++) {
                            $stop = $stops[$i]; $distance = (float) $stop['distance_remaining_m'];
                            if (($stop['eta_status'] ?? null) === 'unavailable'
                                && ($stop['eta_minutes'] ?? null) === null
                                && ($stop['eta']['status'] ?? 'unavailable') === 'unavailable'
                                && $distance > 0 && $distance < $a['distance']) {
                                $seconds = (int) ceil($a['seconds'] * $distance / $a['distance']);
                                $stops[$i] = $this->estimated($stop, $seconds, $now, [$a], 'bounded_before_first_official_anchor');
                            }
                        }
                    }
                }
            }
            $vehicle['upcoming_stops'] = $stops;
            $next = $vehicle['next_stop'] ?? null;
            $first = $stops[0];
            if (is_array($next) && ($next['gtfs_stop_id'] ?? null) === $first['stop_id']
                && ($next['pattern_sequence'] ?? null) === $first['stop_sequence']
                && $first['eta_status'] === 'estimated') {
                $vehicle['eta'] = $first['eta'];
                $vehicle['eta_minutes'] = $first['eta_minutes'];
                $vehicle['next_stop']['eta'] = $first['eta'];
                $vehicle['next_stop']['eta_minutes'] = $first['eta_minutes'];
            }
            return $vehicle;
        } catch (\Throwable $e) {
            return $original;
        }
    }

    private function positive(mixed $value): bool
    {
        return is_numeric($value) && is_finite((float) $value) && $value > 0;
    }

    private function estimated(array $stop, int $seconds, CarbonImmutable $now, array $anchors, string $method): array
    {
        $minutes = (int) ceil($seconds / 60);
        $stop['eta_minutes'] = $minutes;
        $stop['eta_status'] = 'estimated';
        $stop['eta'] = [
            'status' => 'estimated', 'source' => 'sptrans_anchored_distance', 'reason' => null,
            'reference_stop_code' => null,
            'predicted_arrival_at' => $now->addSeconds($seconds)->setTimezone('America/Sao_Paulo')->toIso8601String(),
            'eta_seconds' => $seconds, 'eta_minutes' => $minutes,
            'observed_at' => null, 'estimated_at' => $now->toIso8601String(),
            'method' => $method, 'anchors' => $anchors,
        ];
        return $stop;
    }
}
