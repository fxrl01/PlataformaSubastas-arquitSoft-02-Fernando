# Plan y Tareas — SDD 027

- [x] Especificar SDD 027 (`spec.md` y `tasks.md`) y definir columnas idempotentes en PostgreSQL (`password_reset_*` y `two_factor_*`).
- [x] Implementar generador/validador `TOTP` RFC 6238 + QR SVG local sin dependencias externas, envío de enlaces por `SMTPMailer` y casos de uso en `AuthService`.
- [x] Exponer endpoints REST (`/api/v1/auth/forgot-password`, `/api/v1/auth/reset-password`, `/api/v1/auth/login/2fa`, `/api/v1/auth/2fa/setup|enable|disable`) y sincronizar OpenAPI 3.0.3 en `main`.
- [x] Integrar en la SPA (`index.html`, `app.js`, `styles.css`) la captura automática de links (`?verify_email`, `?reset_token`), formulario *"¿Olvidaste tu contraseña?"*, desafío `2FA` en login y tarjeta de seguridad `2FA` en **Mi Perfil**.
- [x] Añadir pruebas unitarias en Go y pruebas E2E en Playwright para recuperación por link y login con `2FA` (`TOTP` y `EMAIL`).
- [x] Ejecutar todas las suites (`go test -race`, Jest 100%, Playwright E2E/UI/OWASP) y sincronizar `main` y `release-publica`.
