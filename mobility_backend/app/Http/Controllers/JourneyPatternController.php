<?php

namespace App\Http\Controllers;

use App\DTOs\LinePresentation;
use App\Repositories\JourneyPatternRepository;
use App\Repositories\LineRepository;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;

class JourneyPatternController extends Controller
{
    public function __construct(
        private readonly JourneyPatternRepository $patterns,
        private readonly LineRepository $lines,
    ) {}

    public function index(int $id, Request $request): JsonResponse
    {
        // This contract uses an exact operational identity, not a code/direction guess.
        $request->validate([
            'direction' => ['prohibited'],
            'feed_version_id' => ['prohibited'],
            'preview' => ['sometimes', 'boolean'],
        ]);
        $line = $this->lines->findById($id);
        if (!$line) {
            return response()->json(['message' => 'Linha não encontrada.'], 404);
        }

        $patterns = $this->patterns->officialForLine($id);
        $reason = $patterns ? null : 'no_active_confirmed_pattern';
        $preview = [];
        $status = 200;
        if (!$patterns && $request->boolean('preview')) {
            $this->authorizePreview();
            $preview = [
                'mode' => 'preview', 'preview_only' => true,
                'operational_mapping_confirmed' => false, 'official' => false,
            ];
            $patterns = $this->patterns->derivedPreviewsForLine($id);
            $ambiguity = 'ambiguous_gtfs_derivation';
            if (!$patterns) {
                $patterns = $this->patterns->originalPreviewsForLine($id);
                $ambiguity = 'ambiguous_gtfs_preview_candidate';
            }
            if (count($patterns) > 1) {
                $patterns = [];
                $reason = $ambiguity;
                $status = 409;
            } else {
                $reason = $patterns ? null : 'no_gtfs_preview_candidate';
            }
        }

        return response()->json(['data' => [
            'contract_version' => 1,
            'line' => ['id' => $line->id, 'code' => $line->code,
                'sptrans_line_id' => $line->sptrans_id,
                'sptrans_direction' => $line->sptrans_direction === null ? null : (int) $line->sptrans_direction] + LinePresentation::forModel($line),
            'status' => $patterns ? 'available' : 'unavailable',
            'reason' => $reason,
            'patterns' => $patterns,
        ] + $preview], $status)->header('Cache-Control', 'no-store');
    }

    public function preview(int $feedId, int $routeId): JsonResponse
    {
        $this->authorizePreview();
        // Never widen mobility_app privileges or fall back to the importer account.
        $allowed = DB::selectOne("SELECT bool_and(has_table_privilege(current_user,t,'SELECT')) AS allowed
            FROM unnest(ARRAY['gtfs.journey_patterns','gtfs.journey_pattern_stops',
                'gtfs.routes','gtfs.stops','gtfs.shapes','ingest.feed_versions']) AS t");
        if (!$allowed->allowed) {
            return response()->json(['message' => 'Prévia indisponível para o papel PostgreSQL atual.'], 503);
        }
        $patterns = $this->patterns->preview($feedId, $routeId);

        return response()->json(['data' => [
            'contract_version' => 1, 'mode' => 'preview', 'operational_line_id' => null,
            'sptrans_direction' => null, 'feed_version_id' => $feedId, 'route_id' => $routeId,
            'status' => $patterns ? 'available' : 'unavailable',
            'reason' => $patterns ? null : 'ready_feed_route_not_found',
            'patterns' => $patterns,
        ]]);
    }

    public function derivedPreview(int $feedId, int $lineId, string $code): JsonResponse
    {
        $this->authorizePreview();
        $pattern = $this->patterns->derivedPreview($feedId, $lineId, $code);
        abort_unless($pattern, 404);

        return response()->json(['data' => [
            'contract_version' => 1, 'mode' => 'preview', 'preview_only' => true,
            'operational_mapping_confirmed' => $pattern['matching_status'] === 'confirmed',
            'operational_line_id' => $lineId, 'feed_version_id' => $pattern['feed_version_id'],
            'route_id' => $pattern['route_id'], 'pattern_id' => $pattern['pattern_id'],
            'derived_pattern_code' => $pattern['derived_pattern_code'],
            'parent_pattern_id' => $pattern['parent_pattern_id'], 'is_derived' => true,
            'status' => 'available', 'reason' => null, 'patterns' => [$pattern],
        ]])->header('Cache-Control', 'no-store');
    }

    public function publishedPreview(int $feedId, int $routeId, Request $request): JsonResponse
    {
        $this->authorizePreview();

        $selection = $request->validate([
            'pattern_id' => ['required', 'integer', 'min:1'],
            'gtfs_shape_id' => ['required', 'string'],
            'operational_line_id' => ['required', 'integer', 'min:1'],
            'preview_original' => ['sometimes', 'boolean'],
        ]);
        $lineId = (int) $selection['operational_line_id'];
        $line = $this->lines->findById($lineId);
        abort_unless($line, 404);

        $patternId = (int) $selection['pattern_id'];
        $shapeId = $selection['gtfs_shape_id'];
        $derived = $request->boolean('preview_original') ? [] :
            $this->patterns->derivedPreviewsForPublishedSelection($feedId, $routeId, $patternId, $shapeId, $lineId);
        $ambiguous = count($derived) > 1;
        $patterns = match (true) {
            $ambiguous => [],
            $derived !== [] => $derived,
            default => $this->patterns->publishedPreview($feedId, $routeId, $patternId, $shapeId, $lineId),
        };
        $pattern = $patterns[0] ?? [];

        return response()->json(['data' => [
            'contract_version' => 1,
            'mode' => 'preview',
            'preview_only' => true,
            'operational_mapping_confirmed' => ($pattern['matching_status'] ?? null) === 'confirmed',
            'operational_line_id' => $lineId,
            'sptrans_line_id' => $line->sptrans_id,
            'sptrans_direction' => $line->sptrans_direction === null ? null : (int) $line->sptrans_direction,
            'feed_version_id' => $pattern['feed_version_id'] ?? $feedId,
            'route_id' => $pattern['route_id'] ?? $routeId,
            'pattern_id' => $pattern['pattern_id'] ?? $patternId,
            'gtfs_shape_id' => $pattern['gtfs_shape_id'] ?? $shapeId,
            'derived_pattern_code' => $pattern['derived_pattern_code'] ?? null,
            'parent_pattern_id' => $pattern['parent_pattern_id'] ?? null,
            'is_derived' => $pattern['is_derived'] ?? false,
            'status' => $patterns ? 'available' : 'unavailable',
            'reason' => $ambiguous ? 'ambiguous_gtfs_derivation' : ($patterns ? null : 'active_gtfs_selection_not_found'),
            'patterns' => $patterns,
        ]], $ambiguous ? 409 : 200)->header('Cache-Control', 'no-store');
    }

    private function authorizePreview(): void
    {
        abort_unless(config('gtfs.preview_enabled') && app()->environment(['local', 'testing']), 404);
    }
}
