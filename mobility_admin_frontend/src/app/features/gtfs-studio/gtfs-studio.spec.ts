import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Component, input, output } from '@angular/core';
import { type ComponentFixture, TestBed } from '@angular/core/testing';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { PWA_BASE_URL } from '../../core/pwa.config';
import type { VehiclePosition } from './vehicle-evidence';
import type { GtfsPattern, SemanticLine } from './gtfs-catalog';
import { GtfsPatternMap } from './gtfs-pattern-map';
import { GtfsStudio } from './gtfs-studio';
import type { OperationalApprovalState, PatternMapping } from './pattern-mapping';

@Component({ selector: 'ot-gtfs-pattern-map', template: '' })
class MapStub {
  readonly pattern = input.required<GtfsPattern>();
  readonly selected = input<number | null>(null);
  readonly occurrenceSelected = output<number>();
  readonly marks = input<ReadonlyMap<number, readonly string[]>>(new Map());
  readonly traces = input<readonly unknown[]>([]);
  readonly vehicles = input<readonly VehiclePosition[]>([]);
  readonly cartographicStyle = input<string>('auto');
  readonly styleChanged = output<string>();
}

const code = '91A-02';
const url = '/api/v1/admin/gtfs/routes/' + code;
function semanticLine(
  id: number, origin: string | null, destination: string | null, overrides: Partial<SemanticLine> = {},
): SemanticLine {
  return {
    id, code, cl: 1234, sl: 1, is_circular: true, tp: destination, ts: origin,
    origin, destination, expected_origin: origin, expected_destination: destination,
    oriented_description: origin && destination ? origin + ' — ' + destination : null,
    semantic_status: origin && destination ? 'expected' : 'missing_labels',
    semantic_provenance: 'sptrans_tp_ts_sl_admin_preview_v1',
    ...overrides,
  };
}

const repeatedStop = { gtfs_stop_id: 'repeat-stop', name: 'Terminal', lat: -23, lng: -46 };
const firstPattern: GtfsPattern = {
  pattern_id: 3, feed_version_id: 1, route_id: 5, gtfs_direction_id: 0, headsign: 'Terminal',
  gtfs_headsign: 'Terminal', first_stop: { ...repeatedStop, sequence: 4 }, last_stop: { ...repeatedStop, sequence: 19 },
  shape_id: 41, gtfs_shape_id: 'shape-a',
  geometry: { type: 'LineString', coordinates: [[-46, -23], [-46.05, -23.05], [-46.1, -23.1]] },
  trips: [{ trip_id: 50, gtfs_trip_id: 'trip-a', service_id: 51 }],
  stops: [{ ...repeatedStop, sequence: 4 }, { ...repeatedStop, sequence: 19 }],
};
const secondPattern: GtfsPattern = {
  ...firstPattern, pattern_id: 6, headsign: null, gtfs_headsign: null, first_stop: null, last_stop: null, shape_id: null, gtfs_shape_id: null,
  geometry: null, trips: [], stops: [{ ...repeatedStop, sequence: 7, lat: null, lng: null }],
};
const catalog = {
  code,
  lines: [semanticLine(11, 'Bairro', 'Centro')],
  routes: [{ id: 5, feed_version_id: 1, gtfs_route_id: 'route-a', short_name: code }],
  patterns: [firstPattern, secondPattern],
  mappings: [{ id: 20, line_id: 11, feed_version_id: 1, route_id: 5, pattern_id: 3,
    gtfs_direction_id: 0, status: 'confirmed', matching_method: 'manual', valid_from: null, valid_until: null }],
  derivations: [{ line_id: 11, feed_version_id: 2, pattern_id: 8, source_feed_version_id: 1,
    parent_pattern_id: 3, derived_pattern_code: '3.1' }],
};

let fixture: ComponentFixture<GtfsStudio>;
let root: HTMLElement;
let http: HttpTestingController;
let seededLines: boolean;

const listingUrl = '/api/v1/admin/gtfs/catalog/lines';
const operationalRecords = [
  { id: 11, code, sptrans_id: 1234, origin: 'Bairro', destination: 'Centro' },
  { id: 21, code: '92B', origin: 'Praça', destination: null },
  { id: 71, code: '!', origin: null, destination: null },
  { id: 12, code, sptrans_id: 3210, origin: 'Centro', destination: 'Bairro' },
  { id: 14, code: '1014-10', sptrans_id: 35377, origin: 'Morro Doce', destination: 'CPTM Perus' },
  { id: 32, code: '8', origin: 'São Bento', destination: 'Parque' },
];

beforeEach(() => {
  seededLines = false;
  TestBed.configureTestingModule({
    imports: [GtfsStudio],
    providers: [
      provideHttpClient(), provideHttpClientTesting(),
      { provide: PWA_BASE_URL, useValue: 'https://passageiro.example/pwa/' },
    ],
  }).overrideComponent(GtfsStudio, {
    remove: { imports: [GtfsPatternMap] },
    add: { imports: [MapStub] },
  });
  fixture = TestBed.createComponent(GtfsStudio);
  root = fixture.nativeElement;
  http = TestBed.inject(HttpTestingController);
  fixture.detectChanges();
});

afterEach(() => http.verify());

function query<T extends HTMLElement>(selector: string): T {
  const element = root.querySelector<T>(selector);
  if (!element) throw new Error('Elemento ausente: ' + selector);
  return element;
}

function catalogEnvelope(records: readonly {
  id: number; code: string; origin: string | null; destination: string | null;
  provider?: string; sptrans_id?: number | null; feed_source_id?: number;
}[], total = records.length) {
  return { data: { total, records: records.map((record) => ({
    name: null, provider: null, sptrans_id: null, feed_source_id: null, ...record,
  })) } };
}

function seedLines(): void {
  if (seededLines) return;
  http.expectOne(listingUrl).flush(catalogEnvelope(operationalRecords));
  fixture.detectChanges();
  seededLines = true;
}

function selectLine(value: string): void {
  const select = query<HTMLSelectElement>('#gtfs-line');
  const option = Array.from(select.options).find((item) => item.textContent?.startsWith(value + ' —'));
  if (!option) throw new Error('Linha ausente na lista: ' + value);
  changeSelect('#gtfs-line', option.value);
}

