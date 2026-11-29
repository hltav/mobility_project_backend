import type { Routes } from '@angular/router';
import { authGuard, loginGuard } from './core/auth/auth.guard';
import { AdminLayout } from './layout/admin-layout';
import { navigation } from './layout/navigation';

const unavailable = () =>
  import('./features/unavailable/unavailable').then((module) => module.Unavailable);

export const routes: Routes = [
  {
    path: 'login',
    title: 'Acesso administrativo | OpenTransit Admin',
    canActivate: [loginGuard],
    loadComponent: () => import('./features/login/login').then((module) => module.Login),
  },
  {
    path: '',
    component: AdminLayout,
    canActivate: [authGuard],
    canActivateChild: [authGuard],
    children: [
      { path: '', redirectTo: 'dashboard', pathMatch: 'full' },
      {
        path: 'dashboard',
        title: 'Dashboard | OpenTransit Admin',
        data: { label: 'Dashboard' },
        loadComponent: () => import('./features/dashboard/dashboard').then((module) => module.Dashboard),
      },
      {
        path: 'gtfs-studio',
        title: 'GTFS Studio | OpenTransit Admin',
        data: { label: 'GTFS Studio' },
        loadComponent: () => import('./features/gtfs-studio/gtfs-studio').then((module) => module.GtfsStudio),
      },
      ...navigation.flatMap((group) => group.items)
        .filter((item) => item.pending)
        .map((item) => ({
          path: item.path,
          title: `${item.label} | OpenTransit Admin`,
          data: { label: item.label, description: item.description },
          loadComponent: unavailable,
        })),
      {
        path: '**',
        title: 'Página indisponível | OpenTransit Admin',
        data: { label: 'Página indisponível', description: 'O endereço não corresponde a um módulo disponível.' },
        loadComponent: unavailable,
      },
    ],
  },
];
