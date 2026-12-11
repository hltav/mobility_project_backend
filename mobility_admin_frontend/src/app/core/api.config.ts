import { InjectionToken } from '@angular/core';

export const LARAVEL_API_BASE = new InjectionToken<string>('Base da API Laravel', {
  providedIn: 'root',
  factory: () => '/api',
});

export function gtfsStudioBase(apiBase: string): string {
  return apiBase.replace(/\/$/, '') + '/v1/admin/gtfs';
}

export function gtfsDerivedPreviewBase(apiBase: string): string {
  return apiBase.replace(/\/$/, '') + '/v1/gtfs/preview/feeds';
}

export function operationalLinesUrl(apiBase: string): string {
  return apiBase.replace(/\/$/, '') + '/lines';
}

export function operationalLineCatalogUrl(apiBase: string): string {
  return gtfsStudioBase(apiBase) + '/catalog/lines';
}
