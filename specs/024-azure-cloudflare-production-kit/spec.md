# SDD 024 — Kit de Producción Automatizado para Microsoft Azure VM y Cloudflare Edge

## 1. Contexto y Objetivo
Proveer los scripts operativos, plantillas de variables de entorno de producción y guía paso a paso (`deploy/azure/`) para aprovisionar en minutos una máquina virtual Linux en **Microsoft Azure (`Azure for Students`)**, aplicar el tuning de kernel para `2,000+` usuarios concurrentes y exponer la plataforma con HTTPS/WSS y CDN a través de **Cloudflare** (tanto mediante registro DNS `A` como mediante túnel seguro `cloudflared`).

## 2. Criterios de Aceptación
1. **`deploy/azure/bootstrap-azure-vm.sh`:** Instala Docker/Compose si faltan, configura límites `sysctl` y `nofile=65535`, habilita firewall UFW (`22`, `80`, `443`), genera `.env` productivo con secretos aleatorios fuertes (`APP_ENV=production`, `SWAGGER_ENABLED=false`, `PORT=80`) y levanta los 6 contenedores verificando `/health`.
2. **`deploy/azure/start-cloudflare-tunnel.sh`:** Levanta un túnel HTTPS/WSS de Cloudflare (`trycloudflare.com` instantáneo sin dominio previo o dominio propio con `CLOUDFLARE_TUNNEL_TOKEN`).
3. **`.env.example` y `README.md`:** Documentan todas las variables operativas, los 7 módulos (`M1`–`M7`), las 7 carpetas de `/tests`, los 5 workflows de GitHub Actions y el flujo de despliegue Azure + Cloudflare.
