#!/usr/bin/env bash
set -euo pipefail

# ==============================================================================
# LIVEBID — TÚNEL SEGURO HTTPS / WSS CON CLOUDFLARE EDGE (SIN ABRIR PUERTOS)
# Modos de uso:
#   1. Prueba instantánea gratuita (genera URL https://xxxx.trycloudflare.com):
#        bash deploy/azure/start-cloudflare-tunnel.sh
#   2. Dominio propio permanente en Cloudflare Zero Trust:
#        CLOUDFLARE_TUNNEL_TOKEN="eyJh..." bash deploy/azure/start-cloudflare-tunnel.sh
# ==============================================================================

TARGET_PORT="${PORT:-3000}"
if [ -f ".env" ]; then
  ENV_PORT="$(grep -E '^PORT=' .env | head -n1 | cut -d= -f2 || true)"
  if [ -n "${ENV_PORT}" ]; then
    TARGET_PORT="${ENV_PORT}"
  fi
fi

docker rm -f livebid-cloudflared >/dev/null 2>&1 || true

if [ -n "${CLOUDFLARE_TUNNEL_TOKEN:-}" ]; then
  echo "[Cloudflare] Iniciando túnel permanente con dominio personalizado..."
  docker run -d --name livebid-cloudflared \
    --restart unless-stopped \
    --network host \
    cloudflare/cloudflared:latest tunnel --no-autoupdate run --token "${CLOUDFLARE_TUNNEL_TOKEN}"
  echo "OK: Túnel permanente activo (contenedor: livebid-cloudflared)."
else
  echo "[Cloudflare] Generando URL pública temporal HTTPS + WSS hacia http://127.0.0.1:${TARGET_PORT}..."
  docker run -d --name livebid-cloudflared \
    --network host \
    cloudflare/cloudflared:latest tunnel --no-autoupdate --url "http://127.0.0.1:${TARGET_PORT}"

  echo "Esperando asignación de subdominio en Cloudflare Edge..."
  for _ in $(seq 1 20); do
    PUBLIC_URL="$(docker logs livebid-cloudflared 2>&1 | grep -oE 'https://[-a-z0-9]+\.trycloudflare\.com' | head -n1 || true)"
    if [ -n "${PUBLIC_URL}" ]; then
      echo "======================================================================"
      echo " URL PÚBLICA SEGURA (HTTPS + WSS EN VIVO): ${PUBLIC_URL}"
      echo " Ábrela desde cualquier celular o computadora en internet."
      echo " Para detener el túnel cuando termines: docker rm -f livebid-cloudflared"
      echo "======================================================================"
      exit 0
    fi
    sleep 1
  done
  echo "Revisa los logs del túnel con: docker logs livebid-cloudflared"
fi
