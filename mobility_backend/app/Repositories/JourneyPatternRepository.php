<?php

namespace App\Repositories;

use Illuminate\Support\Facades\DB;

class JourneyPatternRepository
{
    private const CONFIRMED_MAPPING = "m.feed_version_id=p.feed_version_id
        AND m.route_id=p.route_id AND m.pattern_id=p.id
        AND m.gtfs_direction_id IS NOT DISTINCT FROM p.gtfs_direction_id
        AND m.status='confirmed'
        AND (m.valid_from IS NULL OR m.valid_from<=CURRENT_TIMESTAMP)
        AND (m.valid_until IS NULL OR m.valid_until>CURRENT_TIMESTAMP)";

    public function officialForLine(int $lineId): array
    {
        $rows = DB::select('SELECT * FROM gtfs.operational_journey_patterns
            WHERE line_id=? ORDER BY feed_version_id,route_id,pattern_id', [$lineId]);
        $patterns = $this->formatPatterns($rows, false, true);
        foreach ($rows as $index => $row) {
            if ($row->derived_pattern_code !== null) {
                $patterns[$index] += $this->derivationMetadata($row);
            }
        }

        return $patterns;
    }

    public function forStopProgress(int $lineId): array
    {
        // Evaluate the previously used published reference and eligibility in one snapshot.
        $rows = DB::select("WITH published AS (
            SELECT m.id FROM gtfs.active_journey_patterns p
            JOIN public.line_route_mappings m ON ".self::CONFIRMED_MAPPING."
            WHERE m.line_id=?
        )
        SELECT e.mapping_id,e.feed_version_id,e.pattern_id,e.gtfs_direction_id,e.mapping_status,
            (SELECT count(*) FROM published) AS published_count,
            EXISTS(SELECT 1 FROM published p WHERE p.id=e.mapping_id) AS was_published
        FROM gtfs.operational_journey_pattern_mappings e WHERE e.line_id=?", [$lineId, $lineId]);

        if ($rows && (int) $rows[0]->published_count === 1) {
            // Preserve the unique incumbent. A different eligible mapping cannot replace it.
            $rows = array_filter($rows, fn ($row) => $row->was_published);
        }

        return array_values(array_map(fn ($row) => [
            'mapping_id' => (int) $row->mapping_id,
            'feed_version_id' => (int) $row->feed_version_id,
            'pattern_id' => (int) $row->pattern_id,
            'gtfs_direction_id' => $row->gtfs_direction_id === null ? null : (int) $row->gtfs_direction_id,
            'matching_status' => $row->mapping_status,
            'operationally_eligible' => true,
        ], $rows));
    }

    /** Published-only lookup used for legacy comparison. */
    public function forLine(int $lineId): array
    {
        // Active views enforce publication even for a restricted mobility_app role.
        $patterns = $this->patterns(
            'JOIN public.line_route_mappings m ON '.self::CONFIRMED_MAPPING.' WHERE m.line_id=?',
            [$lineId],
            official: true,
        );
        if (!$patterns || !$this->hasDerivationPreview()) {
            return $patterns;
        }
        $derived = DB::table('gtfs.derived_pattern_preview')
            ->where('line_id', $lineId)->whereIn('pattern_id', array_column($patterns, 'pattern_id'))
            ->get(['pattern_id', 'derived_pattern_code', 'parent_pattern_id', 'source_feed_version_id'])
            ->keyBy('pattern_id');
        foreach ($patterns as &$pattern) {
            $row = $derived->get($pattern['pattern_id']);
            if ($row) {
                $pattern += $this->derivationMetadata($row);
            }
        }
        return $patterns;
    }

    public function preview(int $feedId, int $routeId): array
    {
        return $this->patterns(
            "JOIN ingest.feed_versions v ON v.id=p.feed_version_id AND v.state='ready'
             WHERE p.feed_version_id=? AND p.route_id=?",
            [$feedId, $routeId],
            useActiveViews: false,
        );
    }

    public function publishedPreview(int $feedId, int $routeId, int $patternId, string $gtfsShapeId, int $lineId): array
    {
        $patterns = $this->patterns(
            'WHERE p.feed_version_id=? AND p.route_id=? AND p.id=? AND s.gtfs_shape_id=?',
            [$feedId, $routeId, $patternId, $gtfsShapeId],
            mappingLineId: $lineId,
        );
        if ($patterns || !$this->hasHistoricalParentPreview()) {
            return $patterns;
        }
        return $this->formatPatterns(DB::select("SELECT p.* FROM gtfs.derived_parent_preview p
            WHERE p.line_id=? AND p.feed_version_id=? AND p.route_id=? AND p.pattern_id=? AND p.gtfs_shape_id=?",
            [$lineId, $feedId, $routeId, $patternId, $gtfsShapeId]), false, false);
    }

    public function derivedPreviewsForPublishedSelection(
        int $feedId,
        int $routeId,
        int $patternId,
        string $gtfsShapeId,
        int $lineId,
    ): array {
        return $this->derivedPreviews($lineId, [$feedId, $routeId, $patternId, $gtfsShapeId]);
    }

    public function derivedPreviewsForLine(int $lineId): array
    {
        return $this->derivedPreviews($lineId);
    }

    private function derivedPreviews(int $lineId, array $parentSelection = []): array
    {
        // Older snapshots can still be previewed in deployments without derivation storage.
        if (!$this->hasDerivationPreview()) {
            return [];
        }

        // The derived view already checks ready state and the live SPTrans CL, SL and code.
        $historicalSelection = $parentSelection
            ? 'AND p.feed_version_id=? AND p.route_id=? AND p.pattern_id=? AND p.gtfs_shape_id=?' : '';
        $activeSelection = $parentSelection
            ? 'AND p.feed_version_id=? AND p.route_id=? AND p.id=? AND s.gtfs_shape_id=?' : '';
        $bindings = [$lineId, ...$parentSelection];
        $candidates = $this->hasHistoricalParentPreview()
            ? "SELECT d.* FROM gtfs.derived_pattern_preview d
                JOIN gtfs.derived_parent_preview p ON p.line_id=d.line_id AND p.pattern_id=d.parent_pattern_id
                    AND p.feed_version_id=d.source_feed_version_id AND p.gtfs_route_id=d.gtfs_route_id
                JOIN ingest.feed_publications pub ON pub.feed_source_id=d.feed_source_id
                    AND pub.active_feed_version_id IN (d.source_feed_version_id,d.feed_version_id)
                WHERE d.line_id=? {$historicalSelection}"
            : "SELECT d.*
            FROM gtfs.derived_pattern_preview d
            JOIN ingest.feed_publications pub ON pub.feed_source_id=d.feed_source_id
                AND pub.active_feed_version_id=d.source_feed_version_id
            JOIN gtfs.active_journey_patterns p ON p.feed_version_id=d.source_feed_version_id
                AND p.id=d.parent_pattern_id
            JOIN gtfs.active_routes r ON r.feed_version_id=p.feed_version_id AND r.id=p.route_id
                AND r.gtfs_route_id=d.gtfs_route_id
            JOIN gtfs.active_shapes s ON s.feed_version_id=p.feed_version_id AND s.id=p.shape_id
            WHERE d.line_id=? {$activeSelection}";

        // Cumulative snapshots assign new internal IDs to equivalent patterns and stops.
        // Keep the newest equivalent result while retaining genuinely competing partitions.
        $mappingStatus = $parentSelection ? ', EXISTS (
            SELECT 1 FROM gtfs.operational_journey_pattern_mappings m
            WHERE (m.line_id,m.feed_version_id,m.route_id,m.pattern_id)=(d.line_id,d.feed_version_id,d.route_id,d.pattern_id)
              AND m.gtfs_direction_id IS NOT DISTINCT FROM d.gtfs_direction_id
        ) AS mapping_confirmed' : '';
        $rows = DB::select("SELECT DISTINCT ON (signature) d.*{$mappingStatus} FROM (
            SELECT p.*, jsonb_build_array(p.source_feed_version_id,p.parent_pattern_id,p.derived_pattern_code,
                p.gtfs_route_id,p.gtfs_direction_id,p.geojson,p.length_m,
                (SELECT jsonb_agg(o.stop - 'id' ORDER BY o.n)
                 FROM jsonb_array_elements(p.stops) WITH ORDINALITY AS o(stop,n))
            ) AS signature
            FROM ({$candidates}) p
        ) d ORDER BY signature,d.feed_version_id DESC LIMIT 2", $bindings);

        return array_map($this->formatDerivedPreview(...), $rows);
    }

