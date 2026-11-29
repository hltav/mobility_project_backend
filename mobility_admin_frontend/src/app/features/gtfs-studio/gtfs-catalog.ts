import * as z from 'zod';

export const routeCode = z.string().regex(/^[A-Za-z0-9][A-Za-z0-9.-]{0,31}$/);
export const derivedCode = z.string().regex(/^[1-9][0-9]*\.[1-9][0-9]*$/);
const id = z.int().positive();
const semanticStatus = z.enum(['expected', 'missing_labels', 'coincident_labels', 'unknown_direction']);

export const semanticStatusLabels: Record<z.infer<typeof semanticStatus>, string> = {
  expected: 'Sentido esperado',
  missing_labels: 'Descrição incompleta',
  coincident_labels: 'Origem e destino coincidentes',
  unknown_direction: 'Sentido indeterminado',
};

export const semanticLineSchema = z.object({
  id,
  cl: id.nullable(),
  sl: z.int().nullable(),
  code: routeCode,
  is_circular: z.boolean().nullable(),
  tp: z.string().nullable(),
  ts: z.string().nullable(),
  expected_origin: z.string().nullable(),
  expected_destination: z.string().nullable(),
  oriented_description: z.string().nullable(),
  semantic_provenance: z.string(),
  semantic_status: semanticStatus,
  origin: z.string().nullable(),
  destination: z.string().nullable(),
});
export type SemanticLine = z.infer<typeof semanticLineSchema>;

const latitude = z.number().min(-90).max(90);
const longitude = z.number().min(-180).max(180);

export const lineStringSchema = z.object({
  type: z.literal('LineString'),
  coordinates: z.array(z.tuple([longitude, latitude])).min(2),
});
export type GtfsLineString = z.infer<typeof lineStringSchema>;

const stop = z.object({
  sequence: z.int().nonnegative(),
  gtfs_stop_id: z.string(),
  name: z.string().nullable(),
  lat: latitude.nullable(),
  lng: longitude.nullable(),
});
const patternView = z.object({
  pattern_id: id,
  feed_version_id: id,
  route_id: id,
  gtfs_direction_id: z.int().nullable(),
  headsign: z.string().nullable(),
  shape_id: id.nullable(),
  gtfs_shape_id: z.string().nullable(),
  geometry: lineStringSchema.nullable(),
});
const pattern = patternView.extend({
  gtfs_headsign: z.string().nullable(),
  first_stop: stop.nullable(),
  last_stop: stop.nullable(),
  trips: z.array(z.object({ trip_id: id, gtfs_trip_id: z.string(), service_id: id })),
  stops: z.array(stop),
});
const derivedStop = stop.omit({ sequence: true }).extend({ pattern_sequence: z.int().nonnegative() })
  .transform(({ pattern_sequence, ...item }) => ({ ...item, sequence: pattern_sequence }));
export const derivedPreviewSchema = z.object({
  preview_only: z.literal(true),
  operational_line_id: id,
  patterns: z.tuple([patternView.extend({
    gtfs_route_id: z.string().nullable(),
    derived_pattern_code: derivedCode,
    stops: z.array(derivedStop),
    origin: derivedStop.nullable(),
    destination: derivedStop.nullable(),
  })]),
});
export type DerivedPattern = z.infer<typeof derivedPreviewSchema>['patterns'][0];

export const catalogSchema = z.object({
  code: routeCode,
  lines: z.array(semanticLineSchema),
  routes: z.array(z.object({
    id,
    feed_version_id: id,
    gtfs_route_id: z.string(),
    short_name: z.string().nullable(),
  })),
  patterns: z.array(pattern),
  mappings: z.array(z.object({
    id,
    line_id: id,
    feed_version_id: id,
    route_id: id,
    pattern_id: id.nullable(),
    gtfs_direction_id: z.int().nullable(),
    status: z.string(),
    matching_method: z.string(),
    valid_from: z.string().nullable(),
    valid_until: z.string().nullable(),
  })),
  derivations: z.array(z.object({
    line_id: id,
    feed_version_id: id,
    pattern_id: id,
    source_feed_version_id: id,
    parent_pattern_id: id,
    derived_pattern_code: derivedCode,
  })),
});

export type GtfsCatalog = z.infer<typeof catalogSchema>;
export type GtfsPattern = z.infer<typeof pattern>;
export type DerivedPatternRef = GtfsCatalog['derivations'][number];
export type StopOccurrence = z.infer<typeof stop>;

export function patternKey(pattern: Pick<GtfsPattern, 'feed_version_id' | 'pattern_id'>): string {
  return pattern.feed_version_id + ':' + pattern.pattern_id;
}
