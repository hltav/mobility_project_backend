import { NgTemplateOutlet } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import {
  ChangeDetectionStrategy, Component, computed, DestroyRef, effect, ElementRef, inject, signal, untracked, viewChild, viewChildren,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import type { Subscription } from 'rxjs';
import { ZodError } from 'zod';
import { PWA_BASE_URL, pwaLineUrl } from '../../core/pwa.config';
import { DerivedPatternEditor } from './derived-pattern-editor';
import { Icon } from '../../layout/icon';
import { type DerivedPattern, type DerivedPatternRef, type GtfsCatalog, type GtfsPattern, patternKey, routeCode, semanticStatusLabels } from './gtfs-catalog';
import { GtfsPatternMap, type MapStyle, type SegmentTrace } from './gtfs-pattern-map';
import { GtfsStudioApi } from './gtfs-studio.api';
import { identifiesPattern, isCurrentMapping, mappingStatus, patternMappingLabel } from './pattern-mapping';
import { type MappingChange, PatternReview, type ReviewPattern } from './pattern-review';
import type { VehiclePosition } from './vehicle-evidence';
import { NormalizationJobs } from './normalization-jobs';
import { lineSearchText, type LineCatalogProgress, OperationalLineCatalog } from './operational-line-catalog';

type PatternChoice =
  | { kind: 'original'; key: string; data: GtfsPattern }
  | { kind: 'derived'; key: string; data: DerivedPatternRef };

const derivedKey = (item: DerivedPatternRef) =>
  'derived:' + item.feed_version_id + ':' + item.line_id + ':' + item.derived_pattern_code;

type SearchState =
  | { kind: 'idle' }
  | { kind: 'loading'; code: string }
  | { kind: 'no-gtfs'; code: string }
  | { kind: 'error'; message: string }
  | { kind: 'success'; data: GtfsCatalog };

@Component({
  selector: 'ot-gtfs-studio',
  imports: [Icon, GtfsPatternMap, NgTemplateOutlet, DerivedPatternEditor, PatternReview],
  providers: [NormalizationJobs],
  templateUrl: './gtfs-studio.html',
  styleUrl: './gtfs-studio.css',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class GtfsStudio {
  private readonly api = inject(GtfsStudioApi);
  private readonly operationalCatalog = inject(OperationalLineCatalog);
  private readonly destroy = inject(DestroyRef);
  private readonly stopRows = viewChildren<ElementRef<HTMLButtonElement>>('stopRow');
  private request?: Subscription;
  private derivedRequest?: Subscription;
  private refreshRequest?: Subscription;
  protected readonly jobs = inject(NormalizationJobs);
  protected readonly semanticStatus = semanticStatusLabels;
  protected readonly mapStyle = signal<MapStyle>('auto');
  protected readonly refreshError = signal('');
  protected readonly derivedStatus = signal('');
  protected readonly derivedPattern = signal<DerivedPattern | null>(null);

  protected readonly editing = signal(false);
  protected readonly reviewing = signal(false);
  private readonly review = viewChild(PatternReview);
  protected readonly associationBusy = computed(() => this.review()?.saving() ?? false);
  private readonly pwaBase = inject(PWA_BASE_URL);
  private readonly emptyVehicles: readonly VehiclePosition[] = [];
  protected readonly vehicles = computed(() => this.review()?.positions() ?? this.emptyVehicles);
  protected readonly mappingStatus = mappingStatus;
  protected readonly reviewPattern = computed<ReviewPattern | null>(() => {
    const pattern = this.pattern();
    const choice = this.choice();
    if (!pattern) return null;
    return {
      pattern_id: pattern.pattern_id, feed_version_id: pattern.feed_version_id,
      route_id: pattern.route_id, shape_id: pattern.shape_id, gtfs_direction_id: pattern.gtfs_direction_id,
      derivedLineId: choice?.kind === 'derived' ? choice.data.line_id : null,
      headsign: this.originalPattern()?.gtfs_headsign ?? this.derivedPattern()?.headsign ?? null,
      firstStop: this.originalPattern()?.first_stop ?? this.derivedPattern()?.origin ?? null,
      lastStop: this.originalPattern()?.last_stop ?? this.derivedPattern()?.destination ?? null,
      stopCount: pattern.stops.length,
    };
  });
  private readonly editor = viewChild(DerivedPatternEditor);
  private readonly emptyMarks: ReadonlyMap<number, readonly string[]> = new Map();
  private readonly emptyTraces: readonly SegmentTrace[] = [];
  protected readonly marks = computed(() => this.editor()?.marks() ?? this.emptyMarks);
  protected readonly traces = computed(() => this.editor()?.traces() ?? this.emptyTraces);

  protected readonly lineCatalog = signal<LineCatalogProgress | null>(null);
  protected readonly loadingLines = signal(false);
  protected readonly lineCatalogError = signal('');
  protected readonly lineFilter = signal('');
  protected readonly selectedLineKey = signal('');
  protected readonly selectedLine = computed(() =>
    this.lineCatalog()?.lines.find((line) => line.key === this.selectedLineKey()),
  );
  protected readonly filteredLines = computed(() => {
    const filter = lineSearchText(this.lineFilter());
    const lines = this.lineCatalog()?.lines ?? [];
    return filter ? lines.filter((line) => line.searchText.includes(filter)) : lines;
  });
  protected readonly lineOptions = computed(() => {
    const selected = this.selectedLine();
    const options = this.filteredLines();
    return selected && !options.includes(selected) ? [selected, ...options] : options;
  });
  protected readonly hasGtfs = computed(() => {
    const data = this.catalog();
    return !!data && (data.routes.length > 0 || data.patterns.length > 0 || this.derivedRefs().length > 0);
  });

  protected readonly state = signal<SearchState>({ kind: 'idle' });
  protected readonly selectedPattern = signal('');
  protected readonly selectedOccurrence = signal<number | null>(null);
  private readonly catalog = computed(() => {
    const state = this.state();
    return state.kind === 'success' ? state.data : null;
  });
  private readonly derivedRefs = computed(() => {
    const catalog = this.catalog();
    if (!catalog) return [];
    const refs = new Map<string, DerivedPatternRef>();
    for (const item of [...catalog.derivations, ...(this.jobs.savedPatterns().get(catalog.code) ?? [])]) {
      refs.set(derivedKey(item), item);
    }
    return [...refs.values()];
  });
  protected readonly choices = computed<PatternChoice[]>(() => {
    const derived = this.derivedRefs();
    const ids = new Set(derived.map(patternKey));
    const originals = this.catalog()?.patterns.filter((item) => !ids.has(patternKey(item))) ?? [];
    return [
      ...originals.map((data) => ({ kind: 'original' as const, key: patternKey(data), data })),
      ...derived.map((data) => ({ kind: 'derived' as const, key: derivedKey(data), data })),
    ];
  });
  protected readonly choice = computed(() => this.choices().find((item) => item.key === this.selectedPattern()));
  protected readonly originalPattern = computed(() => {
    const choice = this.choice();
    return choice?.kind === 'original' ? choice.data : null;
  });
  protected readonly pattern = computed(() => this.originalPattern() ?? this.derivedPattern());
  protected readonly operationalLine = computed(() => {
    const catalog = this.catalog();
    const choice = this.choice();
    if (!catalog || !choice) return null;
    if (choice.kind === 'derived') return catalog.lines.find((line) => line.id === choice.data.line_id) ?? null;

    const pattern = choice.data;
    const now = Date.now();
    const ids = new Set(catalog.mappings.filter((mapping) =>
      mapping.status === 'confirmed'
      && identifiesPattern(mapping, pattern) && isCurrentMapping(mapping, now),
    ).map((mapping) => mapping.line_id));
    return ids.size === 1 ? catalog.lines.find((line) => ids.has(line.id)) ?? null : null;
  });
  protected readonly canEdit = computed(() => {
    const pattern = this.originalPattern();
    const eligibleLines = this.catalog()?.lines.filter((line) => line.cl !== null && (line.sl === 1 || line.sl === 2));
    return !!pattern?.geometry && pattern.geometry.coordinates.length >= 3 && pattern.stops.length >= 3
      && pattern.trips.length > 0 && (eligibleLines?.length ?? 0) >= 2;
  });
  protected readonly route = computed(() => {
    const pattern = this.pattern();
    return this.catalog()?.routes.find((route) =>
      route.id === pattern?.route_id && route.feed_version_id === pattern.feed_version_id,
    );
  });
  protected readonly availableLines = computed(() => {
    const catalog = this.catalog();
    const pattern = this.pattern();
    const now = Date.now();
    return catalog?.lines.map((line) => ({
      line,
      pwaUrl: pwaLineUrl(this.pwaBase, line.id),
      mapping: pattern && catalog.mappings.find((mapping) =>
        mapping.line_id === line.id && identifiesPattern(mapping, pattern) && isCurrentMapping(mapping, now),
      ),
    })) ?? [];
  });
  protected readonly derivations = computed(() => {
    const pattern = this.pattern();
    return this.derivedRefs().filter((item) =>
      !pattern || (item.source_feed_version_id === pattern.feed_version_id && item.parent_pattern_id === pattern.pattern_id),
    );
  });
  protected readonly otherDerivations = computed(() => {
    const selected = new Set(this.derivations());
    return this.derivedRefs().filter((item) => !selected.has(item));
  });

  constructor() {
    effect(() => {
      const completed = this.jobs.completed();
      if (completed) untracked(() => this.refreshCatalog(completed.code));
    });
    this.loadLines();
  }

  protected loadLines(): void {
    if (this.loadingLines()) return;
    this.lineCatalogError.set('');
    this.loadingLines.set(true);
    this.operationalCatalog.load().pipe(takeUntilDestroyed(this.destroy)).subscribe({
      next: (catalog) => this.lineCatalog.set(catalog),
      complete: () => {
        this.loadingLines.set(false);
        const catalog = this.lineCatalog();
        if (catalog && catalog.loadedRecords !== catalog.total) {
          this.lineCatalogError.set('A quantidade de registros recebidos diverge do total informado. Atualize o catálogo.');
        }
      },
      error: (error: unknown) => {
        this.loadingLines.set(false);
        const partial = !!this.lineCatalog()?.lines.length;
        const reason = error instanceof HttpErrorResponse && error.status === 429
          ? 'Limite de consultas atingido. Tente novamente em instantes.'
          : 'Falha ao carregar o catálogo de linhas.';
        this.lineCatalogError.set(reason + (partial ? ' A lista exibida está incompleta.' : ''));
      },
    });
  }

  protected selectLine(key: string): void {
    if (key === this.selectedLineKey()) return;
    this.selectedLineKey.set(key);
    if (this.state().kind === 'loading') {
      this.request?.unsubscribe();
      this.state.set({ kind: 'idle' });
    }
  }

  protected search(event: Event): void {
    event.preventDefault();
    if (this.associationBusy()) return;
    const line = this.selectedLine();
    if (!line) return;
    const code = line.code;
    this.request?.unsubscribe();
    this.refreshRequest?.unsubscribe();
    this.refreshError.set('');
    this.selectPattern('');
    if (!routeCode.safeParse(code).success) {
      this.state.set({ kind: 'error', message: 'O código desta linha cadastrada está fora do formato aceito pelo GTFS Studio.' });
      return;
    }

    this.state.set({ kind: 'loading', code });
    this.request = this.api.catalog(code).pipe(takeUntilDestroyed(this.destroy)).subscribe({
      next: (data) => {
        if (data.lines.length && !data.lines.some((item) => line.operationalIds.has(item.id))) {
          this.state.set({ kind: 'error', message: 'O GTFS Studio retornou outro cadastro para este código público.' });
          return;
        }
        this.state.set(data.lines.length || data.routes.length || data.patterns.length || data.derivations.length
          ? { kind: 'success', data } : { kind: 'no-gtfs', code });
        const first = this.choices()[0];
        if (first) this.selectPattern(first.key);
      },
      error: (error: unknown) => {
        if (error instanceof HttpErrorResponse && error.status === 404
          && error.error?.error === 'gtfs_selection_not_found') {
          this.state.set({ kind: 'no-gtfs', code });
          return;
        }
        this.state.set({ kind: 'error', message: this.errorMessage(error) });
      },
    });
  }

  protected selectPattern(key: string): void {
    if (this.associationBusy() || this.selectedPattern() === key) return;
    this.derivedRequest?.unsubscribe();
    this.editing.set(false);
    this.reviewing.set(false);
    this.selectedPattern.set(key);
    this.selectedOccurrence.set(null);
    this.derivedPattern.set(null);
    this.derivedStatus.set('');
    const choice = this.choice();
    if (choice?.kind !== 'derived') return;
    const ref = choice.data;
    this.derivedStatus.set('Carregando pattern derivado…');
    this.derivedRequest = this.api.derived(ref.feed_version_id, ref.line_id, ref.derived_pattern_code)
      .pipe(takeUntilDestroyed(this.destroy)).subscribe({
        next: (data) => {
          const pattern = data.patterns[0];
          if (pattern.pattern_id !== ref.pattern_id || pattern.feed_version_id !== ref.feed_version_id
            || data.operational_line_id !== ref.line_id || pattern.derived_pattern_code !== ref.derived_pattern_code) {
            this.derivedStatus.set('O Laravel devolveu um pattern diferente da seleção.');
            return;
          }
          this.derivedPattern.set(pattern);
          this.derivedStatus.set('');
        },
        error: (error: unknown) => this.derivedStatus.set(error instanceof HttpErrorResponse && error.status === 404
          ? 'Detalhes do derivado indisponíveis. Verifique a configuração da prévia GTFS no Laravel.'
          : 'Não foi possível carregar os detalhes do pattern derivado.'),
      });
  }

  protected associationLabel(choice: PatternChoice): string {
    const identity = choice.kind === 'original' ? choice.data
      : choice.key === this.selectedPattern() ? this.derivedPattern() ?? undefined : undefined;
    const mappings = this.catalog()?.mappings ?? [];
    const relevant = choice.kind === 'derived'
      ? mappings.filter((mapping) => mapping.line_id === choice.data.line_id) : mappings;
    return patternMappingLabel(relevant, choice.data, identity, Date.now());
  }

  protected selectStop(index: number, fromMap = false): void {
    this.selectedOccurrence.set(index);
    this.editor()?.chooseOccurrence(index);
    if (fromMap) this.stopRows()[index]?.nativeElement.scrollIntoView?.({ block: 'nearest' });
  }

  protected refreshAfterMappingChange(code: string, change: MappingChange): void {
    const message = change === 'association' ? 'Associação salva.'
      : change === 'revoked' ? 'Revogação registrada.' : 'Aprovação registrada.';
    this.refreshCatalog(code, message + ' A atualização do catálogo falhou. Consulte a linha novamente.');
  }

  private refreshCatalog(code: string, errorMessage = 'Job concluído. A atualização do catálogo falhou. Pesquise a linha novamente.'): void {
    if (this.catalog()?.code !== code) return;
    this.refreshRequest?.unsubscribe();
    this.refreshError.set('');
    this.refreshRequest = this.api.catalog(code).pipe(takeUntilDestroyed(this.destroy)).subscribe({
      next: (data) => {
        this.applyRefreshedCatalog(data);
      },
      error: () => this.refreshError.set(errorMessage),
    });
  }

  protected applyRefreshedCatalog(data: GtfsCatalog): void {
    const previous = this.catalog();
    if (previous?.code !== data.code) return;
    const originals = new Map(previous.patterns.map((pattern) => [patternKey(pattern), pattern]));
    this.state.set({ kind: 'success', data: {
      ...data, patterns: data.patterns.map((pattern) => originals.get(patternKey(pattern)) ?? pattern),
    } });
    if (!this.choice()) this.selectPattern(this.choices()[0]?.key ?? '');
  }

  private errorMessage(error: unknown): string {
    if (error instanceof ZodError) return 'A resposta do catálogo GTFS veio em um formato inesperado.';
    if (error instanceof HttpErrorResponse) {
      switch (error.status) {
        case 0: return 'Não foi possível conectar ao Laravel. Tente novamente.';
        case 401: return 'Sua sessão administrativa expirou.';
        case 403: return 'Sua conta não tem acesso ao catálogo GTFS.';
        case 404: return 'O catálogo GTFS não está disponível neste ambiente.';
        case 429: return 'O GTFS Studio está ocupado. Tente novamente em instantes.';
        case 503: return 'O catálogo GTFS está temporariamente indisponível.';
      }
    }
    return 'Não foi possível consultar o catálogo GTFS.';
  }
}
