import { ChangeDetectionStrategy, Component, signal } from '@angular/core';
import { RouterOutlet } from '@angular/router';
import { AdminHeader } from './admin-header';
import { Sidebar } from './sidebar';

@Component({
  selector: 'ot-admin-layout',
  imports: [AdminHeader, RouterOutlet, Sidebar],
  template: `
    <a class="skip-link" href="#main-content">Ir para o conteúdo</a>
    <div class="admin-layout">
      <ot-sidebar [collapsed]="collapsed()" />
      <div class="admin-body">
        <ot-header [page]="label()" [collapsed]="collapsed()" (toggleSidebar)="collapsed.update(invert)" />
        <main id="main-content" class="workspace" tabindex="-1">
          <router-outlet #outlet="outlet" (activate)="label.set(outlet.activatedRouteData['label'] ?? 'Admin')" />
        </main>
      </div>
    </div>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AdminLayout {
  protected readonly collapsed = signal(globalThis.matchMedia?.('(max-width: 760px)').matches ?? false);
  protected readonly label = signal('Admin');
  protected readonly invert = (value: boolean) => !value;
}
