import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';
import { AdminSession } from '../core/auth/admin-session';
import { ThemeService } from '../core/theme';
import { Icon } from './icon';

@Component({
  selector: 'ot-header',
  imports: [Icon],
  template: `
    <header class="topbar">
      <div class="topbar-start">
        <button class="icon-button" type="button" (click)="toggleSidebar.emit()"
          aria-controls="admin-sidebar" [attr.aria-expanded]="!collapsed()"
          [attr.aria-label]="collapsed() ? 'Expandir menu' : 'Recolher menu'">
          <ot-icon name="panel" />
        </button>
        <span class="header-divider" aria-hidden="true"></span>
        <div class="breadcrumbs" aria-label="Página atual">
          <span>Admin</span><ot-icon name="chevron" /><strong>{{ page() }}</strong>
        </div>
      </div>
      <div class="topbar-actions">
        <button class="icon-button" type="button" (click)="theme.toggle()"
          [attr.aria-label]="theme.current() === 'dark' ? 'Ativar tema claro' : 'Ativar tema escuro'">
          <ot-icon [name]="theme.current() === 'dark' ? 'sun' : 'moon'" />
        </button>
        @if (session.user(); as user) {
          <div class="header-account">
            <span class="header-avatar" aria-hidden="true">{{ initials() }}</span>
            <span class="header-identity"><strong>{{ user.name }}</strong><small>{{ user.email }}</small></span>
          </div>
        }
        <button class="button secondary" type="button" (click)="session.signOut()" [disabled]="session.signingOut()">
          {{ session.signingOut() ? 'Saindo…' : 'Sair' }}
        </button>
      </div>
    </header>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AdminHeader {
  readonly page = input.required<string>();
  readonly collapsed = input.required<boolean>();
  readonly toggleSidebar = output<void>();
  protected readonly theme = inject(ThemeService);
  protected readonly session = inject(AdminSession);
  protected readonly initials = computed(() =>
    this.session.user()?.name.trim().split(/\s+/).slice(0, 2).map((word) => word.charAt(0)).join('').toUpperCase(),
  );
}
