<?php

namespace Tests\Feature;

use App\Models\Line;
use App\Models\User;
use App\Repositories\JourneyPatternRepository;
use App\Repositories\LineRepository;
use Laravel\Sanctum\Sanctum;
use Tests\TestCase;

class DerivedJourneyPatternPreviewTest extends TestCase
{
    private const PUBLISHED_URL = '/api/v1/gtfs/preview/published/feeds/1/routes/3/journey-patterns?pattern_id=3&gtfs_shape_id=84061';

    public function test_preview_requires_authentication_and_development_opt_in(): void
    {
        $url = '/api/v1/gtfs/preview/feeds/7/lines/9/derived-patterns/5.2';
        $this->getJson($url)->assertUnauthorized();
        Sanctum::actingAs(new User);
        config(['gtfs.preview_enabled' => false]);
        $this->getJson($url)->assertNotFound();
    }

    public function test_preview_passes_exact_selection_and_never_falls_back_to_peer(): void
    {
        Sanctum::actingAs(new User);
        config(['gtfs.preview_enabled' => true]);
        $repo = $this->mock(JourneyPatternRepository::class);
        $repo->shouldReceive('derivedPreview')->once()->with(7, 9, '5.2')
            ->andReturn(['pattern_id' => 123, 'route_id' => 4, 'feed_version_id' => 7,
                'derived_pattern_code' => '5.2', 'parent_pattern_id' => 5, 'matching_status' => 'unverified']);
        $repo->shouldReceive('derivedPreview')->once()->with(7, 10, '5.2')->andReturn(null);
        $this->getJson('/api/v1/gtfs/preview/feeds/7/lines/9/derived-patterns/5.2')
            ->assertOk()->assertJsonPath('data.preview_only', true)
            ->assertJsonPath('data.operational_mapping_confirmed', false)
            ->assertJsonPath('data.patterns.0.pattern_id', 123);
        $this->getJson('/api/v1/gtfs/preview/feeds/7/lines/10/derived-patterns/5.2')->assertNotFound();
    }

    public function test_published_preview_returns_only_the_selected_lines_derivation(): void
    {
        $this->enablePublishedPreview();
        $repo = $this->mock(JourneyPatternRepository::class);
        $repo->shouldNotReceive('publishedPreview');

        foreach ([[13, 2609, 1, 4512, '3.1', 41], [14, 35377, 2, 4513, '3.2', 40]] as [$line, $cl, $sl, $pattern, $code, $count]) {
            $this->expectLine($line, $cl, $sl);
            $stops = array_map(fn (int $sequence) => ['pattern_sequence' => $sequence], range(1, $count));
            $geometry = ['type' => 'LineString', 'coordinates' => [[-46.6, -23.5], [-46.7, -23.6]]];
            $repo->shouldReceive('derivedPreviewsForPublishedSelection')->once()->with(1, 3, 3, '84061', $line)
                ->andReturn([[
                    'feed_version_id' => 2, 'route_id' => 8, 'pattern_id' => $pattern,
                    'gtfs_shape_id' => 'derived-'.$code, 'matching_status' => 'unverified',
                    'is_derived' => true, 'parent_pattern_id' => 3, 'derived_pattern_code' => $code,
                    'stops' => $stops, 'geometry' => $geometry,
                ]]);

            $this->getJson(self::PUBLISHED_URL.'&operational_line_id='.$line)->assertOk()
                ->assertJsonPath('data.preview_only', true)->assertJsonPath('data.operational_mapping_confirmed', false)
                ->assertJsonPath('data.sptrans_line_id', $cl)->assertJsonPath('data.sptrans_direction', $sl)
                ->assertJsonPath('data.feed_version_id', 2)->assertJsonPath('data.route_id', 8)
                ->assertJsonPath('data.pattern_id', $pattern)->assertJsonPath('data.gtfs_shape_id', 'derived-'.$code)
                ->assertJsonPath('data.is_derived', true)->assertJsonPath('data.parent_pattern_id', 3)
                ->assertJsonPath('data.derived_pattern_code', $code)
                ->assertJsonCount(1, 'data.patterns')->assertJsonCount($count, 'data.patterns.0.stops')
                ->assertJsonPath('data.patterns.0.geometry', $geometry);
        }
    }

