import { HttpClient, provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { firstValueFrom } from 'rxjs';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { adminHttpInterceptor } from '../../core/auth/admin-http.interceptor';
import { AdminSession } from '../../core/auth/admin-session';
import { GtfsStudioApi } from './gtfs-studio.api';

const testToken = crypto.randomUUID();
const token = signal<string | null>(null);
const reject = vi.fn();

beforeEach(() => {
  token.set(testToken);
  reject.mockReset();
  TestBed.configureTestingModule({
    providers: [
      provideHttpClient(withInterceptors([adminHttpInterceptor])),
      provideHttpClientTesting(),
      { provide: AdminSession, useValue: { token, reject } },
    ],
  });
});

afterEach(() => TestBed.inject(HttpTestingController).verify());

test('anexa o token de sessão à consulta Laravel e valida o envelope', async () => {
  const catalog = { code: '1012-10', lines: [], routes: [], patterns: [], mappings: [], derivations: [] };
  const result = firstValueFrom(TestBed.inject(GtfsStudioApi).catalog(catalog.code));
  const request = TestBed.inject(HttpTestingController).expectOne('/api/v1/admin/gtfs/routes/1012-10');
  expect(request.request.method).toBe('GET');
  expect(request.request.headers.get('Authorization')).toBe('Bearer ' + testToken);
  request.flush({ data: catalog });
  await expect(result).resolves.toEqual(catalog);
});

test.each([401, 403] as const)('propaga %s e invalida somente o token utilizado', async (status) => {
  const result = firstValueFrom(TestBed.inject(GtfsStudioApi).history());
  const request = TestBed.inject(HttpTestingController).expectOne('/api/v1/admin/gtfs/normalizations');
  request.flush({}, { status, statusText: 'Access rejected' });
  await expect(result).rejects.toMatchObject({ status });
  expect(reject).toHaveBeenCalledWith(testToken, status);
});

test('bloqueia chamadas administrativas sem sessão', async () => {
  token.set(null);
  const result = firstValueFrom(TestBed.inject(GtfsStudioApi).history());
  await expect(result).rejects.toMatchObject({ status: 401 });
  TestBed.inject(HttpTestingController).expectNone('/api/v1/admin/gtfs/normalizations');
});

test('não envia o token a outros caminhos ou origens', async () => {
  const url = 'https://example.invalid/api/v1/admin/gtfs/normalizations';
  const result = firstValueFrom(TestBed.inject(HttpClient).get(url));
  const request = TestBed.inject(HttpTestingController).expectOne(url);
  expect(request.request.headers.has('Authorization')).toBe(false);
  request.flush({});
  await result;
});

test('envia Sanctum apenas à leitura derivada existente dentro da família de prévia', async () => {
  const http = TestBed.inject(HttpTestingController);
  const client = TestBed.inject(HttpClient);
  const derived = '/api/v1/gtfs/preview/feeds/8/lines/9/derived-patterns/5.2';
  const other = '/api/v1/gtfs/preview/feeds/8/routes/3/journey-patterns';
  const read = firstValueFrom(client.get(derived));
  const request = http.expectOne(derived);
  expect(request.request.headers.get('Authorization')).toBe('Bearer ' + testToken);
  request.flush({});
  const otherRead = firstValueFrom(client.get(other));
  const otherRequest = http.expectOne(other);
  expect(otherRequest.request.headers.has('Authorization')).toBe(false);
  otherRequest.flush({});
  await Promise.all([read, otherRead]);
});

test('anexa Sanctum à leitura dos ônibus por ID operacional no Laravel', async () => {
  const url = '/api/lines/18/buses';
  const result = firstValueFrom(TestBed.inject(HttpClient).get(url));
  const request = TestBed.inject(HttpTestingController).expectOne(url);
  expect(request.request.method).toBe('GET');
  expect(request.request.headers.get('Authorization')).toBe('Bearer ' + testToken);
  request.flush({ data: [] });
  await result;
});

test('usa Sanctum no POST oficial e preserva o erro de autorização', async () => {
  const payload = { operational_line_id: 1, feed_version_id: 2, route_id: 3, pattern_id: 4,
    gtfs_direction_id: 0, confirm: false, reason: 'Conferida', replace_mapping_id: null } as const;
  const result = firstValueFrom(TestBed.inject(GtfsStudioApi).saveMapping(payload));
  const request = TestBed.inject(HttpTestingController).expectOne('/api/v1/admin/gtfs/line-route-mappings');
  expect(request.request.method).toBe('POST');
  expect(request.request.headers.get('Authorization')).toBe('Bearer ' + testToken);
  expect(request.request.body).toEqual(payload);
  request.flush({}, { status: 403, statusText: 'Forbidden' });
  await expect(result).rejects.toMatchObject({ status: 403 });
  expect(reject).toHaveBeenCalledWith(testToken, 403);
});

const approvalsPath = '/api/v1/admin/gtfs/operational-mapping-approvals';

test('consulta o mapping com Sanctum e valida o contrato de revisão zero', async () => {
  const api = TestBed.inject(GtfsStudioApi);
  const http = TestBed.inject(HttpTestingController);
  const state = { mapping_id: 27, revision: 0, decision: null, valid_from: null, valid_until: null,
    publication_status: 'inactive', operationally_available: false };
  const result = firstValueFrom(api.operationalApproval(27));
  const request = http.expectOne(approvalsPath + '/27');
  expect(request.request.method).toBe('GET');
  expect(request.request.headers.get('Authorization')).toBe('Bearer ' + testToken);
  request.flush({ data: state });
  await expect(result).resolves.toEqual(state);

  const invalid = firstValueFrom(api.operationalApproval(27));
  http.expectOne(approvalsPath + '/27').flush({ data: { ...state, decision: 'approved' } });
  await expect(invalid).rejects.toThrow();
});

test('expõe revogação autenticada com revisão, justificativa e evidência', async () => {
  const api = TestBed.inject(GtfsStudioApi);
  const payload = { expected_revision: 1, reason: 'Vistoria invalidada', evidence_reference: 'Relatório 27' };
  const result = firstValueFrom(api.revokeOperationalMapping(27, payload));
  const request = TestBed.inject(HttpTestingController).expectOne(approvalsPath + '/27/revoke');
  expect(request.request.method).toBe('POST');
  expect(request.request.headers.get('Authorization')).toBe('Bearer ' + testToken);
  expect(request.request.body).toEqual(payload);
  const decision = { mapping_id: 27, revision: 2, decision: 'revoked', valid_from: null, valid_until: null,
    publication_status: 'inactive', operationally_available: false, actor_reference: '17',
    reason: payload.reason, evidence_reference: payload.evidence_reference, recorded_at: '2026-11-28T12:00:00Z' };
  request.flush({ data: decision });
  await expect(result).resolves.toEqual(decision);
});

test('rejeita atribuição de autoria no cliente antes de enviar decisão operacional', () => {
  const api = TestBed.inject(GtfsStudioApi);
  const payload = { expected_revision: 0, reason: 'Conferida', evidence_reference: 'Relatório 27' };
  const approval = { ...payload, operational_line_id: 11, feed_version_id: 2, route_id: 30, pattern_id: 8, actor: '17' };
  const revocation = { ...payload, actor_reference: '17' };
  expect(() => api.approveOperationalMapping(approval)).toThrow();
  expect(() => api.revokeOperationalMapping(27, revocation)).toThrow();
  TestBed.inject(HttpTestingController).expectNone((request) => request.url.startsWith(approvalsPath));
});
