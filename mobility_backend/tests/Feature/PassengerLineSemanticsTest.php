<?php

namespace Tests\Feature;

use App\DTOs\LineDTO;
use App\Models\Favorite;
use App\Models\Line;
use App\Models\User;
use App\Repositories\FavoriteRepository;
use App\Repositories\JourneyPatternRepository;
use App\Repositories\LineRepository;
use App\Services\ProcessorService;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Pagination\LengthAwarePaginator;
use Laravel\Sanctum\Sanctum;
use Tests\TestCase;

class PassengerLineSemanticsTest extends TestCase
{
    public function test_same_code_is_oriented_in_detail_listing_favorites_and_journey_metadata(): void
    {
        $user = new User;
        $user->id = 101;
        Sanctum::actingAs($user);

        $a = $this->line(735, 1091, 1);
        $b = $this->line(736, 33859, 2);
        $lines = $this->mock(LineRepository::class);
        $lines->shouldReceive('findById')->times(3)->with(735)->andReturn($a);
        $lines->shouldReceive('findById')->twice()->with(736)->andReturn($b);
        $lines->shouldReceive('search')->once()->with('373T-10', 15)
            ->andReturn(new LengthAwarePaginator(new Collection([$a, $b]), 2, 15));

        $processor = $this->mock(ProcessorService::class);
        $processor->shouldReceive('getBusPositions')->once()->with(1091)->andReturn([]);
        $processor->shouldReceive('getBusPositions')->once()->with(33859)->andReturn([]);
        $processor->shouldReceive('syncLines')->once()->with(['373T-10'])->andReturn([
            ['code' => '373T-10', 'sptrans_id' => 1091, 'sl' => 1, 'origin' => 'JD. ITÁPOLIS', 'destination' => 'METRÔ BRESSER'],
            ['code' => '373T-10', 'sptrans_id' => 33859, 'sl' => 2, 'origin' => 'METRÔ BRESSER', 'destination' => 'JD. ITÁPOLIS'],
        ]);
        $this->mock(JourneyPatternRepository::class)->shouldReceive('officialForLine')->once()->with(735)->andReturn([]);
        $favorite = (new Favorite(['line_id' => 735]))->setRelation('line', $a);
        $this->mock(FavoriteRepository::class)->shouldReceive('getByUser')->once()->with(101)
            ->andReturn(new Collection([$favorite]));

        $this->getJson('/api/lines/735')->assertOk()
            ->assertJsonPath('data.line.name', 'JD. ITÁPOLIS - METRÔ BRESSER')
            ->assertJsonPath('data.line.origin', 'JD. ITÁPOLIS')
            ->assertJsonPath('data.line.destination', 'METRÔ BRESSER')
            ->assertJsonPath('data.line.sptrans_id', 1091)
            ->assertJsonPath('data.line.origin_lat', null)
            ->assertJsonPath('data.line.origin_lng', null)
            ->assertJsonPath('data.line.tp', 'METRÔ BRESSER')
            ->assertJsonPath('data.line.ts', 'JD. ITÁPOLIS')
            ->assertJsonPath('data.line.oriented_description', 'JD. ITÁPOLIS — METRÔ BRESSER')
            ->assertJsonPath('data.buses', []);

        $this->getJson('/api/lines/736')->assertOk()
            ->assertJsonPath('data.line.name', 'METRÔ BRESSER - JD. ITÁPOLIS')
            ->assertJsonPath('data.line.origin', 'METRÔ BRESSER')
            ->assertJsonPath('data.line.destination', 'JD. ITÁPOLIS')
            ->assertJsonPath('data.line.sptrans_id', 33859)
            ->assertJsonPath('data.line.origin_lat', -23.5);

        $this->getJson('/api/lines/search?term=373T-10')->assertOk()
            ->assertJsonPath('data.0.code', '373T-10')
            ->assertJsonPath('data.0.sptrans_id', 1091)
            ->assertJsonPath('data.0.sl', 1)
            ->assertJsonPath('data.0.origin', 'JD. ITÁPOLIS')
            ->assertJsonPath('data.1.sptrans_id', 33859)
            ->assertJsonPath('data.1.sl', 2)
            ->assertJsonPath('data.1.origin', 'METRÔ BRESSER');

        $this->getJson('/api/lines?term=373T-10')->assertOk()
            ->assertJsonPath('data.data.0.origin', 'JD. ITÁPOLIS')
            ->assertJsonPath('data.data.1.origin', 'METRÔ BRESSER');
        $this->getJson('/api/favorites')->assertOk()
            ->assertJsonPath('data.0.line.name', 'JD. ITÁPOLIS - METRÔ BRESSER');
        $this->getJson('/api/v1/lines/735/journey-patterns')->assertOk()
            ->assertJsonPath('data.line.expected_origin', 'JD. ITÁPOLIS')
            ->assertJsonPath('data.line.sptrans_direction', 1)
            ->assertJsonPath('data.reason', 'no_active_confirmed_pattern');

        $this->assertSame('METRÔ BRESSER', $a->origin);
        $this->assertSame(-23.5, $a->origin_lat);
    }

    public function test_unknown_direction_preserves_legacy_string_types_without_inventing_labels(): void
    {
        $line = $this->line(735, 1091, null);
        $presented = LineDTO::fromModel($line)->toArray();

        $this->assertSame('', $presented['origin']);
        $this->assertSame('', $presented['destination']);
        $this->assertSame('unknown_direction', $presented['semantic_status']);
        $this->assertNull($presented['expected_origin']);
        $this->assertNull($presented['origin_lat']);
    }

    public function test_missing_and_coincident_labels_retain_semantic_status_and_coordinate_provenance(): void
    {
        $missing = $this->line(735, 1091, 1)->forceFill(['headsign_secondary_to_primary' => ' ']);
        $coincident = $this->line(736, 33859, 2)->forceFill(['headsign_secondary_to_primary' => ' metrô  bresser ']);

        $missingView = LineDTO::fromModel($missing)->toArray();
        $this->assertSame('missing_labels', $missingView['semantic_status']);
        $this->assertSame('', $missingView['origin']);
        $this->assertSame('METRÔ BRESSER', $missingView['destination']);
        $this->assertNull($missingView['origin_lat']);

        $coincidentView = LineDTO::fromModel($coincident)->toArray();
        $this->assertSame('coincident_labels', $coincidentView['semantic_status']);
        $this->assertSame('sptrans_tp_ts_sl_v1', $coincidentView['semantic_provenance']);
        $this->assertSame(-23.5, $coincidentView['origin_lat']);
        $this->assertSame(-46.6, $coincidentView['origin_lng']);
    }

    private function line(int $id, int $cl, ?int $sl): Line
    {
        return (new Line)->forceFill([
            'id' => $id, 'provider' => 'sptrans', 'code' => '373T-10',
            'name' => 'METRÔ BRESSER - JD. ITÁPOLIS', 'sptrans_id' => $cl, 'sptrans_direction' => $sl,
            'origin' => 'METRÔ BRESSER', 'destination' => 'JD. ITÁPOLIS', 'circular' => false,
            'headsign_primary_to_secondary' => 'METRÔ BRESSER', 'headsign_secondary_to_primary' => 'JD. ITÁPOLIS',
            'origin_lat' => -23.5, 'origin_lng' => -46.6,
        ]);
    }
}
