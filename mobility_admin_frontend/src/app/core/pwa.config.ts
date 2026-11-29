import { DOCUMENT } from '@angular/common';
import { inject, InjectionToken } from '@angular/core';

export const PWA_BASE_URL = new InjectionToken<string>('Base pública do PWA', {
  providedIn: 'root',
  factory: () => {
    const document = inject(DOCUMENT);
    const configured = document.querySelector<HTMLMetaElement>('meta[name="opentransit-pwa-base-url"]')?.content.trim();
    const hostname = document.location?.hostname;
    const loopback = hostname === 'localhost' || hostname === '127.0.0.1' || hostname === '[::1]';
    return configured || (loopback ? 'http://localhost:4200' : '');
  },
});

export function pwaLineUrl(base: string, lineId: number): string | null {
  try {
    const url = new URL(base);
    if ((url.protocol !== 'https:' && url.protocol !== 'http:') || url.username || url.password) return null;
    url.pathname = url.pathname.replace(/\/+$/, '') + '/lines/' + lineId;
    url.search = '';
    url.hash = '';
    return url.href;
  } catch {
    return null;
  }
}
