<?php

namespace App\Http\Controllers;

use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Http;

class GtfsStudioController extends Controller
{
    public function route(Request $request, string $code): JsonResponse
    {
        return $this->forward($request, 'GET', '/routes/'.rawurlencode($code));
    }

    public function preview(Request $request): JsonResponse
    {
        $this->authorizeStudio($request);

        return $this->forward($request, 'POST', '/normalizations/preview', $request->validate($this->planRules()));
    }

    public function store(Request $request): JsonResponse
    {
        $this->authorizeStudio($request);
        $body = $request->validate([
            'plan' => ['required', 'array:code,source_feed_version_id,parent_pattern_id,segments,evidence_reference'],
            'plan_hash' => ['required', 'regex:/\A[a-f0-9]{64}\z/'],
            ...$this->planRules('plan.'),
        ]);
        $body['actor'] = (string) $request->user()->getAuthIdentifier();

        return $this->forward($request, 'POST', '/normalizations', $body);
    }

    public function storeMapping(Request $request): JsonResponse
    {
        $this->authorizeStudio($request);
        $body = $request->validate([
            'operational_line_id' => ['required', 'integer:strict', 'min:1'],
            'feed_version_id' => ['required', 'integer:strict', 'min:1'],
            'route_id' => ['required', 'integer:strict', 'min:1'],
            'pattern_id' => ['required', 'integer:strict', 'min:1'],
            'gtfs_direction_id' => ['sometimes', 'nullable', 'integer:strict', 'in:0,1'],
            'confirm' => ['required', 'boolean:strict'],
            'reason' => ['required', 'string', 'max:500'],
            'replace_mapping_id' => ['sometimes', 'nullable', 'integer:strict', 'min:1'],
        ]);
        $body['actor'] = (string) $request->user()->getAuthIdentifier();

        return $this->forward($request, 'POST', '/line-route-mappings', $body);
    }

    public function index(Request $request): JsonResponse
    {
        return $this->forward($request, 'GET', '/normalizations');
    }

    public function show(Request $request, string $id): JsonResponse
    {
        return $this->forward($request, 'GET', '/normalizations/'.$id);
    }

    private function planRules(string $prefix = ''): array
    {
        return collect([
            'code' => ['required', 'regex:/\A[A-Za-z0-9][A-Za-z0-9.-]{0,31}\z/'],
            'source_feed_version_id' => ['required', 'integer:strict', 'min:1'],
            'parent_pattern_id' => ['required', 'integer:strict', 'min:1'],
            'evidence_reference' => ['sometimes', 'string', 'max:500'],
            'segments' => ['required', 'array', 'list', 'min:2', 'max:8'],
            'segments.*' => ['required', 'array:operational_line_id,source_start_sequence,source_end_sequence,geometry_start_anchor,geometry_end_anchor'],
            'segments.*.operational_line_id' => ['required', 'integer:strict', 'min:1'],
            'segments.*.source_start_sequence' => ['required', 'integer:strict', 'min:0'],
            'segments.*.source_end_sequence' => ['required', 'integer:strict', 'min:1'],
            'segments.*.geometry_start_anchor' => ['sometimes', 'integer:strict', 'min:0'],
            'segments.*.geometry_end_anchor' => ['sometimes', 'integer:strict', 'min:0'],
        ])->mapWithKeys(fn ($rules, $key) => [$prefix.$key => $rules])->all();
    }

    private function authorizeStudio(Request $request): void
    {
        abort_unless(config('gtfs.studio_enabled') && app()->environment(['local', 'testing']), 404);
        $ids = array_map('trim', explode(',', (string) config('gtfs.studio_admin_ids')));
        abort_unless(in_array((string) $request->user()->getAuthIdentifier(), array_filter($ids), true), 403);
    }

    private function forward(Request $request, string $method, string $path, array $body = []): JsonResponse
    {
        $this->authorizeStudio($request);
        $token = (string) config('services.processor.admin_token');
        abort_if(strlen($token) < 32, 503);
        try {
            $response = Http::acceptJson()->withToken($token)->connectTimeout(3)->timeout(35)
                ->send($method, rtrim(config('services.processor.url'), '/').'/admin/gtfs'.$path,
                    $method === 'POST' ? ['json' => $body] : []);
        } catch (ConnectionException) {
            return response()->json(['error' => 'gtfs_studio_unavailable'], 503);
        }

        return response()->json($response->json() ?? ['error' => 'gtfs_studio_unavailable'], $response->status())
            ->header('Cache-Control', 'no-store');
    }
}
