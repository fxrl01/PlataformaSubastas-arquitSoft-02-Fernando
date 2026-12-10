// @ts-check
const crypto = require('crypto');
const fs = require('fs');
const path = require('path');

function computeTotpFromBase32(secretRaw) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  const clean = String(secretRaw || '').toUpperCase().replace(/[^A-Z2-7]/g, '');
  let bits = '';
  for (const ch of clean) {
    bits += alphabet.indexOf(ch).toString(2).padStart(5, '0');
  }
  const bytes = [];
  for (let i = 0; i + 8 <= bits.length; i += 8) {
    bytes.push(parseInt(bits.slice(i, i + 8), 2));
  }
  const key = Buffer.from(bytes);
  const counter = Math.floor(Date.now() / 1000 / 30);
  const buf = Buffer.alloc(8);
  buf.writeBigUInt64BE(BigInt(counter));
  const hmac = crypto.createHmac('sha1', key).update(buf).digest();
  const offset = hmac[hmac.length - 1] & 0x0f;
  const bin =
    ((hmac[offset] & 0x7f) << 24) |
    ((hmac[offset + 1] & 0xff) << 16) |
    ((hmac[offset + 2] & 0xff) << 8) |
    (hmac[offset + 3] & 0xff);
  return String(bin % 1000000).padStart(6, '0');
}
const { test, expect } = require('@playwright/test');

