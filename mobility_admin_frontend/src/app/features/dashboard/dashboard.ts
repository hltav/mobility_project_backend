import { ChangeDetectionStrategy, Component } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Icon } from '../../layout/icon';
import { demoActivity, demoMetrics } from './demo-data';

@Component({
  selector: 'ot-dashboard',
  imports: [Icon, RouterLink],
  template: `
    <section class="page-heading">
      <div>
        <h1>Dashboard</h1>
        <p>Acompanhe os dados e processos de mobilidade urbana.</p>
      </div>
      <a class="button primary" routerLink="/gtfs-studio"><ot-icon name="layers" /> Abrir GTFS Studio <ot-icon name="arrow" /></a>
    </section>

    <section class="dashboard-section" aria-labelledby="overview-title">
      <div class="section-heading">
        <h2 id="overview-title">Visão operacional</h2>
        <span class="status amber"><i></i>Dados demonstrativos</span>
      </div>
      <div class="metric-grid">
        @for (metric of metrics; track metric.label) {
          <article class="panel metric">
            <span class="metric-icon {{ metric.color }}"><ot-icon [name]="metric.icon" /></span>
            <h3>{{ metric.label }}</h3>
            <p class="metric-value">{{ metric.value }}</p>
            <p class="metric-detail">{{ metric.detail }}</p>
          </article>
        }
      </div>
    </section>

    <section class="panel activity-panel" aria-labelledby="activity-title">
      <div class="panel-heading">
        <div class="panel-title"><span class="metric-icon blue"><ot-icon name="activity" /></span>
          <div><h2 id="activity-title">Atividade recente</h2><p>Exemplos de importação, normalização e validação.</p></div>
        </div>
      </div>
      <div class="table-wrap">
        <table aria-labelledby="activity-title">
          <thead><tr><th scope="col">Processo</th><th scope="col">Fonte</th><th scope="col">Tipo</th><th scope="col">Status</th><th scope="col">Atualização</th></tr></thead>
          <tbody>
            @for (row of activity; track row.process) {
              <tr><th scope="row">{{ row.process }}</th><td>{{ row.source }}</td><td>{{ row.type }}</td>
                <td><span class="status {{ row.color }}"><i></i>{{ row.state }}</span></td><td>{{ row.time }}</td></tr>
            }
          </tbody>
        </table>
      </div>
    </section>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Dashboard {
  protected readonly metrics = demoMetrics;
  protected readonly activity = demoActivity;
}
