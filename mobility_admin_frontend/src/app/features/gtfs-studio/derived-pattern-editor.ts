import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, OnInit, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import type { Subscription } from 'rxjs';
import { type GtfsCatalog, type GtfsPattern, semanticStatusLabels } from './gtfs-catalog';
import type { SegmentTrace } from './gtfs-pattern-map';
import { NormalizationJobs } from './normalization-jobs';
import { GtfsStudioApi, type NormalizationPreview } from './gtfs-studio.api';
import { type Boundary, type SegmentDraft, buildNormalizationPlan, maxSegments, minSegments, segmentColors, updateBoundary } from './normalization-plan';

@Component({
  selector: 'ot-derived-pattern-editor',
  templateUrl: './derived-pattern-editor.html',
  styleUrl: './derived-pattern-editor.css',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DerivedPatternEditor implements OnInit {
  readonly pattern = input.required<GtfsPattern>();
  readonly code = input.required<string>();
  readonly lines = input.required<GtfsCatalog['lines']>();
  readonly closed = output<void>();

  protected readonly jobs = inject(NormalizationJobs);
  protected readonly confirming = signal(false);
  protected readonly canSave = computed(() => {
    const preview = this.result();
    return !this.loading() && preview?.status === 'validated'
      && preview.plan.segments.length === preview.segments.length
      && preview.plan.segments.every((segment) => segment.geometry_start_anchor !== undefined
        && segment.geometry_end_anchor !== undefined)
      && this.jobs.canSubmit(preview);
  });
  private readonly api = inject(GtfsStudioApi);
  private readonly destroy = inject(DestroyRef);
  private request?: Subscription;
  private nextId = 1;
  private readonly segments = signal<readonly SegmentDraft[]>([]);
  protected readonly drafts = this.segments.asReadonly();
  protected readonly target = signal<{ id: number; boundary: Boundary } | null>(null);
  protected readonly result = signal<NormalizationPreview | null>(null);
  protected readonly error = signal('');
  protected readonly loading = signal(false);
  protected readonly choices = signal<ReadonlyMap<number, number>>(new Map());
  protected readonly colors = segmentColors;
  protected readonly min = minSegments;
  protected readonly max = maxSegments;
  protected readonly semanticStatus = semanticStatusLabels;
  protected readonly linesById = computed(() => new Map(this.lines().map((line) => [line.id, line])));
  protected readonly available = computed(() => this.lines().filter((line) => line.cl !== null && (line.sl === 1 || line.sl === 2)));
  protected readonly alternatives = computed(() => {
    const preview = this.result();
    return preview?.status === 'requires_anchor_selection' ? Object.entries(preview.anchor_alternatives) : [];
  });
  readonly marks = computed(() => {
    const marks = new Map<number, string[]>();
    this.segments().forEach((segment, index) => {
      for (const occurrence of [segment.start, segment.end]) {
        if (occurrence === null) continue;
        const list = marks.get(occurrence) ?? [];
        if (!list.includes(segmentColors[index])) list.push(segmentColors[index]);
        marks.set(occurrence, list);
      }
    });
    return marks;
  });
  readonly traces = computed<readonly SegmentTrace[]>(() => {
    const preview = this.result();
    return preview?.status === 'validated'
      ? preview.segments.map((segment, index) => ({ geometry: segment.geometry, color: segmentColors[index] }))
      : [];
  });

  ngOnInit(): void { this.reset(); }

  chooseOccurrence(index: number): void {
    const target = this.target();
    if (!target || !this.pattern().stops[index]) return;
    this.replace(updateBoundary(this.segments(), target.id, target.boundary, index));
  }

  protected reset(): void {
    this.replace([
      { id: this.nextId++, start: 0, end: null, line: null },
      { id: this.nextId++, start: null, end: this.pattern().stops.length - 1, line: null },
    ]);
  }

  protected add(): void {
    const drafts = this.segments();
    if (drafts.length >= maxSegments) return;
    const end = this.pattern().stops.length - 1;
    const previous = drafts[drafts.length - 1];
    const split = previous.end === end ? null : previous.end;
    this.replace([...drafts.slice(0, -1), { ...previous, end: split },
      { id: this.nextId++, start: split, end, line: null }]);
  }

  protected remove(id: number): void {
    if (this.segments().length <= minSegments) return;
    const position = this.segments().findIndex((item) => item.id === id);
    if (position < 0) return;
    const remaining = this.segments().filter((item) => item.id !== id);
    this.replace(remaining.map((item, index) => ({
      ...item,
      start: index === 0 ? 0 : index === position ? remaining[index - 1].end : item.start,
      end: index === remaining.length - 1 ? this.pattern().stops.length - 1 : item.end,
    })));
  }

  protected assignLine(id: number, value: string): void {
    this.replace(this.segments().map((segment) => segment.id === id
      ? { ...segment, line: value ? Number(value) : null } : segment));
  }

  protected isTarget(id: number, boundary: Boundary): boolean {
    return this.target()?.id === id && this.target()?.boundary === boundary;
  }

  protected sequence(index: number | null): number | '—' {
    return index === null ? '—' : this.pattern().stops[index]?.sequence ?? '—';
  }

  protected chooseAnchor(sequence: string, value: string): void {
    this.choices.update((current) => {
      const next = new Map(current);
      if (value) next.set(Number(sequence), Number(value));
      else next.delete(Number(sequence));
      return next;
    });
  }

  protected preview(): void {
    if (this.loading()) return;
    const eligible = new Set(this.available().map((line) => line.id));
    const result = buildNormalizationPlan(this.code(), this.pattern(), this.segments(), eligible, this.choices());
    if ('error' in result) {
      this.error.set(result.error);
      return;
    }
    this.target.set(null);
    this.confirming.set(false);
    if (this.result()?.status === 'validated') this.result.set(null);
    this.error.set('');
    this.loading.set(true);
    this.request = this.api.preview(result.plan).pipe(takeUntilDestroyed(this.destroy)).subscribe({
      next: (preview) => {
        if (preview.status === 'validated') this.jobs.refreshed(preview.plan_hash);
        this.result.set(preview);
        this.loading.set(false);
      },
      error: (error: unknown) => {
        this.loading.set(false);
        const status = error instanceof HttpErrorResponse ? error.status : null;
        const reason = status === 422 ? 'O backend rejeitou o plano. Revise os segmentos e as âncoras.'
          : status === 404 ? 'O pattern de origem não está disponível para simulação.'
          : status === 429 ? 'O GTFS Studio está ocupado. Aguarde antes de solicitar nova prévia.'
          : 'Não foi possível gerar a prévia de normalização.';
        this.error.set(reason);
      },
    });
  }

  protected confirmSave(): void {
    if (!this.confirming() || !this.canSave()) return;
    const preview = this.result();
    this.confirming.set(false);
    if (preview?.status === 'validated') this.jobs.save(preview);
  }

  private replace(drafts: readonly SegmentDraft[]): void {
    this.confirming.set(false);
    this.request?.unsubscribe();
    this.loading.set(false);
    this.segments.set(drafts);
    this.target.set(null);
    this.result.set(null);
    this.choices.set(new Map());
    this.error.set('');
  }
}
