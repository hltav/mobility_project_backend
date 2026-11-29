import { ChangeDetectionStrategy, Component, input } from '@angular/core';

const icons = {
  activity: 'M3 12h4l3-8 4 16 3-8h4',
  arrow: 'M5 12h14m-6-6 6 6-6 6',
  bus: 'M5 17V7a3 3 0 0 1 3-3h8a3 3 0 0 1 3 3v10a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2ZM5 11h14M8 15h.01m7.99 0h.01M8 19v2m8-2v2',
  chevron: 'm9 18 6-6-6-6',
  clock: 'M12 8v4l3 2m6-2a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z',
  dashboard: 'M3 3h7v7H3zm11 0h7v7h-7zM3 14h7v7H3zm11 0h7v7h-7z',
  database: 'M20 5c0 1.66-3.58 3-8 3S4 6.66 4 5m16 0c0-1.66-3.58-3-8-3S4 3.34 4 5m16 0v14c0 1.66-3.58 3-8 3s-8-1.34-8-3V5m16 7c0 1.66-3.58 3-8 3s-8-1.34-8-3',
  document: 'M6 3h8l4 4v14H6zm8 0v5h4M9 13h6m-6 4h6',
  layers: 'm12 2 10 5-10 5L2 7l10-5ZM2 12l10 5 10-5M2 17l10 5 10-5',
  map: 'm3 6 6-3 6 3 6-3v15l-6 3-6-3-6 3V6Zm6-3v15m6-12v15',
  monitor: 'M3 5h18v12H3zm5 16h8m-4-4v4M6 11h3l2-3 2 6 2-3h3',
  moon: 'M20.9 13.35A9 9 0 0 1 10.65 3.1 9 9 0 1 0 20.9 13.35Z',
  panel: 'M3 4h18v16H3zm6 0v16m5-11-2 3 2 3',
  search: 'M20 20l-4-4m2-5a7 7 0 1 1-14 0 7 7 0 0 1 14 0Z',
  shield: 'M12 22s7-3 7-9V5l-7-3-7 3v8c0 6 7 9 7 9Zm-3-10 2 2 4-4',
  sun: 'M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5m-3 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z',
} as const;

export type IconName = keyof typeof icons;

@Component({
  selector: 'ot-icon',
  template: `<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor"
    stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path [attr.d]="icons[name()]" />
  </svg>`,
  host: { class: 'inline-grid shrink-0 place-items-center' },
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Icon {
  readonly name = input.required<IconName>();
  protected readonly icons = icons;
}
