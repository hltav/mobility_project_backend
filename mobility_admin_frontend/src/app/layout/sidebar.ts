import { ChangeDetectionStrategy, Component, input } from '@angular/core';
import { RouterLink, RouterLinkActive } from '@angular/router';
import { Icon } from './icon';
import { navigation } from './navigation';

@Component({
  selector: 'ot-sidebar',
  imports: [Icon, RouterLink, RouterLinkActive],
  template: `
    <aside class="sidebar-inner">
      <a class="brand" routerLink="/dashboard" aria-label="OpenTransit Admin, início">
        <span class="brand-icon"><ot-icon name="bus" /></span>
        <span class="brand-text"><strong>OpenTransit</strong><small>ADMIN</small></span>
      </a>
      <nav aria-label="Navegação principal">
        @for (group of navigation; track group.label) {
          <div class="nav-group">
            <p class="nav-label">{{ group.label }}</p>
            @for (item of group.items; track item.path) {
              <a class="nav-link" [routerLink]="['/', item.path]" routerLinkActive="active" ariaCurrentWhenActive="page"
                [attr.aria-label]="item.pending ? item.label + ' (indisponível)' : item.label"
                [title]="item.pending ? item.label + ' (indisponível)' : item.label">
                <ot-icon [name]="item.icon" /><span class="nav-text">{{ item.label }}</span>
                @if (item.pending) { <span class="nav-pending" aria-hidden="true">Em breve</span> }
              </a>
            }
          </div>
        }
      </nav>
      <div class="sidebar-footer"><span class="footer-mark"></span><span class="nav-text">OpenTransit Admin</span></div>
    </aside>
  `,
  host: { '[class.collapsed]': 'collapsed()', id: 'admin-sidebar' },
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Sidebar {
  readonly collapsed = input.required<boolean>();
  protected readonly navigation = navigation;
}
