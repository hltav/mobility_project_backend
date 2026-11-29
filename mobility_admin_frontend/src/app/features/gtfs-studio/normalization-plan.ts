import type { GtfsPattern } from './gtfs-catalog';
import type { NormalizationPlan } from './gtfs-studio.api';

export const segmentColors = ['#60a5fa', '#34d399', '#fbbf24', '#c084fc', '#fb7185', '#22d3ee', '#f97316', '#a3e635'];
export const minSegments = 2;
export const maxSegments = 8;

export interface SegmentDraft {
  readonly id: number;
  readonly start: number | null;
  readonly end: number | null;
  readonly line: number | null;
}

export type Boundary = 'start' | 'end';

export function updateBoundary(segments: readonly SegmentDraft[], id: number, end: Boundary, index: number) {
  const offset = segments.findIndex((segment) => segment.id === id);
  if (offset < 0) return segments;

  const shared = end === 'start' ? offset - 1 : offset + 1;
  const opposite = end === 'start' ? 'end' : 'start';
  return segments.map((segment, position) => {
    if (position === offset) return { ...segment, [end]: index };
    if (position === shared) return { ...segment, [opposite]: index };
    return segment;
  });
}

export function buildNormalizationPlan(
  code: string, pattern: GtfsPattern, drafts: readonly SegmentDraft[],
  eligible: ReadonlySet<number>, anchors: ReadonlyMap<number, number>,
): { plan: NormalizationPlan } | { error: string } {
  if (!pattern.geometry || pattern.stops.length < 3) {
    return { error: 'O pattern precisa de uma geometria válida e pelo menos três ocorrências.' };
  }
  if (drafts.length < minSegments || drafts.length > maxSegments) {
    return { error: 'O plano deve ter de 2 a 8 segmentos.' };
  }
  if (drafts[0].start !== 0 || drafts[drafts.length - 1].end !== pattern.stops.length - 1) {
    return { error: 'Os segmentos devem cobrir da primeira à última ocorrência do pattern original.' };
  }

  const seen = new Set<number>();
  const segments: NormalizationPlan['segments'] = [];
  for (const [index, draft] of drafts.entries()) {
    if (draft.line === null || !eligible.has(draft.line) || seen.has(draft.line)) {
      return { error: 'Associe uma linha operacional elegível e distinta a cada segmento.' };
    }
    const start = draft.start === null ? undefined : pattern.stops[draft.start];
    const end = draft.end === null ? undefined : pattern.stops[draft.end];
    if (!start || !end || end.sequence <= start.sequence
      || (index > 0 && drafts[index - 1].end !== draft.start)) {
      return { error: 'Selecione limites em ordem crescente. Segmentos vizinhos devem compartilhar a ocorrência de divisão.' };
    }

    const first = index > 0 ? anchors.get(start.sequence) : undefined;
    const last = index < drafts.length - 1 ? anchors.get(end.sequence) : undefined;
    segments.push({
      operational_line_id: draft.line,
      source_start_sequence: start.sequence,
      source_end_sequence: end.sequence,
      ...(first !== undefined ? { geometry_start_anchor: first } : {}),
      ...(last !== undefined ? { geometry_end_anchor: last } : {}),
    });
    seen.add(draft.line);
  }

  return { plan: { code, source_feed_version_id: pattern.feed_version_id, parent_pattern_id: pattern.pattern_id, segments } };
}
