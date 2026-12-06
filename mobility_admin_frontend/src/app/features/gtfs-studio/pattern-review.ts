import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, input, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { catchError, exhaustMap, finalize, map, type Observable, of, type Subscription, switchMap, timer } from 'rxjs';
import type { GtfsCatalog, SemanticLine, StopOccurrence } from './gtfs-catalog';
import {
  approvalEvidence, approvalEvidenceLimit, identifiesPattern, isCurrentMapping, mappingConflictSchema,
  mappingReason, mappingReasonLimit, mappingRequestSchema, mappingStatus, operationalApprovalRequestSchema,
  operationalDecisionRequestSchema, type MappingResult, type OperationalApprovalState, type PatternMapping,
} from './pattern-mapping';
import { PWA_BASE_URL, pwaLineUrl } from '../../core/pwa.config';
import { GtfsStudioApi } from './gtfs-studio.api';
import { VehicleEvidenceApi, type VehiclePosition } from './vehicle-evidence';

export interface ReviewPattern {
  readonly pattern_id: number;
  readonly feed_version_id: number;
  readonly route_id: number;
  readonly shape_id: number | null;
  readonly gtfs_direction_id: number | null;
  readonly derivedLineId: number | null;
  readonly headsign: string | null;
  readonly firstStop: StopOccurrence | null;
  readonly lastStop: StopOccurrence | null;
  readonly stopCount: number;
}

