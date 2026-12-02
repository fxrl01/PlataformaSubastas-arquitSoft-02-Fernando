# Guía Operativa: Despliegue en Microsoft Azure ($100 Student) + Cloudflare Edge

## Opción Rápida (Probar HTTPS Público de Cloudflare en 10 segundos, incluso desde tu PC)
Con tu clúster encendido (`docker compose up -d`), puedes abrir un enlace público `https://` real con soporte de WebSockets (`wss://`) desde cualquier celular sin comprar dominio:

```bash
bash deploy/azure/start-cloudflare-tunnel.sh
```

*(Cuando termines tu prueba, ciérralo con `docker rm -f livebid-cloudflared`).*

---

## Despliegue Definitivo en Microsoft Azure + Dominio Cloudflare

### Paso 1: Crear la Máquina Virtual en Azure Portal
1. Entra a `portal.azure.com` con tu suscripción **Azure for Students (\$100 USD)**.
2. Ve a **Virtual machines → Create → Azure virtual machine**:
   * **Image:** `Ubuntu Server 24.04 LTS - x64 Gen2`
   * **Size:** `Standard_B2s` (**2 vCPUs, 4 GiB RAM**, ~\$30/mes cubiertos por tu crédito estudiantil; escalable a `Standard_B4ms` si deseas aún más holgura).
   * **Authentication:** `SSH public key` (descarga tu archivo `.pem` o usa tu llave `~/.ssh/id_ed25519.pub`).
   * **Inbound port rules:** Marca **`SSH (22)`**, **`HTTP (80)`** y **`HTTPS (443)`**.
3. Pulsa **Review + create** y copia la **Public IP address** asignada (ej. `20.84.x.x`).

### Paso 2: Aprovisionar el Clúster con un Solo Comando en la VM
Conéctate por SSH a tu VM de Azure y ejecuta:

```bash
ssh azureuser@<IP_PUBLICA_AZURE>
git clone -b release-publica https://github.com/fxrl01/PlataformaSubastas-arquitSoft-02-Fernando.git
cd PlataformaSubastas-arquitSoft-02-Fernando
sudo bash deploy/azure/bootstrap-azure-vm.sh
```

El script instala Docker, aplica el tuning de red para `2,000+` usuarios, protege el firewall, genera un `.env` productivo seguro (`APP_ENV=production`, `SWAGGER_ENABLED=false`, `PORT=80`) y levanta los 6 contenedores.

### Paso 3: Conectar Dominio / Subdominio, DNS y CDN en Cloudflare (Plan Free \$0)
1. Reclama tu dominio gratuito de estudiante en **GitHub Student Developer Pack** (ej. Namecheap `.me`) y agrégalo a **Cloudflare** (Plan Free).
2. En **Cloudflare → DNS → Records**, haz clic en **Add record**:
   * **Type:** `A`
   * **Name:** `@` (o `subastas` para usar `subastas.tudominio.me`)
   * **IPv4 address:** `<IP_PUBLICA_AZURE>`
   * **Proxy status:** **Proxied (Nube Naranja activada)**
3. En **Cloudflare → SSL/TLS**, selecciona modo **`Flexible`** (si Nginx escucha en puerto `80`) y verifica en **Network** que **`WebSockets`** esté **`ON`**.

### Paso 4 (Opcional): Activar Despliegue Continuo Automático desde GitHub Actions
Si deseas que cada `git push` actualice sola tu VM de Azure usando `.github/workflows/cd.yml`:
1. En GitHub entra a **Settings → Secrets and variables → Actions**.
2. En **Secrets** agrega: `AZURE_VM_HOST`, `AZURE_VM_USER` (`azureuser`), `AZURE_SSH_KEY` y `AZURE_DEPLOY_PATH` (`/home/azureuser/PlataformaSubastas-arquitSoft-02-Fernando`).
3. En **Variables** crea `ENABLE_AZURE_DEPLOY` con valor `true`.
