import { HttpClient } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';
import { EMPTY, expand, map, scan } from 'rxjs';
import * as z from 'zod';
import { LARAVEL_API_BASE, operationalLinesUrl } from '../../core/api.config';

const id = z.int().positive();
const operationalRecord = z.object({
  id,
  code: z.string().min(1),
  name: z.string().nullable().optional(),
  origin: z.string().nullable(),
  destination: z.string().nullable(),
  provider: z.string().min(1).nullish(),
  sptrans_id: id.nullish(),
  feed_source_id: id.nullish(),
});
const pageEnvelope = z.object({
  data: z.object({
    current_page: id,
    last_page: id,
    total: z.int().nonnegative(),
    data: z.array(operationalRecord),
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

export interface LineCatalogProgress {
  readonly page: number;
  readonly lastPage: number;
  readonly total: number;
  readonly loadedRecords: number;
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
  private readonly url = operationalLinesUrl(inject(LARAVEL_API_BASE));

  load() {
    return this.readPage(1).pipe(
      expand((page) => page.current_page < page.last_page ? this.readPage(page.current_page + 1) : EMPTY),
      scan((state, page) => {
        const records = new Map(state.records);
        for (const record of page.data) records.set(record.id, record);
        return { page: page.current_page, lastPage: page.last_page, total: page.total, records };
      }, { page: 0, lastPage: 0, total: 0, records: new Map<number, OperationalRecord>() }),
      map(({ page, lastPage, total, records }): LineCatalogProgress => ({
        page, lastPage, total, loadedRecords: records.size, lines: groupPublicLines(records),
      })),
    );
  }

  private readPage(page: number) {
    // Catalog scope belongs to this request once Laravel exposes a municipality filter.
    return this.http.get<unknown>(this.url, {
      params: { page, per_page: 100 },
      headers: { Accept: 'application/json' },
      timeout: 20000,
    }).pipe(map((response) => {
      const result = pageEnvelope.parse(response).data;
      if (result.current_page !== page) throw new Error('Página do catálogo incompatível com a solicitação.');
      return result;
    }));
  }
}
