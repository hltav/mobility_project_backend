<?php

namespace App\DTOs;

use App\Models\Line;

class LineDTO
{
    public function __construct(
        public readonly int    $id,
        public readonly string $code,
        public readonly string $name,
        public readonly string $origin,
        public readonly string $destination,
        public readonly bool   $circular,
        public readonly int    $sptransId,
        public readonly ?float  $originLat = null,
        public readonly ?float  $originLng = null,
        public readonly array $presentation = [],
    ) {}

    /**
     * Cria um DTO a partir do model Eloquent.
     */
    public static function fromModel(Line $line): self
    {
        $presentation = LinePresentation::forModel($line);
        $coordinates = LinePresentation::originCoordinates($line);

        return new self(
            id: $line->id,
            code: $line->code,
            name: $presentation['name'] ?? (string) $line->name,
            origin: $presentation['origin'] ?? (string) $line->origin,
            destination: $presentation['destination'] ?? (string) $line->destination,
            circular: (bool) $line->circular,
            sptransId: $line->sptrans_id,
            originLat: $coordinates['origin_lat'],
            originLng: $coordinates['origin_lng'],
            presentation: $presentation,
        );
    }

    /**
     * Cria um DTO a partir do payload bruto da SPTrans.
     *
     * Campos SPTrans:
     *  cl  → código da linha (int)
     *  lt  → letreiro (ex: "8000")
     *  tp  → terminus principal
     *  ts  → terminus secundário
     *  lc  → circular (bool)
     */
    public static function fromSptrans(array $data): self
    {
        $tp = $data['tp'] ?? null;
        $ts = $data['ts'] ?? null;
        $presentation = LinePresentation::forLabels($tp, $ts, (int) ($data['sl'] ?? 0), trim("$tp - $ts"));

        return new self(
            id: 0,
            code: $data['lt'] ?? '',
            name: $presentation['name'],
            origin: $presentation['origin'],
            destination: $presentation['destination'],
            circular: (bool) ($data['lc'] ?? false),
            sptransId: $data['cl'] ?? 0,
            presentation: $presentation,
        );
    }

    public function toArray(): array
    {
        return [
            'code'        => $this->code,
            'name'        => $this->name,
            'origin'      => $this->origin,
            'destination' => $this->destination,
            'circular'    => $this->circular,
            'sptrans_id'  => $this->sptransId,
            'origin_lat'  => $this->originLat,
            'origin_lng'  => $this->originLng,
        ] + $this->presentation;
    }
}
