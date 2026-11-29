import { HttpErrorResponse } from '@angular/common/http';
import { computed, DestroyRef, inject, Injectable, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { EMPTY, expand, switchMap, timer } from 'rxjs';
import type { DerivedPatternRef } from './gtfs-catalog';
import { GtfsStudioApi, type NormalizationJob, type ValidatedPreview } from './gtfs-studio.api';

export const jobPollInterval = 2500;

interface TrackedJob {
  readonly id: number;
  readonly code: string;
  readonly hash: string;
  readonly state?: NormalizationJob['state'];
  readonly detail?: NormalizationJob;
}

@Injectable()
export class NormalizationJobs {
  private readonly api = inject(GtfsStudioApi);
  private readonly destroy = inject(DestroyRef);
  private readonly accepted = signal<ReadonlySet<string>>(new Set());
  private readonly record = signal<TrackedJob | null>(null);
  private readonly posting = signal(false);
  private readonly polling = signal(false);
  private readonly message = signal('');
  private readonly stale = signal<string | null>(null);
  private readonly results = signal<ReadonlyMap<string, readonly DerivedPatternRef[]>>(new Map());
  private readonly completion = signal<{ code: string; job: NormalizationJob } | null>(null);

  readonly job = this.record.asReadonly();
  readonly error = this.message.asReadonly();
  readonly submitting = this.posting.asReadonly();
  readonly tracking = this.polling.asReadonly();
  readonly staleHash = this.stale.asReadonly();
  readonly completed = this.completion.asReadonly();
  readonly savedPatterns = this.results.asReadonly();
  readonly unfinished = computed(() => {
    const job = this.record();
    return !!job && job.state !== 'succeeded' && job.state !== 'failed';
  });

  canSubmit(preview: ValidatedPreview): boolean {
    return !this.posting() && !this.polling() && !this.unfinished()
      && !this.accepted().has(preview.plan_hash) && this.stale() !== preview.plan_hash;
  }

  refreshed(hash: string): void {
    if (this.stale() === hash) this.stale.set(null);
  }

  save(preview: ValidatedPreview): void {
    if (!this.canSubmit(preview)) return;
    this.posting.set(true);
    this.message.set('');
    this.api.submit(preview.plan, preview.plan_hash).pipe(takeUntilDestroyed(this.destroy)).subscribe({
      next: (submission) => {
        this.posting.set(false);
        this.accepted.update((hashes) => new Set(hashes).add(preview.plan_hash));
        const job = { id: submission.id, code: preview.plan.code, hash: preview.plan_hash, state: submission.state };
        this.record.set(job);
        this.follow(job);
      },
      error: (error: unknown) => {
        this.posting.set(false);
        if (error instanceof HttpErrorResponse && error.status === 409 && error.error?.error === 'gtfs_plan_changed') {
          this.stale.set(preview.plan_hash);
        }
        this.message.set(jobError(error, 'save'));
      },
    });
  }

  resume(): void {
    const job = this.record();
    if (job && !this.polling()) this.follow(job);
  }

  private follow(job: TrackedJob): void {
    this.polling.set(true);
    this.message.set('');
    const detail = () => this.api.detail(job.id);
    detail().pipe(
      expand((snapshot) => snapshot.state === 'running'
        ? timer(jobPollInterval).pipe(switchMap(detail)) : EMPTY),
      takeUntilDestroyed(this.destroy),
    ).subscribe({
      next: (snapshot) => {
        this.record.set({ ...job, state: snapshot.state, detail: snapshot });
        if (snapshot.state === 'failed') {
          this.accepted.update((hashes) => {
            const next = new Set(hashes);
            next.delete(job.hash);
            return next;
          });
        }
        if (snapshot.state === 'succeeded') {
          const refs = snapshot.patterns?.map((pattern) => ({
            line_id: pattern.operational_line_id,
            feed_version_id: pattern.feed_version_id,
            pattern_id: pattern.pattern_id,
            source_feed_version_id: snapshot.plan.source_feed_version_id,
            parent_pattern_id: pattern.parent_pattern_id,
            derived_pattern_code: pattern.derived_pattern_code,
          })) ?? [];
          this.results.update((all) => new Map(all).set(job.code, [...(all.get(job.code) ?? []), ...refs]));
          this.completion.set({ code: job.code, job: snapshot });
        }
      },
      complete: () => this.polling.set(false),
      error: (error: unknown) => {
        this.polling.set(false);
        this.message.set(jobError(error, 'detail'));
      },
    });
  }
}

function jobError(error: unknown, stage: 'save' | 'detail'): string {
  const fallback = stage === 'save' ? 'Falha ao enviar a normalização.' : 'Falha ao consultar o job.';
  if (!(error instanceof HttpErrorResponse)) return fallback;
  switch (error.status) {
    case 0: return fallback + ' Falha de rede.';
    case 401: return 'A sessão administrativa expirou.';
    case 403: return 'O Laravel negou o acesso à normalização.';
    case 404: return stage === 'save' ? 'O pattern de origem não está disponível.' : 'O Laravel não encontrou o job.';
    case 409: return error.error?.error === 'gtfs_plan_changed'
      ? 'O plano mudou no backend. Gere uma nova prévia.'
      : 'Já existe uma normalização em execução. Tente novamente após a conclusão.';
    case 422: return 'O backend rejeitou o plano ou os parâmetros da normalização.';
    case 429: return 'Limite de requisições atingido. Aguarde antes de tentar novamente.';
    case 503: return error.error?.error === 'gtfs_source_directory_required'
      ? 'O processor precisa do diretório do feed original para persistir.'
      : 'O GTFS Studio está temporariamente indisponível.';
    default: return fallback + ' HTTP ' + error.status + '.';
  }
}
