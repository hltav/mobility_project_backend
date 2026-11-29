import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { ChangeDetectionStrategy, Component } from '@angular/core';
import { bootstrapApplication } from '@angular/platform-browser';
import { provideRouter, RouterOutlet } from '@angular/router';
import { routes } from './app/app.routes';
import { adminHttpInterceptor } from './app/core/auth/admin-http.interceptor';

@Component({
  selector: 'ot-root',
  imports: [RouterOutlet],
  template: '<router-outlet />',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
class App {}

bootstrapApplication(App, { providers: [provideRouter(routes), provideHttpClient(withInterceptors([adminHttpInterceptor]))] })
  .catch((error: unknown) => console.error(error));