    public function test_published_preview_preserves_fallback_and_explicit_original(): void
    {
        $this->enablePublishedPreview();
        $this->expectLine(14, 35377, 2, 2);
        $repo = $this->mock(JourneyPatternRepository::class);
        $repo->shouldReceive('derivedPreviewsForPublishedSelection')->once()->with(1, 3, 3, '84061', 14)
            ->andReturn([]);
        $repo->shouldReceive('publishedPreview')->twice()->with(1, 3, 3, '84061', 14)
            ->andReturn([['feed_version_id' => 1, 'pattern_id' => 3, 'matching_status' => 'confirmed']]);

        foreach (['', '&preview_original=1'] as $query) {
            $this->getJson(self::PUBLISHED_URL.'&operational_line_id=14'.$query)->assertOk()
                ->assertJsonPath('data.feed_version_id', 1)->assertJsonPath('data.pattern_id', 3)
                ->assertJsonPath('data.is_derived', false)->assertJsonPath('data.derived_pattern_code', null)
                ->assertJsonPath('data.operational_mapping_confirmed', true);
        }
    }

    public function test_published_preview_reports_competing_derivations(): void
    {
        $this->enablePublishedPreview();
        $this->expectLine(14, 35377, 2);
        $repo = $this->mock(JourneyPatternRepository::class);
        $repo->shouldNotReceive('publishedPreview');
        $repo->shouldReceive('derivedPreviewsForPublishedSelection')->once()->with(1, 3, 3, '84061', 14)
            ->andReturn([['pattern_id' => 4513], ['pattern_id' => 9999]]);
        $this->getJson(self::PUBLISHED_URL.'&operational_line_id=14')->assertConflict()
            ->assertJsonPath('data.reason', 'ambiguous_gtfs_derivation')->assertJsonCount(0, 'data.patterns');
    }

    public function test_line_preview_resolves_the_derived_pattern_without_gtfs_ids(): void
    {
        $this->enablePublishedPreview();
        $repo = $this->mock(JourneyPatternRepository::class);
        $repo->shouldNotReceive('originalPreviewsForLine');

        foreach ([[13, 2609, 1, 4512, '3.1', 41], [14, 35377, 2, 4513, '3.2', 40]] as [$line, $cl, $sl, $pattern, $code, $count]) {
            $this->expectLine($line, $cl, $sl);
            $repo->shouldReceive('officialForLine')->once()->with($line)->andReturn([]);
            $repo->shouldReceive('derivedPreviewsForLine')->once()->with($line)->andReturn([[
                'feed_version_id' => 2, 'pattern_id' => $pattern, 'official' => false,
                'derived_pattern_code' => $code, 'parent_pattern_id' => 3,
                'stops' => array_map(fn (int $sequence) => ['pattern_sequence' => $sequence], range(1, $count)),
            ]]);

            $this->getJson("/api/v1/lines/{$line}/journey-patterns?preview=1")->assertOk()
                ->assertJsonPath('data.contract_version', 1)->assertJsonPath('data.line.id', $line)
                ->assertJsonPath('data.line.sptrans_line_id', $cl)->assertJsonPath('data.status', 'available')
                ->assertJsonPath('data.mode', 'preview')->assertJsonPath('data.preview_only', true)
                ->assertJsonPath('data.operational_mapping_confirmed', false)
                ->assertJsonCount(1, 'data.patterns')->assertJsonPath('data.patterns.0.official', false)
                ->assertJsonPath('data.patterns.0.pattern_id', $pattern)
                ->assertJsonPath('data.patterns.0.feed_version_id', 2)
                ->assertJsonPath('data.patterns.0.derived_pattern_code', $code)
                ->assertJsonPath('data.patterns.0.parent_pattern_id', 3)->assertJsonCount($count, 'data.patterns.0.stops');
        }
    }

