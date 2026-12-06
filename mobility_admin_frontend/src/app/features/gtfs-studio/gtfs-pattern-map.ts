import {
  afterNextRender, ChangeDetectionStrategy, Component, computed, DestroyRef, effect, ElementRef,
  inject, input, output, signal, viewChild,
} from '@angular/core';
import * as L from 'leaflet';
import { ThemeService } from '../../core/theme';
import type { GtfsPattern, GtfsLineString } from './gtfs-catalog';
import type { VehiclePosition } from './vehicle-evidence';

export interface SegmentTrace {
  readonly geometry: GtfsLineString;
  readonly color: string;
}

export type MapStyle = 'auto' | 'light' | 'dark';

type MapPattern = Pick<GtfsPattern, 'geometry' | 'stops'>;

const osmTiles = 'https://tile.openstreetmap.org/{z}/{x}/{y}.png';

@Component({
  selector: 'ot-gtfs-pattern-map',
  template: `
    <div class="gtfs-map-toolbar">
      <label class="gtfs-map-style">
        <span>Mapa</span>
        <select #styleSelect aria-label="Estilo cartográfico" [value]="cartographicStyle()" (change)="setStyle(styleSelect.value)">
          <option value="auto">Automático</option><option value="light">Claro</option><option value="dark">Escuro</option>
        </select>
      </label>
    </div>
    <div #surface class="gtfs-map-surface" [class.gtfs-map-dark]="dark()" role="region" aria-label="Mapa do pattern selecionado"></div>
    @if (!pattern().geometry || tileFailed()) {
      <div class="gtfs-map-notes">
        @if (!pattern().geometry) {
          <p>O pattern não possui geometria válida. O mapa mostra as ocorrências com coordenadas disponíveis.</p>
        }
        @if (tileFailed()) { <p role="status">Falha ao carregar o mapa-base.</p> }
      </div>
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class GtfsPatternMap {
  readonly pattern = input.required<MapPattern>();
  readonly selected = input<number | null>(null);
  readonly occurrenceSelected = output<number>();
  readonly marks = input<ReadonlyMap<number, readonly string[]>>(new Map());
  readonly traces = input<readonly SegmentTrace[]>([]);
  readonly vehicles = input<readonly VehiclePosition[]>([]);

  private readonly theme = inject(ThemeService);
  readonly cartographicStyle = input<MapStyle>('auto');
  readonly styleChanged = output<MapStyle>();
  protected readonly dark = computed(() =>
    this.cartographicStyle() === 'auto' ? this.theme.current() === 'dark' : this.cartographicStyle() === 'dark',
  );
  protected readonly tileFailed = signal(false);

  private readonly surface = viewChild.required<ElementRef<HTMLDivElement>>('surface');
  private map?: L.Map;
  private layer?: L.FeatureGroup;
  private traceLayer?: L.FeatureGroup;
  private vehicleLayer?: L.LayerGroup;
  private lastTraces?: readonly SegmentTrace[];
  private renderedPattern?: MapPattern;
  private readonly markers = new Map<number, L.Marker>();
  private readonly coincident = new Map<string, number[]>();
  private highlighted: number | null = null;

  constructor() {
    const destroy = inject(DestroyRef);
    afterNextRender(() => {
      const surface = this.surface().nativeElement;
      const map = L.map(surface, { maxZoom: 20, scrollWheelZoom: true, trackResize: false })
        .setView([0, 0], 2);
      this.map = map;
      const tiles = L.tileLayer(osmTiles, {
        attribution: '© <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors',
        maxNativeZoom: 19,
        maxZoom: 20,
        updateWhenIdle: true,
        keepBuffer: 1,
        referrerPolicy: 'strict-origin-when-cross-origin',
      });
      tiles.on('loading', () => this.tileFailed.set(false));
      tiles.on('tileerror', () => this.tileFailed.set(true));
      this.traceLayer = L.featureGroup().addTo(this.map);
      this.layer = L.featureGroup().addTo(this.map);
      this.vehicleLayer = L.layerGroup().addTo(this.map);
      this.map.on('zoomend', () => this.updateMarkers());
      const resize = new ResizeObserver(() => map.invalidateSize({ pan: true }));
      resize.observe(surface);
      destroy.onDestroy(() => {
        resize.disconnect();
        map.remove();
      });
      this.render(this.pattern());
      tiles.addTo(this.map);
      this.highlight(this.selected());
      this.renderTraces(this.traces());
      this.renderVehicles(this.vehicles());
    });
    effect(() => {
      const pattern = this.pattern();
      const selected = this.selected();
      const traces = this.traces();
      this.marks();
      if (!this.map) return;
      if (this.renderedPattern !== pattern) this.render(pattern);
      this.highlight(selected);
      this.updateMarkers();
      this.renderTraces(traces);
    });
    effect(() => this.renderVehicles(this.vehicles()));
  }

  private renderVehicles(vehicles: readonly VehiclePosition[]): void {
    const layer = this.vehicleLayer;
    if (!layer) return;
    layer.clearLayers();
    for (const vehicle of vehicles) {
      const label = this.surface().nativeElement.ownerDocument.createElement('span');
      label.textContent = vehicle.prefix;
      L.marker([vehicle.latitude, vehicle.longitude], {
        title: 'Veículo ' + vehicle.prefix,
        keyboard: false,
        interactive: false,
        zIndexOffset: 200,
        icon: L.divIcon({ className: 'gtfs-vehicle-marker', html: label, iconSize: [0, 0] }),
      }).addTo(layer);
    }
  }

  protected setStyle(style: string): void {
    if (style === 'auto' || style === 'light' || style === 'dark') this.styleChanged.emit(style);
  }

  private renderTraces(traces: readonly SegmentTrace[]): void {
    if (!this.traceLayer || this.lastTraces === traces) return;
    this.lastTraces = traces;
    this.traceLayer.clearLayers();
    for (const trace of traces) {
      L.geoJSON(trace.geometry, {
        style: { color: trace.color, opacity: 0.95, weight: 7, interactive: false },
      }).addTo(this.traceLayer);
    }
  }

  private render(pattern: MapPattern): void {
    const map = this.map;
    const layer = this.layer;
    if (!map || !layer) return;
    this.renderedPattern = pattern;
    this.highlighted = null;
    layer.clearLayers();
    this.markers.clear();
    this.coincident.clear();

    const geometry = pattern.geometry ? L.geoJSON(pattern.geometry, {
      style: { color: '#2e7dff', opacity: 0.95, weight: 4, interactive: false },
    }).addTo(layer) : null;

    pattern.stops.forEach((stop, index) => {
      if (stop.lat === null || stop.lng === null) return;
      const key = stop.lat + ':' + stop.lng;
      const siblings = this.coincident.get(key) ?? [];
      siblings.push(index);
      this.coincident.set(key, siblings);
      const marker = L.marker([stop.lat, stop.lng], {
        title: stop.sequence + ' · ' + (stop.name || stop.gtfs_stop_id),
        alt: 'Ocorrência ' + stop.sequence,
        riseOnHover: true,
        icon: this.markerIcon(stop.sequence, false, []),
      }).addTo(layer);
      marker.on('click', () => {
        const current = siblings.indexOf(this.selected() ?? -1);
        this.occurrenceSelected.emit(siblings[(current + 1) % siblings.length] ?? index);
      });
      this.markers.set(index, marker);
    });

    const bounds = geometry?.getBounds() ?? layer.getBounds();
    if (bounds.isValid()) map.fitBounds(bounds, { padding: [22, 22], maxZoom: 17, animate: false });
    else map.setView([0, 0], 2, { animate: false });
    this.updateMarkers();
  }

  private highlight(index: number | null): void {
    if (index === this.highlighted) return;
    this.highlighted = index;
    const marker = index === null ? undefined : this.markers.get(index);
    if (marker) this.map?.panInside(marker.getLatLng(), { padding: [22, 22], animate: false });
  }

  private updateMarkers(): void {
    const pattern = this.renderedPattern;
    if (!pattern) return;
    for (const [index, marker] of this.markers) {
      const selected = index === this.highlighted;
      marker.setIcon(this.markerIcon(pattern.stops[index].sequence, selected, this.marks().get(index) ?? []));
      marker.setZIndexOffset(selected ? 1000 : this.marks().has(index) ? 500 : 0);
    }
  }

  private markerIcon(sequence: number, selected: boolean, colors: readonly string[]): L.DivIcon {
    const numbered = selected || colors.length > 0 || (this.map?.getZoom() ?? 0) >= 16;
    const label = this.surface().nativeElement.ownerDocument.createElement('span');
    label.textContent = numbered ? String(sequence) : '';
    label.setAttribute('aria-hidden', 'true');
    if (colors.length) {
      label.className = 'gtfs-stop-segment';
      label.style.background = colors.length > 1
        ? 'linear-gradient(135deg, ' + colors[0] + ' 50%, ' + colors[1] + ' 50%)'
        : colors[0];
    }
    const size = numbered ? 18 : 8;
    return L.divIcon({
      className: 'gtfs-stop-marker' + (selected ? ' gtfs-stop-marker-selected' : ''),
      html: label,
      iconSize: [size, size],
    });
  }
}
