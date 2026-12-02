#!/usr/bin/env bash
set -euo pipefail

# ==============================================================================
# LIVEBID — BOOTSTRAP AUTOMATIZADO DE VM UBUNTU EN MICROSOFT AZURE ($100 STUDENT)
# Uso en la VM de Azure (dentro del repositorio clonado):
#   sudo bash deploy/azure/bootstrap-azure-vm.sh
# ==============================================================================

if [ "$(id -u)" -ne 0 ]; then
  echo "Ejecuta este script con privilegios root: sudo bash deploy/azure/bootstrap-azure-vm.sh"
  exit 1
fi

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${REPO_ROOT}"

echo "[1/5] Instalando dependencias base y Docker Engine (si no están presentes)..."
apt-get update -y
apt-get install -y ca-certificates curl gnupg ufw openssl jq

if ! command -v docker >/dev/null 2>&1; then
  install -m 0755 -d /etc/apt/keyrings
  curl -fsSL https://download.docker.com/linux/ubuntu/gpg | gpg --dearmor -o /etc/apt/keyrings/docker.gpg
  chmod a+r /etc/apt/keyrings/docker.gpg
  . /etc/os-release
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/ubuntu ${VERSION_CODENAME} stable" \
    > /etc/apt/sources.list.d/docker.list
  apt-get update -y
  apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
  systemctl enable --now docker
fi

echo "[2/5] Aplicando tuning de kernel Linux para 2,000+ conexiones WebSocket y HTTP..."
cat <<'EOF' > /etc/sysctl.d/99-livebid-scale.conf
fs.file-max = 2097152
net.core.somaxconn = 65535
net.core.netdev_max_backlog = 16384
net.ipv4.ip_local_port_range = 1024 65535
net.ipv4.tcp_tw_reuse = 1
net.ipv4.tcp_fin_timeout = 15
EOF
sysctl --system >/dev/null 2>&1 || true

cat <<'EOF' > /etc/security/limits.d/99-livebid-nofile.conf
* soft nofile 65535
* hard nofile 65535
root soft nofile 65535
root hard nofile 65535
EOF

echo "[3/5] Configurando Firewall UFW (solo SSH 22 y HTTP/HTTPS 80/443 para Cloudflare)..."
ufw allow 22/tcp >/dev/null
ufw allow 80/tcp >/dev/null
ufw allow 443/tcp >/dev/null
ufw --force enable >/dev/null

echo "[4/5] Verificando o generando archivo .env endurecido de producción..."
if [ ! -f "${REPO_ROOT}/.env" ]; then
  PG_PASS="$(openssl rand -hex 20)"
  JWT_SEC="$(openssl rand -hex 32)"
  ADMIN_PASS="LbAdmin!$(openssl rand -hex 8)"

  cat <<EOF > "${REPO_ROOT}/.env"
APP_ENV=production
SWAGGER_ENABLED=false
PORT=80
CORS_ALLOWED_ORIGIN=*

POSTGRES_USER=livebid_admin
POSTGRES_PASSWORD=${PG_PASS}
DB_MAX_CONNS=40
DB_MIN_CONNS=8
PGBOUNCER_MAX_CLIENT_CONN=2500
PGBOUNCER_DEFAULT_POOL_SIZE=40

REDIS_POOL_SIZE=128
REDIS_MIN_IDLE_CONNS=16
AUCTION_CACHE_TTL_SEC=15

JWT_SECRET=${JWT_SEC}
AUTH_RATE_LIMIT_PER_MIN=90
AI_RATE_LIMIT_PER_MIN=60

ADMIN_BOOTSTRAP_EMAIL=admin@livebid.pe
ADMIN_BOOTSTRAP_PASSWORD=${ADMIN_PASS}

GEMINI_API_KEY=
STRIPE_SECRET_KEY=
STRIPE_PUBLISHABLE_KEY=
STRIPE_WEBHOOK_SECRET=
EOF
  chmod 600 "${REPO_ROOT}/.env"
  echo "  -> Archivo .env productivo creado con secretos aleatorios fuertes."
  echo "  -> Toma nota de la clave inicial de ADMIN en '${REPO_ROOT}/.env' (ADMIN_BOOTSTRAP_PASSWORD)."
else
  echo "  -> Archivo .env existente detectado; se conserva sin sobrescribir."
fi

echo "[5/5] Levantando clúster de 6 contenedores (Nginx + 2 Réplicas Go + PgBouncer + Postgres + Redis)..."
APP_PORT="$(grep -E '^PORT=' "${REPO_ROOT}/.env" | cut -d= -f2 || echo 80)"
docker compose up --build -d --wait

echo "Comprobando salud del Gateway en puerto ${APP_PORT}..."
curl -sf "http://127.0.0.1:${APP_PORT}/health" | jq .
echo "LISTO: Clúster LiveBid en producción activo y listo para conectar con Cloudflare."
