import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter, Router } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { firstValueFrom } from 'rxjs';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { routes } from '../../app.routes';
import { adminHttpInterceptor } from '../../core/auth/admin-http.interceptor';
import { GtfsStudioApi } from '../gtfs-studio/gtfs-studio.api';

const storageKey = 'opentransit-admin-session';
const identityKey = 'opentransit-admin-identity';
const probeUrl = '/api/v1/admin/gtfs/normalizations';
const loginUrl = '/api/auth/login';
const token = crypto.randomUUID();
const credentials = { email: `${crypto.randomUUID()}@example.test`, password: crypto.randomUUID() };

beforeEach(() => {
  sessionStorage.removeItem(storageKey);
  sessionStorage.removeItem(identityKey);
  TestBed.configureTestingModule({
    providers: [
      provideRouter(routes),
      provideHttpClient(withInterceptors([adminHttpInterceptor])),
      provideHttpClientTesting(),
    ],
  });
});

afterEach(() => {
  TestBed.inject(HttpTestingController).verify();
  sessionStorage.removeItem(storageKey);
  sessionStorage.removeItem(identityKey);
});

function element<T extends Element>(harness: RouterTestingHarness, selector: string): T {
  const found = harness.routeNativeElement?.querySelector<T>(selector);
  if (!found) throw new Error('Elemento ausente: ' + selector);
  return found;
}