    public function originalPreviewsForLine(int $lineId): array
    {
        // Public code discovers candidates only. SL is not a GTFS direction_id.
        $excludeDerivations = $this->hasDerivationPreview() ? 'AND NOT EXISTS (
            SELECT 1 FROM gtfs.derived_pattern_preview d
            WHERE d.feed_version_id=p.feed_version_id AND d.pattern_id=p.id)' : '';
        return $this->patterns(
            "JOIN public.lines l ON l.id=? AND l.provider='sptrans' AND l.sptrans_line_id IS NOT NULL
                AND l.sptrans_direction IN (1,2) AND l.display_code=r.short_name
             WHERE 1=1 {$excludeDerivations}",
            [$lineId],
            publicationPreview: true,
            limit: 2,
        );
    }

    private function hasDerivationPreview(): bool
    {
        return DB::selectOne("SELECT to_regclass('gtfs.derived_pattern_preview') AS relation")->relation !== null;
    }

    private function hasHistoricalParentPreview(): bool
    {
        return DB::selectOne("SELECT to_regclass('gtfs.derived_parent_preview') AS relation")->relation !== null;
    }

    public function derivedPreview(int $feedId, int $lineId, string $code): ?array
    {
        $rows = DB::select("SELECT p.*, EXISTS (
            SELECT 1 FROM gtfs.operational_journey_pattern_mappings m
            WHERE (m.line_id,m.feed_version_id,m.route_id,m.pattern_id)=(p.line_id,p.feed_version_id,p.route_id,p.pattern_id)
              AND m.gtfs_direction_id IS NOT DISTINCT FROM p.gtfs_direction_id
        ) AS mapping_confirmed FROM gtfs.derived_pattern_preview p
        WHERE p.feed_version_id=? AND p.line_id=? AND p.derived_pattern_code=?", [$feedId, $lineId, $code]);
        if (!$rows) {
            return null;
        }
        return $this->formatDerivedPreview($rows[0]);
    }

    private function formatDerivedPreview(object $row): array
    {
        return $this->formatPatterns([$row], false, false)[0] + $this->derivationMetadata($row) + [
            'length_m' => (float) $row->length_m,
        ];
    }

    private function derivationMetadata(object $row): array
    {
        return [
            'is_derived' => true,
            'derived_pattern_code' => $row->derived_pattern_code,
            'source_feed_version_id' => (int) $row->source_feed_version_id,
            'parent_pattern_id' => (int) $row->parent_pattern_id,
        ];
    }

    private function patterns(
        string $scope,
        array $bindings,
        bool $useActiveViews = true,
        bool $official = false,
        ?int $mappingLineId = null,
        bool $publicationPreview = false,
        ?int $limit = null,
    ): array
    {
        // Only these internal constants choose SQL identifiers, never request values.
        $prefix = $useActiveViews ? 'gtfs.active_' : 'gtfs.';
        $sourceId = $useActiveViews ? 'pub.feed_source_id' : 'v.feed_source_id';
        $mappingStatus = '';
        if ($mappingLineId !== null) {
            $mappingStatus = ', EXISTS (SELECT 1 FROM gtfs.operational_journey_pattern_mappings m
                WHERE m.line_id=? AND (m.feed_version_id,m.route_id,m.pattern_id)=(p.feed_version_id,p.route_id,p.id)
                  AND m.gtfs_direction_id IS NOT DISTINCT FROM p.gtfs_direction_id) AS mapping_confirmed';
            array_unshift($bindings, $mappingLineId);
        }

        $limitClause = $limit === null ? '' : 'LIMIT ?';
        if ($limit !== null) {
            $bindings[] = $limit;
        }
        $rows = DB::select("SELECT p.id AS pattern_id,p.route_id,p.feed_version_id,p.gtfs_direction_id,
            p.headsign,p.shape_id,s.gtfs_shape_id,r.gtfs_route_id,
            {$sourceId} AS feed_source_id{$mappingStatus},
            COALESCE(s.geometry_status,'unavailable') AS geometry_status,
            CASE WHEN s.geometry_status='valid' THEN public.ST_AsGeoJSON(s.path_geom,7,1) END AS geojson,
            COALESCE((SELECT jsonb_agg(jsonb_build_object(
                'id',st.id,'gtfs_stop_id',st.gtfs_stop_id,'name',st.name,
                'lat',public.ST_Y(st.position_geom),'lng',public.ST_X(st.position_geom),
                'pattern_sequence',ps.pattern_sequence) ORDER BY ps.pattern_sequence)
              FROM {$prefix}journey_pattern_stops ps
              JOIN {$prefix}stops st ON st.feed_version_id=ps.feed_version_id AND st.id=ps.gtfs_stop_pk
              WHERE ps.feed_version_id=p.feed_version_id AND ps.pattern_id=p.id),'[]'::jsonb) AS stops
            FROM {$prefix}journey_patterns p
            JOIN {$prefix}routes r ON r.feed_version_id=p.feed_version_id AND r.id=p.route_id
            LEFT JOIN {$prefix}shapes s ON s.feed_version_id=p.feed_version_id AND s.id=p.shape_id
            LEFT JOIN ingest.feed_publications pub ON pub.active_feed_version_id=p.feed_version_id
            {$scope} ORDER BY p.feed_version_id,p.route_id,p.id {$limitClause}", $bindings);

        return $this->formatPatterns($rows, $useActiveViews && !$publicationPreview, $official);
    }

    private function formatPatterns(array $rows, bool $useActiveViews, bool $official): array
    {
        return array_map(function ($row) use ($useActiveViews, $official) {
            $geometry = $row->geojson === null ? null : json_decode($row->geojson, true, 512, JSON_THROW_ON_ERROR);
            $stops = json_decode($row->stops, true, 512, JSON_THROW_ON_ERROR);
            $bbox = $geometry['bbox'] ?? null;
            if ($geometry !== null) {
                unset($geometry['bbox']);
            }

            return [
                'route_id' => (int) $row->route_id,
                'gtfs_route_id' => $row->gtfs_route_id,
                'pattern_id' => (int) $row->pattern_id,
                // The pattern itself identifies the variant; no arbitrary primary trip.
                'variant_id' => (int) $row->pattern_id,
                'gtfs_direction_id' => $row->gtfs_direction_id === null ? null : (int) $row->gtfs_direction_id,
                'headsign' => $row->headsign,
                // These are GTFS endpoints, not unverified SPTrans terminal labels.
                'origin' => $stops[0] ?? null,
                'destination' => $stops ? $stops[count($stops) - 1] : null,
                'shape_id' => $row->shape_id === null ? null : (int) $row->shape_id,
                'gtfs_shape_id' => $row->gtfs_shape_id,
                'geometry_status' => $row->geometry_status,
                'geometry' => $geometry,
                'bbox' => $bbox,
                'source' => 'gtfs',
                'feed_source_id' => (int) $row->feed_source_id,
                'feed_version_id' => (int) $row->feed_version_id,
                'publication_status' => $row->publication_status ?? ($useActiveViews ? 'active' : 'preview'),
                'matching_status' => ($row->mapping_confirmed ?? $official) ? 'confirmed' : 'unverified',
                'official' => $official,
                'stops' => $stops,
            ];
        }, $rows);
    }
}
