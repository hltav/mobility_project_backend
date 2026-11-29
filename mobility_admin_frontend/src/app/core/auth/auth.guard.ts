import { inject } from '@angular/core';
import { type CanActivateFn, Router } from '@angular/router';
import { AdminSession } from './admin-session';

export const authGuard: CanActivateFn = async () => {
  const session = inject(AdminSession);
  const router = inject(Router);
  return await session.restore() || router.createUrlTree(['/login']);
};

export const loginGuard: CanActivateFn = async () => {
  const session = inject(AdminSession);
  const router = inject(Router);
  return await session.restore() ? router.createUrlTree(['/dashboard']) : true;
};
