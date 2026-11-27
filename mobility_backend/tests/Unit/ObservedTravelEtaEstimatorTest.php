<?php

namespace Tests\Unit;

use App\Services\ObservedTravelEtaEstimator;
use Carbon\CarbonImmutable;
use PHPUnit\Framework\TestCase;

class ObservedTravelEtaEstimatorTest extends TestCase
{
    private function now(): CarbonImmutable
    {
        return CarbonImmutable::parse('2026-11-20T12:00:00Z');
    }

    private function observations(): array
    {
        // Entirely synthetic continuity token, not proof of an actual SPTrans trip.
        $current = ['operational_line_id'=>7,'sptrans_line_id'=>99,'sptrans_direction'=>2,
            'vehicle_prefix'=>'000bus-A','feed_version_id'=>10,'pattern_id'=>20,'gtfs_direction_id'=>0,
            'journey_instance_id'=>'synthetic-run-A','lap_index'=>0,'match_status'=>'matched',
            'projection_ambiguous'=>false,'lateral_distance_m'=>3.0,'shape_length_m'=>5000.0,
            'observed_at'=>$this->now()->toIso8601String(),'along_m'=>400.0];
        $previous = $current;
        $previous['observed_at'] = $this->now()->subSeconds(30)->toIso8601String();
        $previous['along_m'] = 100.0;
        return [$previous,$current];
    }

    private function estimate(?array $observations = null, mixed $distance = 600, array $limits = []): array
    {
        return (new ObservedTravelEtaEstimator)->estimate($observations ?? $this->observations(),$distance,$this->now(),$limits);
    }

    public function test_observed_speed_and_eta_use_projected_metres_and_elapsed_seconds(): void
    {
        $out = $this->estimate();
        $this->assertSame('estimated',$out['status']);
        $this->assertSame('observed_gps_along_shape',$out['source']);
        $this->assertSame(10.0,$out['speed_mps']);
        $this->assertSame(60,$out['eta_seconds']);
        $this->assertSame(1,$out['eta_minutes']);
        $this->assertSame('2026-11-20T09:01:00-03:00',$out['predicted_arrival_at']);
        $this->assertTrue($out['experimental']);
        $this->assertNull($out['reference_stop_code']);
        $this->assertSame($this->now()->addSeconds(15)->getTimestamp(),
            CarbonImmutable::parse($out['valid_until'])->getTimestamp());
    }

    public function test_accounts_for_gps_age_and_does_not_infer_arrival_from_elapsed_prediction(): void
    {
        $obs = $this->observations();
        $obs[0]['observed_at']=$this->now()->subSeconds(35)->toIso8601String();
        $obs[1]['observed_at']=$this->now()->subSeconds(5)->toIso8601String();
        $this->assertSame(55,$this->estimate($obs)['eta_seconds']);
        $this->assertSame('prediction_elapsed_or_horizon_exceeded',$this->estimate($obs,10)['reason']);
    }

    public function test_stationary_single_observation_and_regression_are_unavailable(): void
    {
        $obs=$this->observations();
        $this->assertSame('two_consecutive_observations_required',$this->estimate([$obs[1]])['reason']);
        $obs[1]['along_m']=100.0;
        $this->assertSame('vehicle_stationary',$this->estimate($obs)['reason']);
        $obs[1]['along_m']=50.0;
        $this->assertSame('progress_regressed_or_lap_reset',$this->estimate($obs)['reason']);
    }

    public function test_timestamps_are_strict_dated_increasing_and_fresh(): void
    {
        foreach ([null,'invalid','12:00','2026-02-30T12:00:00Z','2026-11-20T12:00:00'] as $stamp) {
            $obs=$this->observations(); $obs[1]['observed_at']=$stamp;
            $this->assertSame('invalid_observation_time',$this->estimate($obs)['reason']);
        }
        $obs=$this->observations(); $obs[1]['observed_at']=$obs[0]['observed_at'];
        $this->assertSame('observation_times_not_increasing',$this->estimate($obs)['reason']);
        $obs=$this->observations(); $obs[1]['observed_at']=$this->now()->addSecond()->toIso8601String();
        $this->assertSame('observation_in_future',$this->estimate($obs)['reason']);
        foreach ([15,16,60] as $age) {
            $obs=$this->observations();
            $obs[0]['observed_at']=$this->now()->subSeconds($age+30)->toIso8601String();
            $obs[1]['observed_at']=$this->now()->subSeconds($age)->toIso8601String();
            $this->assertSame('observation_or_velocity_expired',$this->estimate($obs)['reason']);
        }
    }

