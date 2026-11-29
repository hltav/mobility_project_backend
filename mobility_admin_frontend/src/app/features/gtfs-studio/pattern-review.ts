import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { catchError, exhaustMap, finalize, map, of, type Subscription, timer } from 'rxjs';
import type { SemanticLine, StopOccurrence } from './gtfs-catalog';
import { identifiesPattern, isCurrentMapping, mappingStatus, mappingConflictSchema, mappingReason, mappingReasonLimit, mappingRequestSchema, type MappingResult, type PatternMapping } from './pattern-mapping';
import { PWA_BASE_URL, pwaLineUrl } from '../../core/pwa.config';
import { GtfsStudioApi } from './gtfs-studio.api';
import { VehicleEvidenceApi, type VehiclePosition } from './vehicle-evidence';

export interface ReviewPattern {
  readonly pattern_id: number;
  readonly feed_version_id: number;
  readonly route_id: number;
  readonly shape_id: number | null;
  readonly gtfs_direction_id: number | null;
  readonly headsign: string | null;
  readonly firstStop: StopOccurrence | null;
  readonly lastStop: StopOccurrence | null;
  readonly stopCount: number;
}

type VehicleLoad = { kind: 'ready'; positions: VehiclePosition[] } | { kind: 'error' };

@Component({
  selector: 'ot-pattern-review',
  templateUrl: './pattern-review.html',
  styleUrl: './pattern-review.css',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PatternReview {
  readonly pattern = input.required<ReviewPattern>();
  readonly lines = input.required<readonly SemanticLine[]>();
  readonly mappings = input.required<readonly PatternMapping[]>();
  readonly closed = output<void>();
  readonly saved = output<void>();

  private readonly studio = inject(GtfsStudioApi);
  private readonly pwaBase = inject(PWA_BASE_URL);
  private readonly submitting = signal(false);
  readonly saving = this.submitting.asReadonly();
  protected readonly reason = signal('');
  protected readonly confirm = signal(false);
  protected readonly checked = signal(false);
  protected readonly replaceId = signal<number | null>(null);
  protected readonly conflict = signal<{ error: string; existing_mapping_ids?: number[] } | null>(null);
  protected readonly saveError = signal('');
  protected readonly result = signal<MappingResult | null>(null);
  protected readonly reasonLimit = mappingReasonLimit;
  protected readonly reasonLength = computed(() => Array.from(this.reason().trim()).length);
  protected readonly resultPwa = computed(() => {
    const result = this.result();
    return result?.operationally_available ? pwaLineUrl(this.pwaBase, result.operational_line_id) : null;
  });
  protected readonly conflictIds = computed(() => this.conflict()?.existing_mapping_ids ?? []);
  protected readonly canReplace = computed(() =>
    this.conflict()?.error === 'mapping_conflict' && this.conflictIds().length === 1,
  );
  protected readonly canSave = computed(() => !!this.selectedLine() && !this.saving()
    && this.checked() && mappingReason.safeParse(this.reason()).success
    && (!this.conflict() || (this.canReplace() && this.replaceId() === this.conflictIds()[0] && this.confirm())),
  );

  private readonly api = inject(VehicleEvidenceApi);
  private readonly destroy = inject(DestroyRef);
  private readonly vehiclePositions = signal<readonly VehiclePosition[]>([]);
  private poll?: Subscription;
  readonly positions = this.vehiclePositions.asReadonly();

  protected readonly selectedId = signal<number | null>(null);
  protected readonly showVehicles = signal(true);
  protected readonly gpsState = signal<'idle' | 'loading' | 'ready' | 'empty' | 'error'>('idle');
  protected readonly prefixes = computed(() => [...new Set(this.positions().map((position) => position.prefix))]);
  protected readonly statusLabel = mappingStatus;
  protected readonly selectedLine = computed(() => this.lines().find((line) => line.id === this.selectedId()));
  protected readonly lineMappings = computed(() => {
    const pattern = this.pattern();
    const now = Date.now();
    return this.mappings().filter((mapping) => mapping.line_id === this.selectedId()
      && mapping.feed_version_id === pattern.feed_version_id && isCurrentMapping(mapping, now));
  });
  protected readonly current = computed(() => this.lineMappings().find((mapping) => identifiesPattern(mapping, this.pattern())));
  protected readonly conflicts = computed(() => this.lineMappings().filter((mapping) =>
    mapping.status === 'confirmed' && !identifiesPattern(mapping, this.pattern())));

  protected setLine(value: string): void {
    if (this.saving()) return;
    this.selectedId.set(value ? Number(value) : null);
    this.checked.set(false);
    this.clearConflict();
    this.result.set(null);
    this.watch();
  }

  protected changeMode(value: boolean): void {
    this.confirm.set(value);
    this.checked.set(false);
    if (!value) this.replaceId.set(null);
  }

  protected selectReplacement(value: string): void {
    const id = Number(value);
    this.replaceId.set(this.canReplace() && id === this.conflictIds()[0] ? id : null);
    this.checked.set(false);
  }

  protected clearConflict(): void {
    this.conflict.set(null);
    this.replaceId.set(null);
    this.checked.set(false);
    this.saveError.set('');
  }

  protected knownMapping(id: number): PatternMapping | undefined {
    return this.mappings().find((mapping) => mapping.id === id);
  }

  protected save(event: Event): void {
    event.preventDefault();
    const line = this.selectedLine();
    if (!line || !this.canSave()) return;
    const { feed_version_id, route_id, pattern_id, gtfs_direction_id } = this.pattern();
    const parsed = mappingRequestSchema.safeParse({
      operational_line_id: line.id, feed_version_id, route_id, pattern_id, gtfs_direction_id,
      confirm: this.confirm(), reason: this.reason(), replace_mapping_id: this.replaceId(),
    });
    if (!parsed.success) {
      this.saveError.set('A seleção ou a justificativa não atende ao contrato da associação.');
      return;
    }
    this.submitting.set(true);
    this.saveError.set('');
    this.result.set(null);
    this.checked.set(false);
    this.studio.saveMapping(parsed.data).pipe(
      takeUntilDestroyed(this.destroy), finalize(() => this.submitting.set(false)),
    ).subscribe({
      next: (result) => {
        if (result.operational_line_id !== line.id || result.feed_version_id !== feed_version_id
          || result.route_id !== route_id || result.pattern_id !== pattern_id
          || result.gtfs_direction_id !== gtfs_direction_id || result.line.id !== line.id) {
          this.saveError.set('O servidor devolveu uma associação diferente. Confira o catálogo antes de reenviar.');
          return;
        }
        this.result.set(result);
        this.clearConflict();
        this.saved.emit();
      },
      error: (error: unknown) => {
        if (error instanceof HttpErrorResponse && error.status === 409) {
          const conflict = mappingConflictSchema.safeParse(error.error);
          this.conflict.set(conflict.success ? conflict.data : { error: 'conflict' });
          this.replaceId.set(null);
        }
        this.saveError.set(mappingError(error));
      },
    });
  }

  protected toggleVehicles(visible: boolean): void {
    this.showVehicles.set(visible);
    this.watch();
  }

  private watch(): void {
    this.poll?.unsubscribe();
    this.vehiclePositions.set([]);
    this.gpsState.set('idle');
    const line = this.selectedLine();
    if (!this.showVehicles() || !line || line.cl === null) return;

    this.gpsState.set('loading');
    this.poll = timer(0, 10000).pipe(
      exhaustMap(() => this.api.positions(line.id).pipe(
        map((positions): VehicleLoad => ({ kind: 'ready', positions })),
        catchError(() => of<VehicleLoad>({ kind: 'error' })),
      )),
      takeUntilDestroyed(this.destroy),
    ).subscribe((state) => {
      if (state.kind === 'error') {
        this.vehiclePositions.set([]);
        this.gpsState.set('error');
        return;
      }
      this.vehiclePositions.set(state.positions);
      this.gpsState.set(state.positions.length ? 'ready' : 'empty');
    });
  }
}

function mappingError(error: unknown): string {
  if (!(error instanceof HttpErrorResponse)) return 'A resposta da associação não pôde ser verificada. Confira o catálogo antes de reenviar.';
  const code = mappingConflictSchema.safeParse(error.error).data?.error;
  const detail = code ? ' (' + code + ')' : '';
  switch (error.status) {
    case 0: return 'Falha de comunicação. Confira o catálogo antes de reenviar.';
    case 401: return 'Sessão expirada. Entre novamente.';
    case 403: return 'Sem autorização para salvar a associação.';
    case 404: return 'Recurso indisponível ou GTFS Studio desabilitado.' + detail;
    case 409: return code === 'mapping_conflict'
      ? 'Há conflito com mapping vigente. Confira os vínculos retornados.'
      : 'O backend recusou a substituição ou exige revisão do mapping.' + detail;
    case 422: return code === 'feed_not_operationally_eligible'
      ? 'O feed não está ativo. A confirmação exige publicação ativa.'
      : 'Dados ou associação inválidos.' + detail;
    case 429: return 'Limite de requisições atingido ou Studio ocupado.';
    case 503: return 'A integração ou persistência está indisponível.' + detail;
    default: return 'Não foi possível salvar a associação. HTTP ' + error.status + '.';
  }
}
