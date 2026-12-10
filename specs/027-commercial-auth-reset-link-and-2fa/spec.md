# SDD 027 — Autenticación Comercial Estándar: Confirmación 1-Clic, Recuperación por Enlace y Doble Factor (2FA) Opcional

## 1. Contexto y Objetivo
Evolucionar el módulo de identidad (`M1`) de LiveBid para ofrecer la experiencia completa y estándar de plataformas transaccionales modernas:
1. **Primer Registro con Enlace 1-Clic + Código:** El correo de bienvenida incluye tanto un enlace directo (`/?verify_email=...&code=...`) para confirmar y acceder en un solo clic como el código de 6 dígitos, exigido únicamente en el primer registro.
2. **Recuperación de Contraseña por Enlace Único (`Magic Reset Link`):** Flujo *"¿Olvidaste tu contraseña?"* que despacha un enlace temporal de un solo uso (`/?reset_token=...`, sin códigos manuales), almacenando únicamente su hash `SHA-256` con expiración de 30 minutos y respuesta anti-enumeración OWASP.
3. **Autenticación en Dos Pasos (`2FA`) Opcional en Mi Perfil:** Cualquier usuario autenticado puede activar o desactivar voluntariamente `2FA` eligiendo entre **App Autenticadora (`TOTP` RFC 6238 con código QR generado localmente sin servicios externos)** o **2FA por Correo Electrónico**.

## 2. Criterios de Aceptación
1. **Confirmación de Registro en 1 Clic:** Abrir `/?verify_email=<correo>&code=<otp>` limpia los parámetros sensibles de la URL (`history.replaceState`), valida el correo contra `/api/v1/auth/verify-email` e inicia sesión automáticamente cuando la política lo habilita.
2. **Recuperación por Link sin Códigos:** `POST /api/v1/auth/forgot-password` genera un token aleatorio de 256 bits, guarda su `SHA-256` en PostgreSQL (`30 min`) y envía el link `/?reset_token=<token>`. `POST /api/v1/auth/reset-password` actualiza el `password_hash` con bcrypt e invalida el enlace tras un único uso.
3. **Doble Factor (`2FA`) Dual (`TOTP` QR y `EMAIL`):**
   - `POST /api/v1/auth/2fa/setup` prepara el secreto Base32 + QR SVG local (`TOTP`) o despacha código de confirmación (`EMAIL`).
   - `POST /api/v1/auth/2fa/enable` confirma el primer código y activa `two_factor_enabled = true`.
   - `POST /api/v1/auth/2fa/disable` exige la contraseña actual para desactivar `2FA`.
   - `POST /api/v1/auth/login` devuelve `requires_2fa: true` y un `challenge_token` firmado (5 min) cuando el usuario tiene `2FA` activo; `POST /api/v1/auth/login/2fa` verifica el segundo factor y emite la sesión JWT definitiva.
