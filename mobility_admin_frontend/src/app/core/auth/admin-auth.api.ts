import { HttpClient } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';
import { map } from 'rxjs';
import * as z from 'zod';
import { gtfsStudioBase, LARAVEL_API_BASE } from '../api.config';

export interface Credentials {
  readonly email: string;
  readonly password: string;
}

export const adminIdentitySchema = z.object({ name: z.string().min(1), email: z.string().min(1) });
export type AdminIdentity = z.infer<typeof adminIdentitySchema>;

const loginResponse = z.object({
  data: z.object({ token: z.string().min(1), user: adminIdentitySchema.optional().catch(undefined) }),
});
export type AdminLogin = z.infer<typeof loginResponse>['data'];
const historyEnvelope = z.object({ data: z.array(z.unknown()) });
const acceptJson = { Accept: 'application/json' };

@Injectable({ providedIn: 'root' })
export class AdminAuthApi {
  private readonly http = inject(HttpClient);
  private readonly base = inject(LARAVEL_API_BASE).replace(/\/$/, '');

  login(credentials: Credentials) {
    return this.http.post<unknown>(this.base + '/auth/login', credentials, {
      headers: acceptJson,
      timeout: 15000,
    }).pipe(map((response) => loginResponse.parse(response).data));
  }

  verifyAccess(token: string) {
    return this.http.get<unknown>(gtfsStudioBase(this.base) + '/normalizations', {
      headers: { ...acceptJson, Authorization: 'Bearer ' + token },
      timeout: 40000,
    }).pipe(map((response) => {
      historyEnvelope.parse(response);
    }));
  }

  logout(token: string) {
    return this.http.post<unknown>(this.base + '/auth/logout', null, {
      headers: { ...acceptJson, Authorization: 'Bearer ' + token },
      timeout: 15000,
    });
  }
}
