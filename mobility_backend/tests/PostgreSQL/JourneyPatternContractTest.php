<?php

namespace Tests\PostgreSQL;

use App\Models\User;
use App\Repositories\JourneyPatternRepository;
use App\Repositories\OperationalStopRepository;
use App\Repositories\VehicleProgressRepository;
use App\Services\LineService;
use App\Services\ProcessorService;
use App\Services\ValkeyService;
use Carbon\CarbonImmutable;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Redis;
use Laravel\Sanctum\Sanctum;
use Tests\TestCase;

class JourneyPatternContractTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();
        if (getenv('POSTGRES_STAGE1_TESTS') !== '1' || DB::connection()->getDriverName() !== 'pgsql'
            || !in_array(DB::connection()->getDatabaseName(), ['open_transit_test', 'open_transit_schema_test'], true)) {
            $this->markTestSkipped('Requires the existing isolated PostgreSQL executor.');
        }
        Http::preventStrayRequests();
        DB::beginTransaction();
    }

    protected function tearDown(): void
    {
        while (DB::transactionLevel() > 0) {
            DB::rollBack();
        }
        parent::tearDown();
    }

    private function fixture(bool $ready = true, ?array $parent = null): array
    {
        $source = $parent['source'] ?? DB::table('ingest.feed_sources')->insertGetId([
            'provider' => 'sptrans', 'name' => 'ope38-fixture', 'source_kind' => 'gtfs_schedule', 'profile_version' => 'stage1',
        ]);
        $feed = DB::table('ingest.feed_versions')->insertGetId([
            'feed_source_id' => $source, 'checksum_sha256' => hash('sha256', $parent === null ? 'ope38-fixture' : 'ope45-derived-fixture'),
            'normalizer_version' => 'fixture', 'profile_version' => 'stage1',
        ]);
        $agency = DB::table('gtfs.agencies')->insertGetId(['feed_version_id' => $feed, 'name' => 'Fixture', 'timezone' => 'America/Sao_Paulo']);
        $route = DB::table('gtfs.routes')->insertGetId(['feed_version_id' => $feed, 'agency_id' => $agency, 'gtfs_route_id' => 'fixture-route', 'short_name' => 'Fixture', 'route_type' => 3]);
        $service = DB::table('gtfs.services')->insertGetId(['feed_version_id' => $feed, 'gtfs_service_id' => 'WK', 'has_weekly_calendar' => false]);
        DB::table('gtfs.service_exceptions')->insert(['feed_version_id' => $feed, 'service_id' => $service, 'service_date' => '2026-11-15', 'exception_type' => 1]);
        $stops = [];
        foreach (['A', 'B'] as $name) {
            $stops[] = DB::selectOne("INSERT INTO gtfs.stops(feed_version_id,gtfs_stop_id,name,position_geom)
                VALUES (?,?,?,public.ST_GeomFromText('POINT(-46.63 -23.55)',4326)) RETURNING id", [$feed, $name, $parent === null ? $name : 'Derived '.$name])->id;
        }
        $patterns = $lines = [];
        $path = $parent === null ? 'LINESTRING(-46.63 -23.55,-46.64 -23.54,-46.65 -23.56)'
            : 'LINESTRING(-46.63 -23.55,-46.66 -23.54,-46.65 -23.56)';
        foreach ([0, 1] as $direction) {
            $shape = DB::selectOne("INSERT INTO gtfs.shapes(feed_version_id,gtfs_shape_id,path_geom,geometry_status)
                VALUES (?,?,public.ST_GeomFromText(?,4326),'valid') RETURNING id", [$feed, 'shape-'.$direction, $path])->id;
            $pattern = DB::table('gtfs.journey_patterns')->insertGetId(['feed_version_id' => $feed, 'route_id' => $route, 'shape_id' => $shape, 'gtfs_direction_id' => $direction, 'fingerprint_sha256' => hash('sha256', 'pattern-'.$direction)]);
            $trip = DB::table('gtfs.trips')->insertGetId(['feed_version_id' => $feed, 'route_id' => $route, 'service_id' => $service, 'pattern_id' => $pattern, 'shape_id' => $shape, 'gtfs_direction_id' => $direction, 'gtfs_trip_id' => 'trip-'.$direction]);
            // Insert out of order, including a repeated occurrence of the same stop.
            foreach ([20, 0, 10] as $sequence) {
                $stop = $stops[($sequence === 0 ? 1 : 0) ^ $direction];
                DB::table('gtfs.journey_pattern_stops')->insert(['feed_version_id' => $feed, 'pattern_id' => $pattern, 'pattern_sequence' => $sequence, 'gtfs_stop_pk' => $stop]);
                DB::table('gtfs.stop_times')->insert(['feed_version_id' => $feed, 'trip_id' => $trip, 'stop_sequence' => $sequence, 'gtfs_stop_pk' => $stop]);
            }
            $line = $parent['lines'][$direction] ?? DB::table('public.lines')->insertGetId(['sptrans_line_id' => 91000 + $direction, 'display_code' => 'Fixture', 'display_name' => 'Fixture', 'sptrans_direction' => $direction + 1]);
            $patterns[] = $pattern;
            $lines[] = $line;
        }
        if ($parent !== null) {
            DB::table('ingest.derivation_manifests')->insert(['feed_version_id' => $feed,
                'source_feed_version_id' => $parent['feed'], 'manifest' => '{}']);
            foreach ([0, 1] as $direction) {
                DB::table('gtfs.pattern_derivations')->insert(['feed_version_id' => $feed,
                    'source_feed_version_id' => $parent['feed'], 'derived_pattern_code' => '1.'.($direction + 1),
                    'parent_pattern_id' => $parent['patterns'][$direction], 'pattern_id' => $patterns[$direction], 'route_id' => $route,
                    'line_id' => $lines[$direction], 'operational_cl' => 91000 + $direction, 'operational_sl' => $direction + 1,
                    'length_m' => 1500]);
            }
        }
        if ($ready) {
            DB::table('ingest.import_runs')->insert(['feed_version_id' => $feed, 'state' => 'succeeded']);
            DB::table('ingest.feed_versions')->where('id', $feed)->update(['state' => 'validating']);
            DB::table('ingest.validation_results')->insert(['feed_version_id' => $feed, 'validator_version' => 'fixture-only', 'rule_code' => 'profile.complete', 'severity' => 'info', 'passed' => true]);
            DB::table('ingest.feed_versions')->where('id', $feed)->update(['state' => 'ready']);
        }

        return compact('source', 'feed', 'route', 'patterns', 'lines');
    }

    private function mapping(array $f, string $status = 'confirmed', int $direction = 0, int $index = 0): int
    {
        return DB::table('public.line_route_mappings')->insertGetId(['feed_version_id' => $f['feed'], 'line_id' => $f['lines'][$index],
            'route_id' => $f['route'], 'pattern_id' => $f['patterns'][$index], 'gtfs_direction_id' => $direction,
            'confidence_score' => 1, 'matching_method' => 'fixture_manual', 'status' => $status]);
    }

    private function publish(array $f): void
    {
        DB::selectOne("SELECT ingest.promote_feed(?,?,0,'fixture','contract test')", [$f['source'], $f['feed']]);
    }

    public function test_preview_preserves_shape_sequence_repeated_stops_and_feed_boundaries(): void
    {
        $f = $this->fixture();
        $repo = app(JourneyPatternRepository::class);
        $patterns = $repo->preview($f['feed'], $f['route']);
        $this->assertCount(2, $patterns);
        $this->assertSame([0, 10, 20], array_column($patterns[0]['stops'], 'pattern_sequence'));
        $this->assertSame(['B', 'A', 'A'], array_column($patterns[0]['stops'], 'gtfs_stop_id'));
        $this->assertSame(['A', 'B', 'B'], array_column($patterns[1]['stops'], 'gtfs_stop_id'));
        $this->assertSame([0, 1], array_column($patterns, 'gtfs_direction_id'));
        $this->assertSame('LineString', $patterns[0]['geometry']['type']);
        $this->assertSame([-46.64, -23.54], $patterns[0]['geometry']['coordinates'][1]);
        $this->assertSame([-46.65, -23.56, -46.63, -23.54], $patterns[0]['bbox']);
        $this->assertSame('unverified', $patterns[0]['matching_status']);
        $this->assertSame([], $repo->preview($f['feed'] + 100000, $f['route']));
        $this->assertSame([], $repo->preview($f['feed'], $f['route'] + 100000));
    }

    public function test_ready_and_confirmed_do_not_bypass_publication_and_app_role_can_read_active_contract(): void
    {
        $f = $this->fixture();
        $this->mapping($f);
        $repo = app(JourneyPatternRepository::class);
        $this->assertSame([], $repo->officialForLine($f['lines'][0]));
        $this->publish($f);
        DB::statement('SET LOCAL ROLE mobility_app');
        try {
            $patterns = $repo->officialForLine($f['lines'][0]);
            $this->assertCount(1, $patterns);
            $this->assertSame($f['patterns'][0], $patterns[0]['pattern_id']);
            $this->assertSame('active', $patterns[0]['publication_status']);
            $this->assertSame([], $repo->officialForLine($f['lines'][1]));
        } finally {
            DB::statement('RESET ROLE');
        }
    }

    public function test_pending_mismatched_and_expired_mappings_are_not_official(): void
    {
        $f = $this->fixture();
        $this->publish($f);
        $this->mapping($f, 'pending');
        $repo = app(JourneyPatternRepository::class);
        $this->assertSame([], $repo->officialForLine($f['lines'][0]));
        DB::table('public.line_route_mappings')->where('line_id', $f['lines'][0])->update(['status' => 'confirmed', 'gtfs_direction_id' => 1]);
        $this->assertSame([], $repo->officialForLine($f['lines'][0]));
        DB::table('public.line_route_mappings')->where('line_id', $f['lines'][0])->update(['gtfs_direction_id' => 0, 'valid_until' => '2000-01-01']);
        $this->assertSame([], $repo->officialForLine($f['lines'][0]));
    }

    public function test_confirmed_operational_directions_preserve_their_patterns_and_feed(): void
    {
        $f = $this->fixture();
        $this->mapping($f);
        DB::table('public.line_route_mappings')->insert(['feed_version_id' => $f['feed'], 'line_id' => $f['lines'][1],
            'route_id' => $f['route'], 'pattern_id' => $f['patterns'][1], 'gtfs_direction_id' => 1,
            'confidence_score' => 1, 'matching_method' => 'fixture_manual', 'status' => 'confirmed']);
        $this->publish($f);
        $repo = app(JourneyPatternRepository::class);
        foreach ([0, 1] as $direction) {
            $patterns = $repo->officialForLine($f['lines'][$direction]);
            $this->assertCount(1, $patterns);
            $this->assertSame($f['patterns'][$direction], $patterns[0]['pattern_id']);
            $this->assertSame($f['feed'], $patterns[0]['feed_version_id']);
            $this->assertSame($direction, $patterns[0]['gtfs_direction_id']);
        }
        // A reviewed association may legitimately use SL=1 and GTFS direction=1.
        DB::table('public.line_route_mappings')->where('line_id', $f['lines'][0])
            ->update(['pattern_id' => $f['patterns'][1], 'gtfs_direction_id' => 1]);
        $this->assertSame($f['patterns'][1], $repo->officialForLine($f['lines'][0])[0]['pattern_id']);
    }

    public function test_staging_feed_is_not_previewed(): void
    {
        $f = $this->fixture(false);
        $this->assertSame([], app(JourneyPatternRepository::class)->preview($f['feed'], $f['route']));
    }

    public function test_legacy_read_resolves_internal_direction_without_sync_or_cache(): void
    {
        $f = $this->fixture();
        foreach ($f['lines'] as $index => $line) {
            $stop = DB::table('public.bus_stops')->insertGetId(['name' => 'Legacy-'.$index, 'legacy_visible' => true]);
            DB::table('public.bus_stop_line')->insert(['line_id' => $line, 'bus_stop_id' => $stop]);
        }
        $this->mock(ProcessorService::class, function ($mock) {
            $mock->shouldNotReceive('syncStopsForLine');
            $mock->shouldNotReceive('resolveLineId');
        });
        $this->mock(ValkeyService::class, function ($mock) {
            $mock->shouldNotReceive('getStopsForLine');
            $mock->shouldNotReceive('resolveSptransId');
        });
        $result = app(LineService::class)->stopsForLine($f['lines'][0], 2);
        $this->assertSame('Legacy-1', $result['stops'][0]['name']);
        $this->assertSame(91001, $result['line']['sptrans_id']);
        $this->assertFalse($result['official']);
        $this->assertFalse($result['ordered']);
        DB::table('public.lines')->insert(['sptrans_line_id' => 92000, 'display_code' => 'Fixture',
            'display_name' => 'Ambiguous', 'sptrans_direction' => 2]);
        $ambiguous = app(LineService::class)->stopsForLine($f['lines'][0], 2);
        $this->assertSame('direction_unavailable', $ambiguous['status']);
        $this->assertSame([], $ambiguous['stops']);
        $this->assertNull($ambiguous['line']['sptrans_id']);
    }

    public function test_vehicle_projection_uses_geographic_lengths_and_selected_feed_pattern(): void
    {
        $f = $this->fixture();
        $this->publish($f);
        $mapping = $this->mapping($f);
        $identity = ['mapping_id' => $mapping, 'line_id' => $f['lines'][0],
            'feed_version_id' => $f['feed'], 'pattern_id' => $f['patterns'][0]];
        $rows = app(VehicleProgressRepository::class)->project(
            [$identity],
            [['n' => 0, 'lat' => -23.54, 'lng' => -46.64]], false);
        $this->assertCount(1, $rows);
        $this->assertSame($f['patterns'][0], (int) $rows[0]['pattern_id']);
        $this->assertSame($f['feed'], (int) $rows[0]['feed_version_id']);
        $this->assertGreaterThan(1000, (float) $rows[0]['total_m']);
        $this->assertGreaterThan(1000, (float) $rows[0]['along_m']);
        $this->assertLessThan(1, (float) $rows[0]['lateral_m']);
        $this->assertFalse($rows[0]['ambiguous']);
        $this->assertSame([0, 10, 20], array_column($rows[0]['stops'], 'pattern_sequence'));
        $this->assertSame([], app(VehicleProgressRepository::class)->project(
            [array_replace($identity, ['feed_version_id' => $f['feed'] + 100000])],
            [['n' => 0, 'lat' => -23.54, 'lng' => -46.64]], false));
    }

    public function test_routes_require_auth_and_preview_is_explicitly_gated(): void
    {
        $f = $this->fixture();
        $url = '/api/v1/gtfs/preview/feeds/'.$f['feed'].'/routes/'.$f['route'].'/journey-patterns';
        $this->getJson('/api/v1/lines/'.$f['lines'][0].'/journey-patterns')->assertUnauthorized();
        $this->getJson($url)->assertUnauthorized();
        Sanctum::actingAs(new User);
        config(['gtfs.preview_enabled' => false]);
        $this->getJson($url)->assertNotFound();
        config(['gtfs.preview_enabled' => true]);
        $this->getJson($url)->assertOk()->assertJsonPath('data.mode', 'preview')->assertJsonPath('data.operational_line_id', null);
        $this->getJson('/api/v1/lines/'.$f['lines'][0].'/journey-patterns')
            ->assertOk()->assertJsonPath('data.status', 'unavailable')->assertJsonPath('data.patterns', []);
        $this->getJson('/api/v1/lines/'.$f['lines'][0].'/journey-patterns?direction=2')->assertUnprocessable();
        DB::statement('SET LOCAL ROLE mobility_app');
        try {
            $this->getJson($url)->assertStatus(503);
        } finally {
            DB::statement('RESET ROLE');
        }
    }
    private function decideOperationalMapping(int $id, int $expectedRevision, string $decision): void
    {
        DB::statement('SET LOCAL ROLE mobility_importer');
        try {
            $result = DB::selectOne("SELECT cardinality(ingest.append_operational_pattern_decision(
                ?,?,?,'42','Fixture','fixture:approval-evidence',NULL)) AS conflicts", [$id, $expectedRevision, $decision]);
            $this->assertSame(0, (int) $result->conflicts);
        } finally {
            DB::statement('RESET ROLE');
        }
    }

    public function test_passenger_patterns_include_approved_inactive_derivation_and_drop_it_after_revocation(): void
    {
        $original = $this->fixture();
        $derived = $this->fixture(parent: $original);
        $this->publish($original);
        $originalMapping = $this->mapping($original);
        $derivedMapping = $this->mapping($derived);
        $oppositeMapping = $this->mapping($derived, direction: 1, index: 1);
        $oppositeUrl = '/api/v1/lines/'.$original['lines'][1].'/journey-patterns';
        $line = $original['lines'][0];
        $passengerUrl = '/api/v1/lines/'.$line.'/journey-patterns';
        $previewUrl = '/api/v1/gtfs/preview/feeds/'.$derived['feed'].'/lines/'.$line.'/derived-patterns/1.1';
        Sanctum::actingAs(new User);
        config(['gtfs.preview_enabled' => true]);

        DB::table('public.lines')->whereIn('id', $original['lines'])->update([
            'headsign_primary_to_secondary' => 'Terminal P',
            'headsign_secondary_to_primary' => 'Terminal S',
            'origin_lat' => -23.6,
            'origin_lng' => -46.65,
        ]);
        $outboundBefore = $this->getJson($passengerUrl)->assertOk()->assertJsonCount(1, 'data.patterns')
            ->assertJsonPath('data.patterns.0.pattern_id', $original['patterns'][0])
            ->assertJsonPath('data.line.expected_origin', 'Terminal S')->json('data.line');
        $this->getJson($previewUrl)->assertOk()->assertJsonPath('data.preview_only', true)
            ->assertJsonPath('data.patterns.0.official', false);

        $empty = $this->getJson($oppositeUrl)->assertOk()->assertJsonPath('data.status', 'unavailable')
            ->assertJsonPath('data.line.expected_origin', 'Terminal P')
            ->assertJsonPath('data.reason', 'no_active_confirmed_pattern')->assertJsonCount(0, 'data.patterns');
        $this->assertStringContainsString('no-store', $empty->baseResponse->headers->get('Cache-Control'));
        $inboundBefore = $empty->json('data.line');

        $this->decideOperationalMapping($derivedMapping, 0, 'approved');
        $this->decideOperationalMapping($oppositeMapping, 0, 'approved');
        DB::statement('SET LOCAL ROLE mobility_app');
        try {
            $this->getJson($passengerUrl)->assertOk()
                ->assertJsonPath('data.contract_version', 1)
                ->assertJsonPath('data.line', $outboundBefore)
                ->assertJsonPath('data.line.id', $line)
                ->assertJsonPath('data.line.sptrans_line_id', 91000)
                ->assertJsonPath('data.line.sptrans_direction', 1)
                ->assertJsonPath('data.status', 'available')
                ->assertJsonPath('data.reason', null)
                ->assertJsonCount(2, 'data.patterns')
                ->assertJsonPath('data.patterns.0.pattern_id', $original['patterns'][0])
                ->assertJsonPath('data.patterns.0.feed_version_id', $original['feed'])
                ->assertJsonPath('data.patterns.0.publication_status', 'active')
                ->assertJsonPath('data.patterns.0.stops.0.name', 'B')
                ->assertJsonPath('data.patterns.1.pattern_id', $derived['patterns'][0])
                ->assertJsonPath('data.patterns.1.route_id', $derived['route'])
                ->assertJsonPath('data.patterns.1.feed_version_id', $derived['feed'])
                ->assertJsonPath('data.patterns.1.feed_source_id', $original['source'])
                ->assertJsonPath('data.patterns.1.publication_status', 'inactive')
                ->assertJsonPath('data.patterns.1.official', true)
                ->assertJsonPath('data.patterns.1.matching_status', 'confirmed')
                ->assertJsonPath('data.patterns.1.derived_pattern_code', '1.1')
                ->assertJsonPath('data.patterns.1.source_feed_version_id', $original['feed'])
                ->assertJsonPath('data.patterns.1.parent_pattern_id', $original['patterns'][0])
                ->assertJsonPath('data.patterns.1.geometry.coordinates.1', [-46.66, -23.54])
                ->assertJsonPath('data.patterns.1.stops.0.name', 'Derived B')
                ->assertJsonPath('data.patterns.1.stops.1.pattern_sequence', 10)
                ->assertJsonPath('data.patterns.1.stops.2.pattern_sequence', 20);
            $this->getJson($previewUrl)->assertOk()->assertJsonPath('data.preview_only', true)
                ->assertJsonPath('data.operational_mapping_confirmed', true)
                ->assertJsonPath('data.patterns.0.official', false);
            $this->getJson($oppositeUrl)->assertOk()->assertJsonCount(1, 'data.patterns')
                ->assertJsonPath('data.line', $inboundBefore)
                ->assertJsonPath('data.patterns.0.pattern_id', $derived['patterns'][1])
                ->assertJsonPath('data.patterns.0.derived_pattern_code', '1.2')
                ->assertJsonPath('data.patterns.0.official', true)
                ->assertJsonPath('data.patterns.0.publication_status', 'inactive');
            $this->assertCount(1, app(JourneyPatternRepository::class)->forLine($line));
        } finally {
            DB::statement('RESET ROLE');
        }

        $this->decideOperationalMapping($derivedMapping, 1, 'revoked');
        $this->getJson($passengerUrl)->assertOk()->assertJsonCount(1, 'data.patterns')
            ->assertJsonPath('data.line', $outboundBefore)
            ->assertJsonPath('data.patterns.0.pattern_id', $original['patterns'][0]);
        $this->getJson($previewUrl)->assertOk()->assertJsonPath('data.operational_mapping_confirmed', false)
            ->assertJsonPath('data.patterns.0.official', false);
        $this->assertDatabaseHas('public.line_route_mappings', ['id' => $originalMapping, 'status' => 'confirmed', 'valid_until' => null]);
        $this->assertDatabaseHas('public.line_route_mappings', ['id' => $derivedMapping, 'status' => 'confirmed']);
        $this->assertDatabaseHas('ingest.feed_publications', ['feed_source_id' => $original['source'],
            'active_feed_version_id' => $original['feed'], 'generation' => 1]);
    }

    public function test_published_derivation_without_explicit_approval_does_not_become_official(): void
    {
        $original = $this->fixture();
        $derived = $this->fixture(parent: $original);
        $this->publish($derived);
        $this->mapping($derived);
        Sanctum::actingAs(new User);

        $this->getJson('/api/v1/lines/'.$derived['lines'][0].'/journey-patterns')->assertOk()
            ->assertJsonPath('data.status', 'unavailable')
            ->assertJsonPath('data.reason', 'no_active_confirmed_pattern')
            ->assertJsonCount(0, 'data.patterns');
        $repo = app(JourneyPatternRepository::class);
        $this->assertCount(1, $repo->forLine($derived['lines'][0]));
        $this->assertSame([], $repo->forStopProgress($derived['lines'][0]));
    }

    public function test_stop_progress_keeps_the_incumbent_and_uses_approved_derivation_with_no_incumbent(): void
    {
        $original = $this->fixture();
        $derived = $this->fixture(parent: $original);
        $this->publish($original);
        $this->mapping($original);
        $derivedMapping = $this->mapping($derived);
        $oppositeMapping = $this->mapping($derived, direction: 1, index: 1);
        $outbound = '/api/v1/lines/'.$original['lines'][0].'/vehicles/stop-progress';
        $inbound = '/api/v1/lines/'.$original['lines'][1].'/vehicles/stop-progress';
        Sanctum::actingAs(new User);
        $snapshot = [['prefix' => 'fixture', 'lat' => -23.55, 'lng' => -46.63,
            'captured_at' => now('UTC')->toIso8601String()]];
        $snapshotJson = json_encode($snapshot, JSON_THROW_ON_ERROR);
        Redis::shouldReceive('get')->with('buses:line:91000')->twice()->andReturn($snapshotJson);
        Redis::shouldReceive('get')->with('buses:line:91001')->times(3)->andReturn($snapshotJson);

        $unmapped = $this->getJson($inbound)->assertOk()
            ->assertJsonPath('data.reason', 'no_eligible_pattern')
            ->assertJsonPath('data.vehicles.0.vehicle_prefix', 'fixture')
            ->assertJsonPath('data.vehicles.0.observed_at', $snapshot[0]['captured_at'])
            ->assertJsonPath('data.vehicles.0.pattern_id', null);
        $this->assertStringContainsString('no-store', $unmapped->baseResponse->headers->get('Cache-Control'));

        $this->decideOperationalMapping($derivedMapping, 0, 'approved');
        $this->decideOperationalMapping($oppositeMapping, 0, 'approved');
        DB::statement('SET LOCAL ROLE mobility_app');
        try {
            $this->getJson($outbound)->assertOk()->assertJsonPath('data.vehicles.0.pattern_id', $original['patterns'][0]);
            $this->getJson($inbound)->assertOk()
                ->assertJsonPath('data.contract_version', 1)
                ->assertJsonPath('data.mode', 'operational')
                ->assertJsonPath('data.status', 'available')
                ->assertJsonPath('data.vehicles.0.match_status', 'matched')
                ->assertJsonPath('data.vehicles.0.feed_version_id', $derived['feed'])
                ->assertJsonPath('data.vehicles.0.pattern_id', $derived['patterns'][1])
                ->assertJsonPath('data.vehicles.0.next_stop.name', 'Derived A')
                ->assertJsonPath('data.vehicles.0.upcoming_stops.1.stop_sequence', 10)
                ->assertJsonPath('data.vehicles.0.upcoming_stops.2.stop_sequence', 20)
                ->assertJsonPath('data.vehicles.0.eta.status', 'unavailable');
            $identity = ['mapping_id' => $oppositeMapping, 'line_id' => $original['lines'][1],
                'feed_version_id' => $derived['feed'], 'pattern_id' => $derived['patterns'][1]];
            $projection = app(VehicleProgressRepository::class);
            $point = [['n' => 0, 'lat' => -23.55, 'lng' => -46.63]];
            $this->assertSame([], $projection->project([array_replace($identity, ['feed_version_id' => $original['feed']])], $point, false));
            $this->assertSame([], $projection->project([array_replace($identity, ['line_id' => $original['lines'][0]])], $point, false));
        } finally {
            DB::statement('RESET ROLE');
        }

        DB::table('public.line_route_mappings')->insert(['feed_version_id' => $original['feed'], 'line_id' => $original['lines'][0],
            'route_id' => $original['route'], 'pattern_id' => $original['patterns'][1], 'gtfs_direction_id' => 1,
            'confidence_score' => 1, 'matching_method' => 'fixture_manual', 'status' => 'confirmed']);
        $this->getJson($outbound)->assertOk()->assertJsonPath('data.status', 'unavailable')
            ->assertJsonPath('data.reason', 'multiple_confirmed_patterns')
            ->assertJsonPath('data.vehicles.0.match_status', 'ambiguous')
            ->assertJsonPath('data.vehicles.0.pattern_id', null);
        $this->decideOperationalMapping($oppositeMapping, 1, 'revoked');
        $this->assertSame([], $projection->project([$identity], $point, false));
        $this->getJson($inbound)->assertOk()->assertJsonPath('data.reason', 'no_eligible_pattern')
            ->assertJsonPath('data.vehicles.0.vehicle_prefix', 'fixture');
        $this->assertDatabaseHas('ingest.feed_publications', ['feed_source_id' => $original['source'],
            'active_feed_version_id' => $original['feed'], 'generation' => 1]);
    }

    private function canonicalStop(int $feed, string $externalStop): int
    {
        $pk = DB::table('gtfs.stops')->where('feed_version_id', $feed)->where('gtfs_stop_id', $externalStop)->value('id');
        $canonical = DB::table('public.bus_stops')->insertGetId(['name' => 'Canonical '.$externalStop]);
        DB::table('public.stop_source_references')->insert(['stop_id' => $canonical, 'provider' => 'sptrans',
            'source_kind' => 'gtfs', 'feed_version_id' => $feed, 'gtfs_stop_pk' => $pk,
            'external_stop_id' => $externalStop, 'status' => 'confirmed', 'method' => 'fixture']);

        return $canonical;
    }

    private function confirmStopCode(int $stop, int $line, int $cl, int $code): void
    {
        DB::table('public.stop_source_references')->insert(['stop_id' => $stop, 'provider' => 'sptrans',
            'source_kind' => 'sptrans', 'sptrans_stop_code' => $code, 'external_stop_id' => (string) $code,
            'status' => 'confirmed', 'method' => 'fixture']);
        DB::table('public.line_stop_sources')->insert(['line_id' => $line, 'stop_id' => $stop, 'source' => 'sptrans',
            'external_line_id' => (string) $cl, 'external_stop_id' => (string) $code, 'status' => 'confirmed']);
    }

    public function test_approved_derivation_requires_exact_stop_code_links_and_rejects_repeated_or_ambiguous_codes(): void
    {
        $parent = $this->fixture();
        $derived = $this->fixture(parent: $parent);
        $this->publish($parent);
        $mapping = $this->mapping($derived);
        $line = $derived['lines'][0];
        $repo = app(OperationalStopRepository::class);
        $resolve = fn () => $repo->confirmedPatternCodes($line, 91000, 1, $derived['feed'], $derived['patterns'][0]);
        $this->confirmStopCode($this->canonicalStop($parent['feed'], 'B'), $line, 91000, 701);

        $this->decideOperationalMapping($mapping, 0, 'approved');
        $this->assertSame([], $resolve());
        $this->confirmStopCode($this->canonicalStop($derived['feed'], 'A'), $line, 91000, 702);
        $unique = $this->canonicalStop($derived['feed'], 'B');
        $this->confirmStopCode($unique, $line, 91000, 703);

        DB::statement('SET LOCAL ROLE mobility_app');
        try {
            $this->assertSame([0 => ['stop_id' => 'B', 'cp' => 703]], $resolve());
            $this->assertSame([], $repo->confirmedPatternCodes($line, 91000, 2, $derived['feed'], $derived['patterns'][0]));
        } finally {
            DB::statement('RESET ROLE');
        }
        Sanctum::actingAs(new User);
        CarbonImmutable::setTestNow('2026-11-18T12:00:00Z');
        try {
            Redis::shouldReceive('get')->with('buses:line:91000')->times(3)->andReturn(json_encode([
                ['prefix' => 'fixture', 'lat' => -23.55, 'lng' => -46.63, 'captured_at' => '2026-11-18T12:00:00Z'],
            ], JSON_THROW_ON_ERROR));
            Redis::shouldReceive('get')->with('sptrans:prediction:v1:cl:91000:sl:1')->once()->andReturn(json_encode([
                'schema_version' => 1, 'source' => 'sptrans', 'sptrans_line_id' => 91000, 'sptrans_direction' => 1,
                'status' => 'available', 'fetched_at' => '2026-11-18T12:00:00Z', 'valid_until' => '2026-11-18T12:00:20Z',
                'predictions' => ['hr' => '09:00', 'ps' => [
                    ['cp' => 703, 'vs' => [['p' => 'fixture', 't' => '09:02', 'ta' => '2026-11-18T12:00:00Z']]],
                ]],
            ], JSON_THROW_ON_ERROR));
            $url = '/api/v1/lines/'.$line.'/vehicles/stop-progress';
            $this->getJson($url)->assertOk()->assertJsonPath('data.vehicles.0.eta.status', 'available')
                ->assertJsonPath('data.vehicles.0.eta.reference_stop_code', 703)
                ->assertJsonPath('data.vehicles.0.eta_minutes', 2);
            $this->confirmStopCode($unique, $line, 91000, 704);
            $this->assertSame([], $resolve());
            $this->getJson($url)->assertOk()->assertJsonPath('data.vehicles.0.match_status', 'matched')
                ->assertJsonPath('data.vehicles.0.eta.status', 'unavailable');
            $this->decideOperationalMapping($mapping, 1, 'revoked');
            $this->assertSame([], $resolve());
            $this->getJson($url)->assertOk()->assertJsonPath('data.reason', 'no_eligible_pattern')
                ->assertJsonPath('data.vehicles.0.vehicle_prefix', 'fixture')
                ->assertJsonPath('data.vehicles.0.eta.status', 'unavailable');
        } finally {
            CarbonImmutable::setTestNow();
        }
    }

}