function search(value: string): void {
  seedLines();
  selectLine(value);
  query('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  fixture.detectChanges();
}

test('consulta a linha selecionada e preserva ocorrências repetidas na ordem do catálogo', () => {
  search(code);
  expect(query('[role="status"]').textContent).toContain('Consultando');
  http.expectOne(url).flush({ data: catalog });
  fixture.detectChanges();
  expect(query('#catalog-title').textContent).toContain(code);
  expect(Array.from(root.querySelectorAll('.stop-sequence')).map((item) => item.textContent)).toEqual(['4', '19']);
  expect(root.textContent).toContain('trip-a');
  const map = fixture.debugElement.query((node) => node.componentInstance instanceof MapStub).componentInstance as MapStub;
  expect(map.pattern().geometry).toEqual(firstPattern.geometry);

  const rows = root.querySelectorAll<HTMLButtonElement>('.stop-row');
  rows[1].click();
  fixture.detectChanges();
  expect(map.selected()).toBe(1);

  map.occurrenceSelected.emit(0);
  fixture.detectChanges();
  expect(rows[0].getAttribute('aria-pressed')).toBe('true');
  expect(rows[1].getAttribute('aria-pressed')).toBe('false');

  const select = query<HTMLSelectElement>('#gtfs-pattern');
  select.value = '1:6';
  select.dispatchEvent(new Event('change'));
  fixture.detectChanges();
  expect(map.pattern().pattern_id).toBe(6);
  expect(map.selected()).toBe(null);
  expect(query('.stop-sequence').textContent).toBe('7');
  expect(query('.stop-row').textContent).toContain('Sem coordenadas');
  expect(root.textContent).toContain('Derivações de outros patterns');
  expect(query<HTMLTableRowElement>('section[aria-labelledby="operational-lines"] tbody tr').cells[6].textContent?.trim()).toBe('—');
});

test('mantém mapa e paradas acessíveis ao abrir os identificadores técnicos', () => {
  search(code);
  http.expectOne(url).flush({ data: catalog });
  fixture.detectChanges();

  const map = query('ot-gtfs-pattern-map');
  const stops = query('[aria-labelledby="studio-stops-title"]');
  const technical = query<HTMLDetailsElement>('details.pattern-details');
  expect(technical.open).toBe(false);
  expect(technical.textContent).toContain('GTFS Shape ID');
  expect(technical.textContent).toContain('shape-a');

  technical.open = true;
  fixture.detectChanges();
  expect(query('ot-gtfs-pattern-map')).toBe(map);
  expect(query('[aria-labelledby="studio-stops-title"]')).toBe(stops);
  expect(stops.querySelectorAll('.stop-row')).toHaveLength(2);
});

test('distingue linha cadastrada sem GTFS, indisponibilidade e código incompatível', () => {
  search('!');
  http.expectNone(url);
  expect(query('[role="alert"]').textContent).toContain('fora do formato aceito');
  search(code);
  http.expectOne(url).flush({ error: 'gtfs_selection_not_found' }, { status: 404, statusText: 'Not Found' });
  fixture.detectChanges();
  expect(query('[role="status"]').textContent).toContain('está cadastrada, mas não tem GTFS');
  search(code);
  http.expectOne(url).flush({ error: 'gtfs_studio_unavailable' }, { status: 503, statusText: 'Unavailable' });
  fixture.detectChanges();
  expect(query('[role="alert"]').textContent).toContain('temporariamente indisponível');
});

test('descarta a pesquisa anterior e alerta quando o contrato é incompatível', () => {
  search(code);
  const obsolete = http.expectOne(url);
  search('92B');
  expect(obsolete.cancelled).toBe(true);
  http.expectOne('/api/v1/admin/gtfs/routes/92B').flush({ data: { code: '92B', lines: [] } });
  fixture.detectChanges();
  expect(query('[role="alert"]').textContent).toContain('formato inesperado');
});

const previewUrl = '/api/v1/admin/gtfs/normalizations/preview';
const editablePattern: GtfsPattern = {
  ...firstPattern,
  stops: [...firstPattern.stops,
    { ...repeatedStop, sequence: 35 }, { ...repeatedStop, sequence: 50 }],
};
const editableCatalog = {
  ...catalog,
  patterns: [editablePattern, secondPattern],
  lines: [...catalog.lines,
    semanticLine(12, 'Centro', 'Bairro', { cl: 3210, sl: 2 }),
    semanticLine(13, 'Bairro', 'Terminal', { cl: 4321 })],
};

function clickButton(label: string): void {
  const button = Array.from(root.querySelectorAll<HTMLButtonElement>('button'))
    .find((item) => item.textContent?.trim() === label);
  if (!button) throw new Error('Botão ausente: ' + label);
  button.click();
  fixture.detectChanges();
}

function openEditor(): void {
  search(code);
  http.expectOne(url).flush({ data: editableCatalog });
  fixture.detectChanges();
  clickButton('Criar patterns derivados');
}

function changeSelect(selector: string, value: string): void {
  const select = query<HTMLSelectElement>(selector);
  select.value = value;
  select.dispatchEvent(new Event('change'));
  fixture.detectChanges();
}

test('envia a sequência da ocorrência repetida, aplica a âncora sugerida e plota a geometria da prévia', () => {
  openEditor();
  clickButton('Fim —');
  query<HTMLButtonElement>('.studio-stops li:nth-child(2) button').click();
  fixture.detectChanges();
  const map = fixture.debugElement.query((node) => node.componentInstance instanceof MapStub).componentInstance as MapStub;
  expect(map.marks().get(1)).toHaveLength(2);
  expect(root.textContent).toContain('Início 19');
  changeSelect('.editor-segment:nth-child(1) select', '11');
  changeSelect('.editor-segment:nth-child(2) select', '12');

  clickButton('Gerar prévia');
  const request = http.expectOne(previewUrl);
  const plan = {
    code, source_feed_version_id: 1, parent_pattern_id: 3,
    segments: [
      { operational_line_id: 11, source_start_sequence: 4, source_end_sequence: 19 },
      { operational_line_id: 12, source_start_sequence: 19, source_end_sequence: 50 },
    ],
  };
  expect(request.request.method).toBe('POST');
  expect(request.request.body).toEqual(plan);
  const split = editablePattern.stops[1];
  request.flush({ data: { plan, status: 'requires_anchor_selection', alerts: [],
    anchor_alternatives: { '19': [{ anchor: 26, score_m: 12, position: split }] },
  } });
  fixture.detectChanges();
  changeSelect('#shape-anchor-19', '26');
  clickButton('Gerar prévia');
  const anchored = http.expectOne(previewUrl);
  const anchoredPlan = { ...plan, segments: [
    { ...plan.segments[0], geometry_end_anchor: 26 },
    { ...plan.segments[1], geometry_start_anchor: 26 },
  ] };
  expect(anchored.request.body).toEqual(anchoredPlan);
  anchored.flush({ data: {
    plan: anchoredPlan, status: 'validated', plan_hash: 'a'.repeat(64), alerts: [],
    segments: anchoredPlan.segments.map((segment, index) => ({
      derived_pattern_code: '3.' + (index + 1),
      line: index === 0
        ? semanticLine(11, 'Terminal da prévia', 'Estação da prévia')
        : editableCatalog.lines[index],
      geometry: editablePattern.geometry, length_m: 1200, stops: [split],
      origin: split, destination: split, geometry_start_anchor: index ? 26 : 0, geometry_end_anchor: index ? 44 : 26,
    })),
  } });
  fixture.detectChanges();
  expect(query('.editor-preview').textContent).toContain('Prévia validada');
  expect(map.traces()).toHaveLength(2);
  expect(query('.editor-preview').textContent).toContain('Terminal da prévia — Estação da prévia');
  expect(query('.editor-preview').textContent).toContain('Primeira parada GTFS Terminal');
  expect(query('.editor-preview [title]').getAttribute('title')).toBe('sptrans_tp_ts_sl_admin_preview_v1');
  http.expectNone('/api/v1/admin/gtfs/normalizations');
});

test('permite adicionar, remover e redefinir segmentos, e descarta o editor ao cancelar ou trocar de pattern', () => {
  openEditor();
  clickButton('Adicionar segmento');
  expect(root.querySelectorAll('.editor-segment')).toHaveLength(3);
  query<HTMLButtonElement>('[aria-label="Remover segmento 2"]').click();
  fixture.detectChanges();
  expect(root.querySelectorAll('.editor-segment')).toHaveLength(2);
  clickButton('Adicionar segmento');
  clickButton('Redefinir');
  expect(root.querySelectorAll('.editor-segment')).toHaveLength(2);
  clickButton('Cancelar');
  expect(root.querySelector('ot-derived-pattern-editor')).toBeNull();

  clickButton('Criar patterns derivados');
  clickButton('Adicionar segmento');
  clickButton('Fim —');
  query<HTMLButtonElement>('.studio-stops li:nth-child(2) button').click();
  fixture.detectChanges();
  clickButton('Fim —');
  query<HTMLButtonElement>('.studio-stops li:nth-child(3) button').click();
  fixture.detectChanges();
  changeSelect('.editor-segment:nth-child(1) select', '11');
  changeSelect('.editor-segment:nth-child(2) select', '12');
  changeSelect('.editor-segment:nth-child(3) select', '13');
  clickButton('Gerar prévia');
  const pending = http.expectOne(previewUrl);
  expect(pending.request.body.segments).toHaveLength(3);
  changeSelect('#gtfs-pattern', '1:6');
  expect(root.querySelector('ot-derived-pattern-editor')).toBeNull();
  expect(pending.cancelled).toBe(true);
});

test('aceita divisão pela ocorrência escolhida no mapa e rejeita linhas operacionais duplicadas', () => {
  openEditor();
  const map = fixture.debugElement.query((node) => node.componentInstance instanceof MapStub).componentInstance as MapStub;
  clickButton('Fim —');
  map.occurrenceSelected.emit(2);
  fixture.detectChanges();
  expect(query('.studio-stops li:nth-child(3) button').getAttribute('aria-pressed')).toBe('true');
  expect(root.textContent).toContain('Início 35');
  changeSelect('.editor-segment:nth-child(1) select', '11');
  changeSelect('.editor-segment:nth-child(2) select', '11');
  clickButton('Gerar prévia');
  expect(query('.editor-error').textContent).toContain('elegível e distinta');
  http.expectNone(previewUrl);
});

const submitUrl = '/api/v1/admin/gtfs/normalizations';
const detailUrl = submitUrl + '/72';
const planHash = 'a'.repeat(64);
const resolvedPlan = {
  code, source_feed_version_id: 1, parent_pattern_id: 3,
  segments: [
    { operational_line_id: 11, source_start_sequence: 4, source_end_sequence: 19, geometry_start_anchor: 1, geometry_end_anchor: 26 },
    { operational_line_id: 12, source_start_sequence: 19, source_end_sequence: 50, geometry_start_anchor: 26, geometry_end_anchor: 60 },
  ],
};
const job = {
  id: 72, actor: '7', plan_hash: planHash, plan: resolvedPlan,
  created_at: '2026-01-01T12:00:00Z', finished_at: null, feed_version_id: null,
  state: 'running', patterns: null, error_code: null,
};

function button(label: string): HTMLButtonElement {
  const found = Array.from(root.querySelectorAll<HTMLButtonElement>('button'))
    .find((element) => element.textContent?.trim() === label);
  if (!found) throw new Error('Botão ausente: ' + label);
  return found;
}

function prepareSave(): void {
  openEditor();
  clickButton('Fim —');
  query<HTMLButtonElement>('.studio-stops li:nth-child(2) button').click();
  fixture.detectChanges();
  changeSelect('.editor-segment:nth-child(1) select', '11');
  changeSelect('.editor-segment:nth-child(2) select', '12');
  clickButton('Gerar prévia');
  const stop = editablePattern.stops[1];
  http.expectOne(previewUrl).flush({ data: {
    plan: resolvedPlan, status: 'validated', plan_hash: planHash, alerts: [],
    segments: resolvedPlan.segments.map((segment, index) => ({
      derived_pattern_code: '3.' + (index + 1), line: editableCatalog.lines[index],
      geometry: editablePattern.geometry, length_m: 1200, stops: [stop],
      origin: stop, destination: stop,
      geometry_start_anchor: segment.geometry_start_anchor, geometry_end_anchor: segment.geometry_end_anchor,
    })),
  } });
  fixture.detectChanges();
}

test('uma edição invalida a prévia, o hash e a confirmação', () => {
  prepareSave();
  expect(button('Salvar normalização').disabled).toBe(false);
  clickButton('Salvar normalização');
  expect(button('Confirmar salvamento').disabled).toBe(false);
  changeSelect('.editor-segment:nth-child(2) select', '13');
  expect(button('Salvar normalização').disabled).toBe(true);
  expect(root.textContent).not.toContain('Confirmar salvamento');
  http.expectNone(submitUrl);
});

test('submete apenas o plano resolvido, acompanha 202 até sucesso e oferece um derivado ausente no catálogo', () => {
  vi.useFakeTimers();
  try {
    prepareSave();
    clickButton('Salvar normalização');
    const confirmation = button('Confirmar salvamento');
    confirmation.click();
    confirmation.click();
    const submission = http.expectOne(submitUrl);
    expect(submission.request.method).toBe('POST');
    expect(submission.request.body).toEqual({ plan: resolvedPlan, plan_hash: planHash });
    submission.flush({ data: { id: job.id } }, { status: 202, statusText: 'Accepted' });
    const info = http.expectOne(detailUrl);

    vi.advanceTimersByTime(5000);
    http.expectNone(detailUrl);
    info.flush({ data: job });
    fixture.detectChanges();
    expect(query('.job-panel').textContent).toContain('running');

    vi.advanceTimersByTime(2500);
    const result = http.expectOne(detailUrl);
    result.flush({ data: { ...job, state: 'succeeded', feed_version_id: 8, finished_at: job.created_at,
      patterns: [{ feed_version_id: 8, pattern_id: 90, derived_pattern_code: '3.1',
        parent_pattern_id: 3, operational_line_id: 11, stop_count: 4 }],
    } });
    fixture.detectChanges();
    http.expectOne(url).flush({ data: editableCatalog });
    fixture.detectChanges();
    expect(query('.job-panel').textContent).toContain('succeeded');
    expect(query('.job-panel').textContent).toContain('4 ocorrências');
    expect(button('Salvar normalização').disabled).toBe(true);
    expect(query('#gtfs-pattern').textContent).toContain('Derivado 3.1 · #90');
    vi.advanceTimersByTime(5000);
    http.expectNone(detailUrl);

    changeSelect('#gtfs-pattern', 'derived:8:11:3.1');
    const detail = http.expectOne('/api/v1/gtfs/preview/feeds/8/lines/11/derived-patterns/3.1');
    const [{ sequence, ...stop }] = editablePattern.stops;
    const derivedStop = { ...stop, pattern_sequence: sequence };
    detail.flush({ data: { preview_only: true, operational_line_id: 11,
      patterns: [{ ...editablePattern, feed_version_id: 8, pattern_id: 90, gtfs_route_id: 'route-derived',
        derived_pattern_code: '3.1', stops: [derivedStop], origin: derivedStop, destination: derivedStop }],
    } });
    fixture.detectChanges();
    expect(query('.pattern-metadata').textContent).toContain('Origem esperada SPTrans');
    expect(query('.stop-sequence').textContent).toBe(String(sequence));
    expect(root.textContent).not.toContain('Criar patterns derivados');
  } finally {
    vi.useRealTimers();
  }
});

test('invalida uma submissão conflitada pelo backend e exige nova prévia', () => {
  prepareSave();
  clickButton('Salvar normalização');
  clickButton('Confirmar salvamento');
  http.expectOne(submitUrl).flush({ error: 'gtfs_plan_changed' }, { status: 409, statusText: 'Conflict' });
  fixture.detectChanges();
  expect(query('.job-panel').textContent).toContain('Gere uma nova prévia');
  expect(button('Salvar normalização').disabled).toBe(true);
  http.expectNone(detailUrl);
});

test('exibe falha real do job e encerra a consulta', () => {
  vi.useFakeTimers();
  try {
    prepareSave();
    clickButton('Salvar normalização');
    clickButton('Confirmar salvamento');
    http.expectOne(submitUrl).flush({ data: { id: job.id, state: 'running' } }, { status: 202, statusText: 'Accepted' });
    http.expectOne(detailUrl).flush({ data: {
      ...job, state: 'failed', error_code: 'normalization_failed', finished_at: job.created_at,
    } });
    fixture.detectChanges();
    expect(query('.job-panel').textContent).toContain('normalization_failed');
    vi.advanceTimersByTime(5000);
    http.expectNone(detailUrl);
    http.expectNone(url);
  } finally {
    vi.useRealTimers();
  }
});

test('carrega o catálogo uma vez, agrupa sentidos, ordena e consulta GTFS sob demanda', () => {
  expect(query('[role="status"]').textContent).toContain('Carregando catálogo');
  const request = http.expectOne(listingUrl);
  expect(request.request.method).toBe('GET');
  expect(request.request.params.keys()).toEqual([]);
  request.flush(catalogEnvelope(operationalRecords));
  fixture.detectChanges();
  http.expectNone((pending) => pending.url.startsWith('/api/v1/admin/gtfs/routes/'));

  const labels = Array.from(query<HTMLSelectElement>('#gtfs-line').options).map((option) => option.textContent?.trim());
  expect(labels).toEqual([
    'Selecione uma linha', '! — — / —', '8 — São Bento / Parque', '91A-02 — Bairro / Centro',
    '92B — Praça / —', '1014-10 — Morro Doce / CPTM Perus',
  ]);
  expect(query('.studio-search').textContent).toContain('5 linhas públicas');
  expect(button('Consultar GTFS').disabled).toBe(true);
  selectLine('1014-10');
  expect(button('Consultar GTFS').disabled).toBe(false);
  const selectedUrl = '/api/v1/admin/gtfs/routes/1014-10';
  http.expectNone(selectedUrl);
  clickButton('Consultar GTFS');
  http.expectOne(selectedUrl).flush({ data: {
    code: '1014-10', lines: [semanticLine(14, 'MORRO DOCE', 'CPTM PERUS', { code: '1014-10', cl: 35377, sl: 2 })],
    patterns: [firstPattern], routes: [{ ...catalog.routes[0], short_name: '1014-10' }], mappings: [], derivations: [],
  } });
  fixture.detectChanges();
  expect(query('#catalog-title').textContent).toContain('1014-10');
  expect(query('#gtfs-pattern').textContent).toContain('Original #3');
  expect(query('section[aria-labelledby="operational-lines"]').textContent).toContain('MORRO DOCE — CPTM PERUS');
  http.expectNone((request) => request.url === listingUrl);
});

test('distingue catálogo vazio de falha de API e permite tentar novamente', () => {
  http.expectOne(listingUrl).flush({}, { status: 503, statusText: 'Unavailable' });
  fixture.detectChanges();
  expect(query('[role="alert"]').textContent).toContain('Falha ao carregar o catálogo de linhas');
  clickButton('Tentar novamente');
  http.expectOne(listingUrl).flush(catalogEnvelope([]));
  fixture.detectChanges();
  expect(query('[role="status"]').textContent).toContain('catálogo de linhas está vazio');
  expect(button('Consultar GTFS').disabled).toBe(true);
});

test('usa filtro local e distingue códigos iguais de fontes diferentes', () => {
  http.expectOne(listingUrl).flush(catalogEnvelope([
    ...operationalRecords,
    { id: 120, code, provider: 'outra-fonte', origin: 'Praça Central', destination: 'São Bento' },
  ]));
  fixture.detectChanges();
  const options = () => Array.from(query<HTMLSelectElement>('#gtfs-line').options).map((item) => item.textContent?.trim());
  expect(options().filter((item) => item?.startsWith(code + ' —'))).toEqual([
    '91A-02 — Bairro / Centro · sptrans', '91A-02 — Praça Central / São Bento · outra-fonte',
  ]);
  const filter = query<HTMLInputElement>('#gtfs-line-filter');
  filter.value = 'SAO BENTO';
  filter.dispatchEvent(new Event('input'));
  fixture.detectChanges();
  expect(options()).toEqual(['Selecione uma linha', '8 — São Bento / Parque', '91A-02 — Praça Central / São Bento · outra-fonte']);
  http.expectNone((request) => request.url === listingUrl || request.url.startsWith('/api/v1/admin/gtfs/routes/'));
});

test('mantém linhas operacionais visíveis quando o catálogo GTFS não tem dados associados', () => {
  search('92B');
  http.expectOne('/api/v1/admin/gtfs/routes/92B').flush({ data: {
    code: '92B', lines: [semanticLine(21, null, null, { code: '92B', cl: null, sl: null, tp: 'Praça', semantic_status: 'unknown_direction' })],
    patterns: [], routes: [], mappings: [], derivations: [],
  } });
  fixture.detectChanges();
  expect(query('[role="status"]').textContent).toContain('não tem GTFS disponível');
  expect(query('section[aria-labelledby="operational-lines"]').textContent).toContain('Sentido indeterminado');
});

test.each([
  { total: 2, message: 'diverge do total informado' },
  { total: 1, message: 'registros duplicados' },
])('sinaliza duplicação no catálogo com total $total', ({ total, message }) => {
  http.expectOne(listingUrl).flush(catalogEnvelope([operationalRecords[0], operationalRecords[0]], total));
  fixture.detectChanges();
  expect(query('[role="alert"]').textContent).toContain(message);
  expect(query<HTMLSelectElement>('#gtfs-line').options).toHaveLength(2);
});

test('preserva sentidos operacionais e separa feeds distintos do mesmo provedor', () => {
  http.expectOne(listingUrl).flush(catalogEnvelope([
    { id: 11, code, provider: 'gtfs', feed_source_id: 50, origin: 'A', destination: 'B' },
    { id: 12, code, provider: 'gtfs', feed_source_id: 50, origin: 'B', destination: 'A' },
    { id: 21, code, provider: 'gtfs', feed_source_id: 51, origin: 'C', destination: 'D' },
  ]));
  fixture.detectChanges();

  const options = query<HTMLSelectElement>('#gtfs-line').options;
  expect(Array.from(options).map((option) => option.textContent?.trim())).toEqual([
    'Selecione uma linha', '91A-02 — A / B · Fonte 50', '91A-02 — C / D · Fonte 51',
  ]);
  changeSelect('#gtfs-line', options[1].value);
  http.expectNone(url);
  clickButton('Consultar GTFS');
  http.expectOne(url).flush({ data: { ...catalog, lines: [semanticLine(12, 'B', 'A')] } });
  fixture.detectChanges();
  expect(query('#catalog-title').textContent).toContain(code);
});

function metadata(label: string): string | null | undefined {
  const item = Array.from(root.querySelectorAll('.pattern-metadata dt')).find((term) => term.textContent === label);
  return item?.nextElementSibling?.textContent?.trim();
}

const semanticReferenceCases = [
  {
    code: '1014-10', raw: { tp: 'MORRO DOCE', ts: 'CPTM PERUS' },
    directions: [
      { id: 13, cl: 2609, sl: 1, origin: 'CPTM PERUS', destination: 'MORRO DOCE' },
      { id: 14, cl: 35377, sl: 2, origin: 'MORRO DOCE', destination: 'CPTM PERUS' },
    ],
  },
  {
    code: '1012-10', raw: { tp: 'JD. MONTE BELO', ts: 'TERM. JD. BRITANIA' },
    directions: [
      { id: 10, cl: 2486, sl: 1, origin: 'TERM. JD. BRITANIA', destination: 'JD. MONTE BELO' },
      { id: 9, cl: 35254, sl: 2, origin: 'JD. MONTE BELO', destination: 'TERM. JD. BRITANIA' },
    ],
  },
];

test.each(semanticReferenceCases)('preserva a semântica oficial no catálogo e no editor da linha $code', (reference) => {
  const lines = reference.directions.map((line) => semanticLine(line.id, line.origin, line.destination, {
    code: reference.code, cl: line.cl, sl: line.sl, ...reference.raw,
  }));
  http.expectOne(listingUrl).flush(catalogEnvelope(lines.map((line) => ({
    id: line.id, code: line.code, sptrans_id: line.cl, origin: line.tp, destination: line.ts,
  }))));
  fixture.detectChanges();
  selectLine(reference.code);
  clickButton('Consultar GTFS');
  const original = { ...editablePattern, headsign: 'Alias legado', gtfs_headsign: 'Destino anunciado no GTFS',
    first_stop: { ...editablePattern.stops[0], name: 'Primeira ocorrência' },
    last_stop: { ...editablePattern.stops[3], name: 'Última ocorrência' } };
  http.expectOne('/api/v1/admin/gtfs/routes/' + reference.code).flush({ data: {
    ...catalog, code: reference.code, lines, patterns: [original],
    mappings: [{ ...catalog.mappings[0], line_id: lines[0].id }],
  } });
  fixture.detectChanges();

  expect(metadata('Destino anunciado GTFS')).toBe('Destino anunciado no GTFS');
  expect(metadata('Primeira parada GTFS')).toBe('Primeira ocorrência');
  expect(metadata('Última parada GTFS')).toBe('Última ocorrência');
  expect(metadata('Origem esperada SPTrans')).toBe(reference.directions[0].origin);
  expect(metadata('Destino esperado SPTrans')).toBe(reference.directions[0].destination);

  const table = query('section[aria-labelledby="operational-lines"]');
  clickButton('Criar patterns derivados');
  const options = Array.from(query<HTMLSelectElement>('.editor-segment select').options);
  for (const line of reference.directions) {
    const description = line.origin + ' — ' + line.destination;
    expect(table.textContent).toContain(description);
    expect(options.find((option) => option.value === String(line.id))?.textContent).toContain(description);
  }
});

test('apresenta os estados semânticos e não escolhe uma linha para um pattern com vínculos ambíguos', () => {
  search(code);
  const lines = [
    semanticLine(11, 'Bairro', 'Centro'),
    semanticLine(12, 'Terminal', null, { cl: 3210 }),
    semanticLine(13, 'Estação', 'Estação', { semantic_status: 'coincident_labels' }),
    semanticLine(14, null, null, { semantic_status: 'unknown_direction', sl: null, cl: null, tp: 'Rótulo bruto' }),
  ];
  http.expectOne(url).flush({ data: { ...catalog, lines, mappings: [
    catalog.mappings[0], { ...catalog.mappings[0], id: 21, line_id: 12 },
  ] } });
  fixture.detectChanges();
  expect(metadata('Origem esperada SPTrans')).toBe('—');
  expect(metadata('Destino esperado SPTrans')).toBe('—');

  const table = query('section[aria-labelledby="operational-lines"]');
  expect(table.textContent).toContain('Sentido esperado');
  expect(table.textContent).toContain('Descrição incompleta');
  expect(table.textContent).toContain('Origem e destino coincidentes');
  expect(table.textContent).toContain('Sentido indeterminado');
  expect(table.textContent).not.toContain('Rótulo bruto');
  const row = table.querySelectorAll<HTMLTableRowElement>('tbody tr')[1];
  expect(row.cells[4].textContent).toBe('Terminal');
  expect(row.cells[5].textContent).toBe('—');
});

test('consegue conferir pattern, vínculo vigente, conflito e link do PWA sem executar escrita', () => {
  vi.useFakeTimers();
  try {
    search(code);
    const confirmed = catalog.mappings[0];
    http.expectOne(url).flush({ data: { ...editableCatalog, mappings: [
      confirmed,
      { ...confirmed, id: 31, line_id: 12, status: 'pending' },
      { ...confirmed, id: 32, line_id: 12, pattern_id: 6 },
      { ...confirmed, id: 33, line_id: 13, pattern_id: 6, valid_until: '2020-01-01T00:00:00Z' },
    ] } });
    fixture.detectChanges();
    const options = Array.from(query<HTMLSelectElement>('#gtfs-pattern').options);
    expect(options.find((item) => item.value === '1:3')?.textContent).toContain('Associado · confirmado');
    expect(options.find((item) => item.value === 'derived:2:11:3.1')?.textContent).toContain('Não associado');
    const link = query<HTMLAnchorElement>('.pwa-link');
    expect(link.href).toBe('https://passageiro.example/pwa/lines/11');
    expect(link.target).toBe('_blank');
    expect(link.rel).toContain('noopener');

    clickButton('Associar pattern à linha');
    const panel = query('ot-pattern-review');
    expect(panel.textContent).toContain('Pattern ID3');
    changeSelect('#mapping-line', '12');
    expect(panel.textContent).toContain('#31 · Pendente');
    expect(panel.textContent).toContain('#32');
    expect(panel.textContent).toContain('Centro — Bairro');
    expect(button('Salvar associação').disabled).toBe(true);
    clickButton('Fechar conferência');
    vi.advanceTimersByTime(10000);
    http.expectNone((request) => request.method !== 'GET' || request.url.endsWith('/buses'));
  } finally {
    vi.useRealTimers();
  }
});

test('plota posições brutas, cancela consulta na troca de linha e pausa a camada ao desativar ou fechar', () => {
  vi.useFakeTimers();
  try {
    search(code);
    http.expectOne(url).flush({ data: editableCatalog });
    fixture.detectChanges();
    clickButton('Associar pattern à linha');
    changeSelect('#mapping-line', '11');
    expect(query('ot-pattern-review').textContent).toContain('Carregando posições GPS');
    vi.advanceTimersByTime(0);

    const position = { prefix: 'A1', latitude: -24.1, longitude: -47.2 };
    http.expectOne('/api/lines/11/buses').flush({ data: [position] });
    fixture.detectChanges();
    const map = fixture.debugElement.query((node) => node.componentInstance instanceof MapStub).componentInstance as MapStub;
    expect(map.vehicles()).toEqual([position]);
    expect(map.pattern().geometry).toEqual(editablePattern.geometry);
    expect(query('ot-pattern-review').textContent).toContain('1 veículo localizado');
    expect(query('ot-pattern-review').textContent).toContain('Prefixos · A1');
    expect(query('ot-pattern-review').textContent).toContain('Horário e idade');

    vi.advanceTimersByTime(10000);
    const obsolete = http.expectOne('/api/lines/11/buses');
    changeSelect('#mapping-line', '12');
    expect(obsolete.cancelled).toBe(true);
    expect(map.vehicles()).toEqual([]);
    vi.advanceTimersByTime(0);
    http.expectOne('/api/lines/12/buses').flush({ data: [] });
    fixture.detectChanges();
    expect(query('ot-pattern-review').textContent).toContain('Nenhuma posição retornada');

    vi.advanceTimersByTime(10000);
    http.expectOne('/api/lines/12/buses').flush({}, { status: 503, statusText: 'Unavailable' });
    fixture.detectChanges();
    expect(query('ot-pattern-review').textContent).toContain('Falha ao consultar');

    const checkbox = query<HTMLInputElement>('.review-toggle input');
    checkbox.click();
    fixture.detectChanges();
    vi.advanceTimersByTime(10000);
    http.expectNone('/api/lines/12/buses');
    checkbox.click();
    fixture.detectChanges();
    vi.advanceTimersByTime(0);
    const closedRequest = http.expectOne('/api/lines/12/buses');
    clickButton('Fechar conferência');
    expect(closedRequest.cancelled).toBe(true);
    expect(map.vehicles()).toEqual([]);
  } finally {
    vi.useRealTimers();
  }
});

const mappingUrl = '/api/v1/admin/gtfs/line-route-mappings';
const mappingReason = 'Seleção conferida administrativamente';
const mappingBody = {
  operational_line_id: 12, feed_version_id: 1, route_id: 5, pattern_id: 3,
  gtfs_direction_id: 0, confirm: false, reason: mappingReason, replace_mapping_id: null,
};

function openMapping(gps = false, mappings = editableCatalog.mappings): void {
  search(code);
  http.expectOne(url).flush({ data: { ...editableCatalog, mappings } });
  fixture.detectChanges();
  clickButton('Associar pattern à linha');
  changeSelect('#mapping-line', '12');
  if (!gps) {
    query<HTMLInputElement>('ot-pattern-review .review-toggle input').click();
    fixture.detectChanges();
  }
}

function setMappingReason(value: string): void {
  const input = query<HTMLTextAreaElement>('#mapping-reason');
  input.value = value;
  input.dispatchEvent(new Event('input'));
  fixture.detectChanges();
}

function acknowledgeMapping(): void {
  query<HTMLInputElement>('#mapping-ack').click();
  fixture.detectChanges();
}

function setConfirmMode(): void {
  query<HTMLInputElement>('input[name="mapping-mode"][value="confirmed"]').click();
  fixture.detectChanges();
}

function savedMapping(status: 'pending' | 'confirmed', available: boolean) {
  return {
    id: 60, status, valid_from: status === 'confirmed' ? '2026-01-01T00:00:00Z' : null,
    valid_until: null, actor_reference: '2', reason: mappingReason, replaced_mapping_id: null,
    operational_line_id: 12, feed_version_id: 1, route_id: 5, pattern_id: 3,
    gtfs_direction_id: 0, operationally_available: available, line: editableCatalog.lines[1],
    shape_id: 41, is_derived: false, stop_count: 4, origin: null, destination: 'Terminal',
  };
}

test('salva pendente via 201 com direção zero e mantém painel, pattern, mapa e GPS na atualização', () => {
  vi.useFakeTimers();
  try {
    openMapping(true);
    vi.advanceTimersByTime(0);
    const bus = { prefix: 'A1', latitude: -24.1, longitude: -47.2 };
    http.expectOne('/api/lines/12/buses').flush({ data: [bus] });
    fixture.detectChanges();
    const map = fixture.debugElement.query((node) => node.componentInstance instanceof MapStub).componentInstance as MapStub;
    const pattern = map.pattern();
    const panel = query('ot-pattern-review');
    setMappingReason(mappingReason);
    acknowledgeMapping();
    clickButton('Salvar associação');
    query('.mapping-form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    const request = http.expectOne(mappingUrl);
    expect(request.request.method).toBe('POST');
    expect(request.request.body).toEqual(mappingBody);
    expect(button('Salvando associação…').disabled).toBe(true);
    request.flush({ data: savedMapping('pending', false) }, { status: 201, statusText: 'Created' });
    http.expectOne(url).flush({ data: { ...editableCatalog, mappings: [...catalog.mappings,
      { ...catalog.mappings[0], id: 60, line_id: 12, status: 'pending' },
    ] } });
    fixture.detectChanges();

    expect(query('ot-pattern-review')).toBe(panel);
    expect(query<HTMLSelectElement>('#mapping-line').value).toBe('12');
    expect(query<HTMLSelectElement>('#gtfs-pattern').value).toBe('1:3');
    expect(map.pattern()).toBe(pattern);
    expect(map.vehicles()).toEqual([bus]);
    expect(query('.mapping-result').textContent).toContain('Associação pendente');
    expect(query('.mapping-result').textContent).toContain('indisponível ao PWA');
    expect(root.querySelector('.mapping-result a')).toBeNull();
    expect(query('section[aria-labelledby="operational-lines"]').textContent).toContain('#60 · Pendente');
    clickButton('Fechar conferência');
  } finally {
    vi.useRealTimers();
  }
});

test.each([false, true])('usa a disponibilidade retornada em associação confirmada HTTP 200 (%s)', (available) => {
  openMapping();
  expect(query('ot-pattern-review').textContent).not.toContain('Revogar aprovação');
  setConfirmMode();
  setMappingReason(mappingReason);
  acknowledgeMapping();
  clickButton('Salvar associação');
  const request = http.expectOne(mappingUrl);
  expect(request.request.body).toEqual({ ...mappingBody, confirm: true });
  request.flush({ data: savedMapping('confirmed', available) });
  http.expectOne(url).flush({ data: editableCatalog });
  fixture.detectChanges();
  expect(query('.mapping-result').textContent).toContain('Associação confirmada');
  const link = root.querySelector<HTMLAnchorElement>('.mapping-result a');
  if (available) expect(link?.href).toContain('/lines/12');
  else expect(link).toBeNull();
});

test('exige justificativa válida e autorização explícita', () => {
  openMapping();
  setMappingReason(' '.repeat(7));
  acknowledgeMapping();
  expect(button('Salvar associação').disabled).toBe(true);
  setMappingReason('a'.repeat(501));
  acknowledgeMapping();
  expect(button('Salvar associação').disabled).toBe(true);
  setMappingReason(mappingReason);
  expect(button('Salvar associação').disabled).toBe(true);
  http.expectNone(mappingUrl);
});

test('exige seleção do conflito e autorização nova antes de substituir', () => {
  openMapping(false, [...catalog.mappings, { ...catalog.mappings[0], id: 50, line_id: 12, pattern_id: 6 }]);
  setConfirmMode();
  setMappingReason(mappingReason);
  acknowledgeMapping();
  clickButton('Salvar associação');
  http.expectOne(mappingUrl).flush({ error: 'mapping_conflict', existing_mapping_ids: [50] },
    { status: 409, statusText: 'Conflict' });
  fixture.detectChanges();
  expect(query('.mapping-conflict').textContent).toMatch(/#50\s+· Confirmado · Feed 1 · Rota 5 · Pattern 6/);
  expect(query<HTMLSelectElement>('#mapping-replace').value).toBe('');
  expect(button('Salvar associação').disabled).toBe(true);
  changeSelect('#mapping-replace', '50');
  expect(button('Salvar associação').disabled).toBe(true);
  acknowledgeMapping();
  clickButton('Salvar associação');
  const replace = http.expectOne(mappingUrl);
  expect(replace.request.body).toEqual({ ...mappingBody, confirm: true, replace_mapping_id: 50 });
  replace.flush({ error: 'mapping_not_replaceable', existing_mapping_ids: [50] },
    { status: 409, statusText: 'Conflict' });
  fixture.detectChanges();
  expect(query('.mapping-error').textContent).toContain('mapping_not_replaceable');
  expect(query<HTMLTextAreaElement>('#mapping-reason').value).toBe(mappingReason);
});

test('lista conflitos múltiplos sem autorizar uma substituição incompatível com o contrato', () => {
  openMapping();
  setConfirmMode();
  setMappingReason(mappingReason);
  acknowledgeMapping();
  clickButton('Salvar associação');
  http.expectOne(mappingUrl).flush({ error: 'mapping_conflict', existing_mapping_ids: [50, 51] },
    { status: 409, statusText: 'Conflict' });
  fixture.detectChanges();
  expect(query('.mapping-conflict').textContent).toContain('#50');
  expect(query('.mapping-conflict').textContent).toContain('#51');
  expect(root.querySelector('#mapping-replace')).toBeNull();
  expect(button('Salvar associação').disabled).toBe(true);
  http.expectNone(mappingUrl);
});

test.each([
  [401, 'Sessão expirada'], [403, 'Sem autorização'], [404, 'indisponível'],
  [422, 'inválidos'], [429, 'Limite'], [503, 'persistência'],
] as const)('trata HTTP %s sem retry automático', (status, message) => {
  openMapping();
  setMappingReason(mappingReason);
  acknowledgeMapping();
  clickButton('Salvar associação');
  http.expectOne(mappingUrl).flush({}, { status, statusText: 'Write failed' });
  fixture.detectChanges();
  expect(query('.mapping-error').textContent).toContain(message);
  expect(query<HTMLSelectElement>('#mapping-line').value).toBe('12');
  expect(query<HTMLTextAreaElement>('#mapping-reason').value).toBe(mappingReason);
  http.expectNone(mappingUrl);
});

const approvalsUrl = '/api/v1/admin/gtfs/operational-mapping-approvals';
const derivedApprovalIdentity = {
  operational_line_id: 11, feed_version_id: 2, route_id: 30, pattern_id: 8, gtfs_direction_id: null,
};
const approvalEvidenceReference = 'Vistoria operacional 2026/417, registro de paradas';
const derivedMapping = {
  ...catalog.mappings[0], id: 61, line_id: 11, feed_version_id: 2, route_id: 30, pattern_id: 8,
  gtfs_direction_id: null, valid_from: '2026-01-01T00:00:00Z',
};

function approvalState(revision: number, decision: OperationalApprovalState['decision'], available = false): OperationalApprovalState {
  return {
    mapping_id: derivedMapping.id, revision, decision, operationally_available: available,
    publication_status: 'inactive', valid_from: decision === 'approved' ? derivedMapping.valid_from : null,
    valid_until: null,
  };
}

function openDerivedApproval(mappings: PatternMapping[] = editableCatalog.mappings): void {
  search(code);
  http.expectOne(url).flush({ data: { ...editableCatalog, mappings } });
  fixture.detectChanges();
  changeSelect('#gtfs-pattern', 'derived:2:11:3.1');
  const stops = editablePattern.stops.map(({ sequence, ...stop }) => ({ ...stop, pattern_sequence: sequence }));
  http.expectOne('/api/v1/gtfs/preview/feeds/2/lines/11/derived-patterns/3.1').flush({ data: {
    preview_only: true, operational_line_id: 11,
    patterns: [{ ...editablePattern, ...derivedApprovalIdentity, derived_pattern_code: '3.1',
      gtfs_route_id: 'derived-route', stops, origin: stops[0], destination: stops.at(-1) }],
  } });
  fixture.detectChanges();
  clickButton('Conferir aprovação operacional');
  changeSelect('#mapping-line', '11');
  query<HTMLInputElement>('ot-pattern-review .review-toggle input').click();
  fixture.detectChanges();
}

function setApprovalEvidence(value: string): void {
  const field = query<HTMLTextAreaElement>('#approval-evidence');
  field.value = value;
  field.dispatchEvent(new Event('input'));
  fixture.detectChanges();
}

test('aprova derivado pela identidade completa e mostra elegibilidade com publicação inativa', () => {
  openDerivedApproval([
    { ...derivedMapping, id: 62, gtfs_direction_id: 0 },
    { ...derivedMapping, id: 63, route_id: 31 },
    { ...derivedMapping, id: 64, line_id: 12 },
    { ...derivedMapping, id: 65, feed_version_id: 1 },
    { ...derivedMapping, id: 66, pattern_id: 9 },
  ]);
  http.expectNone((request) => request.url.startsWith(approvalsUrl));
  expect(root.querySelector('input[name="mapping-mode"]')).toBeNull();
  expect(Array.from(query<HTMLSelectElement>('#mapping-line').options, (option) => option.value)).toEqual(['', '11']);
  setMappingReason('  ' + mappingReason + '  ');
  setApprovalEvidence('  ' + approvalEvidenceReference + '  ');
  acknowledgeMapping();
  clickButton('Aprovar operação');
  http.expectNone(mappingUrl);
  const request = http.expectOne(approvalsUrl);
  expect(request.request.method).toBe('POST');
  expect(request.request.body).toEqual({ ...derivedApprovalIdentity, expected_revision: 0,
    reason: mappingReason, evidence_reference: approvalEvidenceReference });
  request.flush({ data: { ...approvalState(1, 'approved', true), actor_reference: '2',
    reason: mappingReason, evidence_reference: approvalEvidenceReference, recorded_at: derivedMapping.valid_from,
  } }, { status: 201, statusText: 'Created' });
  http.expectOne(url).flush({ data: { ...editableCatalog, mappings: [derivedMapping] } });
  fixture.detectChanges();
  const panel = query('ot-pattern-review');
  expect(panel.textContent).toContain('Revisão 1 · Mapping #61');
  expect(panel.textContent).toContain('Elegibilidade operacionalElegível');
  expect(panel.textContent).toContain('Publicação do feedInativa');
  expect(panel.querySelector('a')?.href).toContain('/lines/11');
  expect(button('Aprovar operação').disabled).toBe(true);
  expect(query('section[aria-labelledby="operational-lines"]').textContent).toContain('#61 · Confirmado');
});

test('exige justificativa, evidência válida e confirmação da versão editada', () => {
  openDerivedApproval();
  setMappingReason('   ');
  setApprovalEvidence(approvalEvidenceReference);
  acknowledgeMapping();
  expect(button('Aprovar operação').disabled).toBe(true);
  setMappingReason(mappingReason);
  for (const evidence of ['   ', 'x'.repeat(2001), 'referência\0inválida']) {
    setApprovalEvidence(evidence);
    acknowledgeMapping();
    expect(button('Aprovar operação').disabled).toBe(true);
  }
  setApprovalEvidence(approvalEvidenceReference);
  expect(button('Aprovar operação').disabled).toBe(true);
  http.expectNone(approvalsUrl);
});

test('consulta a decisão anterior mesmo quando o mapping saiu da vigência e bloqueia escrita se a leitura falhar', () => {
  const mappings = [{ ...derivedMapping, valid_until: '2020-01-01T00:00:00Z' }];
  openDerivedApproval(mappings);
  const request = http.expectOne(approvalsUrl + '/61');
  expect(request.request.method).toBe('GET');
  setMappingReason(mappingReason);
  setApprovalEvidence(approvalEvidenceReference);
  expect(button('Aprovar operação').disabled).toBe(true);
  request.flush({}, { status: 503, statusText: 'Unavailable' });
  fixture.detectChanges();
  expect(query('.mapping-error').textContent).toContain('Não foi possível consultar a revisão operacional');
  expect(button('Aprovar operação').disabled).toBe(true);
  http.expectNone(approvalsUrl);

  clickButton('Atualizar revisão operacional');
  http.expectOne(url).flush({ data: { ...editableCatalog, mappings } });
  http.expectOne(approvalsUrl + '/61').flush({ data: approvalState(2, 'revoked') });
  fixture.detectChanges();
  acknowledgeMapping();
  clickButton('Aprovar operação');
  const approval = http.expectOne(approvalsUrl);
  expect(approval.request.body.expected_revision).toBe(2);
  approval.flush({ error: 'mapping_requires_review', existing_mapping_ids: [61] },
    { status: 409, statusText: 'Conflict' });
  fixture.detectChanges();
  expect(query('.mapping-error').textContent).toContain('exige revisão');
  expect(query('.mapping-conflict').textContent).toContain('#61');
  expect(button('Aprovar operação').disabled).toBe(true);
});

test('recarrega catálogo e revisão após conflito, preserva evidência e exige nova confirmação', () => {
  openDerivedApproval();
  setMappingReason(mappingReason);
  setApprovalEvidence(approvalEvidenceReference);
  acknowledgeMapping();
  clickButton('Aprovar operação');
  http.expectOne(approvalsUrl).flush({ error: 'operational_approval_revision_conflict', current_revision: 2 },
    { status: 409, statusText: 'Conflict' });
  fixture.detectChanges();
  expect(button('Aprovar operação').disabled).toBe(true);
  http.expectOne(url).flush({ data: { ...editableCatalog, mappings: [derivedMapping] } });
  http.expectOne(approvalsUrl + '/61').flush({ data: approvalState(2, 'revoked') });
  fixture.detectChanges();
  expect(query('ot-pattern-review').textContent).toContain('Revisão 2 · Mapping #61');
  expect(query('.mapping-error').textContent).toContain('confirme novamente');
  expect(query<HTMLTextAreaElement>('#approval-evidence').value).toBe(approvalEvidenceReference);
  expect(query<HTMLInputElement>('#mapping-ack').checked).toBe(false);
  expect(button('Aprovar operação').disabled).toBe(true);
  http.expectNone(approvalsUrl);
  acknowledgeMapping();
  clickButton('Aprovar operação');
  const request = http.expectOne(approvalsUrl);
  expect(request.request.body.expected_revision).toBe(2);
  request.flush({ error: 'incompatible_pattern_derivation' }, { status: 422, statusText: 'Unprocessable Content' });
  fixture.detectChanges();
  expect(query('.mapping-error').textContent).toContain('derivação é incompatível');
});

test('mantém a aprovação bloqueada se a revisão em conflito não puder ser localizada', () => {
  openDerivedApproval();
  setMappingReason(mappingReason);
  setApprovalEvidence(approvalEvidenceReference);
  acknowledgeMapping();
  clickButton('Aprovar operação');
  http.expectOne(approvalsUrl).flush({ error: 'operational_approval_revision_conflict', current_revision: 1 },
    { status: 409, statusText: 'Conflict' });
  http.expectOne(url).flush({ data: editableCatalog });
  fixture.detectChanges();

  expect(query('ot-pattern-review').textContent).toContain('Não foi possível consultar a revisão operacional');
  expect(button('Aprovar operação').disabled).toBe(true);
  http.expectNone((request) => request.url.startsWith(approvalsUrl));
});

test.each([
  ['operational_approval_conflict', 409, 'conflita com vínculos operacionais'],
  ['feed_not_operationally_eligible', 422, 'feed não está elegível para operação'],
] as const)('exibe %s sem substituição ou reenvio automático', (error, status, message) => {
  openDerivedApproval([derivedMapping]);
  http.expectOne(approvalsUrl + '/61').flush({ data: approvalState(0, null) });
  fixture.detectChanges();
  setMappingReason(mappingReason);
  setApprovalEvidence(approvalEvidenceReference);
  acknowledgeMapping();
  clickButton('Aprovar operação');
  const request = http.expectOne(approvalsUrl);
  expect(request.request.body.expected_revision).toBe(0);
  request.flush({ error, existing_mapping_ids: [20] }, { status, statusText: 'Approval rejected' });
  fixture.detectChanges();
  expect(query('.mapping-error').textContent).toContain(message);
  expect(root.querySelector('#mapping-replace')).toBeNull();
  expect(button('Aprovar operação').disabled).toBe(true);
  http.expectNone(approvalsUrl);
  http.expectNone(mappingUrl);
});

const revocationUrl = approvalsUrl + '/61/revoke';
const revocationReason = 'Vistoria posterior identificou alteração no itinerário';
const revocationEvidence = 'Relatório de campo 2026/419';

function openDerivedMappingWithDecision(state: OperationalApprovalState): void {
  openDerivedApproval([derivedMapping]);
  http.expectOne(approvalsUrl + '/61').flush({ data: state });
  fixture.detectChanges();
}

function decisionResponse(state: OperationalApprovalState, reason: string, evidenceReference: string) {
  return { ...state, actor_reference: '2', reason, evidence_reference: evidenceReference,
    recorded_at: '2026-02-01T12:00:00Z' };
}

test.each([
  ['sem decisão anterior', approvalState(0, null)],
  ['revogada', approvalState(2, 'revoked')],
  ['expirada', { ...approvalState(1, 'approved'), valid_from: '2020-01-01T00:00:00Z', valid_until: '2020-02-01T00:00:00Z' }],
  ['com início futuro', { ...approvalState(1, 'approved'), valid_from: '2100-01-01T00:00:00Z' }],
] as const)('oculta revogação para decisão %s', (_description, state) => {
  openDerivedMappingWithDecision(state);
  expect(query('ot-pattern-review').textContent).not.toContain('Revogar aprovação');
  http.expectNone(revocationUrl);
});

test('exige dados e confirmação próprios para revogar e limpa o formulário ao cancelar', () => {
  openDerivedMappingWithDecision({ ...approvalState(1, 'approved'), valid_from: '2020-01-01T00:00:00Z' });
  setMappingReason(mappingReason);
  setApprovalEvidence(approvalEvidenceReference);
  acknowledgeMapping();
  clickButton('Revogar aprovação');
  expect(query<HTMLInputElement>('#mapping-ack').checked).toBe(false);
  expect(query<HTMLTextAreaElement>('#mapping-reason').value).toBe('');
  expect(query<HTMLTextAreaElement>('#approval-evidence').value).toBe('');

  setMappingReason(revocationReason);
  setApprovalEvidence('   ');
  acknowledgeMapping();
  expect(button('Confirmar revogação').disabled).toBe(true);
  setMappingReason('   ');
  setApprovalEvidence(revocationEvidence);
  acknowledgeMapping();
  expect(button('Confirmar revogação').disabled).toBe(true);
  setMappingReason(revocationReason);
  expect(button('Confirmar revogação').disabled).toBe(true);
  acknowledgeMapping();
  expect(button('Confirmar revogação').disabled).toBe(false);
  setApprovalEvidence(revocationEvidence + ' corrigido');
  expect(button('Confirmar revogação').disabled).toBe(true);
  clickButton('Cancelar revogação');
  expect(query<HTMLTextAreaElement>('#mapping-reason').value).toBe('');
  expect(query<HTMLTextAreaElement>('#approval-evidence').value).toBe('');
  expect(button('Aprovar operação').disabled).toBe(true);
  http.expectNone(revocationUrl);
  http.expectNone(approvalsUrl);
});

test('revoga uma vez, preserva associação e publicação e permite reaprovar o mesmo mapping', () => {
  const approved: OperationalApprovalState = { ...approvalState(4, 'approved', true), valid_from: '2020-01-01T00:00:00Z', publication_status: 'active' };
  openDerivedMappingWithDecision(approved);
  const panel = query('ot-pattern-review');
  expect(panel.querySelector('a')?.href).toContain('/lines/11');
  clickButton('Revogar aprovação');
  http.expectNone(revocationUrl);
  setMappingReason('  ' + revocationReason + '  ');
  setApprovalEvidence('  ' + revocationEvidence + '  ');
  acknowledgeMapping();
  clickButton('Confirmar revogação');
  query('.mapping-form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  const request = http.expectOne(revocationUrl);
  expect(request.request.method).toBe('POST');
  expect(request.request.body).toEqual({ expected_revision: 4, reason: revocationReason, evidence_reference: revocationEvidence });
  expect(button('Registrando revogação…').disabled).toBe(true);
  http.expectNone(approvalsUrl);
  http.expectNone(mappingUrl);
  const revoked: OperationalApprovalState = { ...approvalState(5, 'revoked'), publication_status: 'active' };
  request.flush({ data: decisionResponse(revoked, revocationReason, revocationEvidence) });
  http.expectOne(url).flush({ data: { ...editableCatalog, mappings: [derivedMapping] } });
  fixture.detectChanges();
  expect(query('ot-pattern-review')).toBe(panel);
  expect(panel.textContent).toContain('Revogado');
  expect(panel.textContent).toContain('Revisão 5 · Mapping #61');
  expect(panel.textContent).toContain('#61 · Confirmado');
  expect(panel.textContent).toContain('Elegibilidade operacionalNão elegível');
  expect(panel.textContent).toContain('Publicação do feedAtiva');
  expect(panel.querySelector('a')).toBeNull();
  expect(panel.textContent).not.toContain('Revogar aprovação');
  expect(button('Aprovar operação').disabled).toBe(true);

  setMappingReason(mappingReason);
  setApprovalEvidence(approvalEvidenceReference);
  acknowledgeMapping();
  clickButton('Aprovar operação');
  const approval = http.expectOne(approvalsUrl);
  expect(approval.request.body).toEqual({ ...derivedApprovalIdentity, expected_revision: 5,
    reason: mappingReason, evidence_reference: approvalEvidenceReference });
  approval.flush({ data: decisionResponse({ ...approved, revision: 6 }, mappingReason, approvalEvidenceReference) },
    { status: 201, statusText: 'Created' });
  http.expectOne(url).flush({ data: { ...editableCatalog, mappings: [derivedMapping] } });
  fixture.detectChanges();
  expect(panel.textContent).toContain('Revisão 6 · Mapping #61');
  expect(panel.textContent).toContain('Elegibilidade operacionalElegível');
  expect(button('Revogar aprovação').disabled).toBe(false);
});

test.each(['approved', 'revoked'] as const)('após conflito de revogação, reavalia a decisão vigente %s sem reenvio', (decision) => {
  const approved = { ...approvalState(1, 'approved', true), valid_from: '2020-01-01T00:00:00Z' };
  openDerivedMappingWithDecision(approved);
  clickButton('Revogar aprovação');
  setMappingReason(revocationReason);
  setApprovalEvidence(revocationEvidence);
  acknowledgeMapping();
  clickButton('Confirmar revogação');
  http.expectOne(revocationUrl).flush({ error: 'operational_approval_revision_conflict', current_revision: 2 },
    { status: 409, statusText: 'Conflict' });
  fixture.detectChanges();
  expect(button('Confirmar revogação').disabled).toBe(true);
  http.expectOne(url).flush({ data: { ...editableCatalog, mappings: [derivedMapping] } });
  const updated = decision === 'approved' ? { ...approved, revision: 2 } : approvalState(2, decision);
  http.expectOne(approvalsUrl + '/61').flush({ data: updated });
  fixture.detectChanges();
  expect(query('ot-pattern-review').textContent).toContain('Revisão 2 · Mapping #61');
  expect(query<HTMLTextAreaElement>('#approval-evidence').value).toBe(revocationEvidence);
  expect(query<HTMLInputElement>('#mapping-ack').checked).toBe(false);
  expect(button('Confirmar revogação').disabled).toBe(true);
  http.expectNone(revocationUrl);
  http.expectNone(approvalsUrl);

  if (decision === 'approved') {
    acknowledgeMapping();
    clickButton('Confirmar revogação');
    const request = http.expectOne(revocationUrl);
    expect(request.request.body).toEqual({ expected_revision: 2, reason: revocationReason, evidence_reference: revocationEvidence });
    request.flush({ data: decisionResponse(approvalState(3, 'revoked'), revocationReason, revocationEvidence) });
    http.expectOne(url).flush({}, { status: 503, statusText: 'Unavailable' });
    fixture.detectChanges();
    expect(query('ot-pattern-review').textContent).toContain('Revisão 3 · Mapping #61');
    expect(query('.studio-error').textContent).toContain('Revogação registrada. A atualização do catálogo falhou');
  } else {
    expect(query<HTMLInputElement>('#mapping-ack').disabled).toBe(true);
    query('.mapping-form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    clickButton('Cancelar revogação');
    expect(button('Aprovar operação').disabled).toBe(true);
    expect(query<HTMLTextAreaElement>('#approval-evidence').value).toBe('');
    http.expectNone(revocationUrl);
    http.expectNone(approvalsUrl);
  }
});

test('não reaproveita autorização de revogação se a atualização retornar outro mapping', () => {
  const approved = { ...approvalState(1, 'approved', true), valid_from: '2020-01-01T00:00:00Z' };
  openDerivedMappingWithDecision(approved);
  clickButton('Revogar aprovação');
  setMappingReason(revocationReason);
  setApprovalEvidence(revocationEvidence);
  acknowledgeMapping();
  clickButton('Atualizar revisão operacional');
  http.expectOne(url).flush({ data: { ...editableCatalog, mappings: [{ ...derivedMapping, id: 78 }] } });
  http.expectOne(approvalsUrl + '/78').flush({ data: { ...approved, mapping_id: 78 } });
  fixture.detectChanges();
  expect(query('ot-pattern-review').textContent).toContain('Revisão 1 · Mapping #78');
  expect(button('Confirmar revogação').disabled).toBe(true);
  expect(query<HTMLInputElement>('#mapping-ack').disabled).toBe(true);
  query('.mapping-form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  http.expectNone((request) => request.method === 'POST' && request.url.startsWith(approvalsUrl));
});

test('bloqueia o envio quando a aprovação expira com o formulário de revogação aberto', () => {
  vi.useFakeTimers();
  try {
    vi.setSystemTime(new Date('2026-02-01T12:00:00Z'));
    openDerivedMappingWithDecision({ ...approvalState(1, 'approved', true), valid_until: '2026-02-01T12:00:01Z' });
    clickButton('Revogar aprovação');
    setMappingReason(revocationReason);
    setApprovalEvidence(revocationEvidence);
    acknowledgeMapping();
    expect(button('Confirmar revogação').disabled).toBe(false);
    vi.advanceTimersByTime(1000);
    fixture.detectChanges();
    expect(query('ot-pattern-review').textContent).toContain('fora da vigência');
    expect(query('ot-pattern-review').textContent).toContain('Elegibilidade operacionalNão elegível');
    expect(query('ot-pattern-review').querySelector('a')).toBeNull();
    expect(button('Confirmar revogação').disabled).toBe(true);
    query('.mapping-form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    http.expectNone(revocationUrl);
  } finally {
    vi.useRealTimers();
  }
});
