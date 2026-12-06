import { HttpClient } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';
import { map } from 'rxjs';
import * as z from 'zod';
import { gtfsDerivedPreviewBase, gtfsStudioBase, LARAVEL_API_BASE } from '../../core/api.config';

import { catalogSchema, derivedCode, derivedPreviewSchema, lineStringSchema, routeCode, semanticLineSchema } from './gtfs-catalog';
import {
  mappingRequestSchema, mappingResultSchema, operationalApprovalRequestSchema, operationalApprovalResultSchema,
  operationalApprovalStateSchema, operationalDecisionRequestSchema, operationalRevocationResultSchema,
  type MappingRequest, type OperationalApprovalRequest, type OperationalDecisionRequest,
} from './pattern-mapping';

const approvalsPath = '/operational-mapping-approvals';
const positiveId = z.int().positive();
const nonnegative = z.int().nonnegative();
const planHash = z.string().regex(/^[a-f0-9]{64}$/);
const planSchema = z.strictObject({
  code: routeCode,
  source_feed_version_id: positiveId,
  parent_pattern_id: positiveId,
  evidence_reference: z.string().max(500).optional(),
  segments: z.array(z.strictObject({
    operational_line_id: positiveId,
    source_start_sequence: nonnegative,
    source_end_sequence: positiveId,
    geometry_start_anchor: nonnegative.optional(),
    geometry_end_anchor: nonnegative.optional(),
  })).min(2).max(8),
});
export type NormalizationPlan = z.infer<typeof planSchema>;

const position = z.object({ sequence: nonnegative, lat: z.number(), lng: z.number() });
const occurrence = position.extend({ gtfs_stop_id: z.string(), name: z.string() });
const anchorOption = z.object({ anchor: nonnegative, score_m: z.number().nonnegative(), position });
const previewSegment = z.object({
  derived_pattern_code: derivedCode,
  line: semanticLineSchema,
  geometry: lineStringSchema,
  length_m: z.number().positive(),
  stops: z.array(occurrence),
  origin: occurrence,
  destination: occurrence,
  geometry_start_anchor: nonnegative,
  geometry_end_anchor: nonnegative,
});
const previewBase = z.object({ plan: planSchema, alerts: z.array(z.string()) });
const preview = z.discriminatedUnion('status', [
  previewBase.extend({
    status: z.literal('requires_anchor_selection'),
    anchor_alternatives: z.record(z.string().regex(/^\d+$/), z.array(anchorOption).min(1)),
  }),
  previewBase.extend({
    status: z.literal('validated'),
    plan_hash: planHash,
    segments: z.array(previewSegment).min(2).max(8),
  }),
]);
export type NormalizationPreview = z.infer<typeof preview>;
export type ValidatedPreview = Extract<NormalizationPreview, { status: 'validated' }>;
const jobState = z.enum(['running', 'succeeded', 'failed']);
const job = z.looseObject({
  id: positiveId,
  actor: z.string(),
  state: jobState,
  plan_hash: planHash,
  feed_version_id: positiveId.nullable(),
  error_code: z.string().nullable(),
  created_at: z.string(),
  finished_at: z.string().nullable(),
});
const jobDetail = job.extend({
  plan: planSchema,
  patterns: z.array(z.object({
    pattern_id: positiveId, feed_version_id: positiveId, parent_pattern_id: positiveId,
    derived_pattern_code: derivedCode, operational_line_id: positiveId, stop_count: nonnegative,
  })).nullable(),
});
export type NormalizationJob = z.infer<typeof jobDetail>;
const submission = z.object({ id: positiveId, state: jobState.optional() });

@Injectable({ providedIn: 'root' })
export class GtfsStudioApi {
  private readonly http = inject(HttpClient);
  private readonly apiBase = inject(LARAVEL_API_BASE);
  private readonly base = gtfsStudioBase(this.apiBase);

  catalog(code: string) {
    const pathCode = encodeURIComponent(routeCode.parse(code));
    return this.request('GET', '/routes/' + pathCode, catalogSchema);
  }

  preview(plan: NormalizationPlan) {
    return this.request('POST', '/normalizations/preview', preview, planSchema.parse(plan));
  }

  submit(plan: NormalizationPlan, hash: string) {
    return this.request('POST', '/normalizations', submission, {
      plan: planSchema.parse(plan),
      plan_hash: planHash.parse(hash),
    });
  }

  saveMapping(input: MappingRequest) {
    return this.request('POST', '/line-route-mappings', mappingResultSchema, mappingRequestSchema.parse(input));
  }

  operationalApproval(id: number) {
    return this.request('GET', approvalsPath + '/' + positiveId.parse(id), operationalApprovalStateSchema);
  }

  approveOperationalMapping(input: OperationalApprovalRequest) {
    return this.request('POST', approvalsPath, operationalApprovalResultSchema, operationalApprovalRequestSchema.parse(input));
  }

  revokeOperationalMapping(id: number, input: OperationalDecisionRequest) {
    return this.request('POST', approvalsPath + '/' + positiveId.parse(id) + '/revoke',
      operationalRevocationResultSchema, operationalDecisionRequestSchema.parse(input));
  }

  history() {
    return this.request('GET', '/normalizations', z.array(job));
  }

  detail(id: number) {
    return this.request('GET', '/normalizations/' + positiveId.parse(id), jobDetail);
  }

  derived(feed: number, line: number, code: string) {
    const path = '/' + positiveId.parse(feed) + '/lines/' + positiveId.parse(line)
      + '/derived-patterns/' + encodeURIComponent(derivedCode.parse(code));
    return this.request('GET', path, derivedPreviewSchema, undefined, gtfsDerivedPreviewBase(this.apiBase));
  }

  private request<T extends z.ZodType>(
    method: 'GET' | 'POST', path: string, schema: T, body?: object, base = this.base,
  ) {
    return this.http.request<unknown>(method, base + path, {
      body,
      timeout: 40000,
      headers: { Accept: 'application/json' },
    }).pipe(map((response) => schema.parse(z.object({ data: z.unknown() }).parse(response).data)));
  }
}
