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
        config(['services.processor.url' => 'http://processor.test']);
        $this->postJson($url, $input)->assertUnauthorized();
        $user = new User;
        $user->id = 42;
        Sanctum::actingAs($user);
        config(['gtfs.studio_enabled' => true, 'gtfs.studio_admin_ids' => '12']);
        $this->postJson($url, $input)->assertForbidden();
        config(['gtfs.studio_admin_ids' => '42',
            'services.processor.admin_token' => str_repeat('a', 32)]);
        $this->postJson($url, array_replace($input, ['confirm' => 'true']))->assertUnprocessable();
        Http::assertNothingSent();

        $this->postJson($url, $input)->assertCreated()->assertJsonPath('data.id', 50);
        $this->postJson($url, array_replace($input, ['pattern_id' => 7]))
            ->assertConflict()->assertJsonPath('existing_mapping_ids.0', 50);
        Http::assertSentCount(2);
        Http::assertSent(fn (Request $req) => $req->url() === $internal && $req->method() === 'POST' && $req['actor'] === '42'
            && $req['pattern_id'] === 6 && $req['confirm'] === true
            && $req->hasHeader('Authorization', 'Bearer '.str_repeat('a', 32)));
    }
    public function test_operational_decisions_require_studio_auth_and_reject_actor_input(): void
    {
        Http::fake();
        $base = '/api/v1/admin/gtfs/operational-mapping-approvals';
        $revocation = ['expected_revision' => 1, 'reason' => 'Revisado', 'evidence_reference' => 'fixture:review'];
        $approval = $revocation + ['operational_line_id' => 10, 'feed_version_id' => 5, 'route_id' => 47, 'pattern_id' => 6768];
        $this->postJson($base, $approval)->assertUnauthorized();
        $this->postJson($base.'/27/revoke', $revocation)->assertUnauthorized();

        $user = new User;
        $user->id = 42;
        Sanctum::actingAs($user);
        config(['gtfs.studio_enabled' => false]);
        $this->postJson($base, $approval)->assertNotFound();
        $this->postJson($base.'/27/revoke', $revocation)->assertNotFound();
        config(['gtfs.studio_enabled' => true, 'gtfs.studio_admin_ids' => '12']);
        $this->postJson($base, $approval)->assertForbidden();
        $this->postJson($base.'/27/revoke', $revocation)->assertForbidden();

        config(['gtfs.studio_admin_ids' => '42', 'services.processor.admin_token' => str_repeat('a', 32)]);
        $this->app->instance('env', 'production');
        try {
            $this->postJson($base, $approval)->assertNotFound();
            $this->postJson($base.'/27/revoke', $revocation)->assertNotFound();
        } finally {
            $this->app->instance('env', 'testing');
        }
        $this->postJson($base, $approval + ['actor' => '999'])->assertUnprocessable()->assertJsonValidationErrors('actor');
        $this->postJson($base.'/27/revoke', $revocation + ['actor_reference' => null])
            ->assertUnprocessable()->assertJsonValidationErrors('actor_reference');
        $this->postJson($base, $approval + ['valid_until' => 'tomorrow'])
            ->assertUnprocessable()->assertJsonValidationErrors('valid_until');
        Http::assertNothingSent();
    }

    public function test_operational_decisions_forward_exact_payload_and_go_responses(): void
    {
        $user = new User;
        $user->id = 42;
        Sanctum::actingAs($user);
        $token = str_repeat('a', 32);
        config(['gtfs.studio_enabled' => true, 'gtfs.studio_admin_ids' => '42',
            'services.processor.url' => 'http://processor.test', 'services.processor.admin_token' => $token]);

        $base = '/api/v1/admin/gtfs/operational-mapping-approvals';
        $internal = 'http://processor.test/admin/gtfs/operational-mapping-approvals';
        $approved = ['mapping_id' => 27, 'revision' => 1, 'decision' => 'approved',
            'publication_status' => 'inactive', 'operationally_available' => true];
        $revoked = array_replace($approved, ['revision' => 2, 'decision' => 'revoked', 'operationally_available' => false]);
        $stale = ['error' => 'operational_approval_revision_conflict', 'current_revision' => 1];
        $conflict = ['error' => 'operational_approval_conflict', 'existing_mapping_ids' => [50]];
        Http::preventStrayRequests();
        Http::fake([
            $internal => Http::sequence()->push(['data' => $approved], 201)->push($conflict, 409),
            $internal.'/27/revoke' => Http::sequence()->push($stale, 409)->push(['data' => $revoked], 200),
        ]);

        $approval = ['operational_line_id' => 10, 'feed_version_id' => 5, 'route_id' => 47, 'pattern_id' => 6768,
            'gtfs_direction_id' => null, 'expected_revision' => 0, 'reason' => 'Conferido',
            'evidence_reference' => 'fixture:approval', 'valid_until' => '2035-01-01T10:00:00.123456-03:00'];
        $revocation = ['expected_revision' => 0, 'reason' => 'Revogado', 'evidence_reference' => 'fixture:reversal'];
        $response = $this->postJson($base, $approval)->assertCreated()->assertExactJson(['data' => $approved]);
        $this->assertStringNotContainsString($token, $response->getContent());
        $this->postJson($base, $approval)->assertConflict()->assertExactJson($conflict);
        $this->postJson($base.'/27/revoke', $revocation)->assertConflict()->assertExactJson($stale);
        $revocation['expected_revision'] = 1;
        $this->postJson($base.'/27/revoke', $revocation)->assertOk()->assertExactJson(['data' => $revoked]);

        Http::assertSentCount(4);
        foreach ([$internal => $approval, $internal.'/27/revoke' => $revocation] as $url => $body) {
            $body['actor'] = '42';
            ksort($body);
            Http::assertSent(function (Request $request) use ($url, $body, $token): bool {
                $actual = $request->data();
                ksort($actual);

                return $request->url() === $url && $request->method() === 'POST' && $actual === $body
                    && $request->hasHeader('Authorization', 'Bearer '.$token);
            });
        }
    }

    public function test_operational_decision_status_is_authenticated_and_forwarded_without_caching(): void
    {
        $url = '/api/v1/admin/gtfs/operational-mapping-approvals/27';
        $internal = 'http://processor.test/admin/gtfs/operational-mapping-approvals/27';
        $token = str_repeat('a', 32);
        $base = ['mapping_id' => 27, 'publication_status' => 'inactive', 'operationally_available' => false];
        $undecided = $base + ['revision' => 0, 'decision' => null, 'valid_from' => null, 'valid_until' => null];
        $approved = array_replace($undecided, ['revision' => 1, 'decision' => 'approved',
            'operationally_available' => true, 'valid_from' => '2026-11-29T12:00:00Z']);
        $revoked = array_replace($undecided, ['revision' => 2, 'decision' => 'revoked']);
        $missing = ['error' => 'operational_mapping_not_found'];

        Http::preventStrayRequests();
        Http::fake([$internal => Http::sequence()
            ->push(['data' => $undecided])->push(['data' => $approved])->push(['data' => $revoked])->push($missing, 404)]);
        config(['services.processor.url' => 'http://processor.test']);
        $this->getJson($url)->assertUnauthorized();
        $user = new User;
        $user->id = 42;
        Sanctum::actingAs($user);
        config(['gtfs.studio_enabled' => false]);
        $this->getJson($url)->assertNotFound();
        config(['gtfs.studio_enabled' => true, 'gtfs.studio_admin_ids' => '12']);
        $this->getJson($url)->assertForbidden();
        config(['gtfs.studio_admin_ids' => '42',
            'services.processor.admin_token' => $token]);
        Http::assertNothingSent();

        foreach ([$undecided, $approved, $revoked] as $state) {
            $response = $this->getJson($url)->assertOk()->assertExactJson(['data' => $state]);
            $this->assertStringContainsString('no-store', $response->baseResponse->headers->get('Cache-Control'));
            $this->assertStringNotContainsString($token, $response->getContent());
        }
        $this->getJson($url)->assertNotFound()->assertExactJson($missing);
        Http::assertSentCount(4);
        Http::assertSent(fn (Request $request) => $request->url() === $internal && $request->method() === 'GET'
            && $request->hasHeader('Authorization', 'Bearer '.$token));
    }

}
