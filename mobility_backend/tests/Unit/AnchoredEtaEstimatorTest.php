<?php

namespace Tests\Unit;

use App\Services\AnchoredEtaEstimator;
use App\Services\OfficialPredictionEta;
use Carbon\CarbonImmutable;
use PHPUnit\Framework\TestCase;

class AnchoredEtaEstimatorTest extends TestCase
{
    // Synthetic, dated fixtures. The historical distances are never current ETA.
    private function fixture(array $distances, array $seconds): array
    {
        $now = CarbonImmutable::parse('2026-11-20T12:00:00Z');
        $snapshot = ['schema_version'=>1,'source'=>'sptrans','status'=>'available',
            'sptrans_line_id'=>99,'sptrans_direction'=>2,'fetched_at'=>$now->toIso8601String(),
            'valid_until'=>$now->addSeconds(20)->toIso8601String(),'predictions'=>['hr'=>'09:00','ps'=>[]]];
        foreach ($seconds as $i=>$value) {
            $snapshot['predictions']['ps'][] = ['cp'=>1000+$i,'vs'=>[['p'=>'bus-A',
                't'=>$now->addSeconds($value)->setTimezone('America/Sao_Paulo')->format('H:i:s'),
                'ta'=>$now->toIso8601String()]]];
        }
        $stops = [];
        foreach ($distances as $i=>$distance) {
            $eta = array_key_exists($i,$seconds)
                ? (new OfficialPredictionEta)->forStop($snapshot,99,2,'bus-A',1000+$i,$now)
                : OfficialPredictionEta::unavailable('confirmed_stop_cp_or_occurrence_missing');
            $stops[] = ['stop_id'=>'stop-'.$i,'stop_sequence'=>10+$i,'distance_remaining_m'=>$distance,
                'eta_status'=>$eta['status'],'eta_minutes'=>$eta['eta_minutes'],'eta'=>$eta];
        }
        $vehicle = ['operational_line_id'=>7,'sptrans_line_id'=>99,'sptrans_direction'=>2,
            'feed_version_id'=>10,'pattern_id'=>20,'gtfs_direction_id'=>0,'vehicle_prefix'=>'bus-A',
            'match_status'=>'matched','observed_at'=>$now->toIso8601String(),'upcoming_stops'=>$stops,
            'eta'=>$stops[0]['eta'],'eta_minutes'=>$stops[0]['eta_minutes'],
            'next_stop'=>['gtfs_stop_id'=>$stops[0]['stop_id'],'pattern_sequence'=>$stops[0]['stop_sequence']]];
        $pattern = ['feed_version_id'=>10,'pattern_id'=>20,'gtfs_direction_id'=>0,
            'publication_status'=>'inactive','operationally_eligible'=>true,'matching_status'=>'confirmed'];
        return [$vehicle,$pattern,$snapshot,$now];
    }

    public function test_interpolates_seconds_and_preserves_officials_without_extrapolating(): void
    {
        [$v,$p,$s,$now] = $this->fixture([100,200,300,400],[0=>120,2=>240]);
        $out = (new AnchoredEtaEstimator)->estimate($v,$p,$s,$now);
        $this->assertSame(180,$out['upcoming_stops'][1]['eta']['eta_seconds']);
        $this->assertSame(3,$out['upcoming_stops'][1]['eta_minutes']);
        $this->assertSame('estimated',$out['upcoming_stops'][1]['eta_status']);
        $this->assertSame('sptrans_anchored_distance',$out['upcoming_stops'][1]['eta']['source']);
        $this->assertNull($out['upcoming_stops'][1]['eta']['reference_stop_code']);
        $this->assertSame($v['upcoming_stops'][0],$out['upcoming_stops'][0]);
        $this->assertSame($v['upcoming_stops'][2],$out['upcoming_stops'][2]);
        $this->assertSame($v['upcoming_stops'][3],$out['upcoming_stops'][3]);
        $this->assertSame([100,200,300,400],array_column($out['upcoming_stops'],'distance_remaining_m'));
    }

