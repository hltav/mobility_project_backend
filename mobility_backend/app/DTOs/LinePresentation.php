<?php

namespace App\DTOs;

use App\Models\Line;

final class LinePresentation
{
    /** Keep in step with Processor sptrans.DescribeLine. Only presentation fields belong here. */
    public static function forModel(Line $line): array
    {
        if ($line->provider !== 'sptrans') {
            return [];
        }

        return self::forLabels(
            $line->headsign_primary_to_secondary,
            $line->headsign_secondary_to_primary,
            (int) $line->sptrans_direction,
            (string) $line->name,
        );
    }

    public static function forLabels(?string $tp, ?string $ts, int $sl, string $fallbackName): array
    {
        [$origin, $destination] = match ($sl) {
            1 => [self::label($ts), self::label($tp)],
            2 => [self::label($tp), self::label($ts)],
            default => [null, null],
        };

        $description = $origin !== null && $destination !== null ? "$origin — $destination" : null;
        $status = match (true) {
            $sl !== 1 && $sl !== 2 => 'unknown_direction',
            $description === null => 'missing_labels',
            self::comparable($origin) === self::comparable($destination) => 'coincident_labels',
            default => 'expected',
        };

        return [
            'name' => $description !== null ? "$origin - $destination" : ($origin ?? $destination ?? $fallbackName),
            'origin' => $origin ?? '',
            'destination' => $destination ?? '',
            'tp' => $tp,
            'ts' => $ts,
            'expected_origin' => $origin,
            'expected_destination' => $destination,
            'oriented_description' => $description,
            'semantic_status' => $status,
            'semantic_provenance' => 'sptrans_tp_ts_sl_v1',
        ];
    }

    public static function originCoordinates(Line $line): array
    {
        // The existing geocoder stores the TP point. Only SL 2 uses TP as origin.
        $useStored = $line->provider !== 'sptrans'
            || ((int) $line->sptrans_direction === 2 && self::label($line->headsign_primary_to_secondary) !== null);

        return [
            'origin_lat' => $useStored ? $line->origin_lat : null,
            'origin_lng' => $useStored ? $line->origin_lng : null,
        ];
    }

    private static function label(?string $label): ?string
    {
        $trimmed = preg_replace('/^[\s\p{Z}]+|[\s\p{Z}]+$/u', '', $label ?? '');

        return $trimmed === '' ? null : $trimmed;
    }

    private static function comparable(string $label): string
    {
        return mb_strtolower(preg_replace('/[\s\p{Z}]+/u', ' ', $label), 'UTF-8');
    }
}
