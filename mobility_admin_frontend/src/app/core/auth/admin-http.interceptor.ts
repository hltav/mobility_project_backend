import { HttpErrorResponse, type HttpInterceptorFn } from '@angular/common/http';
import { inject } from '@angular/core';
import { catchError, throwError } from 'rxjs';
import { gtfsDerivedPreviewBase, gtfsStudioBase, LARAVEL_API_BASE, operationalLinesUrl } from '../api.config';
import { AdminSession } from './admin-session';

export const adminHttpInterceptor: HttpInterceptorFn = (request, next) => {
  const apiBase = inject(LARAVEL_API_BASE);
  const adminBase = gtfsStudioBase(apiBase);
  const derivedBase = gtfsDerivedPreviewBase(apiBase) + '/';
  const derivedPath = request.method === 'GET' && request.url.startsWith(derivedBase)
    && /^[0-9]+\/lines\/[0-9]+\/derived-patterns\/[1-9][0-9]*\.[1-9][0-9]*$/.test(request.url.slice(derivedBase.length));
  const lines = operationalLinesUrl(apiBase);
  const lineRead = request.method === 'GET' && (request.url === lines || (request.url.startsWith(lines + '/')
    && /^[1-9][0-9]*\/buses$/.test(request.url.slice(lines.length + 1))));
  if ((!request.url.startsWith(adminBase + '/') && !derivedPath && !lineRead) || request.headers.has('Authorization')) {
    return next(request);
  }

  const session = inject(AdminSession);
  const token = session.token();
  if (!token) {
    return throwError(() => new HttpErrorResponse({
      status: 401,
      statusText: 'Sessão administrativa ausente',
      url: request.url,
    }));
  }

  return next(request.clone({ setHeaders: { Authorization: 'Bearer ' + token } })).pipe(
    catchError((error: unknown) => {
      if (error instanceof HttpErrorResponse && (error.status === 401 || error.status === 403)) {
        session.reject(token, error.status);
      }
      return throwError(() => error);
    }),
  );
};
