<?php

namespace Tests\Feature;

use App\Models\User;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Laravel\Sanctum\Sanctum;
use PHPUnit\Framework\Attributes\PreserveGlobalState;
use PHPUnit\Framework\Attributes\RunInSeparateProcess;
use Tests\TestCase;

class GtfsStudioTest extends TestCase
{
    #[RunInSeparateProcess]
    #[PreserveGlobalState(false)]
    public function test_catalog_route_boots_with_the_global_route_alias_already_loaded(): void
    {
        $this->assertTrue(class_exists('Route'));
        $this->refreshApplication();

        $this->getJson('/api/v1/admin/gtfs/routes/1012-10')->assertUnauthorized();
    }

    public function test_catalog_requires_authentication_environment_and_allowlist(): void
    {
        Http::fake();
        $url = '/api/v1/admin/gtfs/routes/1012-10';
        $this->getJson($url)->assertUnauthorized();
        $user = new User;
        $user->id = 42;
        Sanctum::actingAs($user);
        config(['gtfs.studio_enabled' => false]);
        $this->getJson($url)->assertNotFound();
        config(['gtfs.studio_enabled' => true, 'gtfs.studio_admin_ids' => '12']);
        $this->getJson($url)->assertForbidden();
        Http::assertNothingSent();
    }

    public function test_store_sends_validated_plan_with_server_side_actor(): void
    {
        $user = new User;
        $user->id = 42;
        Sanctum::actingAs($user);
        config(['gtfs.studio_enabled' => true, 'gtfs.studio_admin_ids' => '42',
            'services.processor.url' => 'http://processor.test', 'services.processor.admin_token' => str_repeat('a', 32)]);
        Http::fake(['http://processor.test/admin/gtfs/normalizations' => Http::response(['data' => ['id' => 1]], 202)]);
        $url = '/api/v1/admin/gtfs/normalizations';
        $this->postJson($url, ['plan_hash' => 'invalid'])->assertUnprocessable();
        $this->postJson($url, ['actor' => '999', 'plan_hash' => str_repeat('b', 64), 'plan' => [
            'code' => '1012-10', 'source_feed_version_id' => 1, 'parent_pattern_id' => 1,
            'segments' => [
                ['operational_line_id' => 10, 'source_start_sequence' => 1, 'source_end_sequence' => 23],
                ['operational_line_id' => 9, 'source_start_sequence' => 23, 'source_end_sequence' => 41],
            ],
        ]])->assertAccepted()->assertJsonPath('data.id', 1);
        Http::assertSentCount(1);
        Http::assertSent(fn (Request $req) => $req['actor'] === '42'
            && $req->hasHeader('Authorization', 'Bearer '.str_repeat('a', 32)));
    }

    public function test_mapping_requires_sanctum_and_studio_admin_and_forwards_actor(): void
    {
        $url = '/api/v1/admin/gtfs/line-route-mappings';
        $internal = 'http://processor.test/admin/gtfs/line-route-mappings';
        Http::preventStrayRequests();
        Http::fake([$internal => Http::sequence()
            ->push(['data' => ['id' => 50, 'status' => 'confirmed', 'operationally_available' => true]], 201)
            ->push(['error' => 'mapping_conflict', 'existing_mapping_ids' => [50]], 409)]);
        $input = ['operational_line_id' => 18, 'feed_version_id' => 1, 'route_id' => 5, 'pattern_id' => 6,
            'gtfs_direction_id' => 1, 'confirm' => true, 'reason' => 'Conferida', 'actor' => '999'];
        $this->postJson($url, $input)->assertUnauthorized();
        $user = new User;
        $user->id = 42;
        Sanctum::actingAs($user);
        config(['gtfs.studio_enabled' => true, 'gtfs.studio_admin_ids' => '12']);
        $this->postJson($url, $input)->assertForbidden();
        config(['gtfs.studio_admin_ids' => '42', 'services.processor.url' => 'http://processor.test',
            'services.processor.admin_token' => str_repeat('a', 32)]);
        $this->postJson($url, array_replace($input, ['confirm' => 'true']))->assertUnprocessable();
        Http::assertNothingSent();

        $this->postJson($url, $input)->assertCreated()->assertJsonPath('data.id', 50);
        $this->postJson($url, array_replace($input, ['pattern_id' => 7]))
            ->assertConflict()->assertJsonPath('existing_mapping_ids.0', 50);
        Http::assertSentCount(2);
        Http::assertSent(fn (Request $req) => $req->url() === $internal && $req['actor'] === '42'
            && $req['pattern_id'] === 6 && $req['confirm'] === true
            && $req->hasHeader('Authorization', 'Bearer '.str_repeat('a', 32)));
    }
}