function submit(harness: RouterTestingHarness): void {
  element(harness, 'form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  harness.detectChanges();
}

function submitCredentials(harness: RouterTestingHarness): void {
  element<HTMLInputElement>(harness, '#admin-email').value = credentials.email;
  element<HTMLInputElement>(harness, '#admin-password').value = credentials.password;
  submit(harness);
}

async function resolveLogin(http: HttpTestingController) {
  const login = http.expectOne(loginUrl);
  expect(login.request.method).toBe('POST');
  expect(login.request.body).toEqual(credentials);
  expect(login.request.headers.has('Authorization')).toBe(false);
  login.flush({ data: { user: { id: 7, name: 'Pessoa Teste', email: credentials.email }, token } });
  const probe = await vi.waitFor(() => http.expectOne(probeUrl));
  expect(probe.request.method).toBe('GET');
  expect(probe.request.headers.get('Authorization')).toBe('Bearer ' + token);
  expect(sessionStorage.getItem(storageKey)).toBeNull();
  expect(sessionStorage.getItem(identityKey)).toBeNull();
  return probe;
}

test('redireciona acesso direto ao GTFS Studio sem sessão para o login', async () => {
  const harness = await RouterTestingHarness.create('/gtfs-studio');
  expect(TestBed.inject(Router).url).toBe('/login');
  expect(element(harness, 'h1').textContent).toContain('Acesso administrativo');
  TestBed.inject(HttpTestingController).expectNone(probeUrl);
});

test('valida o formulário, alterna a senha e apresenta o 401 do Laravel', async () => {
  const harness = await RouterTestingHarness.create('/login');
  const http = TestBed.inject(HttpTestingController);
  const password = element<HTMLInputElement>(harness, '#admin-password');
  const toggle = element<HTMLButtonElement>(harness, 'button[aria-controls="admin-password"]');

  submit(harness);
  expect(element(harness, '[role="alert"]').textContent).toContain('Informe um e-mail válido');
  http.expectNone(loginUrl);
  expect(password.type).toBe('password');
  toggle.click();
  harness.detectChanges();
  expect(password.type).toBe('text');
  toggle.click();
  harness.detectChanges();
  expect(password.type).toBe('password');

  submitCredentials(harness);
  expect(element<HTMLButtonElement>(harness, 'button[type="submit"]').disabled).toBe(true);
  submit(harness);
  http.expectOne(loginUrl).flush({}, { status: 401, statusText: 'Unauthorized' });
  await vi.waitFor(() => {
    harness.detectChanges();
    expect(element(harness, '[role="alert"]').textContent).toContain('E-mail ou senha inválidos');
  });
  http.expectNone(probeUrl);
});

test('nega dashboard e mantém o token fora do armazenamento quando a allowlist retorna 403', async () => {
  const harness = await RouterTestingHarness.create('/login');
  const http = TestBed.inject(HttpTestingController);
  submitCredentials(harness);
  const probe = await resolveLogin(http);
  probe.flush({}, { status: 403, statusText: 'Forbidden' });
  await vi.waitFor(() => {
    harness.detectChanges();
    expect(element(harness, '[role="alert"]').textContent).toContain('não tem acesso administrativo');
  });
  expect(sessionStorage.getItem(storageKey)).toBeNull();
  await harness.navigateByUrl('/dashboard');
  expect(TestBed.inject(Router).url).toBe('/login');
});

test('abre o dashboard somente após autorização e aciona o endpoint de logout com o token Sanctum', async () => {
  const harness = await RouterTestingHarness.create('/login');
  const http = TestBed.inject(HttpTestingController);
  submitCredentials(harness);
  const probe = await resolveLogin(http);
  expect(TestBed.inject(Router).url).toBe('/login');
  probe.flush({ data: [] });
  await vi.waitFor(() => expect(TestBed.inject(Router).url).toBe('/dashboard'));
  expect(sessionStorage.getItem(storageKey)).toBe(token);
  await harness.navigateByUrl('/login');
  expect(TestBed.inject(Router).url).toBe('/dashboard');
  harness.detectChanges();
  const profile = element(harness, '.header-account');
  expect(profile.textContent).toContain('Pessoa Teste');
  expect(profile.textContent).toContain(credentials.email);

  const signOut = Array.from(harness.routeNativeElement?.querySelectorAll('button') ?? [])
    .find((button) => button.textContent?.trim() === 'Sair');
  expect(signOut).toBeDefined();
  signOut?.click();
  const request = http.expectOne('/api/auth/logout');
  expect(request.request.method).toBe('POST');
  expect(request.request.headers.get('Authorization')).toBe('Bearer ' + token);
  await vi.waitFor(() => {
    harness.detectChanges();
    expect(TestBed.inject(Router).url).toBe('/login');
    expect(element<HTMLButtonElement>(harness, 'button[type="submit"]').disabled).toBe(true);
  });
  request.flush({ message: 'Logout realizado com sucesso.' });
  await vi.waitFor(() => {
    harness.detectChanges();
    expect(element<HTMLButtonElement>(harness, 'button[type="submit"]').disabled).toBe(false);
  });
  expect(sessionStorage.getItem(storageKey)).toBeNull();
  expect(sessionStorage.getItem(identityKey)).toBeNull();
});

test('revalida o token restaurado e encerra a sessão se uma operação recebe 401', async () => {
  sessionStorage.setItem(storageKey, token);
  const http = TestBed.inject(HttpTestingController);
  const navigation = RouterTestingHarness.create('/gtfs-studio');
  const probe = await vi.waitFor(() => http.expectOne(probeUrl));
  expect(probe.request.headers.get('Authorization')).toBe('Bearer ' + token);
  probe.flush({ data: [] });
  const harness = await navigation;
  expect(TestBed.inject(Router).url).toBe('/gtfs-studio');
  const lines = http.expectOne((request) => request.url === '/api/lines');
  expect(lines.request.headers.get('Authorization')).toBe('Bearer ' + token);
  lines.flush({ data: { current_page: 1, last_page: 1, total: 0, data: [] } });

  const result = firstValueFrom(TestBed.inject(GtfsStudioApi).history());
  http.expectOne(probeUrl).flush({}, { status: 401, statusText: 'Unauthorized' });
  await expect(result).rejects.toMatchObject({ status: 401 });
  await vi.waitFor(() => {
    harness.detectChanges();
    expect(element(harness, '[role="alert"]').textContent).toContain('sessão administrativa não é mais válida');
  });
  expect(TestBed.inject(Router).url).toBe('/login');
  expect(sessionStorage.getItem(storageKey)).toBeNull();
});

test('recusa uma resposta de autorização sem o envelope esperado após recarregar a página', async () => {
  sessionStorage.setItem(storageKey, token);
  const http = TestBed.inject(HttpTestingController);
  const navigation = RouterTestingHarness.create('/dashboard');
  const probe = await vi.waitFor(() => http.expectOne(probeUrl));
  probe.flush({ error: 'gtfs_studio_unavailable' });
  const harness = await navigation;
  expect(TestBed.inject(Router).url).toBe('/login');
  expect(element(harness, '[role="alert"]').textContent).toContain('Não foi possível confirmar o acesso');
  expect(sessionStorage.getItem(storageKey)).toBeNull();
});