    public function test_line_preview_prioritizes_confirmed_patterns(): void
    {
        $this->enablePublishedPreview();
        $this->expectLine(14, 35377, 2);
        $repo = $this->mock(JourneyPatternRepository::class);
        $repo->shouldReceive('officialForLine')->once()->with(14)->andReturn([['pattern_id' => 89, 'official' => true]]);
        $repo->shouldNotReceive('derivedPreviewsForLine');
        $repo->shouldNotReceive('originalPreviewsForLine');

        $this->getJson('/api/v1/lines/14/journey-patterns?preview=1')->assertOk()
            ->assertJsonMissingPath('data.mode')->assertJsonPath('data.patterns.0.official', true);
    }

    public function test_line_preview_requires_authentication_and_opt_in(): void
    {
        $url = '/api/v1/lines/14/journey-patterns';
        config(['gtfs.preview_enabled' => false]);
        $this->mock(LineRepository::class);
        $this->expectLine(14, 35377, 2, 2);
        $repo = $this->mock(JourneyPatternRepository::class);
        $repo->shouldReceive('officialForLine')->twice()->with(14)->andReturn([]);
        $repo->shouldNotReceive('derivedPreviewsForLine');
        $repo->shouldNotReceive('originalPreviewsForLine');

        // Middleware discovery can instantiate the controller on the first request.
        $this->getJson($url.'?preview=1')->assertUnauthorized();
        Sanctum::actingAs(new User);
        $this->getJson($url.'?preview=1')->assertNotFound();
        $this->getJson($url)->assertOk()->assertJsonMissingPath('data.mode')
            ->assertJsonPath('data.reason', 'no_active_confirmed_pattern')->assertJsonCount(0, 'data.patterns');
    }

    public function test_line_preview_falls_back_only_when_no_derivation_exists(): void
    {
        $this->enablePublishedPreview();
        $this->expectLine(14, 35377, 2, 4);
        $repo = $this->mock(JourneyPatternRepository::class);
        $original = ['pattern_id' => 3, 'feed_version_id' => 1, 'official' => false];
        $repo->shouldReceive('officialForLine')->times(4)->with(14)->andReturn([]);
        $repo->shouldReceive('derivedPreviewsForLine')->times(4)->with(14)
            ->andReturn([['pattern_id' => 4513], ['pattern_id' => 9999]], [], [], []);
        $repo->shouldReceive('originalPreviewsForLine')->times(3)->with(14)
            ->andReturn([$original], [$original, ['pattern_id' => 4]], []);
        $url = '/api/v1/lines/14/journey-patterns?preview=1';

        $this->getJson($url)->assertConflict()
            ->assertJsonPath('data.reason', 'ambiguous_gtfs_derivation')->assertJsonCount(0, 'data.patterns');
        $this->getJson($url)->assertOk()->assertJsonPath('data.patterns.0', $original);
        $this->getJson($url)->assertConflict()
            ->assertJsonPath('data.reason', 'ambiguous_gtfs_preview_candidate')->assertJsonCount(0, 'data.patterns');
        $this->getJson($url)->assertOk()->assertJsonPath('data.status', 'unavailable')
            ->assertJsonPath('data.reason', 'no_gtfs_preview_candidate')->assertJsonCount(0, 'data.patterns');
    }

    private function enablePublishedPreview(): void
    {
        Sanctum::actingAs(new User);
        config(['gtfs.preview_enabled' => true]);
        $this->mock(LineRepository::class);
    }

    private function expectLine(int $id, int $cl, int $sl, int $times = 1): void
    {
        $line = new Line(['sptrans_id' => $cl]);
        $line->id = $id;
        $line->code = '1014-10';
        $line->sptrans_direction = $sl;
        app(LineRepository::class)->shouldReceive('findById')->times($times)->with($id)->andReturn($line);
    }
}
