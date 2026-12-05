# Plan y Tareas — SDD 026

- [x] Redactar especificación arquitectónica SDD 026 (`spec.md` y `tasks.md`).
- [x] Implementar validación estricta de correo, OTP de 6 dígitos, adaptador `SMTPMailer`, persistencia de políticas y CRUD administrativo de actores en Go.
- [x] Actualizar contrato `openapi.json` (local completo) y construir la interfaz accesible de validación OTP y consola integral de actores en `index.html`, `styles.css` y `app.js`.
- [x] Añadir pruebas unitarias en Go y pruebas E2E en Playwright cubriendo rechazo de correos inválidos/desechables, validación OTP con acceso inmediato y gestión integral de actores por `ADMIN`.
- [x] Ejecutar batería completa de pruebas (Go, Jest, Docker multi-réplica + Playwright E2E/UI/OWASP) y sincronizar `main` y `release-publica`.
