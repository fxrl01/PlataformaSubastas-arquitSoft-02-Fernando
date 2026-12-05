# SDD 026 — Validación Real de Correo Electrónico (OTP) y Gobernanza Integral de Usuarios y Actores

## 1. Contexto y Problema
Durante las pruebas operativas de registro y administración de cuentas en LiveBid (`https://subastaslive.me` y clúster local), se identificaron tres brechas funcionales:
1. **Validación real de correo electrónico:** El formulario de registro informaba el alta de la cuenta, pero no validaba estrictamente el formato/dominio real del correo ni exigía demostrar propiedad del buzón mediante un código de verificación antes de acceder.
2. **Flujo "validar correo y acceder":** Un comprador (`POSTOR`) legítimo que verifica su correo electrónico necesita poder ingresar inmediatamente (según la política activa), mientras que roles sensibles (`VENDEDOR`, `MARTILLERO`) pueden requerir validación de correo más aprobación KYC del Administrador.
3. **Control total del Administrador sobre usuarios y roles de actores:** El rol `ADMIN` requiere controlar la política global de verificación de correo/auto-activación, visualizar métricas por tipo de actor, buscar usuarios, registrar nuevos actores directamente (`POSTOR`, `VENDEDOR`, `MARTILLERO`, `ADMIN`), editar sus datos/rol/estado/correo verificado/KYC, restablecer contraseñas, reenviar códigos OTP y depurar cuentas de prueba sin historial transaccional.

## 2. Arquitectura y Diseño Hexagonal

### 2.1 Dominio (`internal/core/domain`)
- Validación estricta de correo electrónico (`ValidateEmailAddress`): sintaxis RFC 5322 (`net/mail`), estructura `usuario@dominio.tld` con TLD alfabético $\ge 2$ caracteres, sin puntos consecutivos ni espacios, y bloqueo de dominios desechables conocidos (`mailinator.com`, `yopmail.com`, `tempmail.com`, `10minutemail.com`, `guerrillamail.com`, `trashmail.com`).
- Extensión de `domain.User` con `EmailVerified bool`, `EmailOTPHash string`, `EmailOTPExpiresAt *time.Time`.
- Estructura `domain.AuthGovernancePolicy`:
  - `RequireEmailVerification bool` (por defecto `true`)
  - `AutoActivateVerifiedBidders bool` (por defecto `true`)
  - `AutoActivateVerifiedSellers bool` (por defecto `false`)
- Puerto `domain.EmailSenderPort` (`SendVerificationCode(ctx, toEmail, toName, code string) (deliveryMode string, err error)`).
- Extensión de `domain.AdminUserRepository` / `domain.UserGovernanceRepository` para actualización integral de usuario, gestión de código OTP, política de gobernanza en PostgreSQL y eliminación segura de cuentas sin historial de pujas/subastas/garantías.

### 2.2 Adaptadores (`internal/adapters`)
- **`notifications.SMTPMailer`:** Despacha correos reales HTML + texto plano vía `net/smtp` (`SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM`) con formato compatible con autocompletado de código de un solo uso. Si `SMTP_HOST` está vacío, opera en modo `SANDBOX_ASISTIDO` sin bloquear pruebas locales ni CI/CD.
- **PostgreSQL (`EnsureSchema` + `PostgresUserRepository`):**
  - Columnas idempotentes en `usuarios`: `email_verificado`, `email_otp_hash`, `email_otp_expires_at` (usuarios `ACTIVO` preexistentes quedan con `email_verificado = TRUE`).
  - Tabla `configuracion_auth_politica` para persistir en caliente las reglas del Administrador entre reinicios y réplicas.
- **Endpoints REST (`cmd/server/main.go` + `auth_handler.go`):**
  - `POST /api/v1/auth/verify-email` (`{ email, codigo }`): Verifica el OTP de 6 dígitos; si la política auto-activa el rol solicitado (`POSTOR` por defecto), activa la cuenta y devuelve `access_token` + `user` para acceso inmediato.
  - `POST /api/v1/auth/resend-verification` (`{ email }`): Regenera y envía un nuevo OTP de 6 dígitos.
  - `GET /api/v1/admin/auth-policy` y `PATCH /api/v1/admin/auth-policy`: Consulta y modifica en vivo las reglas de verificación de correo y auto-acceso.
  - `POST /api/v1/admin/users`: Alta directa de cualquier actor (`POSTOR`, `VENDEDOR`, `MARTILLERO`, `ADMIN`) por el Administrador.
  - `PATCH /api/v1/admin/users/{id}`: Edición integral de perfil, correo, rol, estado, `email_verificado`, `kyc_aprobado` y restablecimiento opcional de contraseña.
  - `POST /api/v1/admin/users/{id}/send-verification`: Genera y envía código OTP asistido desde Administración.
  - `DELETE /api/v1/admin/users/{id}`: Elimina cuentas de prueba verificando primero que no posean pujas, garantías ni subastas asociadas (`409 Conflict` en caso contrario, y protección de `usr_admin_root`).

### 2.3 Frontend Accesible (`public/index.html`, `public/styles.css`, `public/app.js`)
- Pestaña / vista **`🔑 Validar Correo`** dentro de `#authDialog` con un único `<input type="text" inputmode="numeric" autocomplete="one-time-code" pattern="\d{6}" maxlength="6">`, botón de reenvío y acceso directo tras validar.
- Panel de Administración ampliado:
  - Resumen cuantitativo por rol de actor y cuentas pendientes.
  - Barra de **Gobernanza de Correo y Acceso** con estado SMTP en vivo e interruptores de política.
  - Buscador `<search>` instantáneo + filtro por rol, estado y verificación de correo.
  - Modal **`＋ Nuevo Actor`** y ficha **`✏️ Gestionar Actor`** con matriz explicativa de permisos por rol (`POSTOR`, `VENDEDOR`, `MARTILLERO`, `ADMIN`), cambio de contraseña, verificación manual/OTP y eliminación segura.
