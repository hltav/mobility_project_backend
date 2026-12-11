import { HttpClient } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';
import { map } from 'rxjs';
import * as z from 'zod';
import { LARAVEL_API_BASE, operationalLineCatalogUrl } from '../../core/api.config';

const id = z.int().positive();
const operationalRecord = z.object({
  id,
  code: z.string().min(1),
  name: z.string().nullable(),
  origin: z.string().nullable(),
  destination: z.string().nullable(),
  provider: z.string().min(1).nullable(),
  sptrans_id: id.nullable(),
  feed_source_id: id.nullable(),
});
const catalogEnvelope = z.object({
  data: z.object({
    total: z.int().nonnegative(),
    records: z.array(operationalRecord),
  }),
});

type OperationalRecord = z.infer<typeof operationalRecord>;

export interface PublicLine {
  readonly key: string;
  readonly code: string;
  readonly label: string;
  readonly searchText: string;
  readonly operationalIds: ReadonlySet<number>;
}

export interface LineCatalog {
  readonly total: number;
  readonly loadedRecords: number;
  readonly hasDuplicates: boolean;
  readonly lines: readonly PublicLine[];
}

export function lineSearchText(value: string): string {
  return value.normalize('NFD').replace(/\p{Diacritic}/gu, '').toLocaleLowerCase('pt-BR').trim();
}

const collator = new Intl.Collator('pt-BR', { numeric: true, sensitivity: 'base' });

function groupPublicLines(records: ReadonlyMap<number, OperationalRecord>): PublicLine[] {
  const groups = new Map<string, { source: string | null; records: OperationalRecord[] }>();
  for (const record of records.values()) {
    // The canonical schema only permits SPTrans IDs on SPTrans operational records.
    const provider = record.provider ?? (record.sptrans_id != null ? 'sptrans' : null);
    const source = record.feed_source_id != null ? 'Fonte ' + record.feed_source_id : provider;
    const key = JSON.stringify([record.code, record.feed_source_id != null
      ? ['feed', record.feed_source_id] : ['provider', provider]]);
    const group = groups.get(key);
    if (group) group.records.push(record);
    else groups.set(key, { source, records: [record] });
  }

  const codes = new Map<string, number>();
  for (const { records } of groups.values()) {
    const code = records[0].code;
    codes.set(code, (codes.get(code) ?? 0) + 1);
  }

  return Array.from(groups, ([key, group]) => {
    const ordered = [...group.records].sort((a, b) =>
      endpointCount(b) - endpointCount(a) || a.id - b.id);
    const line = ordered[0];
    const terminals = (line.origin || '—') + ' / ' + (line.destination || '—');
    const source = (codes.get(line.code) ?? 0) > 1 ? ' · ' + (group.source ?? 'Fonte não informada') : '';
    return {
      key,
      code: line.code,
      label: line.code + ' — ' + terminals + source,
      searchText: lineSearchText([line.code, group.source, ...ordered.flatMap((item) =>
        [item.name, item.origin, item.destination])].join(' ')),
      operationalIds: new Set(ordered.map((item) => item.id)),
    };
  }).sort((a, b) => collator.compare(a.code, b.code) || collator.compare(a.label, b.label));
}

function endpointCount(record: OperationalRecord): number {
  return Number(!!record.origin) + Number(!!record.destination);
}

@Injectable({ providedIn: 'root' })
export class OperationalLineCatalog {
  private readonly http = inject(HttpClient);
  private readonly url = operationalLineCatalogUrl(inject(LARAVEL_API_BASE));

  load() {
    return this.http.get<unknown>(this.url, {
      headers: { Accept: 'application/json' },
      timeout: 20000,
    }).pipe(map((response): LineCatalog => {
      const { total, records } = catalogEnvelope.parse(response).data;
      const unique = new Map(records.map((record) => [record.id, record]));
      return {
        total,
        loadedRecords: unique.size,
        hasDuplicates: unique.size !== records.length,
        lines: groupPublicLines(unique),
      };
    }));
  }
}
