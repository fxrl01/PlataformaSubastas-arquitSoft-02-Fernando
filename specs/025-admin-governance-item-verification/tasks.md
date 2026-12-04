# Plan y Tareas SDD 025

- [x] Sincronizar `ADMIN_BOOTSTRAP_PASSWORD` en `BootstrapAdmin` (`ports.go`, `postgres_user_repository.go`, `cached_user_repository.go`, `auth_service.go`, `main.go`).
- [x] Actualizar `index.html`, `styles.css` y `app.js`: toggle accesible de contraseña, selector exacto de rol en Admin, galería multi-foto (hasta 5 imágenes) y cola de **Verificación de Bienes (`PENDIENTE -> ACTIVA`)** para `ADMIN` y `MARTILLERO`.
- [x] Agregar pruebas unitarias en Go y pruebas E2E/UI cubriendo cambio de clave `BootstrapAdmin`, designación de rol `VENDEDOR`, subida multi-foto de ítem `PENDIENTE` y verificación por `ADMIN`.
- [x] Validar toda la suite localmente y sincronizar `main` y `release-publica`.