type VehicleLoad = { kind: 'ready'; positions: VehiclePosition[] } | { kind: 'error' };
export type MappingChange = 'association' | 'approved' | 'revoked';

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
  readonly saved = output<MappingChange>();
  readonly catalogRefreshed = output<GtfsCatalog>();

  private readonly studio = inject(GtfsStudioApi);
  private readonly pwaBase = inject(PWA_BASE_URL);
  private readonly submitting = signal(false);
  readonly saving = this.submitting.asReadonly();
  protected readonly reason = signal('');
  protected readonly evidence = signal('');
  protected readonly confirm = signal(false);
  protected readonly checked = signal(false);
  protected readonly replaceId = signal<number | null>(null);
  protected readonly conflict = signal<{ error: string; existing_mapping_ids?: number[] } | null>(null);
  protected readonly saveError = signal('');
  protected readonly result = signal<MappingResult | null>(null);
  protected readonly derived = computed(() => this.pattern().derivedLineId !== null);
  protected readonly reviewLines = computed(() => this.derived()
    ? this.lines().filter((line) => line.id === this.pattern().derivedLineId) : this.lines());
  // Undefined blocks writes while the revision is unknown; null means there is no exact mapping.
  protected readonly approval = signal<OperationalApprovalState | null | undefined>(undefined);
  protected readonly loadingApproval = signal(false);
  protected readonly approvalReadError = signal('');
  private readonly approvalClock = signal(Date.now());
  private readonly revocationMappingId = signal<number | null>(null);
  protected readonly revoking = computed(() => this.revocationMappingId() !== null);
  protected readonly approvalInEffect = computed(() => {
    const state = this.approval();
    return state?.decision === 'approved' && isCurrentMapping(state, this.approvalClock());
  });
  protected readonly operationallyEligible = computed(() =>
    this.approvalInEffect() && this.approval()?.operationally_available === true,
  );
  protected readonly revocableApproval = computed(() =>
    this.approvalInEffect() && this.approvalMatchesCatalog() ? this.approval() : null,
  );
  protected readonly decisionReady = computed(() => this.approval() !== undefined
    && this.approvalMatchesCatalog() && !this.conflict()
    && (!this.revoking() || this.revocableApproval()?.mapping_id === this.revocationMappingId()));
  private approvalRequest?: Subscription;
  private approvalMappingId?: number;
  private revisionConflict: { currentRevision?: number } | null = null;
  protected readonly evidenceLimit = approvalEvidenceLimit;
  protected readonly evidenceLength = computed(() => Array.from(this.evidence().trim()).length);
  protected readonly reasonLimit = mappingReasonLimit;
  protected readonly reasonLength = computed(() => Array.from(this.reason().trim()).length);
  protected readonly resultPwa = computed(() => {
    const line = this.selectedLine();
    if (this.derived()) {
      return line && this.operationallyEligible() ? pwaLineUrl(this.pwaBase, line.id) : null;
    }
    const result = this.result();
    return result?.operationally_available ? pwaLineUrl(this.pwaBase, result.operational_line_id) : null;
  });
  protected readonly conflictIds = computed(() => this.conflict()?.existing_mapping_ids ?? []);
  protected readonly canReplace = computed(() =>
    !this.derived() && this.conflict()?.error === 'mapping_conflict' && this.conflictIds().length === 1,
  );
  protected readonly canSave = computed(() => !!this.selectedLine() && !this.saving()
    && this.checked() && mappingReason.safeParse(this.reason()).success
    && (this.derived()
      ? this.decisionReady() && approvalEvidence.safeParse(this.evidence()).success
      : !this.conflict() || (this.canReplace() && this.replaceId() === this.conflictIds()[0] && this.confirm())),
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
  protected readonly selectedLine = computed(() => this.reviewLines().find((line) => line.id === this.selectedId()));
  protected readonly approvalMatchesCatalog = computed(() => {
    const id = this.exactMapping(this.mappings(), this.selectedId())?.id;
    return id === undefined || id === this.approval()?.mapping_id;
  });
  protected readonly lineMappings = computed(() => {
    const pattern = this.pattern();
    const now = Date.now();
    return this.mappings().filter((mapping) => mapping.line_id === this.selectedId()
      && mapping.feed_version_id === pattern.feed_version_id && isCurrentMapping(mapping, now));
  });
  protected readonly current = computed(() => this.lineMappings().find((mapping) => identifiesPattern(mapping, this.pattern())));
  protected readonly conflicts = computed(() => this.lineMappings().filter((mapping) =>
    mapping.status === 'confirmed' && !identifiesPattern(mapping, this.pattern())));

  constructor() {
    effect((onCleanup) => {
      const approval = this.approval();
      if (approval?.decision !== 'approved') return;
      const now = this.approvalClock();
      const boundary = [approval.valid_from, approval.valid_until]
        .find((value) => value !== null && Date.parse(value) > now);
      if (!boundary) return;
      const delay = Math.min(Date.parse(boundary) - now, 2 ** 31 - 1);
      const timeout = setTimeout(() => this.approvalClock.set(Date.now()), delay);
      onCleanup(() => clearTimeout(timeout));
    });
  }

  protected setLine(value: string): void {
    const id = value ? Number(value) : null;
    if (this.saving() || id === this.selectedId()) return;
    if (this.revoking()) this.cancelRevocation();
    this.approvalRequest?.unsubscribe();
    this.selectedId.set(id);
    this.checked.set(false);
    this.clearConflict();
    this.result.set(null);
    this.approval.set(undefined);
    this.approvalMappingId = undefined;
    this.approvalReadError.set('');
    this.revisionConflict = null;
    if (this.derived() && this.selectedLine()) this.loadApproval();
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

  protected prepareRevocation(): void {
    this.approvalClock.set(Date.now());
    const approval = this.revocableApproval();
    if (!this.derived() || !approval || this.saving() || this.revoking()) return;
    this.revocationMappingId.set(approval.mapping_id);
    this.resetDecisionForm();
  }

  protected cancelRevocation(): void {
    if (this.saving()) return;
    this.revocationMappingId.set(null);
    this.resetDecisionForm();
  }

  private resetDecisionForm(): void {
    this.reason.set('');
    this.evidence.set('');
    this.clearConflict();
  }

  protected save(event: Event): void {
    event.preventDefault();
    if (this.revoking()) this.approvalClock.set(Date.now());
    const line = this.selectedLine();
    if (!line || !this.canSave()) return;
    if (this.derived()) {
      this.saveOperationalDecision(line.id);
      return;
    }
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
        this.saved.emit('association');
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

  protected refreshApproval(): void {
    if (this.saving() || this.loadingApproval()) return;
    this.loadApproval(true);
  }

  private exactMapping(mappings: readonly PatternMapping[], lineId: number | null): PatternMapping | undefined {
    return mappings.find((mapping) => mapping.line_id === lineId && identifiesPattern(mapping, this.pattern()));
  }

  private loadApproval(refreshCatalog = false): void {
    const line = this.selectedLine();
    if (!line) return;
    this.checked.set(false);
    this.approval.set(undefined);
    this.approvalReadError.set('');
    this.loadingApproval.set(true);
    const mappings = refreshCatalog ? this.studio.catalog(line.code).pipe(map((data) => {
      if (data.code !== line.code) throw new Error('Catálogo diferente da seleção');
      this.catalogRefreshed.emit(data);
      return data.mappings;
    })) : of(this.mappings());
    this.approvalRequest = mappings.pipe(
      switchMap((items) => {
        const exactId = this.exactMapping(items, line.id)?.id;
        const id = exactId ?? this.approvalMappingId;
        if (id === undefined) {
          if (this.revisionConflict && this.revisionConflict.currentRevision !== 0) {
            throw new Error('Mapping da revisão em conflito ausente no catálogo');
          }
          return of(null);
        }
        this.approvalMappingId = id;
        return this.studio.operationalApproval(id).pipe(map((state) => {
          if (state.mapping_id !== id || state.revision < (this.revisionConflict?.currentRevision ?? 0)) {
            throw new Error('Revisão retornada não corresponde ao mapping');
          }
          return state;
        }));
      }),
      takeUntilDestroyed(this.destroy), finalize(() => this.loadingApproval.set(false)),
    ).subscribe({
      next: (state) => {
        this.revisionConflict = null;
        this.conflict.set(null);
        this.checked.set(false);
        this.approvalClock.set(Date.now());
        this.approval.set(state);
      },
      error: (error: unknown) => {
        this.approvalReadError.set(error instanceof HttpErrorResponse
          ? 'Não foi possível consultar a revisão operacional. ' + mappingError(error, true)
          : 'Não foi possível consultar a revisão operacional para o mapping da seleção.');
      },
    });
  }

  private saveOperationalDecision(lineId: number): void {
    const approval = this.approval();
    if (approval === undefined) return;
    const revocationId = this.revocationMappingId();
    const expectedRevision = approval?.revision ?? 0;
    const decision = { expected_revision: expectedRevision, reason: this.reason(), evidence_reference: this.evidence() };
    let request: Observable<OperationalApprovalState>;
    if (revocationId === null) {
      const { feed_version_id, route_id, pattern_id, gtfs_direction_id } = this.pattern();
      const parsed = operationalApprovalRequestSchema.safeParse({
        ...decision, operational_line_id: lineId, feed_version_id, route_id, pattern_id, gtfs_direction_id,
      });
      if (!parsed.success) {
        this.saveError.set('A seleção, a justificativa ou a referência de evidência é inválida.');
        return;
      }
      request = this.studio.approveOperationalMapping(parsed.data);
    } else {
      const parsed = operationalDecisionRequestSchema.safeParse(decision);
      if (this.revocableApproval()?.mapping_id !== revocationId || !parsed.success) return;
      request = this.studio.revokeOperationalMapping(revocationId, parsed.data);
    }

    this.submitting.set(true);
    this.saveError.set('');
    this.checked.set(false);
    request.pipe(
      takeUntilDestroyed(this.destroy), finalize(() => this.submitting.set(false)),
    ).subscribe({
      next: (state) => {
        if ((approval && state.mapping_id !== approval.mapping_id) || state.revision !== expectedRevision + 1) {
          this.saveError.set('A resposta da decisão diverge da seleção. Confira a revisão operacional.');
          this.loadApproval(true);
          return;
        }
        this.approvalMappingId = state.mapping_id;
        this.approvalClock.set(Date.now());
        this.approval.set(state);
        this.revocationMappingId.set(null);
        this.resetDecisionForm();
        this.saved.emit(revocationId === null ? 'approved' : 'revoked');
      },
      error: (error: unknown) => {
        const problem = error instanceof HttpErrorResponse ? mappingConflictSchema.safeParse(error.error).data : undefined;
        this.saveError.set(mappingError(error, true));
        if (problem?.error === 'operational_approval_revision_conflict' || problem?.error === 'operational_approval_not_found') {
          this.revisionConflict = { currentRevision: problem.current_revision };
          this.loadApproval(true);
        } else if (problem?.error === 'operational_approval_conflict' || problem?.error === 'mapping_requires_review') {
          this.conflict.set(problem);
        }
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

function mappingError(error: unknown, operational = false): string {
  const action = operational ? 'decisão operacional' : 'associação';
  if (!(error instanceof HttpErrorResponse)) return `A resposta da ${action} não pôde ser verificada. Confira o catálogo antes de reenviar.`;
  const code = mappingConflictSchema.safeParse(error.error).data?.error;
  const detail = code ? ' (' + code + ')' : '';
  switch (code) {
    case 'operational_approval_revision_conflict':
      return 'A revisão operacional mudou. Confira os dados atualizados e confirme novamente.';
    case 'operational_approval_not_found':
      return 'O backend não encontrou uma aprovação para revogar. Confira a decisão atualizada.';
    case 'operational_approval_conflict':
      return 'A aprovação conflita com vínculos operacionais existentes. Revise os mappings indicados.';
    case 'incompatible_pattern_derivation':
      return 'A derivação é incompatível com a linha operacional selecionada.';
    case 'mapping_requires_review':
      if (operational) return 'O mapping existente exige revisão antes de receber uma nova decisão.';
      break;
    case 'feed_not_operationally_eligible':
      if (operational) return 'O backend informou que o feed não está elegível para operação.';
      break;
  }
  switch (error.status) {
    case 0: return 'Falha de comunicação. Confira o catálogo antes de reenviar.';
    case 401: return 'Sessão expirada. Entre novamente.';
    case 403: return `Sem autorização para salvar a ${action}.`;
    case 404: return 'Recurso indisponível ou GTFS Studio desabilitado.' + detail;
    case 409: return code === 'mapping_conflict'
      ? 'Há conflito com mapping vigente. Confira os vínculos retornados.'
      : 'O backend recusou a substituição ou exige revisão do mapping.' + detail;
    case 422: return code === 'feed_not_operationally_eligible'
      ? 'O feed não está ativo. A confirmação exige publicação ativa.'
      : 'Dados ou associação inválidos.' + detail;
    case 429: return 'Limite de requisições atingido ou Studio ocupado.';
    case 503: return 'A integração ou persistência está indisponível.' + detail;
    default: return `Não foi possível salvar a ${action}. HTTP ${error.status}.`;
  }
}
