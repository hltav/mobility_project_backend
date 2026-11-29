import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { Router } from '@angular/router';
import { AdminSession } from '../../core/auth/admin-session';
import { ThemeService } from '../../core/theme';
import { Icon } from '../../layout/icon';

@Component({
  selector: 'ot-login',
  imports: [Icon],
  styleUrl: './login.css',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <main class="login-page">
      <button class="icon-button theme-toggle" type="button" (click)="theme.toggle()"
        [attr.aria-label]="theme.current() === 'dark' ? 'Ativar tema claro' : 'Ativar tema escuro'">
        <ot-icon [name]="theme.current() === 'dark' ? 'sun' : 'moon'" />
      </button>

      <section class="panel login-panel" aria-labelledby="login-title">
        <div class="login-brand">
          <span class="brand-icon"><ot-icon name="bus" /></span>
          <span class="brand-text"><strong>OpenTransit</strong><small>ADMIN</small></span>
        </div>
        <h1 id="login-title">Acesso administrativo</h1>
        <p class="login-description">Entre com sua conta OpenTransit autorizada.</p>

        <form novalidate [attr.aria-busy]="busy()" (submit)="submit($event, email, password)">
          <label for="admin-email">E-mail</label>
          <input #email id="admin-email" name="email" type="email" required autocomplete="username"
            autocapitalize="none" spellcheck="false" [readOnly]="busy()"
            [attr.aria-invalid]="invalidField() === 'email'"
            [attr.aria-describedby]="invalidField() === 'email' ? 'login-error' : null">

          <label for="admin-password">Senha</label>
          <div class="password-field">
            <input #password id="admin-password" name="password" [type]="showPassword() ? 'text' : 'password'"
              required autocomplete="current-password" [readOnly]="busy()"
              [attr.aria-invalid]="invalidField() === 'password'"
              [attr.aria-describedby]="invalidField() === 'password' ? 'login-error' : null">
            <button type="button" aria-controls="admin-password"
              [attr.aria-label]="showPassword() ? 'Ocultar senha' : 'Mostrar senha'"
              (click)="showPassword.set(!showPassword())">
              {{ showPassword() ? 'Ocultar' : 'Mostrar' }}
            </button>
          </div>

          @if (validation() || session.notice(); as message) {
            <p class="login-error" id="login-error" role="alert">{{ message }}</p>
          }

          <button class="button primary login-submit" type="submit" [disabled]="busy() || session.signingOut()">
            {{ session.signingOut() ? 'Encerrando sessão…' : busy() ? 'Verificando acesso…' : 'Entrar' }}
          </button>
        </form>
      </section>
    </main>
  `,
})
export class Login {
  protected readonly session = inject(AdminSession);
  protected readonly theme = inject(ThemeService);
  private readonly router = inject(Router);
  protected readonly showPassword = signal(false);
  protected readonly busy = signal(false);
  protected readonly validation = signal('');
  protected readonly invalidField = signal<'email' | 'password' | null>(null);

  protected async submit(event: Event, emailInput: HTMLInputElement, passwordInput: HTMLInputElement): Promise<void> {
    event.preventDefault();
    if (this.busy() || this.session.signingOut()) return;

    const email = emailInput.value.trim();
    const password = passwordInput.value;
    if (!email || emailInput.validity.typeMismatch || email.length > 255) {
      this.invalidField.set('email');
      this.validation.set('Informe um e-mail válido com até 255 caracteres.');
      emailInput.focus();
      return;
    }

    const passwordLength = Array.from(password).length;
    if (passwordLength < 6 || passwordLength > 100) {
      this.invalidField.set('password');
      this.validation.set('Informe uma senha de 6 a 100 caracteres.');
      passwordInput.focus();
      return;
    }

    this.invalidField.set(null);
    this.validation.set('');
    this.showPassword.set(false);
    this.busy.set(true);
    try {
      if (await this.session.signIn({ email, password })) {
        passwordInput.value = '';
        await this.router.navigateByUrl('/dashboard', { replaceUrl: true });
      }
    } finally {
      this.busy.set(false);
    }
  }
}
