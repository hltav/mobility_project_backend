import { DOCUMENT } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { inject, Injectable, signal } from '@angular/core';
import { Router } from '@angular/router';
import { firstValueFrom } from 'rxjs';
import { AdminAuthApi, adminIdentitySchema, type AdminIdentity, type AdminLogin, type Credentials } from './admin-auth.api';

const storageKey = 'opentransit-admin-session';
const identityKey = 'opentransit-admin-identity';
const accessDenied = 'Este usuário não tem acesso administrativo ao GTFS Studio.';
const expired = 'A sessão administrativa não é mais válida. Entre novamente.';

function accessMessage(error: unknown): string {
  if (error instanceof HttpErrorResponse) {
    switch (error.status) {
      case 401: return expired;
      case 403: return accessDenied;
      case 404: return 'O GTFS Studio está desabilitado ou indisponível neste ambiente.';
    }
  }
  return 'Não foi possível confirmar o acesso administrativo. Tente novamente.';
}

@Injectable({ providedIn: 'root' })
export class AdminSession {
  private readonly api = inject(AdminAuthApi);
  private readonly router = inject(Router);
  private readonly document = inject(DOCUMENT);
  private readonly identity = signal<AdminIdentity | null>(null);
  private readonly activeToken = signal<string | null>(null);
  private readonly status = signal('');
  private readonly ending = signal(false);
  private restoration?: Promise<boolean>;

  readonly user = this.identity.asReadonly();
  readonly token = this.activeToken.asReadonly();
  readonly notice = this.status.asReadonly();
  readonly signingOut = this.ending.asReadonly();

  async signIn(credentials: Credentials): Promise<boolean> {
    if (this.ending()) return false;
    this.status.set('');
    let login: AdminLogin;
    try {
      login = await firstValueFrom(this.api.login(credentials));
    } catch (error) {
      const status = error instanceof HttpErrorResponse ? error.status : null;
      this.status.set(status === 401 ? 'E-mail ou senha inválidos.'
        : status === 422 ? 'O Laravel rejeitou os dados informados. Revise o e-mail e a senha.'
        : 'Não foi possível entrar. Tente novamente.');
      return false;
    }
    return this.verify(login.token, login.user ?? null);
  }

  restore(): Promise<boolean> {
    if (this.activeToken()) return Promise.resolve(true);
    if (this.restoration) return this.restoration;

    const token = this.readStoredToken();
    if (!token) return Promise.resolve(false);
    this.restoration = this.verify(token, this.readIdentity()).finally(() => { this.restoration = undefined; });
    return this.restoration;
  }

  async signOut(): Promise<void> {
    const token = this.activeToken();
    if (!token || this.ending()) return;

    this.ending.set(true);
    this.clear('');
    const navigation = this.router.navigateByUrl('/login', { replaceUrl: true });
    try {
      await firstValueFrom(this.api.logout(token));
    } catch (error) {
      if (!(error instanceof HttpErrorResponse && error.status === 401)) {
        this.status.set('Sessão local encerrada. O Laravel não confirmou a revogação do token.');
      }
    } finally {
      this.ending.set(false);
      await navigation;
    }
  }

  reject(token: string, status: 401 | 403): void {
    if (this.activeToken() !== token) return;
    this.clear(status === 401 ? expired : accessDenied);
    void this.router.navigateByUrl('/login', { replaceUrl: true });
  }

  private async verify(token: string, identity: AdminIdentity | null): Promise<boolean> {
    try {
      await firstValueFrom(this.api.verifyAccess(token));
      this.activeToken.set(token);
      this.identity.set(identity);
      this.storeSession(token, identity);
      return true;
    } catch (error) {
      this.clear(accessMessage(error));
      return false;
    }
  }

  private clear(message: string): void {
    this.activeToken.set(null);
    this.identity.set(null);
    this.storeSession(null, null);
    this.status.set(message);
  }

  private readStoredToken(): string | null {
    try {
      return this.document.defaultView?.sessionStorage.getItem(storageKey) ?? null;
    } catch {
      return null;
    }
  }

  private readIdentity(): AdminIdentity | null {
    try {
      const stored = this.document.defaultView?.sessionStorage.getItem(identityKey);
      return stored ? adminIdentitySchema.safeParse(JSON.parse(stored)).data ?? null : null;
    } catch {
      return null;
    }
  }

  private storeSession(token: string | null, identity: AdminIdentity | null): void {
    try {
      const storage = this.document.defaultView?.sessionStorage;
      storage?.removeItem(identityKey);
      if (token === null) storage?.removeItem(storageKey);
      else storage?.setItem(storageKey, token);
      if (identity) storage?.setItem(identityKey, JSON.stringify(identity));
    } catch {
      // A sessão funciona em memória quando o armazenamento está bloqueado.
    }
  }
}