    public function test_jumps_noise_impossible_speed_and_short_intervals_are_rejected(): void
    {
        $obs=$this->observations(); $obs[1]['along_m']=1600.0;
        $this->assertSame('movement_noise_or_position_jump',$this->estimate($obs)['reason']);
        $obs=$this->observations(); $obs[1]['along_m']=1000.0;
        $this->assertSame('observed_speed_outside_limits',$this->estimate($obs)['reason']);
        $obs=$this->observations(); $obs[1]['along_m']=101.0;
        $this->assertSame('movement_noise_or_position_jump',$this->estimate($obs)['reason']);
        $obs=$this->observations(); $obs[0]['observed_at']=$this->now()->subSeconds(4)->toIso8601String();
        $this->assertSame('observation_interval_outside_limits',$this->estimate($obs)['reason']);
    }

    public function test_never_mixes_vehicle_line_direction_feed_pattern_trip_or_lap(): void
    {
        foreach (['operational_line_id'=>8,'sptrans_line_id'=>100,'sptrans_direction'=>1,
            'vehicle_prefix'=>'bus-B','feed_version_id'=>11,'pattern_id'=>21,'gtfs_direction_id'=>1,
            'journey_instance_id'=>'synthetic-run-B','lap_index'=>1] as $key=>$value) {
            $obs=$this->observations(); $obs[1][$key]=$value;
            $this->assertSame('observation_context_changed',$this->estimate($obs)['reason'],$key);
        }
        $obs=$this->observations(); unset($obs[1]['journey_instance_id']);
        $this->assertSame('journey_continuity_unproved',$this->estimate($obs)['reason']);
        $obs=$this->observations(); $obs[1]['shape_length_m']=5010.0;
        $this->assertSame('shape_context_changed',$this->estimate($obs)['reason']);
    }

    public function test_invalid_remaining_distance_projection_and_horizon_are_unavailable(): void
    {
        foreach ([-1,0,INF,NAN,null,'600',4601] as $distance) {
            $out=$this->estimate(null,$distance);
            $this->assertSame('invalid_remaining_distance',$out['reason']);
            $this->assertNull($out['eta_seconds']);
        }
        foreach (['projection_ambiguous'=>true,'match_status'=>'provisional','lateral_distance_m'=>101] as $key=>$value) {
            $obs=$this->observations(); $obs[1][$key]=$value;
            $this->assertSame('projection_not_reliable',$this->estimate($obs)['reason']);
        }
        $obs=$this->observations(); $obs[1]['along_m']=INF;
        $this->assertSame('invalid_projected_distance',$this->estimate($obs)['reason']);
        $this->assertSame('prediction_elapsed_or_horizon_exceeded',$this->estimate(null,600,['max_eta_seconds'=>30])['reason']);
        $this->assertSame('invalid_estimator_configuration',$this->estimate(null,600,['max_speed_mps'=>0])['reason']);
        $this->assertSame('invalid_estimator_configuration',$this->estimate(null,600,['max_velocity_age_seconds'=>61])['reason']);
    }

    public function test_preserves_official_and_anchored_eta_without_computing_a_replacement(): void
    {
        foreach (['available','estimated'] as $status) {
            $existing=['status'=>$status,'source'=>$status==='available'?'sptrans':'sptrans_anchored_distance',
                'eta_minutes'=>3,'eta_seconds'=>150];
            $out=(new ObservedTravelEtaEstimator)->estimate([],600,$this->now(),[],$existing);
            $this->assertSame($existing,$out);
        }
    }

    public function test_previous_observed_estimate_never_bypasses_expiration(): void
    {
        $existing=$this->estimate();
        $out=(new ObservedTravelEtaEstimator)->estimate($this->observations(),600,
            $this->now()->addSeconds(20),[],$existing);
        $this->assertSame('observation_or_velocity_expired',$out['reason']);
        $this->assertNull($out['eta_seconds']);
    }
}
