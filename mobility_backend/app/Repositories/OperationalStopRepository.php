<?php

namespace App\Repositories;

use Illuminate\Support\Facades\DB;

class OperationalStopRepository
{
    /** Resolve existing confirmed identities only; no candidate matching or writes. */
    public function confirmedPatternCodes(int $lineId, int $cl, int $direction, int $feed, int $pattern): array
    {
        $rows = DB::select("WITH linked AS (
            SELECT DISTINCT o.pattern_sequence,o.gtfs_stop_pk,o.gtfs_stop_id,cp.sptrans_stop_code AS cp
            FROM public.lines l
            JOIN gtfs.operational_journey_pattern_occurrences o ON o.line_id=l.id AND o.source_kind='gtfs_schedule'
            JOIN public.stop_source_references g ON (g.feed_version_id,g.gtfs_stop_pk)=(o.feed_version_id,o.gtfs_stop_pk)
              AND g.external_stop_id=o.gtfs_stop_id AND g.source_kind='gtfs' AND g.status='confirmed' AND g.provider=o.feed_provider
            JOIN public.stop_source_references cp ON cp.stop_id=g.stop_id AND cp.source_kind='sptrans'
              AND cp.provider='sptrans' AND cp.status='confirmed'
            JOIN public.line_stop_sources ls ON ls.line_id=l.id AND ls.stop_id=cp.stop_id
              AND ls.source='sptrans' AND ls.status='confirmed' AND ls.feed_version_id IS NULL
              AND ls.external_line_id=l.sptrans_line_id::text AND ls.external_stop_id=cp.external_stop_id
            WHERE l.id=? AND l.provider='sptrans' AND l.sptrans_line_id=? AND l.sptrans_direction=?
              AND o.feed_version_id=? AND o.pattern_id=?
        ) SELECT *,count(*) OVER (PARTITION BY pattern_sequence) AS codes,
            count(*) OVER (PARTITION BY cp) AS occurrences FROM linked", [$lineId,$cl,$direction,$feed,$pattern]);
        $out = [];
        foreach ($rows as $r) {
            // The provider has no stop-occurrence ID: repeated CPs stay unavailable.
            if ((int) $r->codes === 1 && (int) $r->occurrences === 1) {
                $out[(int) $r->pattern_sequence] = ['stop_id' => $r->gtfs_stop_id, 'cp' => (int) $r->cp];
            }
        }
        return $out;
    }

    public function select(int $lineId, int $cl, ?float $lat, ?float $lng, ?int $stopId, float $radiusKm, int $limit): array
    {
        // Both the official CP and its association with this exact CL must be confirmed.
        $query = DB::table('public.bus_stops as b')
            ->join('public.stop_source_references as s', 's.stop_id', '=', 'b.id')
            ->where('s.provider', 'sptrans')->where('s.source_kind', 'sptrans')->where('s.status', 'confirmed')
            ->whereNotNull('b.position_geom')
            ->whereExists(function ($q) use ($lineId, $cl) {
                $q->selectRaw('1')->from('public.line_stop_sources as ls')
                    ->whereColumn('ls.stop_id', 'b.id')->where('ls.line_id', $lineId)
                    ->where('ls.source', 'sptrans')->where('ls.status', 'confirmed')
                    ->where('ls.external_line_id', (string) $cl)->whereColumn('ls.external_stop_id', 's.external_stop_id');
            });
        if (!(clone $query)->exists()) {
            return ['status' => 'unavailable', 'reason' => 'no_confirmed_stop_association', 'stops' => []];
        }
        $query->selectRaw('b.id AS stop_id,s.sptrans_stop_code,b.name AS stop_name,
            public.ST_Y(b.position_geom) AS lat,public.ST_X(b.position_geom) AS lng');
        if ($lat !== null && $lng !== null) {
            $point = 'public.ST_SetSRID(public.ST_MakePoint(?::float8,?::float8),4326)::public.geography';
            $query->selectRaw("public.ST_Distance(b.position_geog,{$point}) AS passenger_distance_m", [$lng, $lat]);
            if ($stopId === null) {
                $query->whereRaw("public.ST_DWithin(b.position_geog,{$point},?)", [$lng, $lat, $radiusKm * 1000]);
            }
            $query->orderBy('passenger_distance_m');
        } else {
            $query->selectRaw('NULL::float8 AS passenger_distance_m');
        }
        if ($stopId !== null) {
            $query->where('b.id', $stopId);
        }
        $rows = $query->orderBy('b.id')->orderBy('s.sptrans_stop_code')->limit($limit)->get();
        $stops = $rows->map(fn($row) => [
            'stop_id' => (int) $row->stop_id, 'sptrans_stop_code' => (int) $row->sptrans_stop_code,
            'stop_name' => $row->stop_name, 'lat' => (float) $row->lat, 'lng' => (float) $row->lng,
            'passenger_distance_m' => $row->passenger_distance_m === null ? null : (float) $row->passenger_distance_m,
        ])->all();
        return ['status' => $stops ? 'available' : 'unavailable',
            'reason' => $stops ? null : ($stopId === null ? 'no_stops_in_radius' : 'stop_not_confirmed_for_line'), 'stops' => $stops];
    }
}
