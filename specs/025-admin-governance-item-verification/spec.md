# SDD 025 — Gobernanza Admin, Subida Multi-Fotografía de Bienes y Cola Oficial de Verificación

## 1. Contexto y Objetivo
Resolver de raíz tres flujos operativos críticos en entorno local y producción (`https://subastaslive.me`):
1. **Acceso garantizado de `ADMIN` y designación exacta de roles:** `BootstrapAdmin` sincroniza automáticamente `password_hash` en PostgreSQL cuando cambia `ADMIN_BOOTSTRAP_PASSWORD` en `.env`, sin bloquear el arranque en `APP_ENV=production`. En el panel `#adminDialog`, el botón **Verificar y Activar** aplica exactamente el rol seleccionado en la fila (`POSTOR`, `VENDEDOR`, `MARTILLERO`, `ADMIN`) y el formulario de acceso incorpora botón accesible Mostrar/Ocultar contraseña (`aria-pressed`).
2. **Subida multi-fotografía de bienes a subastar:** Soporte de hasta **5 fotografías reales por bien** (`<input type="file" multiple accept="image/*">` + compresión inteligente `<canvas>` + enlaces externos), tira de miniaturas con eliminación individual y galería interactiva en la Sala en Vivo.
3. **Flujo real de roles y verificación de ítems (`VENDEDOR` -> `MARTILLERO / ADMIN`):**
   - El **`VENDEDOR` verificado** registra bienes con sus fotografías, ficha y certificado; el lote queda en estado **`PENDIENTE` (*En Verificación de Curaduría*)** sin disparar errores `403`.
   - El **`ADMIN` o `MARTILLERO`** dispone de la nueva pestaña **Verificación de Bienes (`Curaduría`)** en el panel de gobernanza para inspeccionar fotos/precio, asignar Martillero y **Verificar y Publicar en Sala (`ACTIVA`)**.
