import * as z from 'zod';
import { semanticLineSchema } from './gtfs-catalog';
import type { GtfsCatalog, GtfsPattern } from './gtfs-catalog';

export type PatternMapping = GtfsCatalog['mappings'][number];
type PatternRef = Pick<GtfsPattern, 'feed_version_id' | 'pattern_id'>;
type PatternIdentity = Pick<GtfsPattern, 'feed_version_id' | 'pattern_id' | 'route_id' | 'gtfs_direction_id'>;

export function isCurrentMapping(mapping: PatternMapping, now: number): boolean {
  return (mapping.valid_from === null || Date.parse(mapping.valid_from) <= now)
    && (mapping.valid_until === null || Date.parse(mapping.valid_until) > now);
}

export function identifiesPattern(mapping: PatternMapping, pattern: PatternIdentity): boolean {
  return mapping.feed_version_id === pattern.feed_version_id && mapping.pattern_id === pattern.pattern_id
    && mapping.route_id === pattern.route_id && mapping.gtfs_direction_id === pattern.gtfs_direction_id;
}

export function patternMappingLabel(
  mappings: readonly PatternMapping[], ref: PatternRef, identity: PatternIdentity | undefined, now: number,
): string {
  const matches = mappings.filter((mapping) => mapping.feed_version_id === ref.feed_version_id
    && mapping.pattern_id === ref.pattern_id && isCurrentMapping(mapping, now)
    && (!identity || identifiesPattern(mapping, identity)));
  if (matches.some((mapping) => mapping.status === 'confirmed')) {
    return identity ? 'Associado · confirmado' : 'Mapping confirmado no catálogo';
  }
  if (matches.some((mapping) => mapping.status === 'pending')) return 'Não confirmado · pendente';
  return 'Não associado';
}

export function mappingStatus(mapping: PatternMapping): string {
  switch (mapping.status) {
    case 'confirmed': return 'Confirmado';
    case 'pending': return 'Pendente';
    case 'rejected': return 'Rejeitado';
    default: return mapping.status;
  }
}

const positiveId = z.int().positive();
const direction = z.union([z.literal(0), z.literal(1)]).nullable();
const identity = {
  operational_line_id: positiveId,
  feed_version_id: positiveId,
  route_id: positiveId,
  pattern_id: positiveId,
};

export const mappingReasonLimit = 500;
export const mappingReason = z.string().trim().min(1).refine((value) =>
  Array.from(value).length <= mappingReasonLimit && !value.includes('\0'),
);

export const mappingRequestSchema = z.strictObject({
  ...identity,
  gtfs_direction_id: direction.optional(),
  confirm: z.boolean(),
  reason: mappingReason,
  replace_mapping_id: positiveId.nullable().optional(),
}).refine((value) => value.replace_mapping_id == null || value.confirm);

export type MappingRequest = z.input<typeof mappingRequestSchema>;

export const mappingResultSchema = z.object({
  ...identity,
  gtfs_direction_id: direction,
  id: positiveId,
  status: z.enum(['pending', 'confirmed']),
  valid_from: z.iso.datetime({ offset: true }).nullable(),
  valid_until: z.iso.datetime({ offset: true }).nullable(),
  actor_reference: z.string().nullable(),
  reason: z.string().nullable(),
  replaced_mapping_id: positiveId.nullable(),
  operationally_available: z.boolean(),
  line: semanticLineSchema,
  shape_id: positiveId.nullable(),
  is_derived: z.boolean(),
  stop_count: z.int().nonnegative(),
  origin: z.string().nullable(),
  destination: z.string().nullable(),
});

export type MappingResult = z.infer<typeof mappingResultSchema>;

export const mappingConflictSchema = z.object({
  error: z.string(),
  existing_mapping_ids: z.array(positiveId).optional(),
});
