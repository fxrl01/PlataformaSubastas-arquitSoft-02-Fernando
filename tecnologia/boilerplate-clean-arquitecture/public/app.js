/**
 * =============================================================================
 * LIVEBID — CONTROLADOR MULTI-VISTA, MODO CLARO/OSCURO, SOCIAL FEED Y PERFIL
 *  1. Cronograma y Buscador de Subastas (vista principal limpia para el usuario)
 *  2. Sala en Vivo centrada en el usuario (paletas anónimas, sin datos de otros postores)
 *  3. Catálogo dedicado de Bienes y Consignación con fotos reales
 *  4. Social Feed interactivo respaldado en PostgreSQL (/api/v1/social/posts)
 *  5. Mi Perfil, Watchlist y Ajustes de Modo Claro / Oscuro (/api/v1/auth/me)
 *  6. Concierge flotante dinámico con Google Gemini (/api/v1/ia/asistente)
 * =============================================================================
 */

document.addEventListener('DOMContentLoaded', async () => {
  const isLocalhost = ['localhost', '127.0.0.1', '::1'].includes(window.location.hostname);
  document.querySelectorAll('.localhost-dev-only').forEach((el) => {
    el.classList.toggle('hidden', !isLocalhost);
  });

  if (!('closedBy' in HTMLDialogElement.prototype)) {
    const outside = (e, dialog) => {
      const r = dialog.getBoundingClientRect();
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
    };
    for (const dialog of document.querySelectorAll('dialog[closedby="any"]')) {
      let pressedOutside = false;
      dialog.addEventListener('pointerdown', (e) => { pressedOutside = outside(e, dialog); });
      dialog.addEventListener('pointerup', (e) => { if (pressedOutside && outside(e, dialog)) dialog.close(); });
    }
  }

  // MANDATORY (viewport-aware-dropdowns): cargar polyfill de popover solo si falta soporte nativo
  if (!Object.hasOwn(HTMLElement.prototype, 'popover')) {
    import('https://unpkg.com/@oddbird/popover-polyfill@latest/dist/popover.min.js').catch(() => {});
  }

  inicializarValidacionAccesible();

  // ---------------------------------------------------------------------------
  // 1. ESTADO DE LA APLICACIÓN
  // ---------------------------------------------------------------------------
  const savedUser = (() => {
    try { return JSON.parse(localStorage.getItem('livebid_user') || 'null'); } catch (_) { return null; }
  })();
  const savedWatchlist = (() => {
    try { return JSON.parse(localStorage.getItem('livebid_watchlist') || '[]'); } catch (_) { return []; }
  })();

  const state = {
    vistaActiva: 'cronograma',
    subastaId: 'SUB-2026-001',
    subastas: [],
    filtroCategoria: 'TODOS',
    scheduleQuery: '',
    scheduleStatus: 'TODOS',
    watchlist: new Set(Array.isArray(savedWatchlist) ? savedWatchlist : []),
    socialPosts: [],
    subastaActual: null,
    precioActual: 45000,
    precioBase: 45000,
    incrementoMinimo: 1000,
    postorLiderId: 'NINGUNO',
    authToken: localStorage.getItem('livebid_token') || '',
    usuarioActual: savedUser,
    imagenReferencialDataUrl: '',
    nuevaSubastaImagenDataUrl: '',
    lotEditGallery: [],
    nuevaSubastaGallery: [],
    adminActiveTab: 'usuarios',
    stripeIntentActual: null,
    garantiaActiva: null,
    tiempoSegundos: 120,
    activa: true,
    totalPujas: 0,
    timerInterval: null,
    ws: null,
    wsSubastaId: '',
    seenBidIds: new Set(),
    seenRoomMsgIds: new Set(),
    misSubastasOfertadas: new Set(),
    alertasCierreEnviadas: new Set(),
    notificaciones: [],
    aiHistory: []
  };

  if (!state.authToken) {
    state.usuarioActual = null;
  }

  // ---------------------------------------------------------------------------
  // 2. SISTEMA DE MODO CLARO / MODO OSCURO (dark-mode + dark-mode-toggle)
  // ---------------------------------------------------------------------------
  inicializarSistemaDeTemas();

  function inicializarSistemaDeTemas() {
    const metaScheme = document.querySelector('meta[name="color-scheme"]');
    const quickToggleBtn = document.getElementById('btnThemeToggle');
    const radios = document.querySelectorAll('input[name="themePreference"]');
    const systemDarkQuery = window.matchMedia('(prefers-color-scheme: dark)');

    function obtenerEsquemaRenderizadoActual() {
      const stored = localStorage.getItem('color-scheme');
      if (stored === 'light' || stored === 'dark') return stored;
      return systemDarkQuery.matches ? 'dark' : 'light';
    }

    function aplicarPreferenciaTema(valor) {
      if (!metaScheme) return;
      if (valor === 'light' || valor === 'dark') {
        metaScheme.content = valor;
        try { localStorage.setItem('color-scheme', valor); } catch (_) {}
      } else {
        metaScheme.content = 'light dark';
        try { localStorage.removeItem('color-scheme'); } catch (_) {}
      }
      sincronizarControlesTema();
    }

    function sincronizarControlesTema() {
      const stored = localStorage.getItem('color-scheme') || 'light dark';
      radios.forEach((r) => { r.checked = r.value === stored; });
      const label = document.getElementById('themeToggleLabel');
      if (label) {
        label.textContent = obtenerEsquemaRenderizadoActual() === 'dark' ? 'Modo Claro' : 'Modo Oscuro';
      }
    }

    // Regla dark-mode-toggle: el botón de 2 estados invierte lo que se ve actualmente
    // y elimina localStorage si el objetivo coincide con la preferencia del sistema.
    quickToggleBtn?.addEventListener('click', () => {
      const actual = obtenerEsquemaRenderizadoActual();
      const objetivo = actual === 'dark' ? 'light' : 'dark';
      const sistema = systemDarkQuery.matches ? 'dark' : 'light';
      if (objetivo === sistema) {
        aplicarPreferenciaTema('light dark');
      } else {
        aplicarPreferenciaTema(objetivo);
      }
    });

    radios.forEach((r) => {
      r.addEventListener('change', () => {
        if (r.checked) aplicarPreferenciaTema(r.value);
      });
    });

    // MANDATORY (dark-mode): escuchar cambios dinámicos del sistema y de otras pestañas
    systemDarkQuery.addEventListener('change', sincronizarControlesTema);
    window.addEventListener('storage', (ev) => {
      if (ev.key === 'color-scheme' && metaScheme) {
        metaScheme.content = ev.newValue ?? 'light dark';
        sincronizarControlesTema();
      }
    });

    sincronizarControlesTema();
  }

  // ---------------------------------------------------------------------------
  // 3. NAVEGACIÓN ABIERTA ENTRE LAS 5 SECCIONES DE LA APP
  // ---------------------------------------------------------------------------
  const vistasMap = {
    cronograma: document.getElementById('viewCronograma'),
    sala: document.getElementById('viewSala'),
    catalogo: document.getElementById('viewCatalogo'),
    social: document.getElementById('viewSocial'),
    perfil: document.getElementById('viewPerfil')
  };

  function cambiarVistaActiva(nombreVista) {
    if (!vistasMap[nombreVista]) return;
    const cambioReal = state.vistaActiva !== nombreVista;
    state.vistaActiva = nombreVista;

    const aplicarCambioDOM = () => {
      Object.entries(vistasMap).forEach(([key, el]) => {
        if (el) el.classList.toggle('hidden', key !== nombreVista);
      });

      document.querySelectorAll('[data-nav-view]').forEach((btn) => {
        if (btn.getAttribute('data-nav-view') === nombreVista) {
          btn.setAttribute('aria-current', 'page');
        } else {
          btn.removeAttribute('aria-current');
        }
      });
    };

    if (
      cambioReal &&
      typeof document.startViewTransition === 'function' &&
      !window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      document.startViewTransition(aplicarCambioDOM);
    } else {
      aplicarCambioDOM();
    }

    if (nombreVista === 'social') {
      cargarSocialFeed();
    } else if (nombreVista === 'perfil') {
      renderizarVistaPerfil();
    }
    window.scrollTo({ top: 0, behavior: 'smooth' });
  }

  document.querySelectorAll('[data-nav-view]').forEach((btn) => {
    btn.addEventListener('click', () => cambiarVistaActiva(btn.getAttribute('data-nav-view')));
  });

  document.querySelectorAll('[data-go-view]').forEach((el) => {
    el.addEventListener('click', (ev) => {
      ev.preventDefault();
      cambiarVistaActiva(el.getAttribute('data-go-view'));
    });
  });

  document.getElementById('btnGoLiveFromHero')?.addEventListener('click', () => {
    cambiarVistaActiva('sala');
  });

  // ---------------------------------------------------------------------------
  // 4. REFERENCIAS DOM Y GESTIÓN DE USUARIO / PERFIL
  // ---------------------------------------------------------------------------
  const elAuctionSelector = document.getElementById('auctionSelector');
  const elTopAuctionStateLabel = document.getElementById('topAuctionStateLabel');
  const elNavUserName = document.getElementById('navUserName');
  const elNavUserRoleBadge = document.getElementById('navUserRoleBadge');
  const elUserInitials = document.getElementById('userInitials');
  const elAuthBtnLabel = document.getElementById('authBtnLabel');
  const elEscrowBadge = document.getElementById('escrowBadge');
  const elBtnLogoutUser = document.getElementById('btnLogoutUser');
  const elFeedbackToast = document.getElementById('feedbackToast');

  const authDialog = document.getElementById('authDialog');
  const lotManagerDialog = document.getElementById('lotManagerDialog');
  const adminDialog = document.getElementById('adminDialog');
  const stripeDialog = document.getElementById('stripeDialog');
  const sellerStorefrontDialog = document.getElementById('sellerStorefrontDialog');

  // Centro de Notificaciones Inteligentes (Campana Superior)
  function registrarNotificacion(texto, subastaId = '') {
    state.notificaciones.unshift({
      id: `ntf_${Date.now()}_${Math.random().toString(16).slice(2, 6)}`,
      texto,
      subastaId,
      leida: false,
      hora: new Date().toLocaleTimeString('es-PE', { hour: '2-digit', minute: '2-digit' })
    });
    if (state.notificaciones.length > 20) state.notificaciones.length = 20;
    renderizarNotificaciones();
  }

  function renderizarNotificaciones() {
    const badge = document.getElementById('notifUnreadBadge');
    const list = document.getElementById('notificationsList');
    const noLeidas = state.notificaciones.filter((n) => !n.leida).length;

    if (badge) {
      badge.textContent = String(noLeidas);
      badge.classList.toggle('hidden', noLeidas === 0);
    }
    if (!list) return;
    list.innerHTML = '';

    if (state.notificaciones.length === 0) {
      const p = document.createElement('p');
      p.className = 'notif-empty-msg';
      p.textContent = 'Te avisaremos aquí cuando una subasta guardada esté por cerrar o superen tu oferta.';
      list.appendChild(p);
      return;
    }

    state.notificaciones.forEach((n) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = `notif-item-btn${n.leida ? '' : ' unread'}`;
      const mainSpan = document.createElement('span');
      mainSpan.textContent = n.texto;
      const timeSpan = document.createElement('span');
      timeSpan.className = 'notif-item-time';
      timeSpan.textContent = n.hora;
      btn.append(mainSpan, timeSpan);
      btn.addEventListener('click', () => {
        n.leida = true;
        renderizarNotificaciones();
        const pop = document.getElementById('notificationsPopover');
        if (pop?.hidePopover) {
          try { pop.hidePopover(); } catch (_) {}
        }
        if (n.subastaId) irASalaDeBien(n.subastaId);
      });
      list.appendChild(btn);
    });
  }

  document.getElementById('btnClearNotifs')?.addEventListener('click', () => {
    state.notificaciones.forEach((n) => { n.leida = true; });
    renderizarNotificaciones();
  });

  // Vitrina Pública de Vendedores Verificados
  async function abrirVitrinaVendedor(sellerId) {
    if (!sellerId || !sellerStorefrontDialog) return;
    try {
      const res = await fetch(`/api/v1/vendedores/${encodeURIComponent(sellerId)}/vitrina`);
      if (!res.ok) return;
      const v = await res.json();

      document.getElementById('storefrontSellerName').textContent = v.nombre || 'Vendedor Verificado';
      document.getElementById('storefrontInitials').textContent = inicialesDeNombre(v.nombre);
      document.getElementById('storefrontRoleBadge').textContent = v.rol || 'VENDEDOR';
      document.getElementById('storefrontVerifiedBadge').textContent = v.verificado ? '✓ Identidad Verificada' : 'Perfil Registrado';
      document.getElementById('storefrontLikesStat').textContent = `${v.reputacion_likes || 0} reacciones en comunidad`;
      document.getElementById('storefrontBioText').textContent = v.bio || 'Consignante de bienes verificados en la plataforma.';

      const aucList = document.getElementById('storefrontAuctionsList');
      aucList.innerHTML = '';
      const bienes = Array.isArray(v.bienes_subastados) ? v.bienes_subastados : [];
      if (bienes.length === 0) {
        const empty = document.createElement('p');
        empty.style.fontSize = '0.82rem';
        empty.style.color = 'var(--text-secondary)';
        empty.textContent = 'Pronto publicará nuevos bienes en el cronograma.';
        aucList.appendChild(empty);
      } else {
        bienes.forEach((b) => {
          const box = document.createElement('div');
          box.className = 'spec-box';
          const t = document.createElement('strong');
          t.textContent = b.titulo;
          const p = document.createElement('span');
          p.style.fontSize = '0.78rem';
          p.style.color = 'var(--accent-gold)';
          p.textContent = `S/. ${formatearNumero(b.precio_actual || b.precio_base)}`;
          const goBtn = document.createElement('button');
          goBtn.type = 'button';
          goBtn.className = 'btn-pill-quick';
          goBtn.style.marginTop = '6px';
          goBtn.textContent = 'Entrar a esta Subasta';
          goBtn.addEventListener('click', () => {
            sellerStorefrontDialog.close();
            irASalaDeBien(b.id);
          });
          box.append(t, p, goBtn);
          aucList.appendChild(box);
        });
      }

      const postsList = document.getElementById('storefrontPostsList');
      postsList.innerHTML = '';
      const pubs = Array.isArray(v.publicaciones) ? v.publicaciones : [];
      pubs.slice(0, 4).forEach((pub) => {
        const pBox = document.createElement('div');
        pBox.className = 'room-chat-line';
        pBox.textContent = `«${pub.contenido}» (${pub.likes_count || 0} reacciones)`;
        postsList.appendChild(pBox);
      });

      sellerStorefrontDialog.showModal();
    } catch (_) {}
  }

  const assistantDrawerApi = inicializarDrawerAsistente();

  const capturedUrlSecurityParams = (() => {
    const p = new URLSearchParams(window.location.search);
    const verifyEmail = p.get('verify_email') || '';
    const verifyCode = p.get('code') || '';
    const resetToken = p.get('reset_token') || '';
    if (verifyEmail || resetToken) {
      p.delete('verify_email');
      p.delete('code');
      p.delete('reset_token');
      const cleanQuery = p.toString();
      const cleanUrl = `${window.location.pathname}${cleanQuery ? `?${cleanQuery}` : ''}${window.location.hash}`;
      window.history.replaceState({}, document.title, cleanUrl);
    }
    return { verifyEmail, verifyCode, resetToken };
  })();

  actualizarCabeceraUsuario();
  await cargarCatalogoSubastas();
  await sincronizarEstadoInicial();
  await cargarSocialFeed();

  function obtenerRolUsuario() {
    if (!state.authToken || !state.usuarioActual) return 'VISITANTE';
    return state.usuarioActual.role || state.usuarioActual.rol || 'POSTOR';
  }

  function obtenerPaletaAnonima(idRaw) {
    if (!idRaw || idRaw === 'NINGUNO') return '';
    let hash = 0;
    const s = String(idRaw);
    for (let i = 0; i < s.length; i++) hash = (hash * 31 + s.charCodeAt(i)) % 900;
    return `Paleta #${100 + Math.abs(hash)}`;
  }

  function textoLiderCentradoEnUsuario() {
    if (!state.postorLiderId || state.postorLiderId === 'NINGUNO') {
      return 'Aún sin ofertas — puedes abrir la subasta';
    }
    if (state.usuarioActual?.id && state.usuarioActual.id === state.postorLiderId) {
      return '✓ ¡Tú tienes la oferta más alta en este momento!';
    }
    return `Oferta líder registrada (${obtenerPaletaAnonima(state.postorLiderId)})`;
  }

  function actualizarContadoresCuraduria() {
    const pendientes = state.subastas.filter((s) => s.estado === 'PENDIENTE').length;
    const countTxt = document.getElementById('pendingLotsCountText');
    if (countTxt) countTxt.textContent = String(pendientes);
    const navDot = document.getElementById('adminPendingBadge');
    if (navDot) {
      navDot.textContent = String(pendientes);
      navDot.classList.toggle('hidden', pendientes === 0);
    }
  }

  function aplicarPermisosVisualesPorRol() {
    const autenticado = Boolean(state.authToken && state.usuarioActual);
    const rol = obtenerRolUsuario();

    const esAdmin = autenticado && rol === 'ADMIN';
    const puedeCuraduria = autenticado && ['ADMIN', 'MARTILLERO'].includes(rol);
    const puedeGestionarLote = autenticado && ['VENDEDOR', 'MARTILLERO', 'ADMIN'].includes(rol);
    const puedeUsarMartillo = autenticado && ['MARTILLERO', 'ADMIN'].includes(rol);

    document.getElementById('btnOpenAdminModal')?.classList.toggle('hidden', !puedeCuraduria);
    const adminNavTxt = document.getElementById('adminBtnNavText');
    if (adminNavTxt) adminNavTxt.textContent = esAdmin ? 'Administración' : 'Curaduría';
    document.getElementById('tabBtnAdminUsers')?.classList.toggle('hidden', !esAdmin);

    document.getElementById('btnOpenLotModal')?.classList.toggle('hidden', !puedeGestionarLote);
    document.getElementById('btnQuickUploadImage')?.classList.toggle('hidden', !puedeGestionarLote);
    document.getElementById('btnEditEncargadoQuick')?.classList.toggle('hidden', !puedeUsarMartillo);
    document.getElementById('gavelConsoleSection')?.classList.toggle('hidden', !puedeUsarMartillo);
    elBtnLogoutUser?.classList.toggle('hidden', !autenticado);

    const autoVerifyRow = document.getElementById('newSubAutoVerifyRow');
    const autoVerifyChk = document.getElementById('newSubAutoVerify');
    const submitNewBtn = document.getElementById('btnSubmitNewAuction');
    if (autoVerifyRow && autoVerifyChk) {
      autoVerifyRow.classList.toggle('hidden', !puedeUsarMartillo);
      if (!puedeUsarMartillo) {
        autoVerifyChk.checked = false;
      } else if (!autoVerifyChk.dataset.touched) {
        autoVerifyChk.checked = true;
      }
    }
    if (submitNewBtn) {
      submitNewBtn.textContent = puedeUsarMartillo && autoVerifyChk?.checked
        ? 'Publicar Bien e Iniciar Subasta'
        : 'Enviar Bien a Verificación Oficial';
    }

    actualizarContadoresCuraduria();

    const socialHint = document.getElementById('socialComposerAuthHint');
    if (socialHint) {
      socialHint.textContent = autenticado
        ? `Publicando como ${state.usuarioActual.name} (${rol})`
        : 'Inicia sesión para publicar novedades y comentar.';
    }
  }

  function actualizarGuiaPersonalEnSala() {
    const autenticado = Boolean(state.authToken && state.usuarioActual);
    const tieneGarantia = Boolean(state.garantiaActiva && state.garantiaActiva.estado === 'RETENIDA');
    const reqDep = Math.round((state.precioBase || 45000) * 0.1);
    const sigMin = (state.precioActual || 45000) + state.incrementoMinimo;

    const stepAuth = document.getElementById('stepAuthItem');
    const stepGar = document.getElementById('stepGuaranteeItem');
    const stepGarTxt = document.getElementById('stepGuaranteeText');
    const stepNextMin = document.getElementById('stepNextMinText');

    if (stepAuth) {
      stepAuth.classList.toggle('is-done', autenticado);
      stepAuth.querySelector('.step-bullet').textContent = autenticado ? '✓' : '1';
    }
    if (stepGar) {
      stepGar.classList.toggle('is-done', tieneGarantia);
      stepGar.querySelector('.step-bullet').textContent = tieneGarantia ? '✓' : '2';
    }
    if (stepGarTxt) {
      stepGarTxt.textContent = tieneGarantia
        ? `Garantía activa y reservada por S/. ${formatearNumero(state.garantiaActiva.monto)}.`
        : `Reserva temporalmente S/. ${formatearNumero(reqDep)} (10% reembolsable si no ganas).`;
    }
    if (stepNextMin) {
      stepNextMin.textContent = `S/. ${formatearNumero(sigMin)}`;
    }

    const watchBtn = document.getElementById('btnToggleWatchCurrent');
    if (watchBtn) {
      const siguiendo = state.watchlist.has(state.subastaId);
      watchBtn.textContent = siguiendo ? 'Guardada en Mi Perfil' : 'Guardar';
    }
  }

  function actualizarCabeceraUsuario() {
    const autenticado = Boolean(state.authToken && state.usuarioActual);
    if (autenticado) {
      const u = state.usuarioActual;
      const nombre = u.name || u.nombre || 'Usuario';
      const rol = obtenerRolUsuario();

      elNavUserName.textContent = nombre;
      elNavUserRoleBadge.textContent = rol;
      elUserInitials.textContent = inicialesDeNombre(nombre);
      elAuthBtnLabel.textContent = 'Cambiar Cuenta';

      if (state.garantiaActiva && state.garantiaActiva.estado === 'RETENIDA') {
        elEscrowBadge.textContent = `Garantía: S/. ${formatearNumero(state.garantiaActiva.monto)} (RETENIDA)`;
      } else {
        elEscrowBadge.textContent = 'Ir a Mi Perfil y Ajustes';
      }
    } else {
      elNavUserName.textContent = 'Visitante';
      elNavUserRoleBadge.textContent = 'EXPLORANDO';
      elUserInitials.textContent = 'VS';
      elAuthBtnLabel.textContent = 'Ingresar / Crear Cuenta';
      elEscrowBadge.textContent = 'Ver mi perfil y actividad';
    }

    aplicarPermisosVisualesPorRol();
    actualizarGuiaPersonalEnSala();
    actualizarContextoAsistente();
  }

  document.getElementById('userProfileBadge')?.addEventListener('click', () => {
    cambiarVistaActiva('perfil');
  });

  elBtnLogoutUser?.addEventListener('click', () => {
    state.authToken = '';
    state.usuarioActual = null;
    state.garantiaActiva = null;
    localStorage.removeItem('livebid_token');
    localStorage.removeItem('livebid_user');
    if (state.ws) {
      try { state.ws.close(); } catch (_) {}
      state.ws = null;
    }
    actualizarCabeceraUsuario();
    renderizarVistaPerfil();
    mostrarToast('Has cerrado tu sesión.', 'success');
  });

  function guardarSesion(token, user) {
    state.authToken = token;
    state.usuarioActual = user;
    localStorage.setItem('livebid_token', token);
    localStorage.setItem('livebid_user', JSON.stringify(user));
    actualizarCabeceraUsuario();
    sincronizarGarantiaActivaBackend();
    conectarWebSocketSala();
    renderizarVistaPerfil();
  }

  // ---------------------------------------------------------------------------
  // 5. WATCHLIST (GUARDAR RECORDATORIOS EN PERFIL)
  // ---------------------------------------------------------------------------
  function alternarSeguimientoSubasta(id) {
    if (!id) return;
    if (state.watchlist.has(id)) {
      state.watchlist.delete(id);
      mostrarToast('Subasta retirada de tus guardados.', 'success');
    } else {
      state.watchlist.add(id);
      const sub = state.subastas.find((x) => x.id === id);
      registrarNotificacion(`Guardaste "${sub?.titulo || id}" en tus recordatorios.`, id);
      mostrarToast('Subasta guardada en Mi Perfil y Alertas.', 'success');
    }
    try {
      localStorage.setItem('livebid_watchlist', JSON.stringify([...state.watchlist]));
    } catch (_) {}
    renderizarCronograma();
    renderizarVitrinaCatalogo();
    actualizarGuiaPersonalEnSala();
    if (state.vistaActiva === 'perfil') renderizarVistaPerfil();
  }

  document.getElementById('btnToggleWatchCurrent')?.addEventListener('click', () => {
    alternarSeguimientoSubasta(state.subastaId);
  });

  // ---------------------------------------------------------------------------
  // 6. CRONOGRAMA Y CATÁLOGO DE BIENES (POSTGRESQL)
  // ---------------------------------------------------------------------------
  function svgPorCategoria(catRaw, size = 26) {
    const c = String(catRaw || '').toUpperCase();
    const attrs = `viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"`;
    if (c.includes('VEHIC') || c.includes('AUTO') || c.includes('4X4')) {
      return `<svg ${attrs}><path d="M5 17h14v-5l-2-5H7l-2 5v5Z"/><circle cx="7.5" cy="17.5" r="1.5"/><circle cx="16.5" cy="17.5" r="1.5"/><path d="M3 12h18"/></svg>`;
    }
    if (c.includes('RELOJ') || c.includes('JOYA') || c.includes('ORO')) {
      return `<svg ${attrs}><circle cx="12" cy="12" r="6"/><polyline points="12 9 12 12 14 13.5"/><path d="m16.51 17.35-.35 3.83a2 2 0 0 1-2 1.82H9.83a2 2 0 0 1-2-1.82l-.35-3.83m.01-10.7.35-3.83A2 2 0 0 1 9.83 1h4.35a2 2 0 0 1 2 1.82l.35 3.83"/></svg>`;
    }
    if (c.includes('ARTE') || c.includes('ANTIG') || c.includes('PINT')) {
      return `<svg ${attrs}><rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="8.5" cy="8.5" r="1.5"/><path d="m21 15-5-5L5 21"/></svg>`;
    }
    if (c.includes('INMUEB') || c.includes('CASA') || c.includes('PROP')) {
      return `<svg ${attrs}><path d="M3 21h18M5 21V7l7-4 7 4v14M9 9v.01M15 9v.01M9 13v.01M15 13v.01M10 21v-4h4v4"/></svg>`;
    }
    return `<svg ${attrs}><path d="M6 3h12l4 6-10 13L2 9Z"/><path d="M11 3 8 9l4 13 4-13-3-6"/><path d="M2 9h20"/></svg>`;
  }

  function formatearCategoriaHumana(catRaw) {
    if (!catRaw) return 'Lote Especial';
    return String(catRaw)
      .replace(/_/g, ' ')
      .toLowerCase()
      .replace(/\b\w/g, (l) => l.toUpperCase());
  }

  function formatearFechaCorta(iso) {
    if (!iso) return 'Horario continuo';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return 'Horario continuo';
    return d.toLocaleString('es-PE', { day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' });
  }

  async function irASalaDeBien(id) {
    state.subastaId = id;
    if (elAuctionSelector) elAuctionSelector.value = id;
    cambiarVistaActiva('sala');
    await sincronizarEstadoInicial();
  }

  function renderizarCronograma() {
    const grid = document.getElementById('scheduleGrid');
    if (!grid) return;
    grid.innerHTML = '';

    const q = state.scheduleQuery.trim().toLowerCase();
    const filtradas = state.subastas.filter((s) => {
      const estado = s.estado || 'ACTIVA';
      if (state.scheduleStatus === 'EN_VIVO' && (estado === 'CERRADA' || estado === 'PENDIENTE')) return false;
      if (state.scheduleStatus === 'CERRADAS' && estado !== 'CERRADA') return false;
      if (!q) return true;
      const texto = `${s.titulo || ''} ${s.descripcion || ''} ${s.detalles_lote?.categoria || ''} ${s.detalles_lote?.ubicacion || ''}`.toLowerCase();
      return texto.includes(q);
    });

    if (filtradas.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'card';
      empty.textContent = 'No se encontraron subastas con ese criterio en el cronograma.';
      grid.appendChild(empty);
      return;
    }

    filtradas.forEach((s) => {
      const det = s.detalles_lote || {};
      const imgUrl = Array.isArray(det.imagenes_urls) && det.imagenes_urls.length > 0 ? det.imagenes_urls[0] : '';
      const estado = s.estado || 'ACTIVA';
      const precio = s.precio_actual ?? s.precio_base ?? 0;
      const siguiendo = state.watchlist.has(s.id);

      const card = document.createElement('article');
      card.className = 'schedule-card';

      const timeBanner = document.createElement('div');
      timeBanner.className = 'schedule-time-banner';
      const estadoSpan = document.createElement('span');
      if (estado === 'CERRADA') {
        estadoSpan.className = 'card-state-pill closed';
        estadoSpan.textContent = 'Finalizada';
      } else if (estado === 'PENDIENTE') {
        estadoSpan.className = 'card-state-pill pending';
        estadoSpan.textContent = 'En Verificación';
      } else {
        estadoSpan.className = 'card-state-pill live';
        estadoSpan.textContent = 'En Vivo';
      }
      const cierreSpan = document.createElement('span');
      cierreSpan.textContent = `Cierre: ${formatearFechaCorta(s.cierre)}`;
      timeBanner.append(estadoSpan, cierreSpan);
      card.appendChild(timeBanner);

      if (imgUrl) {
        const img = document.createElement('img');
        img.src = imgUrl;
        img.alt = s.titulo || 'Bien programado';
        img.loading = 'lazy';
        card.appendChild(img);
      }

      const body = document.createElement('div');
      body.className = 'schedule-meta-list';
      const h3 = document.createElement('h3');
      h3.textContent = s.titulo;
      const loc = document.createElement('span');
      loc.textContent = `${formatearCategoriaHumana(det.categoria)} • ${det.ubicacion || 'Exhibición Lima'}`;
      const pr = document.createElement('strong');
      pr.style.color = 'var(--accent-gold)';
      pr.textContent = `${estado === 'CERRADA' ? 'Adjudicado en' : 'Oferta actual'}: S/. ${formatearNumero(precio)}`;
      body.append(h3, loc, pr);

      const footer = document.createElement('div');
      footer.className = 'schedule-card-footer';

      const watchBtn = document.createElement('button');
      watchBtn.type = 'button';
      watchBtn.className = `btn-watch-item${siguiendo ? ' is-watched' : ''}`;
      watchBtn.textContent = siguiendo ? 'Guardado' : 'Recordar';
      watchBtn.addEventListener('click', () => alternarSeguimientoSubasta(s.id));

      const enterBtn = document.createElement('button');
      enterBtn.type = 'button';
      enterBtn.className = 'btn-enter-lot';
      enterBtn.textContent = estado === 'CERRADA' ? 'Ver Resultado' : (estado === 'PENDIENTE' ? 'Ver Ficha en Revisión' : 'Entrar a Sala');
      enterBtn.addEventListener('click', () => irASalaDeBien(s.id));

      footer.append(watchBtn, enterBtn);
      card.append(body, footer);
      grid.appendChild(card);
    });
  }

  document.getElementById('scheduleSearchInput')?.addEventListener('input', (e) => {
    state.scheduleQuery = e.target.value;
    renderizarCronograma();
  });

  document.getElementById('scheduleStatusSelect')?.addEventListener('change', (e) => {
    state.scheduleStatus = e.target.value;
    renderizarCronograma();
  });

  function coincideFiltroCategoria(subasta, filtro) {
    if (!filtro || filtro === 'TODOS') return true;
    const texto = `${subasta?.detalles_lote?.categoria || ''} ${subasta?.titulo || ''}`.toUpperCase();
    switch (filtro) {
      case 'VEHICULOS': return /VEHIC|AUTO|4X4|HILUX|PORSCHE/.test(texto);
      case 'JOYAS': return /RELOJ|JOYA|ROLEX|PATEK|ORO/.test(texto);
      case 'ARTE': return /ARTE|COLECC|ANTIG|VALOR/.test(texto);
      case 'INMUEBLES': return /INMUEB|PENTHOUSE|CASA|TERRENO/.test(texto);
      default: return true;
    }
  }

  function renderizarVitrinaCatalogo() {
    const grid = document.getElementById('catalogGrid');
    const countBadge = document.getElementById('catalogCountBadge');
    if (countBadge) countBadge.textContent = String(state.subastas.length);
    if (!grid) return;

    const filtradas = state.subastas.filter((s) => coincideFiltroCategoria(s, state.filtroCategoria));
    grid.innerHTML = '';

    if (filtradas.length === 0) {
      const empty = document.createElement('article');
      empty.className = 'catalog-card';
      const h = document.createElement('header');
      const h3 = document.createElement('h3');
      h3.textContent = 'Sin bienes en esta categoría';
      h.appendChild(h3);
      empty.appendChild(h);
      grid.appendChild(empty);
      return;
    }

    filtradas.forEach((s) => {
      const det = s.detalles_lote || {};
      const imgUrl = Array.isArray(det.imagenes_urls) && det.imagenes_urls.length > 0 ? det.imagenes_urls[0] : '';
      const estado = s.estado || 'ACTIVA';
      const precio = s.precio_actual ?? s.precio_base ?? 0;

      const card = document.createElement('article');
      card.className = `catalog-card${s.id === state.subastaId ? ' is-selected' : ''}`;

      if (imgUrl) {
        const img = document.createElement('img');
        img.className = 'catalog-card-img';
        img.src = imgUrl;
        img.alt = s.titulo || 'Bien en catálogo';
        img.loading = 'lazy';
        card.appendChild(img);
      } else {
        const media = document.createElement('div');
        media.className = 'media';
        media.setAttribute('aria-hidden', 'true');
        const em = document.createElement('span');
        em.className = 'media-emoji';
        em.innerHTML = svgPorCategoria(det.categoria || s.titulo, 32);
        const cap = document.createElement('span');
        cap.className = 'media-caption';
        cap.textContent = det.ubicacion || 'Sala Oficial';
        media.append(em, cap);
        card.appendChild(media);
      }

      const header = document.createElement('header');
      const badges = document.createElement('div');
      badges.className = 'card-badges-row';
      const cat = document.createElement('span');
      cat.className = 'card-cat-tag';
      cat.textContent = formatearCategoriaHumana(det.categoria);
      const pill = document.createElement('span');
      if (estado === 'CERRADA') {
        pill.className = 'card-state-pill closed';
        pill.textContent = 'Finalizada';
      } else if (estado === 'PENDIENTE') {
        pill.className = 'card-state-pill pending';
        pill.textContent = 'En verificación';
      } else {
        pill.className = 'card-state-pill live';
        pill.textContent = 'En vivo';
      }
      badges.append(cat, pill);
      const h3 = document.createElement('h3');
      h3.textContent = s.titulo;
      header.append(badges, h3);

      const details = document.createElement('div');
      details.className = 'catalog-card-details';
      const desc = document.createElement('p');
      desc.textContent = (s.descripcion || 'Bien verificado para subasta.').slice(0, 95);
      const priceRow = document.createElement('div');
      priceRow.className = 'catalog-card-price-row';
      const lbl = document.createElement('span');
      lbl.textContent = 'Precio actual';
      const val = document.createElement('strong');
      val.className = 'catalog-card-price-val';
      val.textContent = `S/. ${formatearNumero(precio)}`;
      priceRow.append(lbl, val);
      details.append(desc, priceRow);

      const footer = document.createElement('footer');
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'btn-enter-lot';
      btn.textContent = 'Participar en Sala';
      btn.addEventListener('click', () => irASalaDeBien(s.id));
      footer.appendChild(btn);

      card.append(header, details, footer);
      grid.appendChild(card);
    });
  }

  document.querySelectorAll('[data-cat-filter]').forEach((chip) => {
    chip.addEventListener('click', () => {
      document.querySelectorAll('[data-cat-filter]').forEach((c) => c.classList.remove('active'));
      chip.classList.add('active');
      state.filtroCategoria = chip.getAttribute('data-cat-filter') || 'TODOS';
      renderizarVitrinaCatalogo();
    });
  });

  async function cargarCatalogoSubastas() {
    try {
      const res = await fetch('/api/v1/subastas');
      if (!res.ok) return;
      const lista = await res.json();
      if (!Array.isArray(lista) || lista.length === 0) return;

      state.subastas = lista;
      if (!lista.some((s) => s.id === state.subastaId)) {
        state.subastaId = lista[0].id;
      }

      elAuctionSelector.innerHTML = '';
      const socialAuctionSelect = document.getElementById('socialPostAuctionSelect');
      if (socialAuctionSelect) {
        socialAuctionSelect.innerHTML = '<option value="">Sin vínculo a lote</option>';
      }

      lista.forEach((s) => {
        const opt = document.createElement('option');
        opt.value = s.id;
        opt.textContent = `${s.titulo.slice(0, 34)} (${s.estado === 'CERRADA' ? 'Cerrada' : 'En vivo'})`;
        if (s.id === state.subastaId) opt.selected = true;
        elAuctionSelector.appendChild(opt);

        if (socialAuctionSelect) {
          const sOpt = document.createElement('option');
          sOpt.value = s.id;
          sOpt.textContent = s.titulo.slice(0, 40);
          socialAuctionSelect.appendChild(sOpt);
        }
      });

      renderizarCronograma();
      renderizarVitrinaCatalogo();
    } catch (_) {}
  }

  elAuctionSelector.addEventListener('change', async (e) => {
    await irASalaDeBien(e.target.value);
  });

  // ---------------------------------------------------------------------------
  // 7. SALA EN VIVO, WEBSOCKET Y OFERTAS CON PALETAS ANÓNIMAS
  // ---------------------------------------------------------------------------
  function conectarWebSocketSala() {
    if (!state.authToken || !state.subastaId) return;
    if (state.ws && state.wsSubastaId === state.subastaId && state.ws.readyState <= WebSocket.OPEN) return;
    if (state.ws) {
      try { state.ws.close(); } catch (_) {}
      state.ws = null;
    }
    const wsProto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const wsUrl = `${wsProto}//${window.location.host}/ws/subastas/${encodeURIComponent(state.subastaId)}?token=${encodeURIComponent(state.authToken)}`;
    try {
      const ws = new WebSocket(wsUrl);
      state.ws = ws;
      state.wsSubastaId = state.subastaId;
      ws.addEventListener('message', (msgEvent) => {
        try {
          const ev = JSON.parse(msgEvent.data);
          if (ev.type === 'bid.accepted' && ev.auction_id === state.subastaId) {
            if (ev.bid_id && state.seenBidIds.has(ev.bid_id)) return;
            if (ev.bid_id) state.seenBidIds.add(ev.bid_id);
            state.precioActual = Number(ev.amount);
            state.postorLiderId = ev.bidder_id;
            state.totalPujas++;
            const esMia = state.usuarioActual?.id === ev.bidder_id;
            if (!esMia && state.misSubastasOfertadas.has(ev.auction_id)) {
              registrarNotificacion(
                `Superaron tu oferta en "${state.subastaActual?.titulo || ev.auction_id}" (Nueva oferta: S/. ${formatearNumero(state.precioActual)}).`,
                ev.auction_id
              );
            }
            const etiqueta = esMia ? 'Tu oferta' : obtenerPaletaAnonima(ev.bidder_id);
            actualizarPreciosUI();
            if (ev.extended) dispararReglaAntiSniping();
            agregarPujaAlTimeline(Number(ev.amount), etiqueta);
            renderizarCronograma();
            renderizarVitrinaCatalogo();
          } else if (ev.type === 'auction.closed' && ev.auction_id === state.subastaId) {
            if (ev.winner_id) {
              state.postorLiderId = ev.winner_id;
              state.precioActual = Number(ev.amount || state.precioActual);
            }
            if (state.watchlist.has(ev.auction_id) || state.misSubastasOfertadas.has(ev.auction_id)) {
              registrarNotificacion(
                `Finalizó "${state.subastaActual?.titulo || ev.auction_id}" en S/. ${formatearNumero(state.precioActual)}.`,
                ev.auction_id
              );
            }
            finalizarSubastaPorTiempo();
          } else if (ev.type === 'room.social' && ev.auction_id === state.subastaId) {
            if (ev.id && state.seenRoomMsgIds.has(ev.id)) return;
            if (ev.id) state.seenRoomMsgIds.add(ev.id);
            if (ev.kind === 'REACTION') {
              lanzarReaccionFlotante(ev.text);
            } else {
              agregarMensajeChatSalaUI(ev.author_label || 'Sala', ev.text);
            }
          }
        } catch (_) {}
      });
    } catch (_) {}
  }

  async function sincronizarEstadoInicial() {
    state.seenBidIds.clear();
    try {
      const res = await fetch(`/api/v1/subastas/${state.subastaId}`);
      if (res.ok) {
        const data = await res.json();
        state.subastaActual = data;
        renderizarSubastaCompleta(data);
      }
      const histRes = await fetch(`/api/v1/subastas/${state.subastaId}/pujas?page=1&per_page=40`);
      if (histRes.ok) {
        const hist = await histRes.json();
        const items = Array.isArray(hist.items) ? hist.items : [];
        state.totalPujas = hist.total ?? items.length;
        renderizarHistorialAnonimo(items, state.precioBase);
        actualizarPreciosUI();
      }
    } catch (_) {
      actualizarPreciosUI();
    }
    await sincronizarGarantiaActivaBackend();
    await cargarMensajesSala();
    conectarWebSocketSala();
    actualizarGuiaPersonalEnSala();
    actualizarContextoAsistente();
  }

  async function cargarMensajesSala() {
    state.seenRoomMsgIds.clear();
    const box = document.getElementById('roomLiveChatList');
    if (!box) return;
    try {
      const res = await fetch(`/api/v1/subastas/${encodeURIComponent(state.subastaId)}/mensajes`);
      if (!res.ok) return;
      const msgs = await res.json();
      box.innerHTML = '';
      if (!Array.isArray(msgs) || msgs.length === 0) {
        const empty = document.createElement('p');
        empty.className = 'room-chat-empty';
        empty.textContent = 'Saluda o comenta el lote en tiempo real con la sala.';
        box.appendChild(empty);
        return;
      }
      msgs.forEach((m) => {
        if (m.id) state.seenRoomMsgIds.add(m.id);
        agregarMensajeChatSalaUI(m.autor_etiqueta, m.mensaje);
      });
    } catch (_) {}
  }

  function agregarMensajeChatSalaUI(autor, texto) {
    const box = document.getElementById('roomLiveChatList');
    if (!box) return;
    box.querySelector('.room-chat-empty')?.remove();
    const line = document.createElement('div');
    line.className = 'room-chat-line';
    const st = document.createElement('strong');
    st.textContent = `${autor}: `;
    line.append(st, document.createTextNode(texto));
    box.appendChild(line);
    box.scrollTop = box.scrollHeight;
  }

  function lanzarReaccionFlotante(emoji) {
    const stage = document.getElementById('liveReactionStage');
    if (!stage) return;
    const node = document.createElement('span');
    node.className = 'floating-reaction-emoji';
    node.textContent = emoji;
    node.style.left = `${18 + Math.floor(Math.random() * 64)}%`;
    stage.appendChild(node);
    setTimeout(() => node.remove(), 2200);
  }

  document.querySelectorAll('[data-room-reaction]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const emoji = btn.getAttribute('data-room-reaction');
      lanzarReaccionFlotante(emoji);
      if (!state.authToken) return;
      try {
        const r = await fetch(`/api/v1/subastas/${encodeURIComponent(state.subastaId)}/mensajes`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
          body: JSON.stringify({ tipo: 'REACTION', mensaje: emoji })
        });
        const d = await r.json().catch(() => ({}));
        if (d.id) state.seenRoomMsgIds.add(d.id);
      } catch (_) {}
    });
  });

  document.getElementById('roomLiveChatForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!state.authToken) {
      mostrarToast('Inicia sesión para participar en el chat en vivo de la sala.', 'error');
      cambiarTabAuth('login', false);
      authDialog.showModal();
      return;
    }
    const input = document.getElementById('roomLiveChatInput');
    const txt = input.value.trim();
    if (!txt) return;

    const r = await fetch(`/api/v1/subastas/${encodeURIComponent(state.subastaId)}/mensajes`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
      body: JSON.stringify({ tipo: 'CHAT', mensaje: txt })
    });
    const d = await r.json().catch(() => ({}));
    if (r.ok) {
      input.value = '';
      if (d.id && !state.seenRoomMsgIds.has(d.id)) {
        state.seenRoomMsgIds.add(d.id);
        agregarMensajeChatSalaUI(d.autor_etiqueta || 'Tu paleta', d.mensaje || txt);
      }
    }
  });

  function renderizarHistorialAnonimo(items, precioBase) {
    const timeline = document.getElementById('bidsTimeline');
    if (!timeline) return;
    timeline.innerHTML = '';

    if (!Array.isArray(items) || items.length === 0) {
      timeline.innerHTML = `
        <div class="bid-item winner-bid">
          <div class="bid-correlative">#0</div>
          <div class="bid-details">
            <div class="bid-row-top">
              <span class="bid-amount">S/. ${formatearNumero(precioBase)}</span>
              <span class="bid-time">Apertura</span>
            </div>
            <div class="bid-row-bottom">
              <span>Precio Base de Salida</span>
              <span class="audit-tag">Abierto</span>
            </div>
          </div>
        </div>
      `;
      return;
    }

    items.forEach((b, idx) => {
      if (b.id) state.seenBidIds.add(b.id);
      const esMio = state.usuarioActual?.id && b.postor_id === state.usuarioActual.id;
      const etiqueta = esMio ? 'Tu oferta' : obtenerPaletaAnonima(b.postor_id || idx);
      const correlativo = Math.max(1, (state.totalPujas || items.length) - idx);
      const row = document.createElement('div');
      row.className = `bid-item${idx === 0 ? ' winner-bid' : ''}`;
      row.innerHTML = `
        <div class="bid-correlative">#${correlativo}</div>
        <div class="bid-details">
          <div class="bid-row-top">
            <span class="bid-amount">S/. ${formatearNumero(b.monto)}</span>
            <span class="bid-time">${b.recibida_en ? new Date(b.recibida_en).toLocaleTimeString('es-PE', { hour: '2-digit', minute: '2-digit' }) : 'En sala'}</span>
          </div>
          <div class="bid-row-bottom">
            <span>${escaparHTML(etiqueta)}</span>
            <span class="audit-tag">✓ Registrada</span>
          </div>
        </div>
      `;
      timeline.appendChild(row);
    });
  }

  function renderizarSubastaCompleta(data) {
    state.precioBase = data.precio_base ?? 45000;
    state.precioActual = data.precio_actual ?? state.precioBase;
    state.postorLiderId = data.postor_lider_id || 'NINGUNO';

    const estado = data.estado || 'ACTIVA';
    const phaseTag = document.getElementById('auctionPhaseTag');
    if (estado === 'CERRADA') {
      state.activa = false;
      state.tiempoSegundos = 0;
      elTopAuctionStateLabel.textContent = 'SALA CERRADA';
      if (phaseTag) phaseTag.textContent = 'ESTRADO CERRADO • LOTE ADJUDICADO';
    } else if (estado === 'PENDIENTE') {
      state.activa = false;
      state.tiempoSegundos = 0;
      elTopAuctionStateLabel.textContent = 'EN VERIFICACIÓN';
      if (phaseTag) phaseTag.textContent = 'EN CURADURÍA • PENDIENTE DE VERIFICACIÓN OFICIAL';
    } else if (estado === 'EN_CONTEO') {
      state.activa = true;
      if (state.tiempoSegundos > 15 || state.tiempoSegundos <= 0) state.tiempoSegundos = 15;
      elTopAuctionStateLabel.textContent = 'ÚLTIMOS LLAMADOS';
      if (phaseTag) phaseTag.textContent = 'ÚLTIMOS LLAMADOS • ¡A LA UNA, A LAS DOS!';
    } else {
      state.activa = true;
      if (data.cierre) {
        const diffSec = Math.floor((new Date(data.cierre).getTime() - Date.now()) / 1000);
        state.tiempoSegundos = diffSec > 0 ? Math.min(diffSec, 5999) : 120;
      } else {
        state.tiempoSegundos = 120;
      }
      elTopAuctionStateLabel.textContent = 'SALA EN VIVO';
      if (phaseTag) phaseTag.textContent = 'ESTRADO ABIERTO • PUJAS EN VIVO';
    }

    document.getElementById('lotIdTag').textContent = `LOTE OFICIAL #${data.id}`;
    document.getElementById('lotTitle').textContent = data.titulo || 'Bien en Subasta';
    document.getElementById('lotDescription').textContent = data.descripcion || 'Bien verificado para subasta en tiempo real.';

    const det = data.detalles_lote || {};
    document.getElementById('lotCategoryBadge').textContent = formatearCategoriaHumana(det.categoria || 'Catálogo').toUpperCase();
    document.getElementById('lotLocationBadge').textContent = det.ubicacion || 'LIMA - PERÚ';
    document.getElementById('lotInspectorBadge').textContent = det.inspeccionado_por ? det.inspeccionado_por : 'BIEN VERIFICADO';
    document.getElementById('defaultLotEmoji').innerHTML = svgPorCategoria(det.categoria || data.titulo, 48);

    const mainImg = document.getElementById('mainLotImage');
    const iconStage = document.getElementById('defaultLotIconStage');
    const thumbsBar = document.getElementById('lotGalleryThumbs');
    const urls = Array.isArray(det.imagenes_urls) ? det.imagenes_urls.filter(Boolean) : [];
    const imgUrl = urls.length > 0 ? urls[0] : '';
    if (imgUrl) {
      mainImg.src = imgUrl;
      mainImg.classList.remove('hidden');
      iconStage.classList.add('hidden');
    } else {
      mainImg.classList.add('hidden');
      iconStage.classList.remove('hidden');
    }

    if (thumbsBar) {
      thumbsBar.innerHTML = '';
      if (urls.length > 1) {
        thumbsBar.classList.remove('hidden');
        urls.forEach((u, idx) => {
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.className = `thumb-chip thumb-chip-btn${idx === 0 ? ' is-active' : ''}`;
          btn.setAttribute('aria-label', `Ver fotografía ${idx + 1} del bien`);
          const im = document.createElement('img');
          im.src = u;
          im.alt = '';
          btn.appendChild(im);
          btn.addEventListener('click', () => {
            mainImg.src = u;
            thumbsBar.querySelectorAll('.thumb-chip').forEach((c) => c.classList.remove('is-active'));
            btn.classList.add('is-active');
          });
          thumbsBar.appendChild(btn);
        });
      } else {
        thumbsBar.classList.add('hidden');
      }
    }

    const certWrap = document.getElementById('lotCertLinkWrap');
    if (certWrap) {
      certWrap.innerHTML = '';
      if (det.certificado_peritaje_url && /^https?:\/\//i.test(det.certificado_peritaje_url)) {
        const a = document.createElement('a');
        a.href = det.certificado_peritaje_url;
        a.target = '_blank';
        a.rel = 'noopener noreferrer';
        a.style.color = 'inherit';
        a.style.textDecoration = 'underline';
        a.textContent = estado === 'PENDIENTE' ? 'Revisar Certificado Adjunto' : '✓ Tasación Verificada (Ver Documento)';
        certWrap.appendChild(a);
      } else {
        certWrap.textContent = estado === 'PENDIENTE'
          ? 'EN REVISIÓN DE CURADURÍA OFICIAL'
          : 'TASACIÓN Y AUTENTICIDAD VERIFICADAS';
      }
    }

    state.lotEditGallery = [...urls].slice(0, 5);
    actualizarContadoresCuraduria();

    const specsGrid = document.getElementById('lotSpecsGrid');
    if (specsGrid) {
      const extraSpecs = det.especificaciones || {};
      const extraCar = extraSpecs.caracteristica
        ? `<div class="spec-box"><span class="spec-label">CARACTERÍSTICA</span><span class="spec-value">${escaparHTML(extraSpecs.caracteristica)}</span></div>`
        : '';
      const extraDoc = extraSpecs.documentacion
        ? `<div class="spec-box"><span class="spec-label">DOCUMENTACIÓN</span><span class="spec-value">${escaparHTML(extraSpecs.documentacion)}</span></div>`
        : '';
      specsGrid.innerHTML = `
        <div class="spec-box">
          <span class="spec-label">PRECIO DE APERTURA</span>
          <span class="spec-value highlight">S/. ${formatearNumero(state.precioBase)}</span>
        </div>
        <div class="spec-box">
          <span class="spec-label">VALOR DE RESERVA</span>
          <span class="spec-value">S/. ${formatearNumero(det.precio_reserva || state.precioBase)}</span>
        </div>
        <div class="spec-box">
          <span class="spec-label">EXHIBICIÓN</span>
          <span class="spec-value">${escaparHTML(det.ubicacion || 'Sala Lima')}</span>
        </div>
        <div class="spec-box">
          <span class="spec-label">VERIFICACIÓN</span>
          <span class="spec-value">${escaparHTML(det.inspeccionado_por || 'Especialista LiveBid')}</span>
        </div>
        ${extraCar}
        ${extraDoc}
      `;
    }

    const enc = data.encargado || {};
    document.getElementById('encargadoNombre').textContent = enc.nombre || 'Dr. Carlos Mendoza Ríos';
    document.getElementById('encargadoCargo').textContent = enc.cargo || 'Martillero Público Oficial';
    document.getElementById('encargadoLicencia').textContent = enc.licencia ? `Lic. ${enc.licencia}` : 'Acreditado';
    document.getElementById('encargadoContacto').textContent = enc.contacto || '';
    document.getElementById('encargadoExperiencia').textContent = enc.experiencia || '';

    const editIdLbl = document.getElementById('lotEditCurrentIdLabel');
    if (editIdLbl) editIdLbl.textContent = `#${data.id}`;
    const detTituloEl = document.getElementById('detTitulo');
    if (detTituloEl) detTituloEl.value = data.titulo || '';
    const detDescEl = document.getElementById('detDescripcion');
    if (detDescEl) detDescEl.value = data.descripcion || '';
    const detPrecioEl = document.getElementById('detPrecioBase');
    if (detPrecioEl) {
      detPrecioEl.value = state.precioBase;
      const tienePujas = Boolean(data.postor_lider_id && data.postor_lider_id !== 'NINGUNO');
      detPrecioEl.readOnly = tienePujas;
      detPrecioEl.title = tienePujas
        ? 'El precio base no se modifica una vez que ya existen ofertas registradas.'
        : 'Precio inicial de salida del bien.';
    }

    const catSelect = document.getElementById('detCategoria');
    if (catSelect) {
      const catVal = det.categoria || 'VEHICULOS_COLECCION';
      if (![...catSelect.options].some((o) => o.value === catVal)) {
        const dynOpt = document.createElement('option');
        dynOpt.value = catVal;
        dynOpt.textContent = formatearCategoriaHumana(catVal);
        catSelect.appendChild(dynOpt);
      }
      catSelect.value = catVal;
    }
    document.getElementById('detUbicacion').value = det.ubicacion || 'San Isidro, Lima';
    document.getElementById('detReserva').value = det.precio_reserva || state.precioBase;
    document.getElementById('detInspector').value = det.inspeccionado_por || 'Ing. Roberto Salazar';
    document.getElementById('detCertUrl').value = det.certificado_peritaje_url || '';
    if (document.getElementById('detSpecMotor')) {
      document.getElementById('detSpecMotor').value = det.especificaciones?.caracteristica || '';
    }
    if (document.getElementById('detSpecKm')) {
      document.getElementById('detSpecKm').value = det.especificaciones?.documentacion || '';
    }

    document.getElementById('encNombre').value = enc.nombre || 'Dr. Carlos Mendoza Ríos';
    document.getElementById('encMartilleroId').value = enc.martillero_id || 'MART-01';
    document.getElementById('encCargo').value = enc.cargo || 'Martillero Público Oficial';
    document.getElementById('encLicencia').value = enc.licencia || 'REG-SUNARP-2026-0412';
    document.getElementById('encContacto').value = enc.contacto || 'cmendoza@livebid.pe';
    document.getElementById('encExperiencia').value = enc.experiencia || '';

    renderizarRelojInstantaneo();
    actualizarPreciosUI();
  }

  function renderizarRelojInstantaneo() {
    const m = Math.floor(Math.max(0, state.tiempoSegundos) / 60);
    const s = Math.max(0, state.tiempoSegundos) % 60;
    document.getElementById('minutes').textContent = String(m).padStart(2, '0');
    document.getElementById('seconds').textContent = String(s).padStart(2, '0');
  }

  state.timerInterval = setInterval(() => {
    if (!state.activa) return;
    if (state.tiempoSegundos > 0) {
      state.tiempoSegundos--;
      renderizarRelojInstantaneo();
      if (state.tiempoSegundos <= 300 && state.watchlist.has(state.subastaId) && !state.alertasCierreEnviadas.has(state.subastaId)) {
        state.alertasCierreEnviadas.add(state.subastaId);
        registrarNotificacion(
          `Tu subasta guardada "${state.subastaActual?.titulo || state.subastaId}" está en sus últimos minutos.`,
          state.subastaId
        );
      }
    } else {
      finalizarSubastaPorTiempo();
    }
  }, 1000);

  function dispararReglaAntiSniping() {
    if (state.tiempoSegundos <= 15) {
      state.tiempoSegundos += 30;
      renderizarRelojInstantaneo();
      const banner = document.getElementById('antiSnipingBanner');
      banner?.classList.remove('hidden');
      setTimeout(() => banner?.classList.add('hidden'), 5000);
    }
  }

  function finalizarSubastaPorTiempo() {
    state.activa = false;
    document.getElementById('minutes').textContent = '00';
    document.getElementById('seconds').textContent = '00';
    document.getElementById('auctionPhaseTag').textContent = 'ESTRADO CERRADO • LOTE ADJUDICADO';
    elTopAuctionStateLabel.textContent = 'SALA CERRADA';
  }

  function actualizarPreciosUI() {
    document.getElementById('currentPriceValue').textContent = formatearNumero(state.precioActual);
    document.getElementById('currentLeaderName').textContent = textoLiderCentradoEnUsuario();
    document.getElementById('totalBidsCount').textContent = `${state.totalPujas} oferta${state.totalPujas === 1 ? '' : 's'}`;

    const bidInput = document.getElementById('bidInput');
    const sigMin = state.precioActual + state.incrementoMinimo;
    if (bidInput) {
      bidInput.min = sigMin;
      bidInput.value = sigMin;
    }
    actualizarGuiaPersonalEnSala();
    actualizarContextoAsistente();
  }

  document.querySelectorAll('.btn-quick').forEach((btn) => {
    btn.addEventListener('click', () => {
      const inc = Number(btn.getAttribute('data-add'));
      const bidInput = document.getElementById('bidInput');
      if (bidInput) {
        bidInput.value = state.precioActual + inc;
        bidInput.focus();
      }
    });
  });

  document.getElementById('btnEmitirPuja')?.addEventListener('click', async () => {
    if (!state.authToken || !state.usuarioActual) {
      mostrarToast('Inicia sesión para confirmar tu oferta en sala.', 'error');
      cambiarTabAuth('login', false);
      authDialog.showModal();
      return;
    }

    const bidInput = document.getElementById('bidInput');
    const monto = Number(bidInput.value);
    if (monto < state.precioActual + state.incrementoMinimo) {
      mostrarToast(`Tu oferta mínima actual es S/. ${formatearNumero(state.precioActual + state.incrementoMinimo)}.`, 'error');
      return;
    }

    if (state.usuarioActual.id && state.usuarioActual.id === state.postorLiderId) {
      mostrarToast('Ya tienes la oferta más alta en este momento.', 'error');
      return;
    }

    const btn = document.getElementById('btnEmitirPuja');
    btn.disabled = true;
    try {
      const res = await fetch(`/api/v1/subastas/${state.subastaId}/pujas`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'Idempotency-Key': `idem-${state.subastaId}-${state.usuarioActual.id}-${monto}-${Date.now()}`,
          Authorization: `Bearer ${state.authToken}`
        },
        body: JSON.stringify({ monto })
      });
      const data = await res.json().catch(() => ({}));
      if (res.ok) {
        if (data.puja_id) state.seenBidIds.add(data.puja_id);
        state.misSubastasOfertadas.add(state.subastaId);
        state.precioActual = monto;
        state.postorLiderId = state.usuarioActual.id;
        state.totalPujas++;
        actualizarPreciosUI();
        dispararReglaAntiSniping();
        agregarPujaAlTimeline(monto, 'Tu oferta');
        mostrarToast(`✓ ¡Tu oferta de S/. ${formatearNumero(monto)} lidera la sala!`, 'success');
      } else if (res.status === 409 && String(data.error || '').toLowerCase().includes('guarantee')) {
        mostrarToast('Primero activa tu garantía reembolsable para ofertar en este bien.', 'error');
        abrirModalStripe();
      } else {
        mostrarToast(`No se pudo registrar la oferta: ${data.error || res.statusText}`, 'error');
      }
    } catch (_) {
      mostrarToast('Error de conexión al enviar tu oferta.', 'error');
    } finally {
      btn.disabled = false;
    }
  });

  function agregarPujaAlTimeline(monto, etiqueta) {
    const timeline = document.getElementById('bidsTimeline');
    if (!timeline) return;
    const item = document.createElement('div');
    item.className = 'bid-item winner-bid';
    item.innerHTML = `
      <div class="bid-correlative">#${state.totalPujas}</div>
      <div class="bid-details">
        <div class="bid-row-top">
          <span class="bid-amount">S/. ${formatearNumero(monto)}</span>
          <span class="bid-time">Ahora</span>
        </div>
        <div class="bid-row-bottom">
          <span>${escaparHTML(etiqueta)}</span>
          <span class="audit-tag">✓ Registrada</span>
        </div>
      </div>
    `;
    timeline.querySelector('.winner-bid')?.classList.remove('winner-bid');
    timeline.insertBefore(item, timeline.firstChild);
  }

  document.getElementById('btnActivarSubasta')?.addEventListener('click', async () => {
    await fetch(`/api/v1/subastas/${state.subastaId}/activar`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${state.authToken}` }
    });
    await cargarCatalogoSubastas();
    await sincronizarEstadoInicial();
  });

  document.getElementById('btnMartilloConteo')?.addEventListener('click', async () => {
    await fetch(`/api/v1/subastas/${state.subastaId}/conteo`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${state.authToken}` }
    });
    if (state.tiempoSegundos > 15) state.tiempoSegundos = 15;
    await cargarCatalogoSubastas();
    await sincronizarEstadoInicial();
  });

  document.getElementById('btnAdjudicar')?.addEventListener('click', async () => {
    await fetch(`/api/v1/subastas/${state.subastaId}/cerrar`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${state.authToken}` }
    });
    finalizarSubastaPorTiempo();
    await cargarCatalogoSubastas();
    await sincronizarEstadoInicial();
  });

  // ---------------------------------------------------------------------------
  // 8. SOCIAL FEED EN POSTGRESQL (/api/v1/social/posts)
  // ---------------------------------------------------------------------------
  async function cargarSocialFeed() {
    try {
      const res = await fetch('/api/v1/social/posts');
      if (!res.ok) return;
      const posts = await res.json();
      if (Array.isArray(posts)) {
        state.socialPosts = posts;
        renderizarSocialFeed();
      }
    } catch (_) {}
  }

  function renderizarSocialFeed() {
    const list = document.getElementById('socialFeedList');
    if (!list) return;
    list.innerHTML = '';

    if (state.socialPosts.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'card';
      empty.textContent = 'Sé el primero en compartir una publicación con la comunidad.';
      list.appendChild(empty);
      return;
    }

    state.socialPosts.forEach((p) => {
      const card = document.createElement('article');
      card.className = 'social-post-card';

      const header = document.createElement('div');
      header.className = 'social-post-header';

      const authorWrap = document.createElement('div');
      authorWrap.className = 'social-author-wrap';
      const avatar = document.createElement('div');
      avatar.className = 'user-avatar';
      avatar.textContent = inicialesDeNombre(p.autor_nombre || 'AU');
      const authorMeta = document.createElement('div');
      const nameBtn = document.createElement('button');
      nameBtn.type = 'button';
      nameBtn.className = 'btn-seller-link';
      nameBtn.textContent = p.autor_nombre || 'Participante';
      nameBtn.title = 'Ver vitrina pública y reputación';
      nameBtn.addEventListener('click', () => abrirVitrinaVendedor(p.autor_id || 'usr_admin_root'));
      const subEl = document.createElement('div');
      subEl.style.fontSize = '0.72rem';
      subEl.style.color = 'var(--text-muted)';
      subEl.textContent = `${p.autor_rol || 'COMUNIDAD'} • ${formatearFechaCorta(p.created_at)}`;
      authorMeta.append(nameBtn, subEl);
      authorWrap.append(avatar, authorMeta);

      const tagPill = document.createElement('span');
      tagPill.className = 'tier-pill';
      tagPill.textContent = p.etiqueta || 'COMUNIDAD';
      header.append(authorWrap, tagPill);

      const content = document.createElement('p');
      content.className = 'social-post-content';
      content.textContent = p.contenido;

      card.append(header, content);

      if (p.imagen_url) {
        const img = document.createElement('img');
        img.className = 'social-post-img';
        img.src = p.imagen_url;
        img.alt = 'Imagen compartida en la comunidad';
        img.loading = 'lazy';
        card.appendChild(img);
      }

      if (p.subasta_id) {
        const lotBtn = document.createElement('button');
        lotBtn.type = 'button';
        lotBtn.className = 'social-linked-lot';
        lotBtn.textContent = `Ver bien vinculado en Sala (${p.subasta_id})`;
        lotBtn.addEventListener('click', () => irASalaDeBien(p.subasta_id));
        card.appendChild(lotBtn);
      }

      const actions = document.createElement('div');
      actions.className = 'social-post-actions';
      const likeBtn = document.createElement('button');
      likeBtn.type = 'button';
      likeBtn.className = 'btn-social-like';
      likeBtn.textContent = `Me interesa (${p.likes_count || 0})`;
      likeBtn.addEventListener('click', async () => {
        if (!state.authToken) {
          mostrarToast('Inicia sesión para reaccionar a las publicaciones de la comunidad.', 'error');
          cambiarTabAuth('login', false);
          authDialog.showModal();
          return;
        }
        const r = await fetch(`/api/v1/social/posts/${encodeURIComponent(p.id)}/like`, {
          method: 'POST',
          headers: { Authorization: `Bearer ${state.authToken}` }
        });
        if (r.ok) {
          const d = await r.json();
          p.likes_count = d.likes_count;
          likeBtn.textContent = `Me interesa (${p.likes_count})`;
        }
      });
      actions.appendChild(likeBtn);
      card.appendChild(actions);

      const commentsBox = document.createElement('div');
      commentsBox.className = 'social-comments-box';
      const comments = Array.isArray(p.comentarios) ? p.comentarios : [];
      comments.forEach((c) => {
        const cItem = document.createElement('div');
        cItem.className = 'social-comment-item';
        const cAuthor = document.createElement('strong');
        cAuthor.textContent = `${c.autor_nombre}: `;
        cItem.append(cAuthor, document.createTextNode(c.comentario));
        commentsBox.appendChild(cItem);
      });

      const cForm = document.createElement('form');
      cForm.className = 'social-comment-form';
      const cInput = document.createElement('input');
      cInput.type = 'text';
      cInput.placeholder = 'Escribe un comentario...';
      cInput.maxLength = 400;
      cInput.required = true;
      const cBtn = document.createElement('button');
      cBtn.type = 'submit';
      cBtn.className = 'btn-pill-quick';
      cBtn.textContent = 'Comentar';
      cForm.append(cInput, cBtn);

      cForm.addEventListener('submit', async (ev) => {
        ev.preventDefault();
        if (!state.authToken) {
          cambiarTabAuth('login', false);
          authDialog.showModal();
          return;
        }
        const txt = cInput.value.trim();
        if (!txt) return;
        const r = await fetch(`/api/v1/social/posts/${encodeURIComponent(p.id)}/comentarios`, {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            Authorization: `Bearer ${state.authToken}`
          },
          body: JSON.stringify({ comentario: txt })
        });
        if (r.ok) {
          cInput.value = '';
          await cargarSocialFeed();
        }
      });

      commentsBox.appendChild(cForm);
      card.appendChild(commentsBox);
      list.appendChild(card);
    });
  }

  document.getElementById('socialPostForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!state.authToken) {
      mostrarToast('Inicia sesión para publicar en el Social Feed.', 'error');
      cambiarTabAuth('login', false);
      authDialog.showModal();
      return;
    }

    const input = document.getElementById('socialPostInput');
    const tag = document.getElementById('socialPostTag')?.value || 'COMUNIDAD';
    const subastaId = document.getElementById('socialPostAuctionSelect')?.value || '';
    const imgUrl = document.getElementById('socialPostImageUrl')?.value.trim() || '';

    const res = await fetch('/api/v1/social/posts', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${state.authToken}`
      },
      body: JSON.stringify({
        contenido: input.value.trim(),
        etiqueta: tag,
        subasta_id: subastaId,
        imagen_url: imgUrl
      })
    });

    if (res.ok) {
      e.target.reset();
      await cargarSocialFeed();
      mostrarToast('Tu publicación ya está visible en el Social Feed.', 'success');
    } else {
      mostrarToast('No se pudo publicar en este momento.', 'error');
    }
  });

  // ---------------------------------------------------------------------------
  // 9. SECCIÓN MI PERFIL Y AJUSTES (PATCH /api/v1/auth/me)
  // ---------------------------------------------------------------------------
  async function renderizarVistaPerfil() {
    const autenticado = Boolean(state.authToken && state.usuarioActual);
    if (autenticado) {
      try {
        const r = await fetch('/api/v1/auth/me', {
          headers: { Authorization: `Bearer ${state.authToken}` }
        });
        if (r.ok) {
          const fresh = await r.json();
          state.usuarioActual = fresh;
          localStorage.setItem('livebid_user', JSON.stringify(fresh));
          actualizarCabeceraUsuario();
        }
      } catch (_) {}
    }

    const u = state.usuarioActual;
    const bigInitials = document.getElementById('profileBigInitials');
    const heading = document.getElementById('profileHeading');
    const rolePill = document.getElementById('profileRolePill');
    const emailTxt = document.getElementById('profileEmailText');
    const bioPreview = document.getElementById('profileBioPreview');
    const authActionBtn = document.getElementById('btnProfileAuthAction');

    if (autenticado && u) {
      bigInitials.textContent = inicialesDeNombre(u.name);
      heading.textContent = u.name;
      rolePill.textContent = u.role || 'POSTOR';
      emailTxt.textContent = `${u.email} • Estado: ${u.status || 'ACTIVO'}`;
      bioPreview.textContent = u.bio || 'Completa tu biografía e intereses de colección en el formulario.';
      if (authActionBtn) authActionBtn.textContent = 'Cambiar de Cuenta';

      document.getElementById('profName').value = u.name || '';
      document.getElementById('profPhone').value = u.telefono || '';
      document.getElementById('profDoc').value = u.documento_identidad || '';
      document.getElementById('profWallet').value = u.wallet_address || '';
      document.getElementById('profBio').value = u.bio || '';
    } else {
      bigInitials.textContent = 'VS';
      heading.textContent = 'Visitante';
      rolePill.textContent = 'EXPLORANDO';
      emailTxt.textContent = 'Sin sesión iniciada';
      bioPreview.textContent = 'Inicia sesión o crea tu cuenta para editar tu perfil y sincronizar tu actividad.';
      if (authActionBtn) authActionBtn.textContent = 'Iniciar Sesión / Crear Cuenta';
    }

    renderizarSeccion2FAPerfil();

    const watchGrid = document.getElementById('profileWatchlistGrid');
    if (watchGrid) {
      watchGrid.innerHTML = '';
      const guardadas = state.subastas.filter((s) => state.watchlist.has(s.id));
      if (guardadas.length === 0) {
        const p = document.createElement('p');
        p.style.fontSize = '0.84rem';
        p.style.color = 'var(--text-secondary)';
        p.textContent = 'Aún no has guardado subastas desde el Cronograma.';
        watchGrid.appendChild(p);
      } else {
        guardadas.forEach((s) => {
          const item = document.createElement('div');
          item.className = 'spec-box';
          const title = document.createElement('strong');
          title.textContent = s.titulo;
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.className = 'btn-pill-quick';
          btn.style.marginTop = '8px';
          btn.textContent = 'Ir a la Subasta';
          btn.addEventListener('click', () => irASalaDeBien(s.id));
          item.append(title, btn);
          watchGrid.appendChild(item);
        });
      }
    }
  }

  document.getElementById('btnProfileAuthAction')?.addEventListener('click', () => {
    cambiarTabAuth('login', false);
    authDialog.showModal();
  });

  document.getElementById('btnProfilePublishAction')?.addEventListener('click', solicitarPublicarBien);

  document.getElementById('profileEditForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!state.authToken) {
      mostrarFeedbackDialog('profileSaveFeedback', 'Primero inicia sesión para guardar los datos de tu perfil.', 'error');
      return;
    }

    const res = await fetch('/api/v1/auth/me', {
      method: 'PATCH',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${state.authToken}`
      },
      body: JSON.stringify({
        name: document.getElementById('profName').value.trim(),
        telefono: document.getElementById('profPhone').value.trim(),
        documento_identidad: document.getElementById('profDoc').value.trim(),
        wallet_address: document.getElementById('profWallet').value.trim(),
        bio: document.getElementById('profBio').value.trim()
      })
    });

    if (res.ok) {
      const updated = await res.json();
      state.usuarioActual = updated;
      localStorage.setItem('livebid_user', JSON.stringify(updated));
      actualizarCabeceraUsuario();
      await renderizarVistaPerfil();
      mostrarFeedbackDialog('profileSaveFeedback', '✓ Tus datos y biografía se actualizaron correctamente.', 'success');
    } else {
      mostrarFeedbackDialog('profileSaveFeedback', 'No se pudo actualizar el perfil.', 'error');
    }
  });

  // ---------------------------------------------------------------------------
  // 10. MODALES DE AUTENTICACIÓN, VERIFICACIÓN OTP, LOTES, ADMIN Y GARANTÍA
  // ---------------------------------------------------------------------------
  let webOtpAbortController = null;

  function stopWebOtpListener() {
    if (webOtpAbortController) {
      webOtpAbortController.abort();
      webOtpAbortController = null;
    }
  }

  async function startWebOtpListener() {
    const otpInput = document.getElementById('verifyOtpInput');
    const otpForm = document.getElementById('verifyEmailForm');
    if (!otpInput || !('OTPCredential' in window)) return;

    stopWebOtpListener();
    const ac = new AbortController();
    webOtpAbortController = ac;
    try {
      const otp = await navigator.credentials.get({
        otp: { transport: ['sms'] },
        signal: ac.signal
      });
      if (otp?.code) {
        otpInput.value = otp.code;
        otpForm?.requestSubmit();
      }
    } catch (err) {
      if (err && err.name === 'AbortError') return;
    }
  }

  function mostrarCodigoAsistidoUI(dispatchInfo) {
    const banner = document.getElementById('verifyAssistedCodeBanner');
    const codeEl = document.getElementById('verifyAssistedCodeValue');
    const linkEl = document.getElementById('btnAssistedConfirmLink');
    if (!banner || !codeEl) return;
    if (dispatchInfo?.codigo_asistido) {
      codeEl.textContent = dispatchInfo.codigo_asistido;
      if (linkEl) {
        if (dispatchInfo.enlace_confirmacion) {
          linkEl.href = dispatchInfo.enlace_confirmacion;
          linkEl.classList.remove('hidden');
        } else {
          linkEl.classList.add('hidden');
        }
      }
      banner.classList.remove('hidden');
    } else {
      codeEl.textContent = '------';
      linkEl?.classList.add('hidden');
      banner.classList.add('hidden');
    }
  }

  function mostrarPasoConfirmacionCorreo(emailDestino, dispatchInfo, keepFeedback = false) {
    document.getElementById('verifyEmailAddress').value = emailDestino;
    const lbl = document.getElementById('verifyTargetEmailLabel');
    if (lbl) lbl.textContent = emailDestino;
    document.getElementById('verifyOtpInput').value = '';
    mostrarCodigoAsistidoUI(dispatchInfo);
    cambiarTabAuth('verify', false, keepFeedback);
    document.getElementById('verifyOtpInput')?.focus();
  }

  function cambiarTabAuth(tab, modoVendedor = false, keepFeedback = false) {
    const isSubFlow = ['verify', 'forgot', 'reset', '2fa'].includes(tab);
    document.getElementById('authTabsBar')?.classList.toggle('hidden', isSubFlow);
    const titleEl = document.getElementById('authDialogTitle');
    if (titleEl) {
      const titles = {
        verify: 'Confirma tu correo electrónico',
        forgot: 'Recuperar contraseña',
        reset: 'Crear nueva contraseña',
        '2fa': 'Verificación en dos pasos (2FA)'
      };
      titleEl.textContent = titles[tab] || 'Ingresa o Crea tu Cuenta';
    }

    document.querySelectorAll('[data-auth-tab]').forEach((b) => {
      b.classList.toggle('active', b.getAttribute('data-auth-tab') === tab);
    });
    document.getElementById('loginForm')?.classList.toggle('hidden', tab !== 'login');
    document.getElementById('registerForm')?.classList.toggle('hidden', tab !== 'register');
    document.getElementById('verifyEmailForm')?.classList.toggle('hidden', tab !== 'verify');
    document.getElementById('forgotPasswordForm')?.classList.toggle('hidden', tab !== 'forgot');
    document.getElementById('resetPasswordForm')?.classList.toggle('hidden', tab !== 'reset');
    document.getElementById('login2faForm')?.classList.toggle('hidden', tab !== '2fa');
    document.getElementById('sellerOnboardingBanner')?.classList.toggle('hidden', !modoVendedor);
    if (!keepFeedback) {
      document.getElementById('authFeedbackMsg')?.classList.add('hidden');
    }
    if (modoVendedor) {
      document.getElementById('regRole').value = 'VENDEDOR';
    }
    if (tab === 'verify') {
      startWebOtpListener();
    } else {
      stopWebOtpListener();
    }
  }

  authDialog?.addEventListener('close', stopWebOtpListener);

  function solicitarPublicarBien() {
    const rol = obtenerRolUsuario();
    if (state.authToken && ['VENDEDOR', 'MARTILLERO', 'ADMIN'].includes(rol)) {
      abrirModalLote('nueva');
      return;
    }
    cambiarTabAuth('register', true);
    authDialog.showModal();
  }

  document.getElementById('btnPublishItemNav')?.addEventListener('click', solicitarPublicarBien);
  document.getElementById('btnPublishItemCatalog')?.addEventListener('click', solicitarPublicarBien);
  document.getElementById('btnOpenAuthModal')?.addEventListener('click', () => {
    cambiarTabAuth('login', false);
    authDialog.showModal();
  });

  document.getElementById('btnBackToRegister')?.addEventListener('click', () => {
    const prevEmail = document.getElementById('verifyEmailAddress')?.value || '';
    cambiarTabAuth('register', false);
    if (prevEmail) document.getElementById('regEmail').value = prevEmail;
    document.getElementById('regEmail')?.focus();
  });

  document.getElementById('btnUseAssistedCode')?.addEventListener('click', () => {
    const code = document.getElementById('verifyAssistedCodeValue')?.textContent?.trim() || '';
    if (/^\d{6}$/.test(code)) {
      const inp = document.getElementById('verifyOtpInput');
      inp.value = code;
      inp.focus();
    }
  });

  document.querySelectorAll('[data-auth-tab]').forEach((btn) => {
    btn.addEventListener('click', () => cambiarTabAuth(btn.getAttribute('data-auth-tab'), false));
  });

  const EYE_OPEN_SVG = '<svg class="ui-icon" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/></svg>';
  const EYE_OFF_SVG = '<svg class="ui-icon" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9.88 9.88a3 3 0 1 0 4.24 4.24"/><path d="M10.73 5.08A10.43 10.43 0 0 1 12 5c7 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68"/><path d="M6.61 6.61A13.526 13.526 0 0 0 2 12s3 7 10 7a9.74 9.74 0 0 0 5.39-1.61"/><line x1="2" x2="22" y1="2" y2="22"/></svg>';

  document.querySelectorAll('[data-toggle-pwd]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const targetId = btn.getAttribute('data-toggle-pwd');
      const input = document.getElementById(targetId);
      if (!input) return;
      const showing = input.type === 'text';
      input.type = showing ? 'password' : 'text';
      btn.setAttribute('aria-pressed', String(!showing));
      btn.setAttribute('aria-label', showing ? 'Mostrar contraseña' : 'Ocultar contraseña');
      btn.innerHTML = showing ? EYE_OPEN_SVG : EYE_OFF_SVG;
    });
  });

  document.getElementById('newSubAutoVerify')?.addEventListener('change', (e) => {
    e.target.dataset.touched = '1';
    aplicarPermisosVisualesPorRol();
  });

  document.getElementById('btnFillAdminCreds')?.addEventListener('click', () => {
    document.getElementById('loginEmail').value = 'admin@livebid.pe';
    document.getElementById('loginPassword').value = 'AdminLiveBid2026!';
  });

  function mostrarFeedbackDialog(elId, msg, tipo = 'success') {
    const el = document.getElementById(elId);
    if (!el) return;
    el.textContent = msg;
    el.className = `dialog-feedback ${tipo}`;
    el.classList.remove('hidden');
  }

  document.getElementById('loginForm').addEventListener('submit', async (e) => {
    e.preventDefault();
    const emailVal = document.getElementById('loginEmail').value.trim();
    const res = await fetch('/api/v1/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        email: emailVal,
        password: document.getElementById('loginPassword').value
      })
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      if (data.error === 'email_not_verified') {
        mostrarPasoConfirmacionCorreo(emailVal, data.verificacion_correo || null, true);
        mostrarFeedbackDialog(
          'authFeedbackMsg',
          data.message || 'Enviamos un código de 6 dígitos a tu correo para confirmar tu cuenta e ingresar.',
          'success'
        );
        return;
      }
      mostrarFeedbackDialog(
        'authFeedbackMsg',
        data.message || 'Correo o contraseña incorrectos.',
        'error'
      );
      return;
    }

    if (data.requires_2fa && data.challenge_token) {
      document.getElementById('login2faChallengeToken').value = data.challenge_token;
      const lead = document.getElementById('login2faLeadText');
      if (lead) {
        lead.textContent = data.mensaje || 'Ingresa el código de 6 dígitos de tu segundo factor de seguridad.';
      }
      const assistBanner = document.getElementById('login2faAssistedBanner');
      const assistVal = document.getElementById('login2faAssistedValue');
      if (assistBanner && assistVal) {
        if (data.codigo_asistido) {
          assistVal.textContent = data.codigo_asistido;
          assistBanner.classList.remove('hidden');
        } else {
          assistVal.textContent = '------';
          assistBanner.classList.add('hidden');
        }
      }
      document.getElementById('login2faCodeInput').value = '';
      cambiarTabAuth('2fa', false);
      document.getElementById('login2faCodeInput')?.focus();
      return;
    }

    guardarSesion(data.access_token, data.user);
    mostrarFeedbackDialog('authFeedbackMsg', `¡Bienvenido, ${data.user.name}!`, 'success');
    mostrarToast(`Sesión iniciada como ${data.user.name}.`, 'success');
    setTimeout(() => authDialog.close(), 400);
  });

  // Desafío 2FA en Login, Recuperación por Link y Gestión Opcional 2FA en Mi Perfil
  document.getElementById('btnUse2faAssistedCode')?.addEventListener('click', () => {
    const code = document.getElementById('login2faAssistedValue')?.textContent?.trim() || '';
    if (/^\d{6}$/.test(code)) {
      const inp = document.getElementById('login2faCodeInput');
      inp.value = code;
      inp.focus();
    }
  });

  document.getElementById('btnCancelLogin2fa')?.addEventListener('click', () => {
    document.getElementById('login2faChallengeToken').value = '';
    cambiarTabAuth('login', false);
  });

  document.getElementById('login2faForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const challengeToken = document.getElementById('login2faChallengeToken').value.trim();
    const codigo = document.getElementById('login2faCodeInput').value.trim();
    const res = await fetch('/api/v1/auth/login/2fa', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ challenge_token: challengeToken, codigo })
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog('authFeedbackMsg', data.message || 'Código 2FA inválido o expirado.', 'error');
      return;
    }
    document.getElementById('login2faChallengeToken').value = '';
    document.getElementById('login2faCodeInput').value = '';
    guardarSesion(data.access_token, data.user);
    mostrarFeedbackDialog('authFeedbackMsg', `✓ Identidad verificada en dos pasos. Bienvenido, ${data.user.name}.`, 'success');
    mostrarToast(`Sesión iniciada con protección 2FA como ${data.user.name}.`, 'success');
    setTimeout(() => authDialog.close(), 350);
  });

  document.getElementById('btnForgotPasswordLink')?.addEventListener('click', () => {
    const currentEmail = document.getElementById('loginEmail')?.value.trim() || '';
    if (currentEmail) document.getElementById('forgotEmailInput').value = currentEmail;
    document.getElementById('forgotAssistedLinkBanner')?.classList.add('hidden');
    cambiarTabAuth('forgot', false);
    document.getElementById('forgotEmailInput')?.focus();
  });

  document.getElementById('btnBackToLoginFromForgot')?.addEventListener('click', () => {
    cambiarTabAuth('login', false);
  });

  document.getElementById('forgotPasswordForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const email = document.getElementById('forgotEmailInput').value.trim();
    const res = await fetch('/api/v1/auth/forgot-password', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email })
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog('authFeedbackMsg', data.message || 'Verifica el correo ingresado.', 'error');
      return;
    }
    const assistBanner = document.getElementById('forgotAssistedLinkBanner');
    const assistLink = document.getElementById('btnOpenAssistedResetLink');
    if (assistBanner && assistLink) {
      if (data.enlace_asistido) {
        assistLink.href = data.enlace_asistido;
        assistBanner.classList.remove('hidden');
      } else {
        assistBanner.classList.add('hidden');
      }
    }
    mostrarFeedbackDialog(
      'authFeedbackMsg',
      data.mensaje || 'Si el correo está registrado, enviamos un enlace seguro para cambiar tu contraseña.',
      'success'
    );
  });

  document.getElementById('btnOpenAssistedResetLink')?.addEventListener('click', (e) => {
    const href = e.currentTarget.getAttribute('href') || '';
    try {
      const u = new URL(href, window.location.origin);
      const tok = u.searchParams.get('reset_token');
      if (tok) {
        e.preventDefault();
        document.getElementById('resetTokenHidden').value = tok;
        document.getElementById('resetNewPassword').value = '';
        document.getElementById('resetConfirmPassword').value = '';
        cambiarTabAuth('reset', false);
        document.getElementById('resetNewPassword')?.focus();
      }
    } catch (_) {}
  });

  document.getElementById('resetPasswordForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const token = document.getElementById('resetTokenHidden').value.trim();
    const newPassword = document.getElementById('resetNewPassword').value;
    const confirmPassword = document.getElementById('resetConfirmPassword').value;
    if (newPassword !== confirmPassword) {
      mostrarFeedbackDialog('authFeedbackMsg', 'Las contraseñas no coinciden. Verifícalas antes de guardar.', 'error');
      return;
    }
    const res = await fetch('/api/v1/auth/reset-password', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token, new_password: newPassword })
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog('authFeedbackMsg', data.message || 'El enlace de recuperación es inválido o expiró.', 'error');
      return;
    }
    document.getElementById('resetTokenHidden').value = '';
    e.target.reset();
    cambiarTabAuth('login', false, true);
    mostrarFeedbackDialog(
      'authFeedbackMsg',
      data.message || '✓ Tu contraseña ha sido actualizada correctamente. Ya puedes iniciar sesión.',
      'success'
    );
    mostrarToast('Contraseña actualizada con éxito.', 'success');
  });

  async function procesarEnlacesSeguridadEnURL() {
    const { verifyEmail, verifyCode, resetToken } = capturedUrlSecurityParams;
    if (!verifyEmail && !resetToken) return;

    if (resetToken) {
      document.getElementById('resetTokenHidden').value = resetToken;
      document.getElementById('resetNewPassword').value = '';
      document.getElementById('resetConfirmPassword').value = '';
      cambiarTabAuth('reset', false);
      authDialog?.showModal();
      document.getElementById('resetNewPassword')?.focus();
      return;
    }

    if (verifyEmail && verifyCode) {
      try {
        const res = await fetch('/api/v1/auth/verify-email', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ email: verifyEmail, codigo: verifyCode })
        });
        const data = await res.json().catch(() => ({}));
        if (res.ok && data.acceso_inmediato && data.access_token && data.user) {
          guardarSesion(data.access_token, data.user);
          mostrarToast(`Correo confirmado. Sesión iniciada como ${data.user.name} (${data.user.role}).`, 'success');
          return;
        }
        cambiarTabAuth('login', false, true);
        document.getElementById('loginEmail').value = verifyEmail;
        authDialog?.showModal();
        if (res.ok) {
          mostrarFeedbackDialog(
            'authFeedbackMsg',
            `✓ Correo ${verifyEmail} confirmado con éxito. Tu cuenta está lista para aprobación KYC o inicio de sesión.`,
            'success'
          );
        } else {
          mostrarFeedbackDialog(
            'authFeedbackMsg',
            data.message || 'El enlace de confirmación ya fue utilizado o expiró.',
            'error'
          );
        }
      } catch (_) {}
    }
  }

  function renderizarSeccion2FAPerfil() {
    const autenticado = Boolean(state.authToken && state.usuarioActual);
    const pill = document.getElementById('twoFactorStatusPill');
    const desc = document.getElementById('twoFactorDescText');
    const inactiveBox = document.getElementById('twoFactorInactiveActions');
    const setupBox = document.getElementById('twoFactorSetupPanel');
    const activeBox = document.getElementById('twoFactorActivePanel');
    if (!pill || !desc || !inactiveBox || !setupBox || !activeBox) return;

    if (!autenticado) {
      pill.className = 'tier-pill';
      pill.textContent = 'Inicia sesión';
      desc.textContent = 'Inicia sesión en tu cuenta para activar opcionalmente la autenticación en dos pasos (2FA).';
      inactiveBox.classList.add('hidden');
      setupBox.classList.add('hidden');
      activeBox.classList.add('hidden');
      return;
    }

    const enabled = Boolean(state.usuarioActual.two_factor_enabled);
    const method = state.usuarioActual.two_factor_method || '';
    if (enabled) {
      const methodLabel = method === 'TOTP' ? 'App Autenticadora (QR)' : 'Correo Electrónico';
      pill.className = 'kyc-pill-ok';
      pill.textContent = `2FA Activo • ${methodLabel}`;
      desc.textContent = `Tu cuenta está protegida con verificación en dos pasos mediante ${methodLabel} en cada inicio de sesión.`;
      inactiveBox.classList.add('hidden');
      setupBox.classList.add('hidden');
      activeBox.classList.remove('hidden');
    } else {
      pill.className = 'tier-pill';
      pill.textContent = 'Desactivado (Opcional)';
      desc.textContent = 'Activa opcionalmente un segundo factor al iniciar sesión eligiendo entre App Autenticadora (Google Authenticator / Authy) o código por correo.';
      inactiveBox.classList.remove('hidden');
      activeBox.classList.add('hidden');
    }
  }

  async function iniciarConfiguracion2FAPerfil(metodo) {
    if (!state.authToken) return;
    document.getElementById('profile2faFeedback')?.classList.add('hidden');
    const res = await fetch('/api/v1/auth/2fa/setup', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${state.authToken}`
      },
      body: JSON.stringify({ metodo })
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog('profile2faFeedback', data.message || 'No se pudo iniciar la configuración 2FA.', 'error');
      return;
    }

    document.getElementById('setup2faMethodHidden').value = metodo;
    document.getElementById('setup2faCodeInput').value = '';
    document.getElementById('twoFactorInactiveActions')?.classList.add('hidden');
    document.getElementById('twoFactorSetupPanel')?.classList.remove('hidden');

    const qrWrap = document.getElementById('totpQrWrap');
    const assistBanner = document.getElementById('setup2faAssistedBanner');
    const codeLabel = document.getElementById('setup2faCodeLabel');

    if (metodo === 'TOTP') {
      document.getElementById('totpQrImg').src = data.qr_svg_data_url || '';
      document.getElementById('totpManualSecretCode').textContent = data.secret_manual || '';
      qrWrap?.classList.remove('hidden');
      assistBanner?.classList.add('hidden');
      if (codeLabel) codeLabel.textContent = 'Ingresa el código de 6 dígitos que muestra tu aplicación autenticadora';
    } else {
      qrWrap?.classList.add('hidden');
      if (codeLabel) codeLabel.textContent = 'Ingresa el código de 6 dígitos enviado a tu correo electrónico';
      if (data.codigo_asistido) {
        document.getElementById('setup2faAssistedValue').textContent = data.codigo_asistido;
        assistBanner?.classList.remove('hidden');
      } else {
        assistBanner?.classList.add('hidden');
      }
    }
    document.getElementById('setup2faCodeInput')?.focus();
  }

  document.getElementById('btnStartSetupTotp')?.addEventListener('click', () => iniciarConfiguracion2FAPerfil('TOTP'));
  document.getElementById('btnStartSetupEmail2fa')?.addEventListener('click', () => iniciarConfiguracion2FAPerfil('EMAIL'));

  document.getElementById('btnCancelSetup2fa')?.addEventListener('click', () => {
    document.getElementById('twoFactorSetupPanel')?.classList.add('hidden');
    renderizarSeccion2FAPerfil();
  });

  document.getElementById('btnUseSetup2faAssisted')?.addEventListener('click', () => {
    const code = document.getElementById('setup2faAssistedValue')?.textContent?.trim() || '';
    if (/^\d{6}$/.test(code)) {
      const inp = document.getElementById('setup2faCodeInput');
      inp.value = code;
      inp.focus();
    }
  });

  document.getElementById('confirmEnable2faForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const metodo = document.getElementById('setup2faMethodHidden').value;
    const codigo = document.getElementById('setup2faCodeInput').value.trim();
    const res = await fetch('/api/v1/auth/2fa/enable', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${state.authToken}`
      },
      body: JSON.stringify({ metodo, codigo })
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog('profile2faFeedback', data.message || 'El código de 6 dígitos es inválido.', 'error');
      return;
    }
    state.usuarioActual = data;
    localStorage.setItem('livebid_user', JSON.stringify(data));
    document.getElementById('twoFactorSetupPanel')?.classList.add('hidden');
    renderizarSeccion2FAPerfil();
    mostrarFeedbackDialog('profile2faFeedback', `✓ Protección 2FA (${metodo}) activada en tu cuenta.`, 'success');
  });

  document.getElementById('disable2faForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const password = document.getElementById('disable2faPwdInput').value;
    const res = await fetch('/api/v1/auth/2fa/disable', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${state.authToken}`
      },
      body: JSON.stringify({ password })
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog('profile2faFeedback', data.message || 'Contraseña incorrecta; no se desactivó 2FA.', 'error');
      return;
    }
    document.getElementById('disable2faPwdInput').value = '';
    state.usuarioActual = data;
    localStorage.setItem('livebid_user', JSON.stringify(data));
    renderizarSeccion2FAPerfil();
    mostrarFeedbackDialog('profile2faFeedback', 'Autenticación en dos pasos (2FA) desactivada.', 'success');
  });

  document.getElementById('registerForm').addEventListener('submit', async (e) => {
    e.preventDefault();
    const payload = {
      name: document.getElementById('regName').value.trim(),
      email: document.getElementById('regEmail').value.trim(),
      password: document.getElementById('regPassword').value,
      rol_solicitado: document.getElementById('regRole').value,
      documento_identidad: document.getElementById('regDoc').value.trim(),
      telefono: document.getElementById('regPhone').value.trim(),
      wallet_address: document.getElementById('regWallet').value.trim()
    };

    const res = await fetch('/api/v1/auth/register', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog(
        'authFeedbackMsg',
        `No se pudo crear la cuenta: ${data.message || data.error || 'verifica que el correo sea real y válido'}`,
        'error'
      );
      return;
    }

    const reqRole = data.requested_role || payload.rol_solicitado;
    const verif = data.verificacion_correo || {};

    mostrarToast(
      `Cuenta creada. El correo ${data.email} quedó registrado con solicitud de rol ${reqRole}. Confirma el código enviado a tu correo.`,
      'success'
    );
    e.target.reset();

    if (data.status === 'ACTIVO' && verif.requiere_verificacion === false) {
      document.getElementById('loginEmail').value = data.email;
      cambiarTabAuth('login', false, true);
      mostrarFeedbackDialog('authFeedbackMsg', `✓ Cuenta ${data.email} activa. Ya puedes iniciar sesión.`, 'success');
      return;
    }

    mostrarPasoConfirmacionCorreo(data.email, verif, false);
  });

  document.getElementById('verifyEmailForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    stopWebOtpListener();
    const email = document.getElementById('verifyEmailAddress').value.trim();
    const codigo = document.getElementById('verifyOtpInput').value.trim();

    const res = await fetch('/api/v1/auth/verify-email', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email, codigo })
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog(
        'authFeedbackMsg',
        data.message || 'El código de 6 dígitos es inválido o expiró.',
        'error'
      );
      return;
    }

    mostrarCodigoAsistidoUI(null);
    document.getElementById('verifyOtpInput').value = '';

    if (data.acceso_inmediato && data.access_token && data.user) {
      guardarSesion(data.access_token, data.user);
      mostrarFeedbackDialog('authFeedbackMsg', `✓ Correo verificado. Bienvenido, ${data.user.name}.`, 'success');
      mostrarToast(`Correo verificado y sesión iniciada como ${data.user.name} (${data.user.role}).`, 'success');
      setTimeout(() => authDialog.close(), 350);
      return;
    }

    cambiarTabAuth('login', false, true);
    document.getElementById('loginEmail').value = email;
    mostrarFeedbackDialog(
      'authFeedbackMsg',
      `✓ Tu correo ${email} fue verificado con éxito. Tu solicitud de rol (${data.user?.requested_role || data.user?.role || 'VENDEDOR'}) quedó lista para aprobación KYC del Administrador.`,
      'success'
    );
  });

  document.getElementById('btnResendOtp')?.addEventListener('click', async () => {
    const email = document.getElementById('verifyEmailAddress').value.trim();
    if (!email) {
      mostrarFeedbackDialog('authFeedbackMsg', 'Indica primero el correo electrónico registrado.', 'error');
      return;
    }
    const res = await fetch('/api/v1/auth/resend-verification', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email })
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog('authFeedbackMsg', data.message || 'No se pudo reenviar el código a ese correo.', 'error');
      return;
    }
    mostrarCodigoAsistidoUI(data);
    startWebOtpListener();
    mostrarFeedbackDialog('authFeedbackMsg', `Se generó y envió un nuevo código de 6 dígitos para ${email}.`, 'success');
  });

  const MAX_LOT_PHOTOS = 5;

  function renderizarGaleriaEditable(galleryArr, stripId, previewImgId, placeholderId, counterId) {
    const strip = document.getElementById(stripId);
    const prevImg = document.getElementById(previewImgId);
    const placeholder = document.getElementById(placeholderId);
    const counter = document.getElementById(counterId);

    if (counter) {
      counter.textContent = `${galleryArr.length} / ${MAX_LOT_PHOTOS} fotos cargadas`;
    }
    if (prevImg && placeholder) {
      if (galleryArr.length > 0) {
        prevImg.src = galleryArr[0];
        prevImg.classList.remove('hidden');
        placeholder.classList.add('hidden');
      } else {
        prevImg.src = '';
        prevImg.classList.add('hidden');
        placeholder.classList.remove('hidden');
      }
    }
    if (!strip) return;
    strip.innerHTML = '';

    galleryArr.forEach((src, idx) => {
      const chip = document.createElement('div');
      chip.className = `thumb-chip${idx === 0 ? ' is-active' : ''}`;
      const im = document.createElement('img');
      im.src = src;
      im.alt = `Fotografía ${idx + 1}`;
      im.addEventListener('click', () => {
        if (prevImg) prevImg.src = src;
      });
      const rmBtn = document.createElement('button');
      rmBtn.type = 'button';
      rmBtn.className = 'btn-remove-thumb';
      rmBtn.setAttribute('aria-label', `Eliminar fotografía ${idx + 1}`);
      rmBtn.textContent = '✕';
      rmBtn.addEventListener('click', () => {
        galleryArr.splice(idx, 1);
        renderizarGaleriaEditable(galleryArr, stripId, previewImgId, placeholderId, counterId);
      });
      chip.append(im, rmBtn);
      strip.appendChild(chip);
    });
  }

  function abrirModalLote(tab = 'detalles') {
    const rol = obtenerRolUsuario();
    const puedeMartillo = ['MARTILLERO', 'ADMIN'].includes(rol);
    const tabEnc = document.querySelector('[data-lot-tab="encargado"]');
    if (tabEnc) tabEnc.classList.toggle('hidden', !puedeMartillo);
    if (tab === 'encargado' && !puedeMartillo) tab = 'detalles';

    document.querySelectorAll('[data-lot-tab]').forEach((b) => {
      b.classList.toggle('active', b.getAttribute('data-lot-tab') === tab);
    });
    document.getElementById('lotDetailsForm').classList.toggle('hidden', tab !== 'detalles');
    document.getElementById('encargadoForm').classList.toggle('hidden', tab !== 'encargado');
    document.getElementById('newAuctionForm').classList.toggle('hidden', tab !== 'nueva');

    renderizarGaleriaEditable(
      state.lotEditGallery,
      'lotEditThumbsList',
      'lotUploadPreviewImg',
      'lotUploadPlaceholder',
      'lotImagesCounterHint'
    );
    renderizarGaleriaEditable(
      state.nuevaSubastaGallery,
      'newSubThumbsList',
      'newSubPreviewImg',
      'newSubPreviewPlaceholder',
      'newSubImagesCounterHint'
    );
    aplicarPermisosVisualesPorRol();
    lotManagerDialog.showModal();
  }

  document.getElementById('btnOpenLotModal')?.addEventListener('click', () => abrirModalLote('detalles'));
  document.getElementById('btnQuickUploadImage')?.addEventListener('click', () => abrirModalLote('detalles'));
  document.getElementById('btnSwitchToNewLotFromEdit')?.addEventListener('click', () => abrirModalLote('nueva'));
  document.getElementById('btnEditEncargadoQuick')?.addEventListener('click', () => abrirModalLote('encargado'));
  document.querySelectorAll('[data-lot-tab]').forEach((btn) => {
    btn.addEventListener('click', () => abrirModalLote(btn.getAttribute('data-lot-tab')));
  });

  function comprimirImagenADataURL(file) {
    return new Promise((resolve, reject) => {
      if (!file.type || !file.type.startsWith('image/')) {
        reject(new Error('El archivo seleccionado no es una imagen válida.'));
        return;
      }
      const reader = new FileReader();
      reader.onload = (ev) => {
        const img = new Image();
        img.onload = () => {
          const maxW = 820;
          const scale = img.width > maxW ? maxW / img.width : 1;
          const canvas = document.createElement('canvas');
          canvas.width = Math.max(1, Math.round(img.width * scale));
          canvas.height = Math.max(1, Math.round(img.height * scale));
          canvas.getContext('2d').drawImage(img, 0, 0, canvas.width, canvas.height);
          resolve(canvas.toDataURL('image/jpeg', 0.80));
        };
        img.onerror = () => reject(new Error('No se pudo leer la fotografía seleccionada.'));
        img.src = ev.target.result;
      };
      reader.onerror = () => reject(new Error('Error al leer el archivo local.'));
      reader.readAsDataURL(file);
    });
  }

  async function procesarSeleccionMultiplesFotos(fileList, targetGallery, stripId, prevId, placeId, countId) {
    const files = Array.from(fileList || []);
    if (files.length === 0) return;
    const cupo = MAX_LOT_PHOTOS - targetGallery.length;
    if (cupo <= 0) {
      mostrarToast(`Ya alcanzaste el máximo de ${MAX_LOT_PHOTOS} fotografías por bien.`, 'error');
      return;
    }
    for (const file of files.slice(0, cupo)) {
      try {
        const dataUrl = await comprimirImagenADataURL(file);
        targetGallery.push(dataUrl);
      } catch (err) {
        mostrarToast(err.message || 'Formato de imagen no compatible; usa JPG, PNG o WebP.', 'error');
      }
    }
    renderizarGaleriaEditable(targetGallery, stripId, prevId, placeId, countId);
  }

  function agregarUrlAGaleria(inputId, targetGallery, stripId, prevId, placeId, countId) {
    const inp = document.getElementById(inputId);
    const val = (inp?.value || '').trim();
    if (!val) return;
    if (!/^https?:\/\/.+/i.test(val)) {
      mostrarToast('Ingresa un enlace válido que empiece con https://', 'error');
      return;
    }
    if (targetGallery.length >= MAX_LOT_PHOTOS) {
      mostrarToast(`Máximo ${MAX_LOT_PHOTOS} fotografías por bien.`, 'error');
      return;
    }
    targetGallery.push(val);
    inp.value = '';
    renderizarGaleriaEditable(targetGallery, stripId, prevId, placeId, countId);
  }

  document.getElementById('lotImageFileInput')?.addEventListener('change', async (e) => {
    await procesarSeleccionMultiplesFotos(
      e.target.files,
      state.lotEditGallery,
      'lotEditThumbsList',
      'lotUploadPreviewImg',
      'lotUploadPlaceholder',
      'lotImagesCounterHint'
    );
    e.target.value = '';
  });

  document.getElementById('newSubImageFile')?.addEventListener('change', async (e) => {
    await procesarSeleccionMultiplesFotos(
      e.target.files,
      state.nuevaSubastaGallery,
      'newSubThumbsList',
      'newSubPreviewImg',
      'newSubPreviewPlaceholder',
      'newSubImagesCounterHint'
    );
    e.target.value = '';
  });

  document.getElementById('btnAddLotImageUrl')?.addEventListener('click', () => {
    agregarUrlAGaleria('lotImageUrlInput', state.lotEditGallery, 'lotEditThumbsList', 'lotUploadPreviewImg', 'lotUploadPlaceholder', 'lotImagesCounterHint');
  });

  document.getElementById('btnAddNewSubImageUrl')?.addEventListener('click', () => {
    agregarUrlAGaleria('newSubImageUrl', state.nuevaSubastaGallery, 'newSubThumbsList', 'newSubPreviewImg', 'newSubPreviewPlaceholder', 'newSubImagesCounterHint');
  });

  document.getElementById('lotDetailsForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const urlManual = document.getElementById('lotImageUrlInput').value.trim();
    const imagenes = [...state.lotEditGallery];
    if (urlManual && /^https?:\/\/.+/i.test(urlManual) && imagenes.length < MAX_LOT_PHOTOS) {
      imagenes.push(urlManual);
    }

    const specs = {};
    const specMotor = document.getElementById('detSpecMotor')?.value.trim();
    const specKm = document.getElementById('detSpecKm')?.value.trim();
    if (specMotor) specs.caracteristica = specMotor;
    if (specKm) specs.documentacion = specKm;

    const payloadFicha = {
      titulo: document.getElementById('detTitulo')?.value.trim() || state.subastaActual?.titulo || '',
      descripcion: document.getElementById('detDescripcion')?.value.trim() ?? '',
      categoria: document.getElementById('detCategoria').value.trim(),
      ubicacion: document.getElementById('detUbicacion').value.trim(),
      precio_reserva: Number(document.getElementById('detReserva').value) || state.precioBase,
      inspeccionado_por: document.getElementById('detInspector').value.trim(),
      certificado_peritaje_url: document.getElementById('detCertUrl').value.trim(),
      imagenes_urls: imagenes,
      especificaciones: specs
    };
    const detPrecioEl = document.getElementById('detPrecioBase');
    if (detPrecioEl && !detPrecioEl.readOnly && Number(detPrecioEl.value) > 0) {
      payloadFicha.precio_base = Number(detPrecioEl.value);
    }

    const res = await fetch(`/api/v1/subastas/${state.subastaId}/detalles-lote`, {
      method: 'PUT',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${state.authToken}`
      },
      body: JSON.stringify(payloadFicha)
    });
    if (res.ok) {
      document.getElementById('lotImageUrlInput').value = '';
      await cargarCatalogoSubastas();
      await sincronizarEstadoInicial();
      lotManagerDialog.close();
      mostrarToast(`✓ Ficha y ${imagenes.length} fotografía(s) guardadas correctamente.`, 'success');
    } else {
      const errData = await res.json().catch(() => ({}));
      mostrarFeedbackDialog('lotDialogFeedback', `No se pudo guardar: ${errData.error || res.statusText}`, 'error');
    }
  });

  document.getElementById('encargadoForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const res = await fetch(`/api/v1/subastas/${state.subastaId}/encargado`, {
      method: 'PUT',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${state.authToken}`
      },
      body: JSON.stringify({
        martillero_id: document.getElementById('encMartilleroId').value.trim(),
        nombre: document.getElementById('encNombre').value.trim(),
        cargo: document.getElementById('encCargo').value.trim(),
        licencia: document.getElementById('encLicencia').value.trim(),
        contacto: document.getElementById('encContacto').value.trim(),
        experiencia: document.getElementById('encExperiencia').value.trim()
      })
    });
    if (res.ok) {
      await sincronizarEstadoInicial();
      lotManagerDialog.close();
      mostrarToast('Martillero responsable actualizado.', 'success');
    }
  });

  document.getElementById('newAuctionForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const durMin = Number(document.getElementById('newSubDuracionMin').value) || 60;
    const inicio = new Date();
    const cierre = new Date(inicio.getTime() + durMin * 60 * 1000);
    const precioBase = Number(document.getElementById('newSubPrecioBase').value) || 35000;
    const reserva = Number(document.getElementById('newSubReserva').value) || precioBase;
    const urlImg = document.getElementById('newSubImageUrl').value.trim();
    const certUrl = document.getElementById('newSubCertUrl')?.value.trim() || '';

    const imgs = [...state.nuevaSubastaGallery];
    if (urlImg && /^https?:\/\/.+/i.test(urlImg) && imgs.length < MAX_LOT_PHOTOS) {
      imgs.push(urlImg);
    }

    const rolActual = obtenerRolUsuario();
    const puedeAutoVerificar = ['ADMIN', 'MARTILLERO'].includes(rolActual);
    const autoVerificar = puedeAutoVerificar && Boolean(document.getElementById('newSubAutoVerify')?.checked);

    const res = await fetch('/api/v1/subastas', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${state.authToken}`
      },
      body: JSON.stringify({
        titulo: document.getElementById('newSubTitulo').value.trim(),
        descripcion: document.getElementById('newSubDesc').value.trim(),
        precio_base: precioBase,
        inicio: inicio.toISOString(),
        cierre: cierre.toISOString(),
        encargado: {
          martillero_id: 'MART-01',
          nombre: document.getElementById('encNombre').value.trim() || 'Dr. Carlos Mendoza Ríos',
          cargo: 'Martillero Público Oficial',
          licencia: 'REG-SUNARP-2026-0412',
          contacto: 'cmendoza@livebid.pe'
        },
        detalles_lote: {
          categoria: document.getElementById('newSubCategoria').value,
          ubicacion: document.getElementById('newSubUbicacion').value.trim() || 'San Isidro, Lima',
          precio_reserva: reserva >= precioBase ? reserva : precioBase,
          certificado_peritaje_url: certUrl,
          inspeccionado_por: autoVerificar
            ? `Verificado por ${state.usuarioActual?.name || 'Curaduría Oficial'}`
            : `Consignado por ${state.usuarioActual?.name || 'Vendedor'} (Pendiente de Curaduría)`,
          imagenes_urls: imgs
        }
      })
    });

    const created = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarToast(`No se pudo registrar el bien: ${created.error || res.statusText}`, 'error');
      return;
    }

    if (autoVerificar) {
      await fetch(`/api/v1/subastas/${created.id}/activar`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${state.authToken}` }
      });
    }

    state.nuevaSubastaGallery = [];
    e.target.reset();
    if (puedeAutoVerificar && document.getElementById('newSubAutoVerify')) {
      document.getElementById('newSubAutoVerify').checked = true;
    }
    lotManagerDialog.close();
    await cargarCatalogoSubastas();
    await irASalaDeBien(created.id);

    if (autoVerificar) {
      mostrarToast(`"${created.titulo}" verificado y publicado en el Cronograma, Catálogo y Sala en Vivo.`, 'success');
    } else {
      mostrarToast(`"${created.titulo}" registrado con ${imgs.length} foto(s). Quedó en Cola de Verificación Oficial para que un Martillero o Admin lo active.`, 'success');
    }
  });

  // Panel de Gobernanza Admin (Usuarios/Roles KYC) y Curaduría de Bienes (Admin + Martillero)
  function cambiarTabAdmin(tab) {
    const rol = obtenerRolUsuario();
    if (rol !== 'ADMIN') tab = 'lotes';
    state.adminActiveTab = tab;

    document.querySelectorAll('[data-admin-tab]').forEach((b) => {
      b.classList.toggle('active', b.getAttribute('data-admin-tab') === tab);
    });
    document.getElementById('adminUsersSection')?.classList.toggle('hidden', tab !== 'usuarios');
    document.getElementById('adminLotsSection')?.classList.toggle('hidden', tab !== 'lotes');

    if (tab === 'usuarios') {
      cargarPoliticaAuthAdmin();
      cargarUsuariosAdmin();
    } else {
      renderizarTablaVerificacionLotes();
    }
  }

  async function abrirPanelAdmin() {
    document.getElementById('adminFeedbackMsg')?.classList.add('hidden');
    adminDialog.showModal();
    await cargarCatalogoSubastas();
    const rol = obtenerRolUsuario();
    cambiarTabAdmin(rol === 'ADMIN' ? 'usuarios' : 'lotes');
  }

  document.getElementById('btnOpenAdminModal')?.addEventListener('click', abrirPanelAdmin);
  document.getElementById('btnRefreshUsers')?.addEventListener('click', () => {
    cargarPoliticaAuthAdmin();
    cargarUsuariosAdmin();
  });
  document.getElementById('btnRefreshPendingLots')?.addEventListener('click', async () => {
    await cargarCatalogoSubastas();
    renderizarTablaVerificacionLotes();
  });
  document.getElementById('adminFilterRole')?.addEventListener('change', cargarUsuariosAdmin);
  document.getElementById('adminFilterStatus')?.addEventListener('change', cargarUsuariosAdmin);
  document.getElementById('adminFilterEmailVerified')?.addEventListener('change', renderizarTablaUsuariosAdminFiltrada);
  document.getElementById('adminUserSearchInput')?.addEventListener('input', renderizarTablaUsuariosAdminFiltrada);
  document.querySelectorAll('[data-admin-tab]').forEach((btn) => {
    btn.addEventListener('click', () => cambiarTabAdmin(btn.getAttribute('data-admin-tab')));
  });

  async function cargarPoliticaAuthAdmin() {
    if (obtenerRolUsuario() !== 'ADMIN' || !state.authToken) return;
    try {
      const res = await fetch('/api/v1/admin/auth-policy', {
        headers: { Authorization: `Bearer ${state.authToken}` }
      });
      if (!res.ok) return;
      const pol = await res.json();
      const reqEmail = document.getElementById('policyReqEmailChk');
      const autoBid = document.getElementById('policyAutoBidderChk');
      const autoSell = document.getElementById('policyAutoSellerChk');
      const smtpBadge = document.getElementById('adminSmtpStatusBadge');
      if (reqEmail) reqEmail.checked = Boolean(pol.require_email_verification);
      if (autoBid) autoBid.checked = Boolean(pol.auto_activate_verified_bidders);
      if (autoSell) autoSell.checked = Boolean(pol.auto_activate_verified_sellers);
      if (smtpBadge) {
        if (pol.smtp_configured) {
          smtpBadge.className = 'kyc-pill-ok';
          smtpBadge.textContent = `SMTP activo (${pol.smtp_host || 'configurado'})`;
        } else {
          smtpBadge.className = 'kyc-pill-pending';
          smtpBadge.textContent = 'Modo asistido local (define SMTP_HOST en .env)';
        }
      }
    } catch (_) {}
  }

  async function guardarPoliticaAuthAdmin() {
    const payload = {
      require_email_verification: Boolean(document.getElementById('policyReqEmailChk')?.checked),
      auto_activate_verified_bidders: Boolean(document.getElementById('policyAutoBidderChk')?.checked),
      auto_activate_verified_sellers: Boolean(document.getElementById('policyAutoSellerChk')?.checked)
    };
    const res = await fetch('/api/v1/admin/auth-policy', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
      body: JSON.stringify(payload)
    });
    if (res.ok) {
      mostrarFeedbackDialog('adminFeedbackMsg', '✓ Política global de verificación de correo y auto-acceso actualizada.', 'success');
      await cargarPoliticaAuthAdmin();
    } else {
      mostrarFeedbackDialog('adminFeedbackMsg', 'No se pudo actualizar la política de acceso.', 'error');
    }
  }

  ['policyReqEmailChk', 'policyAutoBidderChk', 'policyAutoSellerChk'].forEach((id) => {
    document.getElementById(id)?.addEventListener('change', guardarPoliticaAuthAdmin);
  });

  function renderizarTablaVerificacionLotes() {
    const tbody = document.getElementById('adminLotsTableBody');
    if (!tbody) return;
    tbody.innerHTML = '';

    actualizarContadoresCuraduria();

    const ordenadas = [...state.subastas].sort((a, b) => {
      const pa = a.estado === 'PENDIENTE' ? 0 : (a.estado === 'CERRADA' ? 2 : 1);
      const pb = b.estado === 'PENDIENTE' ? 0 : (b.estado === 'CERRADA' ? 2 : 1);
      return pa - pb;
    });

    if (ordenadas.length === 0) {
      const tr = document.createElement('tr');
      tr.innerHTML = `<td colspan="6">No hay bienes registrados en este momento.</td>`;
      tbody.appendChild(tr);
      return;
    }

    ordenadas.forEach((s) => {
      const det = s.detalles_lote || {};
      const imgs = Array.isArray(det.imagenes_urls) ? det.imagenes_urls.filter(Boolean) : [];
      const thumbHtml = imgs.length > 0
        ? `<img src="${escaparHTML(imgs[0])}" alt="" class="admin-lot-thumb">`
        : `<div class="admin-lot-thumb" style="display:grid;place-items:center;color:var(--text-muted);">${svgPorCategoria(det.categoria || s.titulo, 20)}</div>`;

      const estadoPill = s.estado === 'PENDIENTE'
        ? `<span class="kyc-pill-pending">PENDIENTE</span>`
        : (s.estado === 'CERRADA'
          ? `<span class="tier-pill">CERRADA</span>`
          : `<span class="kyc-pill-ok">VERIFICADO (${escaparHTML(s.estado)})</span>`);

      const tr = document.createElement('tr');
      tr.innerHTML = `
        <th scope="row">
          <div class="admin-lot-cell">
            ${thumbHtml}
            <div>
              <div>${escaparHTML(s.titulo)}</div>
              <div style="font-size:0.72rem; color:var(--text-muted); font-weight:400;">#${escaparHTML(s.id)} • ${imgs.length} foto(s)</div>
            </div>
          </div>
        </th>
        <td>${escaparHTML(formatearCategoriaHumana(det.categoria))} • ${escaparHTML(det.ubicacion || 'Lima')}</td>
        <td>
          <strong>S/. ${formatearNumero(s.precio_base)}</strong>
          <div style="font-size:0.72rem; color:var(--text-muted);">Reserva: S/. ${formatearNumero(det.precio_reserva || s.precio_base)}</div>
        </td>
        <td>${escaparHTML(det.inspeccionado_por || 'Consignación Directa')}</td>
        <td>${estadoPill}</td>
        <td>
          <div class="admin-action-group">
            ${s.estado === 'PENDIENTE'
              ? `<button type="button" class="btn-table-act approve" data-lot-verify="${escaparHTML(s.id)}">Verificar y Publicar</button>`
              : ''}
            <button type="button" class="btn-pill-quick" data-lot-inspect="${escaparHTML(s.id)}">Revisar Ficha</button>
            <button type="button" class="btn-pill-quick" data-lot-open="${escaparHTML(s.id)}">Ir a Sala</button>
          </div>
        </td>
      `;
      tbody.appendChild(tr);
    });

    tbody.querySelectorAll('[data-lot-verify]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const lotId = btn.getAttribute('data-lot-verify');
        const target = state.subastas.find((x) => x.id === lotId);
        if (target?.detalles_lote) {
          const detUpd = {
            ...target.detalles_lote,
            inspeccionado_por: `Verificado por ${state.usuarioActual?.name || 'Curaduría Oficial'} (${obtenerRolUsuario()})`
          };
          await fetch(`/api/v1/subastas/${encodeURIComponent(lotId)}/detalles-lote`, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
            body: JSON.stringify(detUpd)
          });
        }
        const r = await fetch(`/api/v1/subastas/${encodeURIComponent(lotId)}/activar`, {
          method: 'POST',
          headers: { Authorization: `Bearer ${state.authToken}` }
        });
        if (r.ok || r.status === 204) {
          await cargarCatalogoSubastas();
          if (state.subastaId === lotId) await sincronizarEstadoInicial();
          renderizarTablaVerificacionLotes();
          mostrarFeedbackDialog('adminFeedbackMsg', `✓ Bien #${lotId} verificado oficialmente y abierto en Sala en Vivo.`, 'success');
        } else {
          mostrarFeedbackDialog('adminFeedbackMsg', `No se pudo activar el lote #${lotId}.`, 'error');
        }
      });
    });

    tbody.querySelectorAll('[data-lot-inspect]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const lotId = btn.getAttribute('data-lot-inspect');
        adminDialog.close();
        await irASalaDeBien(lotId);
        abrirModalLote('detalles');
      });
    });

    tbody.querySelectorAll('[data-lot-open]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const lotId = btn.getAttribute('data-lot-open');
        adminDialog.close();
        await irASalaDeBien(lotId);
      });
    });
  }

  const ACTOR_ROLE_DESCRIPTIONS = {
    POSTOR: {
      title: 'Permisos del Actor: POSTOR (Comprador)',
      desc: 'Activa garantías reembolsables (10%), emite ofertas en tiempo real, usa el chat de sala y guarda subastas en su agenda.'
    },
    VENDEDOR: {
      title: 'Permisos del Actor: VENDEDOR (Consignante)',
      desc: 'Sube hasta 5 fotografías reales, precio base/reserva y certificados de sus bienes para revisión oficial y posee vitrina pública.'
    },
    MARTILLERO: {
      title: 'Permisos del Actor: MARTILLERO (Director Oficial)',
      desc: 'Revisa y publica bienes consignados en Curaduría, conduce el conteo "¡A la una, a las dos!" y adjudica lotes en vivo.'
    },
    ADMIN: {
      title: 'Permisos del Actor: ADMIN (Gobernanza Total)',
      desc: 'Controla políticas de verificación de correo, crea/edita/suspende usuarios, asigna todos los roles, aprueba KYC y verifica bienes.'
    }
  };

  function actualizarResumenPermisosActorModal() {
    const rol = document.getElementById('actorRoleSelect')?.value || 'POSTOR';
    const info = ACTOR_ROLE_DESCRIPTIONS[rol] || ACTOR_ROLE_DESCRIPTIONS.POSTOR;
    const tEl = document.getElementById('actorRoleSummaryTitle');
    const dEl = document.getElementById('actorRoleSummaryDesc');
    if (tEl) tEl.textContent = info.title;
    if (dEl) dEl.textContent = info.desc;
  }

  document.getElementById('actorRoleSelect')?.addEventListener('change', actualizarResumenPermisosActorModal);

  const adminActorDialog = document.getElementById('adminActorDialog');
  state.adminUsersCache = [];

  function abrirModalActorAdmin(userObj = null) {
    if (!adminActorDialog) return;
    document.getElementById('adminActorFeedbackMsg')?.classList.add('hidden');
    const isEdit = Boolean(userObj && userObj.id);

    document.getElementById('actorEditUserId').value = isEdit ? userObj.id : '';
    document.getElementById('adminActorEyebrow').textContent = isEdit ? `GESTIÓN INTEGRAL • #${userObj.id}` : 'ALTA DIRECTA DE ACTOR';
    document.getElementById('adminActorDialogTitle').textContent = isEdit ? `Editar Actor: ${userObj.name}` : 'Registrar Nuevo Actor o Usuario';
    document.getElementById('actorNameInput').value = isEdit ? (userObj.name || '') : '';
    document.getElementById('actorEmailInput').value = isEdit ? (userObj.email || '') : '';
    document.getElementById('actorRoleSelect').value = isEdit
      ? (userObj.status === 'PENDIENTE' && userObj.requested_role ? userObj.requested_role : (userObj.role || 'POSTOR'))
      : 'VENDEDOR';
    document.getElementById('actorStatusSelect').value = isEdit ? (userObj.status || 'ACTIVO') : 'ACTIVO';
    document.getElementById('actorDocInput').value = isEdit ? (userObj.documento_identidad || '') : '';
    document.getElementById('actorPhoneInput').value = isEdit ? (userObj.telefono || '') : '';
    document.getElementById('actorWalletInput').value = isEdit ? (userObj.wallet_address || '') : '';
    document.getElementById('actorBioInput').value = isEdit ? (userObj.bio || '') : '';

    const pwdInput = document.getElementById('actorPasswordInput');
    const pwdLabel = document.getElementById('actorPasswordLabel');
    pwdInput.value = '';
    pwdInput.required = !isEdit;
    pwdInput.placeholder = isEdit ? 'Dejar vacío para conservar su contraseña actual' : 'Mínimo 8 caracteres';
    if (pwdLabel) {
      pwdLabel.textContent = isEdit ? 'Restablecer Contraseña (Opcional)' : 'Contraseña Inicial (mín. 8 caracteres)';
    }

    document.getElementById('actorEmailVerifiedChk').checked = isEdit ? Boolean(userObj.email_verificado) : true;
    document.getElementById('actorKycApprovedChk').checked = isEdit ? Boolean(userObj.kyc_aprobado) : true;
    document.getElementById('actorEditExtraActions')?.classList.toggle('hidden', !isEdit);
    document.getElementById('btnSaveActorSubmit').textContent = isEdit ? 'Guardar Cambios del Actor' : 'Crear y Habilitar Actor';

    actualizarResumenPermisosActorModal();
    adminActorDialog.showModal();
  }

  document.getElementById('btnOpenCreateActorModal')?.addEventListener('click', () => abrirModalActorAdmin(null));

  document.getElementById('adminActorForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const editId = document.getElementById('actorEditUserId').value.trim();
    const pwdVal = document.getElementById('actorPasswordInput').value;
    const payload = {
      name: document.getElementById('actorNameInput').value.trim(),
      email: document.getElementById('actorEmailInput').value.trim(),
      rol: document.getElementById('actorRoleSelect').value,
      estado: document.getElementById('actorStatusSelect').value,
      documento_identidad: document.getElementById('actorDocInput').value.trim(),
      telefono: document.getElementById('actorPhoneInput').value.trim(),
      wallet_address: document.getElementById('actorWalletInput').value.trim(),
      bio: document.getElementById('actorBioInput').value.trim(),
      email_verificado: Boolean(document.getElementById('actorEmailVerifiedChk').checked),
      kyc_aprobado: Boolean(document.getElementById('actorKycApprovedChk').checked)
    };
    if (!editId || pwdVal.trim() !== '') {
      payload.password = pwdVal;
    }

    const url = editId ? `/api/v1/admin/users/${encodeURIComponent(editId)}` : '/api/v1/admin/users';
    const method = editId ? 'PATCH' : 'POST';
    const res = await fetch(url, {
      method,
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
      body: JSON.stringify(payload)
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog('adminActorFeedbackMsg', data.message || data.error || 'No se pudo guardar el actor.', 'error');
      return;
    }

    adminActorDialog.close();
    await cargarUsuariosAdmin();
    mostrarFeedbackDialog(
      'adminFeedbackMsg',
      editId
        ? `✓ Actor ${data.name} (${data.role}) actualizado correctamente.`
        : `✓ Nuevo actor ${data.name} creado con rol ${data.role} y estado ${data.status}.`,
      'success'
    );
  });

  document.getElementById('btnAdminActorSendOtp')?.addEventListener('click', async () => {
    const uid = document.getElementById('actorEditUserId').value.trim();
    if (!uid) return;
    const res = await fetch(`/api/v1/admin/users/${encodeURIComponent(uid)}/send-verification`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${state.authToken}` }
    });
    const d = await res.json().catch(() => ({}));
    if (!res.ok) {
      mostrarFeedbackDialog('adminActorFeedbackMsg', d.message || 'No se pudo generar el código OTP.', 'error');
      return;
    }
    const extra = d.codigo_asistido ? ` Código de soporte: ${d.codigo_asistido}` : '';
    mostrarFeedbackDialog('adminActorFeedbackMsg', `Código OTP de 6 dígitos enviado (${d.modo_entrega}).${extra}`, 'success');
  });

  document.getElementById('btnAdminActorDelete')?.addEventListener('click', async () => {
    const uid = document.getElementById('actorEditUserId').value.trim();
    if (!uid) return;
    const res = await fetch(`/api/v1/admin/users/${encodeURIComponent(uid)}`, {
      method: 'DELETE',
      headers: { Authorization: `Bearer ${state.authToken}` }
    });
    if (res.status === 204) {
      adminActorDialog.close();
      await cargarUsuariosAdmin();
      mostrarFeedbackDialog('adminFeedbackMsg', `Cuenta ${uid} eliminada del registro.`, 'success');
      return;
    }
    const d = await res.json().catch(() => ({}));
    mostrarFeedbackDialog('adminActorFeedbackMsg', d.message || d.error || 'No se pudo eliminar la cuenta.', 'error');
  });

  function actualizarEstadisticasUsuariosAdmin(allUsers) {
    const list = Array.isArray(allUsers) ? allUsers : [];
    const setNum = (id, val) => {
      const el = document.getElementById(id);
      if (el) el.textContent = String(val);
    };
    setNum('statTotalUsers', list.length);
    setNum('statPendingUsers', list.filter((u) => u.status === 'PENDIENTE' || !u.email_verificado).length);
    setNum('statBidders', list.filter((u) => u.role === 'POSTOR').length);
    setNum('statSellers', list.filter((u) => u.role === 'VENDEDOR').length);
    setNum('statAuctioneers', list.filter((u) => u.role === 'MARTILLERO').length);
    setNum('statAdmins', list.filter((u) => u.role === 'ADMIN').length);
  }

  async function cargarUsuariosAdmin() {
    const params = new URLSearchParams();
    const rf = document.getElementById('adminFilterRole').value;
    const sf = document.getElementById('adminFilterStatus').value;
    if (rf) params.set('rol', rf);
    if (sf) params.set('estado', sf);

    const res = await fetch(`/api/v1/admin/users?${params.toString()}`, {
      headers: { Authorization: `Bearer ${state.authToken}` }
    });
    if (!res.ok) {
      mostrarFeedbackDialog('adminFeedbackMsg', 'Tu sesión no cuenta con permisos de Administrador o expiró; vuelve a iniciar sesión.', 'error');
      return;
    }
    const users = await res.json();
    state.adminUsersCache = Array.isArray(users) ? users : [];
    if (!rf && !sf) {
      actualizarEstadisticasUsuariosAdmin(state.adminUsersCache);
    } else {
      fetch('/api/v1/admin/users', { headers: { Authorization: `Bearer ${state.authToken}` } })
        .then((r) => (r.ok ? r.json() : null))
        .then((all) => { if (all) actualizarEstadisticasUsuariosAdmin(all); })
        .catch(() => {});
    }
    renderizarTablaUsuariosAdminFiltrada();
  }

  function renderizarTablaUsuariosAdminFiltrada() {
    const tbody = document.getElementById('adminUsersTableBody');
    if (!tbody) return;
    tbody.innerHTML = '';

    const q = (document.getElementById('adminUserSearchInput')?.value || '').trim().toLowerCase();
    const ef = document.getElementById('adminFilterEmailVerified')?.value || '';

    const filtrados = (state.adminUsersCache || []).filter((u) => {
      if (ef === 'VERIFICADO' && !u.email_verificado) return false;
      if (ef === 'SIN_VERIFICAR' && u.email_verificado) return false;
      if (!q) return true;
      const hay = `${u.name || ''} ${u.email || ''} ${u.documento_identidad || ''} ${u.telefono || ''} ${u.role || ''} ${u.requested_role || ''}`.toLowerCase();
      return hay.includes(q);
    });

    if (filtrados.length === 0) {
      const tr = document.createElement('tr');
      tr.innerHTML = `<td colspan="6">No se encontraron usuarios o actores con ese criterio.</td>`;
      tbody.appendChild(tr);
      return;
    }

    filtrados.forEach((u) => {
      const reqRole = u.requested_role || u.role || 'POSTOR';
      const initialSelectRole = u.status === 'PENDIENTE' && u.requested_role ? u.requested_role : u.role;
      const emailBadge = u.email_verificado
        ? `<span class="kyc-pill-ok">Correo OK</span>`
        : `<span class="kyc-pill-pending">Sin validar</span>`;
      const kycBadge = u.kyc_aprobado
        ? `<span class="kyc-pill-ok">KYC OK</span>`
        : `<span class="kyc-pill-pending">Sin KYC</span>`;

      const tr = document.createElement('tr');
      tr.innerHTML = `
        <th scope="row">
          <div>${escaparHTML(u.name)}</div>
          <div style="font-size:0.72rem; color:var(--text-muted); font-weight:400;">${escaparHTML(u.email)}</div>
        </th>
        <td>${escaparHTML(u.documento_identidad || '-')} • ${escaparHTML(u.telefono || '-')}</td>
        <td><span class="tier-pill">${escaparHTML(reqRole)}</span></td>
        <td>
          <select class="admin-role-select brand-select" data-user-id="${escaparHTML(u.id)}" aria-label="Designar rol para ${escaparHTML(u.name)}">
            <option value="POSTOR" ${initialSelectRole === 'POSTOR' ? 'selected' : ''}>POSTOR (Comprador)</option>
            <option value="VENDEDOR" ${initialSelectRole === 'VENDEDOR' ? 'selected' : ''}>VENDEDOR (Consignante)</option>
            <option value="MARTILLERO" ${initialSelectRole === 'MARTILLERO' ? 'selected' : ''}>MARTILLERO (Director)</option>
            <option value="ADMIN" ${initialSelectRole === 'ADMIN' ? 'selected' : ''}>ADMIN (Gobernanza)</option>
          </select>
        </td>
        <td>
          <div><strong>${escaparHTML(u.status)}</strong></div>
          <div style="margin-top:4px; display:flex; gap:4px; flex-wrap:wrap;">${emailBadge} ${kycBadge}</div>
        </td>
        <td>
          <div class="admin-action-group">
            <button type="button" class="btn-table-act approve" data-action="approve" data-id="${escaparHTML(u.id)}">Verificar y Activar</button>
            <button type="button" class="btn-pill-quick" data-action="manage" data-id="${escaparHTML(u.id)}">Gestionar</button>
            ${!u.email_verificado
              ? `<button type="button" class="btn-pill-quick" data-action="send-otp" data-id="${escaparHTML(u.id)}">Código OTP</button>`
              : ''}
            <button type="button" class="btn-table-act suspend" data-action="suspend" data-id="${escaparHTML(u.id)}">Suspender</button>
            <button type="button" class="btn-table-act block" data-action="block" data-id="${escaparHTML(u.id)}">Bloquear</button>
          </div>
        </td>
      `;
      tbody.appendChild(tr);
    });

    tbody.querySelectorAll('.admin-role-select').forEach((sel) => {
      sel.addEventListener('change', async (ev) => {
        const uid = ev.target.getAttribute('data-user-id');
        const nuevoRol = ev.target.value;
        const r = await fetch(`/api/v1/admin/users/${encodeURIComponent(uid)}/role`, {
          method: 'PATCH',
          headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
          body: JSON.stringify({ rol: nuevoRol })
        });
        if (r.ok) {
          mostrarFeedbackDialog('adminFeedbackMsg', `✓ Rol actualizado a ${nuevoRol}. Pulsa "Verificar y Activar" si la cuenta aún está PENDIENTE.`, 'success');
          await cargarUsuariosAdmin();
        } else {
          const errD = await r.json().catch(() => ({}));
          mostrarFeedbackDialog('adminFeedbackMsg', errD.message || 'No se pudo cambiar el rol.', 'error');
        }
      });
    });

    tbody.querySelectorAll('[data-action]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const action = btn.getAttribute('data-action');
        const uid = btn.getAttribute('data-id');
        const row = btn.closest('tr');
        const roleSelect = row?.querySelector('.admin-role-select');
        const chosenRole = roleSelect?.value || 'POSTOR';

        if (action === 'manage') {
          const found = (state.adminUsersCache || []).find((x) => x.id === uid);
          if (found) abrirModalActorAdmin(found);
          return;
        }

        if (action === 'send-otp') {
          const rOtp = await fetch(`/api/v1/admin/users/${encodeURIComponent(uid)}/send-verification`, {
            method: 'POST',
            headers: { Authorization: `Bearer ${state.authToken}` }
          });
          const dOtp = await rOtp.json().catch(() => ({}));
          if (rOtp.ok) {
            const codeTxt = dOtp.codigo_asistido ? ` (Código asistido: ${dOtp.codigo_asistido})` : '';
            mostrarFeedbackDialog('adminFeedbackMsg', `Código OTP de 6 dígitos enviado al usuario ${uid} vía ${dOtp.modo_entrega}.${codeTxt}`, 'success');
          } else {
            mostrarFeedbackDialog('adminFeedbackMsg', dOtp.message || 'No se pudo enviar el código OTP.', 'error');
          }
          return;
        }

        if (action === 'approve') {
          await fetch(`/api/v1/admin/users/${encodeURIComponent(uid)}/role`, {
            method: 'PATCH',
            headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
            body: JSON.stringify({ rol: chosenRole })
          });
          await fetch(`/api/v1/admin/users/${encodeURIComponent(uid)}/status`, {
            method: 'PATCH',
            headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
            body: JSON.stringify({ estado: 'ACTIVO', kyc_aprobado: true })
          });
          mostrarFeedbackDialog('adminFeedbackMsg', `✓ Usuario ${uid} activado con KYC aprobado y rol ${chosenRole}.`, 'success');
        } else if (action === 'suspend') {
          await fetch(`/api/v1/admin/users/${encodeURIComponent(uid)}/status`, {
            method: 'PATCH',
            headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
            body: JSON.stringify({ estado: 'SUSPENDIDO', kyc_aprobado: false })
          });
          mostrarFeedbackDialog('adminFeedbackMsg', `Cuenta ${uid} suspendida temporalmente.`, 'success');
        } else if (action === 'block') {
          await fetch(`/api/v1/admin/users/${encodeURIComponent(uid)}/status`, {
            method: 'PATCH',
            headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
            body: JSON.stringify({ estado: 'BLOQUEADO', kyc_aprobado: false })
          });
          mostrarFeedbackDialog('adminFeedbackMsg', `Cuenta ${uid} bloqueada.`, 'success');
        }
        await cargarUsuariosAdmin();
      });
    });
  }

  // Garantía Reembolsable
  async function sincronizarGarantiaActivaBackend() {
    if (!state.authToken) {
      state.garantiaActiva = null;
      actualizarGuiaPersonalEnSala();
      return;
    }
    try {
      const res = await fetch(`/api/v1/subastas/${state.subastaId}/garantias/me`, {
        headers: { Authorization: `Bearer ${state.authToken}` }
      });
      if (res.ok) {
        const g = await res.json();
        state.garantiaActiva = g;
        elEscrowBadge.textContent = `Garantía: S/. ${formatearNumero(g.monto)} (${g.estado})`;
        document.getElementById('guaranteeStatusNote').innerHTML =
          `✓ <strong>Garantía Activa:</strong> Tienes S/. ${formatearNumero(g.monto)} reservados de forma reembolsable para ofertar en este bien.`;
      } else {
        state.garantiaActiva = null;
        actualizarCabeceraUsuario();
      }
    } catch (_) {}
    actualizarGuiaPersonalEnSala();
  }

  async function prepararStripePaymentIntent() {
    const reqDefault = Math.round((state.precioBase || 45000) * 0.1);
    document.getElementById('stripeSummaryAuction').textContent = state.subastaActual?.titulo || state.subastaId;
    document.getElementById('stripeSummaryAmount').textContent = `S/. ${formatearNumero(reqDefault)}`;
    document.getElementById('stripeHoldAmountInput').value = reqDefault;
    document.getElementById('stripeCardHolder').value = state.usuarioActual?.name || '';

    if (!state.authToken) {
      document.getElementById('stripeSummaryIntentId').textContent = 'Inicia sesión para continuar';
      return;
    }

    const res = await fetch(`/api/v1/subastas/${state.subastaId}/garantias/stripe-intent`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
      body: JSON.stringify({ monto: reqDefault })
    });
    const data = await res.json().catch(() => ({}));
    if (res.ok) {
      state.stripeIntentActual = data;
      document.getElementById('stripeSummaryAmount').textContent = `S/. ${formatearNumero(data.monto_requerido)}`;
      document.getElementById('stripeSummaryIntentId').textContent = data.payment_intent_id;
      document.getElementById('stripeHoldAmountInput').value = data.monto_retencion || data.monto_requerido;
    }
  }

  async function abrirModalStripe() {
    stripeDialog.showModal();
    await prepararStripePaymentIntent();
  }

  document.getElementById('btnOpenStripeModal')?.addEventListener('click', abrirModalStripe);
  document.getElementById('btnOpenStripeNav')?.addEventListener('click', abrirModalStripe);
  document.getElementById('btnRecalcStripeIntent')?.addEventListener('click', prepararStripePaymentIntent);

  document.getElementById('stripeGuaranteeForm')?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const monto = Number(document.getElementById('stripeHoldAmountInput').value) || Math.round(state.precioBase * 0.1);
    const res = await fetch(`/api/v1/subastas/${state.subastaId}/garantias`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${state.authToken}` },
      body: JSON.stringify({
        monto,
        payment_intent_id: state.stripeIntentActual?.payment_intent_id || ''
      })
    });
    const data = await res.json().catch(() => ({}));
    if (res.ok) {
      state.garantiaActiva = data;
      actualizarCabeceraUsuario();
      await sincronizarGarantiaActivaBackend();
      stripeDialog.close();
      mostrarToast(`Garantía reembolsable RETENIDA (S/. ${formatearNumero(data.monto)}).`, 'success');
    } else {
      mostrarFeedbackDialog('stripeFeedbackMsg', `No se pudo confirmar: ${data.error || res.statusText}`, 'error');
    }
  });

  // ---------------------------------------------------------------------------
  // 11. ASISTENTE GEMINI FLOTANTE DINÁMICO Y DRAWER LATERAL
  // ---------------------------------------------------------------------------
  document.getElementById('btnDismissAiBubble')?.addEventListener('click', () => {
    document.getElementById('aiGreetingBubble')?.classList.add('hidden');
  });

  document.querySelectorAll('[data-ai-quick]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      document.getElementById('aiGreetingBubble')?.classList.add('hidden');
      await assistantDrawerApi.open();
      enviarConsultaAsistente(btn.getAttribute('data-ai-quick'));
    });
  });

  document.querySelectorAll('[data-assistant-goto]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const target = btn.getAttribute('data-assistant-goto');
      assistantDrawerApi.close();
      cambiarVistaActiva(target);
    });
  });

  function inicializarDrawerAsistente() {
    const drawer = document.getElementById('aiAssistantDrawer');
    const scroller = drawer?.querySelector('.Drawer-scroller');
    const sheet = drawer?.querySelector('.Drawer-sheet');
    const closeBtn = document.getElementById('btnCloseAiDrawer');
    const openTriggers = [
      document.getElementById('btnOpenAiDrawer'),
      document.getElementById('btnFloatingAiAssistant'),
      document.getElementById('btnOpenAiFromCard'),
      document.getElementById('btnOpenAiFromSocial')
    ].filter(Boolean);

    if (!drawer || !scroller || !sheet) {
      return { open: async () => {}, close: () => {} };
    }

    const setExpanded = (val) => {
      openTriggers.forEach((b) => {
        if (b.hasAttribute('aria-expanded')) b.setAttribute('aria-expanded', String(val));
      });
    };

    async function openDrawer() {
      document.getElementById('aiGreetingBubble')?.classList.add('hidden');
      if (!drawer.open) drawer.showModal();
      actualizarContextoAsistente();

      if (!CSS.supports('scroll-initial-target', 'nearest')) {
        scroller.scrollTo({ left: 0, behavior: 'instant' });
        await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
      }
      scroller.scrollTo({ left: scroller.scrollWidth, behavior: 'auto' });
    }

    function closeDrawer() {
      if (!drawer.open) return;
      scroller.scrollTo({ left: 0, behavior: 'auto' });
    }

    if (!CSS.supports('animation-timeline: scroll()')) {
      scroller.addEventListener('scroll', () => {
        const w = sheet.offsetWidth || 1;
        drawer.style.setProperty('--drawer-backdrop', String(Math.min(1, Math.max(0, scroller.scrollLeft / w))));
      });
    }

    const visibleThreshold = 1 / Math.max(window.innerWidth, 320);
    const observer = new IntersectionObserver(
      (entries) => {
        const entry = entries.at(-1);
        if (!entry) return;
        if (entry.intersectionRatio < visibleThreshold && drawer.open) {
          drawer.close();
          setExpanded(false);
        } else if (entry.intersectionRatio >= 0.98 && drawer.open) {
          setExpanded(true);
        }
      },
      { root: drawer, threshold: [visibleThreshold, 0.98, 1] }
    );
    observer.observe(sheet);

    openTriggers.forEach((b) => b.addEventListener('click', openDrawer));
    closeBtn?.addEventListener('click', closeDrawer);
    drawer.addEventListener('click', (ev) => {
      if (!sheet.contains(ev.target)) closeDrawer();
    });
    drawer.addEventListener('cancel', (ev) => {
      if (ev.cancelable) {
        ev.preventDefault();
        closeDrawer();
      }
    });

    return { open: openDrawer, close: closeDrawer };
  }

  function actualizarContextoAsistente() {
    const elCtx = document.getElementById('aiLiveContextText');
    if (!elCtx) return;
    const titulo = state.subastaActual?.titulo || 'Cronograma general';
    elCtx.textContent = `Bien activo: ${titulo} • S/. ${formatearNumero(state.precioActual)}`;
  }

  function agregarMensajeChat(rol, texto, etiqueta = '') {
    const container = document.getElementById('aiChatMessages');
    if (!container) return;

    const bubble = document.createElement('div');
    bubble.className = `ai-msg ${rol === 'user' ? 'user' : 'assistant'}`;

    const author = document.createElement('div');
    author.className = 'ai-msg-author';
    author.textContent = rol === 'user' ? 'Tú' : (etiqueta || 'Asistente LiveBid');

    const body = document.createElement('div');
    body.className = 'ai-msg-text';
    String(texto).split(/(\*\*[^*]+\*\*)/g).forEach((part) => {
      if (part.startsWith('**') && part.endsWith('**') && part.length > 4) {
        const strong = document.createElement('strong');
        strong.textContent = part.slice(2, -2);
        body.appendChild(strong);
      } else {
        body.appendChild(document.createTextNode(part));
      }
    });

    bubble.append(author, body);
    container.appendChild(bubble);
    container.scrollTop = container.scrollHeight;
  }

  async function enviarConsultaAsistente(mensajeRaw) {
    const mensaje = String(mensajeRaw || '').trim();
    if (!mensaje) return;

    const input = document.getElementById('aiChatInput');
    const sendBtn = document.getElementById('btnSendAiChat');
    const badge = document.getElementById('aiProviderBadge');

    if (input) input.value = '';
    agregarMensajeChat('user', mensaje);
    if (sendBtn) sendBtn.disabled = true;
    if (badge) badge.textContent = 'Escribiendo...';

    try {
      const res = await fetch('/api/v1/ia/asistente', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          mensaje,
          subasta_id: state.subastaId,
          rol_usuario: obtenerRolUsuario(),
          nombre_usuario: state.usuarioActual?.name || 'Visitante',
          tiene_garantia: Boolean(state.garantiaActiva && state.garantiaActiva.estado === 'RETENIDA'),
          historial: state.aiHistory.slice(-6)
        })
      });
      const data = await res.json().catch(() => ({}));
      if (res.ok && data.respuesta) {
        agregarMensajeChat('assistant', data.respuesta, data.modo_local ? 'Asistente LiveBid' : 'Asistente LiveBid • Gemini');
        if (badge) badge.textContent = data.modo_local ? 'En línea' : 'Gemini Activo';
        state.aiHistory.push({ rol: 'user', texto: mensaje }, { rol: 'assistant', texto: data.respuesta });
      } else {
        agregarMensajeChat('assistant', 'No pude procesar tu mensaje en este instante, intenta nuevamente.');
        if (badge) badge.textContent = 'En línea';
      }
    } catch (_) {
      agregarMensajeChat('assistant', 'Error temporal de conexión.');
      if (badge) badge.textContent = 'En línea';
    } finally {
      if (sendBtn) sendBtn.disabled = false;
    }
  }

  document.getElementById('aiChatForm')?.addEventListener('submit', (e) => {
    e.preventDefault();
    const input = document.getElementById('aiChatInput');
    if (input?.value.trim()) enviarConsultaAsistente(input.value);
  });

  document.querySelectorAll('#aiSuggestionChips [data-ai-prompt]').forEach((chip) => {
    chip.addEventListener('click', () => enviarConsultaAsistente(chip.getAttribute('data-ai-prompt')));
  });

  // ---------------------------------------------------------------------------
  // 12. VALIDACIÓN ACCESIBLE POS-INTERACCIÓN Y UTILIDADES
  // ---------------------------------------------------------------------------
  function inicializarValidacionAccesible() {
    const linkError = (el, shown) => {
      const errorId = el.dataset?.error;
      if (!errorId) return;
      const ids = (el.getAttribute('aria-describedby') || '').split(/\s+/).filter((id) => id && id !== errorId);
      if (shown) ids.push(errorId);
      if (ids.length) el.setAttribute('aria-describedby', ids.join(' '));
      else el.removeAttribute('aria-describedby');
    };

    if (!CSS.supports('selector(:user-invalid)')) {
      const dirty = new WeakMap();
      const upd = (input) => {
        const ok = input.validity.valid;
        input.classList.toggle('user-invalid-fallback', !ok);
        input.setAttribute('aria-invalid', ok ? 'false' : 'true');
        linkError(input, !ok);
      };
      document.addEventListener('blur', (e) => {
        const st = dirty.get(e.target) || {};
        st.b = true;
        dirty.set(e.target, st);
        if (st.i && e.target.checkValidity) upd(e.target);
      }, true);
      document.addEventListener('input', (e) => {
        const st = dirty.get(e.target) || {};
        st.i = true;
        dirty.set(e.target, st);
        if (st.b && e.target.checkValidity) upd(e.target);
      });
      return;
    }

    const syncAria = (el) => {
      if (!el?.matches?.('input, select, textarea')) return;
      const inv = el.matches(':user-invalid');
      el.setAttribute('aria-invalid', inv ? 'true' : 'false');
      linkError(el, inv);
    };

    document.querySelectorAll('input, select, textarea').forEach(syncAria);
    document.addEventListener('blur', (e) => syncAria(e.target), true);
    document.addEventListener('input', (e) => syncAria(e.target));
    document.addEventListener('invalid', (e) => syncAria(e.target), true);
  }

  function inicialesDeNombre(nombre) {
    return String(nombre || 'US')
      .split(' ')
      .filter(Boolean)
      .map((p) => p[0])
      .join('')
      .slice(0, 2)
      .toUpperCase() || 'US';
  }

  function formatearNumero(num) {
    return Number(num || 0).toLocaleString('es-PE');
  }

  function escaparHTML(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function mostrarToast(mensaje, tipo = 'success') {
    elFeedbackToast.textContent = mensaje;
    elFeedbackToast.className = `feedback-toast ${tipo}`;
    elFeedbackToast.classList.remove('hidden');
    clearTimeout(elFeedbackToast.toastTimer);
    elFeedbackToast.toastTimer = setTimeout(() => {
      elFeedbackToast.classList.add('hidden');
    }, 4500);
  }

  await procesarEnlacesSeguridadEnURL();
});
