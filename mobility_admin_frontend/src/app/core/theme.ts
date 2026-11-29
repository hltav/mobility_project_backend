import { DOCUMENT } from '@angular/common';
import { effect, inject, Injectable, signal } from '@angular/core';

type Theme = 'dark' | 'light';
const storageKey = 'opentransit-admin-theme';

@Injectable({ providedIn: 'root' })
export class ThemeService {
  private readonly document = inject(DOCUMENT);
  private readonly preference = signal<Theme>(this.read());
  readonly current = this.preference.asReadonly();

  constructor() {
    effect(() => {
      const theme = this.current();
      this.document.documentElement.dataset['theme'] = theme;
      try {
        this.document.defaultView?.localStorage.setItem(storageKey, theme);
      } catch {
        // O tema continua ativo na sessão mesmo com armazenamento bloqueado.
      }
    });
  }

  toggle(): void {
    this.preference.update((theme) => theme === 'dark' ? 'light' : 'dark');
  }

  private read(): Theme {
    try {
      return this.document.defaultView?.localStorage.getItem(storageKey) === 'light' ? 'light' : 'dark';
    } catch {
      return 'dark';
    }
  }
}