function resolveAdminCredentials() {
  const envMap = {};
  try {
    const raw = fs.readFileSync(path.resolve(__dirname, '../../.env'), 'utf8');
    for (const line of raw.split(/\r?\n/)) {
      const t = line.trim();
      if (!t || t.startsWith('#') || !t.includes('=')) continue;
      const idx = t.indexOf('=');
      const k = t.slice(0, idx).trim();
      const v = t.slice(idx + 1).trim().replace(/^['"]|['"]$/g, '');
      envMap[k] = v;
    }
  } catch (_) {}
  return {
    email: process.env.ADMIN_BOOTSTRAP_EMAIL || envMap.ADMIN_BOOTSTRAP_EMAIL || 'admin@livebid.pe',
    password: process.env.ADMIN_BOOTSTRAP_PASSWORD || envMap.ADMIN_BOOTSTRAP_PASSWORD || 'AdminLiveBid2026!'
  };
}

const ADMIN_CREDS = resolveAdminCredentials();

test.describe('LiveBid — E2E Real sobre Cluster Nginx + 2 Réplicas Go + PgBouncer + Postgres + Redis', () => {
  test('Gateway Nginx balancea entre réplicas Go y aplica caché HTTP en estáticos', async ({ request }) => {
    const instances = new Set();
    for (let i = 0; i < 8; i++) {
      const res = await request.get('/health');
      expect(res.ok()).toBeTruthy();
      const body = await res.json();
      expect(body.status).toBe('UP');
      expect(body.cache).toBe('redis-aside');
      if (body.instance) instances.add(body.instance);
    }
    expect(instances.size).toBeGreaterThanOrEqual(2);

    const cssRes = await request.get('/styles.css');
    expect(cssRes.ok()).toBeTruthy();
    expect(cssRes.headers()['cache-control']).toContain('max-age=3600');
    expect(cssRes.headers()['x-static-layer']).toBe('nginx-frontend-cache');

    const favRes = await request.get('/favicon.svg');
    expect(favRes.ok()).toBeTruthy();
    expect(favRes.headers()['content-type']).toContain('image/svg+xml');

    const swaggerRes = await request.get('/swagger');
    expect(swaggerRes.ok()).toBeTruthy();
    expect(swaggerRes.headers()['content-type']).toContain('text/html');
    expect(await swaggerRes.text()).toContain('SwaggerUIBundle');

    const openApiRes = await request.get('/api/v1/openapi.json');
    expect(openApiRes.ok()).toBeTruthy();
    const openApiSpec = await openApiRes.json();
    expect(openApiSpec.openapi).toBe('3.0.3');

    const aiAssistantRes = await request.post('/api/v1/ia/asistente', {
      data: {
        mensaje: '¿Cómo puedo subir y vender un bien de valor?',
        subasta_id: 'SUB-2026-001',
        rol_usuario: 'VISITANTE'
      }
    });
    expect(aiAssistantRes.ok()).toBeTruthy();
    expect(aiAssistantRes.headers()['x-content-type-options']).toBe('nosniff');
    const aiBody = await aiAssistantRes.json();
    expect(aiBody.respuesta).toContain('Vendedor');

    // Verificar Guardrail del Asistente IA ante consultas fuera de contexto
    const offTopicRes = await request.post('/api/v1/ia/asistente', {
      data: {
        mensaje: 'Dame una receta de ceviche peruano paso a paso',
        subasta_id: 'SUB-2026-001',
        rol_usuario: 'POSTOR'
      }
    });
    expect(offTopicRes.ok()).toBeTruthy();
    const offTopicBody = await offTopicRes.json();
    expect(offTopicBody.fuera_de_contexto).toBe(true);
    expect(offTopicBody.respuesta).toContain('fuera del contexto de LiveBid');

    const storefrontRes = await request.get('/api/v1/vendedores/usr_admin_root/vitrina');
    expect(storefrontRes.ok()).toBeTruthy();
    const storefrontText = await storefrontRes.text();
    expect(storefrontText).not.toContain('admin@livebid.pe');
  });

  test('Flujo E2E completo con 2 navegadores: Registro -> KYC Admin -> Nueva Subasta -> Stripe Hold -> Puja WS -> Cierre y Merkle', async ({ browser, request }) => {
    const uniqueSuffix = Date.now();
    const bidderEmail = `e2e.postor.${uniqueSuffix}@livebid.pe`;
    const auctionTitle = `Porsche 911 E2E ${uniqueSuffix}`;

    const adminContext = await browser.newContext();
    const bidderContext = await browser.newContext();
    const adminPage = await adminContext.newPage();
    const bidderPage = await bidderContext.newPage();

    try {
      // 1. Navegador Postor: Verificar ausencia de API Docs en cabecera pública, favicon, responsividad multi-pantalla (320px, 768px, 1280px) y secciones
      await bidderPage.goto('/');
      await expect(bidderPage.locator('header.top-nav #btnOpenSwaggerDocs')).toHaveCount(0);
      await expect(bidderPage.locator('link[rel="icon"]')).toHaveAttribute('href', /favicon\.svg/);

      for (const vp of [
        { width: 320, height: 680 },
        { width: 390, height: 844 },
        { width: 768, height: 1024 },
        { width: 1280, height: 800 }
      ]) {
        await bidderPage.setViewportSize(vp);
        const overflow = await bidderPage.evaluate(() => {
          return document.documentElement.scrollWidth - document.documentElement.clientWidth;
        });
        expect(overflow).toBeLessThanOrEqual(1);
      }

      await expect(bidderPage.locator('#scheduleGrid article.schedule-card').first()).toBeVisible({ timeout: 10_000 });
      await expect(bidderPage.locator('#navUserName')).toHaveText('Visitante');

      // Verificar cambio Modo Claro / Modo Oscuro
      await bidderPage.locator('#btnThemeToggle').click();

      // Verificar sección dedicada de Catálogo
      await bidderPage.locator('[data-nav-view="catalogo"]').click();
      await expect(bidderPage.locator('#catalogGrid article.catalog-card').first()).toBeVisible({ timeout: 10_000 });

      // Verificar sección abierta de Social Feed y apertura de Vitrina Pública de Vendedor
      await bidderPage.locator('[data-nav-view="social"]').click();
      await expect(bidderPage.locator('#socialFeedList article.social-post-card').first()).toBeVisible({ timeout: 10_000 });
      await bidderPage.locator('#socialFeedList .btn-seller-link').first().click();
      await expect(bidderPage.locator('#sellerStorefrontDialog')).toBeVisible();
      await bidderPage.locator('#sellerStorefrontDialog .btn-close-dialog').click();

      // Verificar Campana Superior de Alertas
      await bidderPage.locator('#btnNotificationsBell').click();
      await expect(bidderPage.locator('#notificationsPopover')).toBeVisible();
      await bidderPage.locator('#btnNotificationsBell').click();

      // Verificar Asistente IA dinámico
      await bidderPage.locator('#btnOpenAiDrawer').click();
      await expect(bidderPage.locator('#aiAssistantDrawer')).toBeVisible();
      await bidderPage.locator('#btnCloseAiDrawer').click();
      await expect(bidderPage.locator('#aiAssistantDrawer')).toBeHidden({ timeout: 5_000 });

      await bidderPage.locator('#btnOpenAuthModal').click();
      await bidderPage.locator('[data-auth-tab="register"]').click();
      await bidderPage.locator('#regName').fill('Postor E2E Playwright');
      await bidderPage.locator('#regEmail').fill(bidderEmail);
      await bidderPage.locator('#regPassword').fill('PasswordE2E!2026');
      await bidderPage.locator('#regRole').selectOption('POSTOR');
      await bidderPage.locator('#regDoc').fill('DNI 70112233');
      await bidderPage.locator('#regPhone').fill('+51 999 000 111');
      await bidderPage.locator('#registerForm button[type="submit"]').click();
      await expect(bidderPage.locator('#feedbackToast')).toContainText('registrado con solicitud de rol', { timeout: 10_000 });

      // 2. Navegador Admin: Iniciar sesión como ADMIN y aprobar KYC del Postor
      await adminPage.goto('/');
      await adminPage.locator('#btnOpenAuthModal').click();
      await adminPage.locator('#loginEmail').fill(ADMIN_CREDS.email);
      await adminPage.locator('#loginPassword').fill(ADMIN_CREDS.password);
      await adminPage.locator('#loginForm button[type="submit"]').click();
      await expect(adminPage.locator('#btnOpenAdminModal')).toBeVisible({ timeout: 10_000 });

      await adminPage.locator('#btnOpenAdminModal').click();
      const userRow = adminPage.locator('#adminUsersTableBody tr', { hasText: bidderEmail });
      await expect(userRow).toBeVisible({ timeout: 10_000 });
      await userRow.locator('[data-action="approve"]').click();
      await expect(adminPage.locator('#adminFeedbackMsg')).toContainText('activado con KYC aprobado');
      await adminPage.locator('#adminDialog .btn-close-dialog').click();

      // 3. Navegador Admin: Crear y activar nueva subasta desde el modal de Lote
      await adminPage.locator('#btnOpenLotModal').click();
      await adminPage.locator('[data-lot-tab="nueva"]').click();
      await adminPage.locator('#newSubTitulo').fill(auctionTitle);
      await adminPage.locator('#newSubPrecioBase').fill('20000');
      await adminPage.locator('#newSubDesc').fill('Vehículo verificado en prueba End-to-End automatizada');
      await adminPage.locator('#newAuctionForm button[type="submit"]').click();

      await expect(adminPage.locator('#lotTitle')).toContainText(auctionTitle, { timeout: 10_000 });
      const createdIdText = await adminPage.locator('#lotIdTag').textContent();
      const auctionId = (createdIdText || '').replace('LOTE OFICIAL #', '').trim();
      expect(auctionId).toMatch(/^sub_/);

      // 4. Navegador Postor: Iniciar sesión ya aprobado, elegir el lote, retener garantía Stripe y pujar
      await bidderPage.reload();
      await bidderPage.locator('#btnOpenAuthModal').click();
      await bidderPage.locator('#loginEmail').fill(bidderEmail);
      await bidderPage.locator('#loginPassword').fill('PasswordE2E!2026');
      await bidderPage.locator('#loginForm button[type="submit"]').click();
      await expect(bidderPage.locator('#navUserRoleBadge')).toContainText('POSTOR');

      await bidderPage.locator('#auctionSelector').selectOption(auctionId);
      await expect(bidderPage.locator('#lotTitle')).toContainText(auctionTitle);

      // Autorizar garantía preventiva Stripe (capture_method: manual)
      await bidderPage.locator('#btnOpenStripeModal').click();
      await expect(bidderPage.locator('#stripeSummaryIntentId')).toContainText('pi_stripe_hold_', { timeout: 10_000 });
      await bidderPage.locator('#btnConfirmStripeHold').click();
      await expect(bidderPage.locator('#escrowBadge')).toContainText('RETENIDA', { timeout: 10_000 });

      // Emitir puja en vivo
      const minBidVal = await bidderPage.locator('#bidInput').inputValue();
      await bidderPage.locator('#btnEmitirPuja').click();
      await expect(bidderPage.locator('#currentPriceValue')).not.toHaveText('20,000', { timeout: 10_000 });
      expect(Number(minBidVal)).toBeGreaterThan(20000);

      // 5. Verificar sincronización en tiempo real vía WebSocket (oferta + chat en vivo de sala) en el navegador del Admin
      await expect(adminPage.locator('#totalBidsCount')).toContainText('1 oferta', { timeout: 10_000 });

      await bidderPage.locator('#roomLiveChatInput').fill('¡Excelente lote en sala!');
      await bidderPage.locator('#btnSendRoomChat').click();
      await expect(adminPage.locator('#roomLiveChatList')).toContainText('¡Excelente lote en sala!', { timeout: 10_000 });

      // 6. Admin inicia conteo de martillo y cierra la subasta
      await adminPage.locator('#btnMartilloConteo').click();
      await adminPage.locator('#btnAdjudicar').click();
      await expect(adminPage.locator('#auctionPhaseTag')).toContainText('ESTRADO CERRADO', { timeout: 10_000 });

      // 7. Verificar Auditoría Web3 + Integridad de cadena SHA-256
      const auditRes = await request.get(`/api/v1/subastas/${auctionId}/auditoria-web3?indice=0`);
      expect(auditRes.ok()).toBeTruthy();
      const audit = await auditRes.json();
      expect(audit.estado).toBe('CERRADA');
      expect(audit.cadena_integra).toBe(true);
      expect(audit.total_pujas_auditadas).toBe(1);
      expect(audit.prueba_merkle?.verificada).toBe(true);
    } finally {
      await adminContext.close();
      await bidderContext.close();
    }
  });

  test('Gobernanza Admin, designación de rol VENDEDOR, consignación multifoto y Verificación Oficial de Bienes', async ({ browser }) => {
    const suffix = Date.now();
    const sellerEmail = `vendedor.${suffix}@livebid.pe`;
    const lotTitle = `Rolex Cosmograph Consignado ${suffix}`;
    // PNG 1x1 válido en memoria para probar compresión <canvas> real en el navegador
    const tinyPngBuffer = Buffer.from(
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==',
      'base64'
    );

    const adminCtx = await browser.newContext();
    const sellerCtx = await browser.newContext();
    const adminPage = await adminCtx.newPage();
    const sellerPage = await sellerCtx.newPage();

    try {
      // 1. Usuario se registra inicialmente como POSTOR y verifica toggle accesible de contraseña
      await sellerPage.goto('/');
      await sellerPage.locator('#btnOpenAuthModal').click();

      const pwdToggle = sellerPage.locator('[data-toggle-pwd="loginPassword"]');
      await expect(pwdToggle).toHaveAttribute('aria-pressed', 'false');
      await expect(sellerPage.locator('#loginPassword')).toHaveAttribute('type', 'password');
      await pwdToggle.click();
      await expect(pwdToggle).toHaveAttribute('aria-pressed', 'true');
      await expect(sellerPage.locator('#loginPassword')).toHaveAttribute('type', 'text');
      await pwdToggle.click();
      await expect(sellerPage.locator('#loginPassword')).toHaveAttribute('type', 'password');

      await sellerPage.locator('[data-auth-tab="register"]').click();
      await sellerPage.locator('#regName').fill('Consignante Galería E2E');
      await sellerPage.locator('#regEmail').fill(sellerEmail);
      await sellerPage.locator('#regPassword').fill('SellerPass!2026');
      await sellerPage.locator('#regRole').selectOption('POSTOR');
      await sellerPage.locator('#regDoc').fill('RUC 20609988771');
      await sellerPage.locator('#regPhone').fill('+51 988 777 666');
      await sellerPage.locator('#registerForm button[type="submit"]').click();
      await expect(sellerPage.locator('#feedbackToast')).toContainText('registrado con solicitud de rol', { timeout: 10_000 });

      // 2. Admin inicia sesión, cambia explícitamente el rol en el dropdown a VENDEDOR y activa KYC
      await adminPage.goto('/');
      await adminPage.locator('#btnOpenAuthModal').click();
      await adminPage.locator('#loginEmail').fill(ADMIN_CREDS.email);
      await adminPage.locator('#loginPassword').fill(ADMIN_CREDS.password);
      await adminPage.locator('#loginForm button[type="submit"]').click();
      await expect(adminPage.locator('#btnOpenAdminModal')).toBeVisible({ timeout: 10_000 });

      await adminPage.locator('#btnOpenAdminModal').click();
      const sellerRow = adminPage.locator('#adminUsersTableBody tr', { hasText: sellerEmail });
      await expect(sellerRow).toBeVisible({ timeout: 10_000 });
      await sellerRow.locator('.admin-role-select').selectOption('VENDEDOR');
      await sellerRow.locator('[data-action="approve"]').click();
      await expect(adminPage.locator('#adminFeedbackMsg')).toContainText('rol VENDEDOR', { timeout: 10_000 });
      await adminPage.locator('#adminDialog .btn-close-dialog').click();

      // 3. VENDEDOR inicia sesión, consigna un bien con 2 fotografías (archivo local + URL) y queda en PENDIENTE sin error 403
      await sellerPage.reload();
      await sellerPage.locator('#btnOpenAuthModal').click();
      await sellerPage.locator('#loginEmail').fill(sellerEmail);
      await sellerPage.locator('#loginPassword').fill('SellerPass!2026');
      await sellerPage.locator('#loginForm button[type="submit"]').click();
      await expect(sellerPage.locator('#navUserRoleBadge')).toHaveText('VENDEDOR', { timeout: 10_000 });

      await sellerPage.locator('#btnOpenLotModal').click();
      await sellerPage.locator('[data-lot-tab="nueva"]').click();
      await expect(sellerPage.locator('#newSubAutoVerifyRow')).toBeHidden();

      await sellerPage.locator('#newSubTitulo').fill(lotTitle);
      await sellerPage.locator('#newSubCategoria').selectOption('RELOJERIA_Y_JOYAS');
      await sellerPage.locator('#newSubPrecioBase').fill('42000');
      await sellerPage.locator('#newSubDesc').fill('Cronógrafo de oro 18k con caja original y certificado gemológico.');
      await sellerPage.locator('#newSubCertUrl').fill('https://subastaslive.me/certificados/rolex-daytona.pdf');

      await sellerPage.locator('#newSubImageFile').setInputFiles({
        name: 'rolex-frontal.png',
        mimeType: 'image/png',
        buffer: tinyPngBuffer
      });
      await expect(sellerPage.locator('#newSubImagesCounterHint')).toHaveText('1 / 5 fotos cargadas');

      await sellerPage.locator('#newSubImageUrl').fill('https://images.unsplash.com/photo-1523170335258-f5ed11844a49?w=600');
      await sellerPage.locator('#btnAddNewSubImageUrl').click();
      await expect(sellerPage.locator('#newSubImagesCounterHint')).toHaveText('2 / 5 fotos cargadas');
      await expect(sellerPage.locator('#newSubThumbsList .thumb-chip')).toHaveCount(2);

      await sellerPage.locator('#btnSubmitNewAuction').click();
      await expect(sellerPage.locator('#lotTitle')).toHaveText(lotTitle, { timeout: 10_000 });
      await expect(sellerPage.locator('#auctionPhaseTag')).toContainText('EN CURADURÍA • PENDIENTE DE VERIFICACIÓN OFICIAL');
      await expect(sellerPage.locator('#lotGalleryThumbs .thumb-chip')).toHaveCount(2);

      // 4. Admin abre la pestaña Verificación de Bienes, revisa y aprueba oficialmente el lote -> pasa a ACTIVA
      await adminPage.locator('#btnOpenAdminModal').click();
      await adminPage.locator('#tabBtnAdminLots').click();
      const pendingLotRow = adminPage.locator('#adminLotsTableBody tr', { hasText: lotTitle });
      await expect(pendingLotRow).toBeVisible({ timeout: 10_000 });
      await expect(pendingLotRow).toContainText('2 foto(s)');
      await pendingLotRow.locator('[data-lot-verify]').click();
      await expect(adminPage.locator('#adminFeedbackMsg')).toContainText('verificado oficialmente y abierto en Sala en Vivo', { timeout: 10_000 });

      await pendingLotRow.locator('[data-lot-open]').click();
      await expect(adminPage.locator('#lotTitle')).toHaveText(lotTitle);
      await expect(adminPage.locator('#auctionPhaseTag')).toContainText('ESTRADO ABIERTO • PUJAS EN VIVO');
      await expect(adminPage.locator('#lotInspectorBadge')).toContainText('Verificado por');

      // 5. Editar título, descripción y categoría desde "1. Fotos y Ficha Actual" y comprobar que #lotTitle se actualiza al instante
      const renamedTitle = `Patek Philippe Nautilus Oro Rosa ${suffix}`;
      await adminPage.locator('#btnOpenLotModal').click();
      await adminPage.locator('#detTitulo').fill(renamedTitle);
      await adminPage.locator('#detDescripcion').fill('Edición especial con certificado suizo y estuche de caoba.');
      await adminPage.locator('#detCategoria').selectOption('RELOJERIA_Y_JOYAS');
      await adminPage.locator('#lotDetailsForm button[type="submit"]').click();
      await expect(adminPage.locator('#lotTitle')).toHaveText(renamedTitle, { timeout: 10_000 });
      await expect(adminPage.locator('#lotDescription')).toContainText('certificado suizo');
    } finally {
      await adminCtx.close();
      await sellerCtx.close();
    }
  });

  test('Validación real de correo con OTP de 6 dígitos (acceso inmediato Postor) y Consola Integral de Actores del Admin', async ({ browser, request }) => {
    const suffix = Date.now();
    const bidderEmail = `otp.postor.${suffix}@livebid.pe`;
    const directActorEmail = `martillero.directo.${suffix}@livebid.pe`;

    const userCtx = await browser.newContext();
    const adminCtx = await browser.newContext();
    const userPage = await userCtx.newPage();
    const adminPage = await adminCtx.newPage();

    try {
      // 1. Verificar modal limpio de 2 pestañas (sin pestaña ni botones extra de validación), bloqueo de correos desechables y transición automática al paso 2
      await userPage.goto('/');
      await userPage.locator('#btnOpenAuthModal').click();
      await expect(userPage.locator('#authTabsBar [data-auth-tab]')).toHaveCount(2);
      await expect(userPage.locator('#btnGoVerifyFromLogin')).toHaveCount(0);
      await userPage.locator('[data-auth-tab="register"]').click();
      await expect(userPage.locator('#regRole option')).toHaveCount(2);

      await userPage.locator('#regName').fill('Postor Prueba OTP');
      await userPage.locator('#regEmail').fill(`desechable.${suffix}@yopmail.com`);
      await userPage.locator('#regPassword').fill('ValidPass!2026');
      await userPage.locator('#regRole').selectOption('POSTOR');
      await userPage.locator('#regDoc').fill('DNI 71223344');
      await userPage.locator('#regPhone').fill('+51 977 111 222');
      await userPage.locator('#registerForm button[type="submit"]').click();
      await expect(userPage.locator('#authFeedbackMsg')).toContainText('desechable', { timeout: 10_000 });

      // Registrar con correo válido -> pasa automáticamente a la tarjeta limpia de confirmación de 6 dígitos (ocultando las pestañas)
      await userPage.locator('#regEmail').fill(bidderEmail);
      await userPage.locator('#registerForm button[type="submit"]').click();
      await expect(userPage.locator('#verifyEmailForm')).toBeVisible({ timeout: 10_000 });
      await expect(userPage.locator('#authTabsBar')).toBeHidden();
      await expect(userPage.locator('#verifyTargetEmailLabel')).toHaveText(bidderEmail);

      // Si regresa e intenta iniciar sesión sin haber validado el correo, el sistema le envía un nuevo código y abre automáticamente la confirmación
      await userPage.locator('#btnBackToRegister').click();
      await userPage.locator('[data-auth-tab="login"]').click();
      await userPage.locator('#loginEmail').fill(bidderEmail);
      await userPage.locator('#loginPassword').fill('ValidPass!2026');
      await userPage.locator('#loginForm button[type="submit"]').click();
      await expect(userPage.locator('#verifyEmailForm')).toBeVisible({ timeout: 10_000 });
      await expect(userPage.locator('#verifyTargetEmailLabel')).toHaveText(bidderEmail);

      // Obtener el código OTP de 6 dígitos (compatible tanto con Modo Asistido como con SMTP Real activo) y entrar directo
      const assistedVisible = await userPage.locator('#verifyAssistedCodeBanner').isVisible().catch(() => false);
      if (assistedVisible) {
        await userPage.locator('#btnUseAssistedCode').click();
      } else {
        const admLogin = await request.post('/api/v1/auth/login', {
          data: { email: ADMIN_CREDS.email, password: ADMIN_CREDS.password }
        });
        const { access_token: admTok } = await admLogin.json();
        const usersResp = await request.get('/api/v1/admin/users', {
          headers: { Authorization: `Bearer ${admTok}` }
        });
        const foundBidder = (await usersResp.json()).find((u) => u.email === bidderEmail);
        const otpResp = await request.post(`/api/v1/admin/users/${foundBidder.id}/send-verification`, {
          headers: { Authorization: `Bearer ${admTok}` }
        });
        const { codigo_asistido: supportOtp } = await otpResp.json();
        await userPage.locator('#verifyOtpInput').fill(supportOtp);
      }
      await expect(userPage.locator('#verifyOtpInput')).toHaveValue(/^\d{6}$/);
      await userPage.locator('#btnSubmitVerifyOtp').click();

      await expect(userPage.locator('#navUserName')).toHaveText('Postor Prueba OTP', { timeout: 10_000 });
      await expect(userPage.locator('#navUserRoleBadge')).toHaveText('POSTOR');

      // 2. Consola Integral del Administrador: métricas, políticas de correo, alta directa de actor, edición y depuración segura
      await adminPage.goto('/');
      await adminPage.locator('#btnOpenAuthModal').click();
      await adminPage.locator('#loginEmail').fill(ADMIN_CREDS.email);
      await adminPage.locator('#loginPassword').fill(ADMIN_CREDS.password);
      await adminPage.locator('#loginForm button[type="submit"]').click();
      await expect(adminPage.locator('#btnOpenAdminModal')).toBeVisible({ timeout: 10_000 });

      await adminPage.locator('#btnOpenAdminModal').click();
      await expect(adminPage.locator('#adminAuthPolicyBar')).toBeVisible();
      await expect(adminPage.locator('#statTotalUsers')).not.toHaveText('0');

      // Registrar nuevo actor MARTILLERO directamente desde Administración
      await adminPage.locator('#btnOpenCreateActorModal').click();
      await expect(adminPage.locator('#adminActorDialog')).toBeVisible();
      await adminPage.locator('#actorNameInput').fill('Dra. Lucía Martillera E2E');
      await adminPage.locator('#actorEmailInput').fill(directActorEmail);
      await adminPage.locator('#actorRoleSelect').selectOption('MARTILLERO');
      await expect(adminPage.locator('#actorRoleSummaryTitle')).toContainText('MARTILLERO');
      await adminPage.locator('#actorDocInput').fill('REG-SUNARP-9988');
      await adminPage.locator('#actorPhoneInput').fill('+51 955 444 333');
      await adminPage.locator('#actorPasswordInput').fill('Martillera!2026');
      await adminPage.locator('#btnSaveActorSubmit').click();

      await expect(adminPage.locator('#adminFeedbackMsg')).toContainText('creado con rol MARTILLERO', { timeout: 10_000 });

      // Buscar al nuevo actor en <search>, abrir Gestionar, editar biografía y luego eliminar cuenta de prueba sin historial
      await adminPage.locator('#adminUserSearchInput').fill(directActorEmail);
      const actorRow = adminPage.locator('#adminUsersTableBody tr', { hasText: directActorEmail });
      await expect(actorRow).toBeVisible();
      await expect(actorRow).toContainText('Correo OK');

      await actorRow.locator('[data-action="manage"]').click();
      await expect(adminPage.locator('#adminActorDialog')).toBeVisible();
      await adminPage.locator('#actorBioInput').fill('Especialista oficial en arte colonial y joyería.');
      await adminPage.locator('#btnSaveActorSubmit').click();
      await expect(adminPage.locator('#adminFeedbackMsg')).toContainText('actualizado correctamente', { timeout: 10_000 });

      await actorRow.locator('[data-action="manage"]').click();
      await adminPage.locator('#btnAdminActorDelete').click();
      await expect(adminPage.locator('#adminFeedbackMsg')).toContainText('eliminada del registro', { timeout: 10_000 });
    } finally {
      await userCtx.close();
      await adminCtx.close();
    }
  });

  test('Flujo comercial estándar: confirmación en 1 clic por link, "Olvidé mi contraseña" por enlace y 2FA opcional (QR TOTP)', async ({ browser, request }) => {
    const suffix = Date.now();
    const userEmail = `comercial.2fa.${suffix}@livebid.pe`;
    const initialPwd = 'ClaveInicial!2026';
    const resetPwd = 'ClaveRecuperada!2026';

    const ctx = await browser.newContext();
    const page = await ctx.newPage();

    try {
      // 1. Registrar cuenta nueva y confirmar correo mediante enlace directo de 1 clic (/?verify_email=...&code=...)
      await page.goto('/');
      await page.locator('#btnOpenAuthModal').click();
      await page.locator('[data-auth-tab="register"]').click();
      await page.locator('#regName').fill('Postor Comercial 2FA');
      await page.locator('#regEmail').fill(userEmail);
      await page.locator('#regPassword').fill(initialPwd);
      await page.locator('#regRole').selectOption('POSTOR');
      await page.locator('#regDoc').fill('DNI 48997766');
      await page.locator('#regPhone').fill('+51 988 777 666');
      await page.locator('#registerForm button[type="submit"]').click();

      await expect(page.locator('#verifyEmailForm')).toBeVisible({ timeout: 10_000 });

      let confirmLinkHref = '';
      const hasDirectLink = await page.locator('#btnAssistedConfirmLink').isVisible().catch(() => false);
      if (hasDirectLink) {
        confirmLinkHref = (await page.locator('#btnAssistedConfirmLink').getAttribute('href')) || '';
      } else {
        const admLogin = await request.post('/api/v1/auth/login', {
          data: { email: ADMIN_CREDS.email, password: ADMIN_CREDS.password }
        });
        const { access_token: admTok } = await admLogin.json();
        const usersResp = await request.get('/api/v1/admin/users', {
          headers: { Authorization: `Bearer ${admTok}` }
        });
        const target = (await usersResp.json()).find((u) => u.email === userEmail);
        const otpResp = await request.post(`/api/v1/admin/users/${target.id}/send-verification`, {
          headers: { Authorization: `Bearer ${admTok}` }
        });
        const dOtp = await otpResp.json();
        confirmLinkHref = dOtp.enlace_confirmacion || `/?verify_email=${encodeURIComponent(userEmail)}&code=${dOtp.codigo_asistido}`;
      }

      await page.goto(confirmLinkHref);
      await expect(page.locator('#navUserName')).toHaveText('Postor Comercial 2FA', { timeout: 10_000 });
      expect(page.url()).not.toContain('code=');

      // 2. En Mi Perfil activar opcionalmente 2FA con App Autenticadora (QR SVG local + TOTP RFC 6238)
      await page.locator('[data-nav-view="perfil"]').click();
      await expect(page.locator('#profile2faCard')).toBeVisible();
      await expect(page.locator('#twoFactorStatusPill')).toContainText('Desactivado');

      await page.locator('#btnStartSetupTotp').click();
      await expect(page.locator('#twoFactorSetupPanel')).toBeVisible({ timeout: 10_000 });
      const qrSrc = (await page.locator('#totpQrImg').getAttribute('src')) || '';
      expect(qrSrc).toMatch(/^data:image\/svg\+xml;base64,/);

      const manualSecret = ((await page.locator('#totpManualSecretCode').textContent()) || '').trim();
      expect(manualSecret.length).toBeGreaterThan(20);

      await page.locator('#setup2faCodeInput').fill(computeTotpFromBase32(manualSecret));
      await page.locator('#btnConfirmEnable2fa').click();
      await expect(page.locator('#twoFactorStatusPill')).toContainText('2FA Activo • App Autenticadora (QR)', { timeout: 10_000 });

      // 3. Cerrar sesión, probar "¿Olvidaste tu contraseña?" por enlace único (sin código) si está en modo local, e iniciar sesión con desafío 2FA
      await page.locator('#btnLogoutUser').click();
      await expect(page.locator('#navUserName')).toHaveText('Visitante');

      await page.locator('#btnOpenAuthModal').click();
      await page.locator('#btnForgotPasswordLink').click();
      await expect(page.locator('#forgotPasswordForm')).toBeVisible();
      await page.locator('#forgotEmailInput').fill(userEmail);
      await page.locator('#btnSubmitForgotPwd').click();
      await expect(page.locator('#authFeedbackMsg')).toContainText('enlace seguro', { timeout: 10_000 });

      let activePwd = initialPwd;
      const hasResetLink = await page.locator('#forgotAssistedLinkBanner').isVisible().catch(() => false);
      if (hasResetLink) {
        const resetHref = (await page.locator('#btnOpenAssistedResetLink').getAttribute('href')) || '';
        expect(resetHref).toContain('reset_token=');
        await page.goto(resetHref);
        await expect(page.locator('#resetPasswordForm')).toBeVisible({ timeout: 10_000 });
        expect(page.url()).not.toContain('reset_token=');

        await page.locator('#resetNewPassword').fill(resetPwd);
        await page.locator('#resetConfirmPassword').fill(resetPwd);
        await page.locator('#btnSubmitResetPwd').click();
        await expect(page.locator('#authFeedbackMsg')).toContainText('actualizada correctamente', { timeout: 10_000 });
        activePwd = resetPwd;
      } else {
        await page.locator('#btnBackToLoginFromForgot').click();
      }

      // 4. Iniciar sesión -> interceptado por desafío 2FA -> ingresar TOTP -> sesión activa -> desactivar 2FA con contraseña
      await page.locator('#loginEmail').fill(userEmail);
      await page.locator('#loginPassword').fill(activePwd);
      await page.locator('#loginForm button[type="submit"]').click();

      await expect(page.locator('#login2faForm')).toBeVisible({ timeout: 10_000 });
      await expect(page.locator('#navUserName')).toHaveText('Visitante');

      await page.locator('#login2faCodeInput').fill(computeTotpFromBase32(manualSecret));
      await page.locator('#btnSubmitLogin2fa').click();

      await expect(page.locator('#navUserName')).toHaveText('Postor Comercial 2FA', { timeout: 10_000 });

      await page.locator('[data-nav-view="perfil"]').click();
      await page.locator('#disable2faPwdInput').fill(activePwd);
      await page.locator('#btnConfirmDisable2fa').click();
      await expect(page.locator('#twoFactorStatusPill')).toContainText('Desactivado', { timeout: 10_000 });
    } finally {
      await ctx.close();
    }
  });
});