    public function test_historical_distance_regression_before_first_is_explicit_opt_in(): void
    {
        [$v,$p,$s,$now] = $this->fixture([64,739,1125,1494,1866,2380,2771],
            [2=>180,3=>300,4=>420,5=>540,6=>600]);
        $estimator = new AnchoredEtaEstimator;
        $default = $estimator->estimate($v,$p,$s,$now);
        $this->assertNull($default['upcoming_stops'][0]['eta_minutes']);
        $this->assertNull($default['upcoming_stops'][1]['eta_minutes']);
        $out = $estimator->estimate($v,$p,$s,$now,['before_first_enabled'=>true]);
        $this->assertSame([1,2,3,5,7,9,10],array_column($out['upcoming_stops'],'eta_minutes'));
        $this->assertSame(119,$out['upcoming_stops'][1]['eta']['eta_seconds']);
        $this->assertSame(1,$out['eta_minutes']);
        $this->assertSame($out['upcoming_stops'][0]['eta'],$out['eta']);
        $this->assertSame($out['eta'],$out['next_stop']['eta']);
        foreach (range(2,6) as $i) {
            $this->assertSame($v['upcoming_stops'][$i],$out['upcoming_stops'][$i]);
        }
        $v['next_stop']['pattern_sequence'] = 999;
        $out = $estimator->estimate($v,$p,$s,$now,['before_first_enabled'=>true]);
        $this->assertNull($out['eta_minutes']);
        $this->assertArrayNotHasKey('eta',$out['next_stop']);
    }

    public function test_missing_stale_or_different_vehicle_context_does_not_estimate(): void
    {
        [$v,$p,$s,$now] = $this->fixture([100,200,300],[0=>120,2=>240]);
        $estimator = new AnchoredEtaEstimator;
        $this->assertSame($v,$estimator->estimate($v,$p,null,$now));
        $this->assertSame($v,$estimator->estimate($v,$p,$s,$now->addSeconds(20)));
        foreach (['vehicle_prefix'=>'bus-B','sptrans_direction'=>1,'sptrans_line_id'=>100,
            'feed_version_id'=>11,'pattern_id'=>21,'gtfs_direction_id'=>1,'match_status'=>'provisional'] as $key=>$value) {
            $changed=$v; $changed[$key]=$value;
            $this->assertSame($changed,$estimator->estimate($changed,$p,$s,$now),$key);
        }
        [$v,$p,$s,$now] = $this->fixture([100,200,300],[]);
        $this->assertSame($v,$estimator->estimate($v,$p,$s,$now,['before_first_enabled'=>true]));
    }

    public function test_invalid_order_repeated_stops_and_excessive_intervals_fail_closed(): void
    {
        $estimator=new AnchoredEtaEstimator;
        foreach ([[100,200,300],[100,100,100]] as $distances) {
            [$v,$p,$s,$now]=$this->fixture($distances,[0=>240,2=>120]);
            $this->assertSame($v,$estimator->estimate($v,$p,$s,$now));
        }
        [$v,$p,$s,$now]=$this->fixture([100,200,300],[0=>120,2=>240]);
        foreach ([-1,INF,NAN,'invalid'] as $distance) {
            $changed=$v; $changed['upcoming_stops'][1]['distance_remaining_m']=$distance;
            $out=$estimator->estimate($changed,$p,$s,$now);
            $this->assertSame('unavailable',$out['upcoming_stops'][1]['eta_status']);
        }
        $repeated=$v; $repeated['upcoming_stops'][1]['stop_id']='stop-0';
        $this->assertSame($repeated,$estimator->estimate($repeated,$p,$s,$now));
        $this->assertSame($v,$estimator->estimate($v,$p,$s,$now,['max_gap_m'=>100]));
        $this->assertSame($v,$estimator->estimate($v,$p,$s,$now,['max_gap_seconds'=>60]));
        $this->assertSame($v,$estimator->estimate($v,$p,$s,$now,['enabled'=>false]));
    }

    public function test_before_first_requires_fresh_gps_and_bounded_implicit_speed(): void
    {
        [$v,$p,$s,$now]=$this->fixture([50,1000],[1=>180]);
        $estimator=new AnchoredEtaEstimator;
        $stale=$v; $stale['observed_at']=$now->subSeconds(21)->toIso8601String();
        $this->assertSame($stale,$estimator->estimate($stale,$p,$s,$now,['before_first_enabled'=>true]));
        $this->assertSame($v,$estimator->estimate($v,$p,$s,$now,
            ['before_first_enabled'=>true,'before_first_max_speed_mps'=>2]));
        $this->assertSame($v,$estimator->estimate($v,$p,$s,$now,
            ['before_first_enabled'=>true,'before_first_max_distance_m'=>500]));
    }
}
