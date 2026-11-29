import { HttpClient } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';
import { map } from 'rxjs';
import * as z from 'zod';
import { LARAVEL_API_BASE, operationalLinesUrl } from '../../core/api.config';

const position = z.object({
  prefix: z.string().min(1),
  latitude: z.number().min(-90).max(90),
  longitude: z.number().min(-180).max(180),
});

const response = z.object({ data: z.array(position) });

export type VehiclePosition = z.infer<typeof position>;

@Injectable({ providedIn: 'root' })
export class VehicleEvidenceApi {
  private readonly http = inject(HttpClient);
  private readonly base = operationalLinesUrl(inject(LARAVEL_API_BASE));

  positions(lineId: number) {
    return this.http.get<unknown>(this.base + '/' + lineId + '/buses', {
      headers: { Accept: 'application/json' },
      timeout: 8000,
    }).pipe(map((value) => response.parse(value).data.filter((vehicle) =>
      vehicle.latitude !== 0 || vehicle.longitude !== 0,
    )));
  }
}
