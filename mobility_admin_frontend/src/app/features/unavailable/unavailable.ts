import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { ActivatedRoute, RouterLink } from '@angular/router';

@Component({
  selector: 'ot-unavailable',
  imports: [RouterLink],
  template: `
    <div class="page-heading">
      <div><h1>{{ title }}</h1><p>{{ description }}</p></div>
      <span class="status amber"><i></i>Indisponível</span>
    </div>
    <section class="panel empty">
      <h2>Módulo indisponível nesta fase</h2>
      <a class="button secondary" routerLink="/dashboard">Voltar ao dashboard</a>
    </section>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Unavailable {
  private readonly route = inject(ActivatedRoute);
  protected readonly title: string = this.route.snapshot.data['label'];
  protected readonly description: string = this.route.snapshot.data['description'];
}
