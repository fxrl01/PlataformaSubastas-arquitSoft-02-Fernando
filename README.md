# LiveBid — Plataforma de Subastas en Tiempo Real

> **Enfoque de Diseño:** Software Design Description (SDD) · Monolito Modular Hexagonal (Clean Architecture) · Modelo C4 · Go 1.23+ & PostgreSQL 16

---

## 📌 Descripción del Sistema

**LiveBid** es una plataforma transaccional de subastas en vivo de alto rendimiento y confianza cero (**Zero-Trust**), diseñada bajo una arquitectura de **Monolito Modular Hexagonal en Go 1.23+**. Permite la concurrencia masiva de postores durante el conteo final del martillo garantizando:

- **Gobernanza estricta por roles (`RBAC`) y KYC:** Separación formal de responsabilidades entre **Administrador (`ADMIN`)**, **Martillero Oficial (`MARTILLERO`)**, **Vendedor/Consignante (`VENDEDOR`)** y **Postor (`POSTOR`)**, con invalidación reactiva en caché (`CachedUserRepository`).
- **Custodia financiera preventiva (Escrow con Stripe & Web3):** Retención de fondos en tarjeta vía **Stripe `PaymentIntents` (`capture_method: manual`)** antes de habilitar pujas, captura automática al ganador (`Capture`), liberación inmediata a no ganadores (`Cancel`) y soporte híbrido de colateral on-chain (`Base L2`).
- **Resolución atómica y baja latencia (`< 25 ms` local):** Eliminación de condiciones de carrera mediante semáforos distribuidos en memoria (**Redis `SETNX`** de `1.5s` con liberación Lua), bloqueo pesimista ACID en **PostgreSQL 16 (`SELECT ... FOR UPDATE`)** y difusión multiplexada $O(1)$ por sala vía **WebSockets (`AuctionRoomHub`)**.
- **Inteligencia Artificial resiliente y Agentes Autónomos:** Evaluación crediticia dinámica con **Google Gemini** protegida por un **`CircuitBreaker`** (`150 ms` con *fallback* determinista local), enrutador multi-modelo en caliente (`MultiModelRouter`), detección asíncrona de anomalías y delegación de **Auto-Puja** con límite presupuestario (`max_cap`).
- **Trazabilidad legal y criptográfica inmutable:** Cadena de hashes `SHA-256` por puja, árbol de Merkle verificable (`MerkleRoot` + `MerkleProof`), firmas tipadas `EIP-712` y ficha pericial/encargado oficial en `JSONB`.

---

## 📂 Estructura del Repositorio (Docs-as-Code)

El repositorio separa formalmente la especificación arquitectónica (`docs/`) de la implementación en producción (`tecnologia/`):

```text
PlataformaSubastas-arquitSoft-02-Fernando/
├── docs/
│   ├── 01-analisis-de-sistema/             # Requisitos, actores, RNF, drivers, ADRs y escenarios SEI
│   │   ├── 01-actores.md
│   │   ├── 02-historias-de-usuario.md
│   │   ├── 03-requisitos-funcionales.md
│   │   ├── 04-atributos-de-calidad.md      # Atributos de calidad (AC01-AC08) + RNF (RNF-01 a RNF-08)
│   │   ├── 05-restricciones.md
│   │   ├── 06-drivers-arquitectonicos.md
│   │   ├── 07-decisiones-arquitectonicas.md
│   │   └── 08-escenarios-atributos-calidad.md
│   ├── 02-arquitectura-software/           # Estilo arquitectónico, 6 módulos y visor interactivo
│   │   ├── arquitectura-inicial.md
│   │   ├── componentes-arquitectonicos.md
│   │   ├── estilo-arquitectonico.md
│   │   ├── enfoque-aquitectonico.md
│   │   ├── livebid-arquitectura.architecture.json
│   │   └── livebid-arquitectura.html       # Diagrama interactivo explorable
│   ├── 03-diseño-de-software/              # SDD: diseño interno, BD/caché, patrones GoF/Cloud y SOLID
│   │   ├── analisis-bd-y-estrategia-cache.md
│   │   └── diseño-interno/
│   │       ├── diseño-interno-de-modulos.md
│   │       ├── patrones-de-diseño.md
│   │       └── principios-de-diseño.md
│   ├── 04-modelo-c4/                       # Niveles 1 al 4 de Simon Brown
│   │   ├── Nivel1-DiagramadeContextodelSistema.md
│   │   ├── Nivel2-DiagramadeContenedores.md
│   │   ├── Nivel3-Diagrama-de-Componentes.md
│   │   └── Nivel4-DiagramadeCodigo.md
│   ├── 05-api-openapi/                     # Guía e integración OpenAPI 3.0.3 / Swagger UI
│   │   └── documentacion-openapi-swagger.md
│   └── 06-validacion-atributos-calidad/    # Evidencias cuantitativas AC01-AC08, RNF y SEI
│       └── evidencias-validacion-atributos-calidad.md
├── tecnologia/
│   ├── livebid-backend/                    # Backend Principal en Go 1.23+ (Clean/Hexagonal Architecture)
│   │   ├── cmd/server/main.go              # Punto de entrada, DI, rutas HTTP/WS y Scheduler
│   │   └── internal/
│   │       ├── core/domain/                # Entidades puras, máquina de estados y puertos (Ports)
│   │       ├── core/services/              # Casos de uso (Auth, Catálogo, Pujas, Garantías, IA, Web3)
│   │       └── adapters/                   # Handlers HTTP/WS, Postgres, Redis, Stripe, Gemini IA, Web3
│   └── boilerplate-clean-arquitecture/     # Cliente Web SPA (public/) + Referencia histórica TypeScript
│       ├── public/                         # Interfaz SPA reactiva por rol (index.html, app.js, styles.css)
│       └── src/app/                        # Prototipo inicial de reglas de dominio en TypeScript
├── specs/                                  # 24 especificaciones incrementales SDD (001 a 024)
├── tests/                                  # Laboratorio Integral de Calidad 360° (7 suites + runner maestro)
│   ├── coverage/                           # Cobertura unificada Go (-race) + Jest (100% global)
│   ├── e2e/                                # Flujo transaccional real con 2 navegadores + WS + Merkle
│   ├── ui/                                 # Modo Claro/Oscuro, WCAG 2.2 y barra móvil desde 320px
│   ├── security/                           # Pentesting OWASP DAST (401, 403, 429, 413, XSS/SQLi)
│   ├── load/                               # Rampas k6 progresivas (155, 2,000 y 5,000 VUs)
│   ├── stress/                             # Estrés por pico súbito Anti-Sniping (k6 Spike)
│   ├── resilience/                         # Chaos/Failover HA (caída en caliente con 0% downtime)
│   └── run-all-tests.sh                    # Ejecutor maestro automatizado de las suites
├── deploy/
│   └── azure/                              # Aprovisionamiento automático VM Azure + Túnel/DNS Cloudflare
├── .github/workflows/                      # 5 pipelines CI, CD GHCR/Azure, DevSecOps Trivy, Unit Matrix y k6
├── docker/
│   ├── init.sql                            # Esquema DDL relacional ACID en PostgreSQL 16
│   └── nginx/nginx.conf                    # Reverse Proxy least_conn, caché HTTP y failover instantáneo
├── docker-compose.yml                      # Clúster HA: Nginx + 2 Réplicas Go + PgBouncer + Postgres + Redis
├── Dockerfile                              # Build multi-stage sin privilegios (USER livebiduser)
├── .env.example                            # Plantilla completa de variables locales y de producción
└── README.md
```

---

## 🗺️ Trazabilidad Arquitectónica (SDD & Modelo C4)

| Nivel C4 | Documento | Pregunta que responde | Artefactos Clave |
| :--- | :--- | :--- | :--- |
| **Nivel 1** | [Contexto del Sistema](docs/04-modelo-c4/Nivel1-DiagramadeContextodelSistema.md) | ¿Quién usa el sistema y con qué servicios externos se conecta? | Postor, Vendedor, Martillero, Admin, **Stripe API**, **Google Gemini IA**, **Cloud Storage/KYC**, **Base L2 Web3** |
| **Nivel 2** | [Contenedores](docs/04-modelo-c4/Nivel2-DiagramadeContenedores.md) | ¿Qué aplicaciones y almacenes ejecutables existen? | Frontend Web SPA, **Monolito Modular Go (`livebid-backend`)**, **PostgreSQL 16** (Única BD ACID), **Redis 7** (Bus efímero) |
| **Nivel 3** | [Componentes](docs/04-modelo-c4/Nivel3-Diagrama-de-Componentes.md) | ¿Cómo se estructuran los 6 módulos internos del backend? | M1 Auth/RBAC, M2 Catálogo/Lote, M3 Garantías Stripe/Web3, M4 Motor Pujas/WS Hub, M5 Copiloto IA, M6 Auditoría Merkle |
| **Nivel 4** | [Código](docs/04-modelo-c4/Nivel4-DiagramadeCodigo.md) | ¿Cómo interactúan las interfaces y structs del caso de uso crítico? | Diagramas UML de dominio, secuencia atómica de puja y liquidación de garantías con Stripe |

---

## ⚙️ Estado de Implementación (7 Módulos Operativos)

El backend principal en Go ([`tecnologia/livebid-backend`](tecnologia/livebid-backend)) y el cliente SPA responsivo implementan de extremo a extremo los **7 módulos arquitectónicos**:

1. **M1 — Identidad, Roles (`RBAC`), Perfil y KYC:** Registro con rol solicitado, login con JWT + Refresh Tokens, edición de perfil (`PATCH /api/v1/auth/me`), `BootstrapAdmin` y panel administrativo (`/api/v1/admin/users/*`).
2. **M2 — Cronograma, Catálogo y Ficha del Lote:** Creación de bienes con fotografías, asignación de Martillero (`PUT /encargado`), peritaje en `JSONB` (`PUT /detalles-lote`) y cierre automático (`AuctionScheduler`).
3. **M3 — Custodia de Garantías (Stripe `PaymentIntents` Hold & Web3):** Pre-autorización bancaria (`POST /garantias/stripe-intent`), confirmación (`POST /garantias`), liquidación al cierre (`Capture` al ganador / `Cancel` a perdedores) y receptor firmado (`POST /api/v1/webhooks/stripe`).
4. **M4 — Motor de Pujas en Tiempo Real y Anti-Sniping:** Exclusión mutua en Redis (`SETNX`), persistencia transaccional con `Idempotency-Key`, extensión automática de `+30s` en los últimos `15s` y difusión WebSocket sin asignaciones dinámicas por sala (`/ws/subastas/{id}`).
5. **M5 — Riesgo IA, Asistente Contextual Gemini y Auto-Puja:** Evaluación con Google Gemini bajo `CircuitBreaker`, asistente conversacional (`/api/v1/ia/asistente`), cambio de modelo en caliente y delegación de agentes.
6. **M6 — Auditoría Criptográfica y Web3:** Verificación de firmas `EIP-712` y generación de certificados de integridad con `MerkleRoot` y `MerkleProof` (`GET /auditoria-web3`).
7. **M7 — Comunidad Social, Vitrina Sanitizada y Sala Interactiva:** Muro social persistido en PostgreSQL (`/api/v1/social/posts`), vitrina pública de vendedores sin datos privados (`/api/v1/vendedores/{id}/vitrina`), alertas y chat/reacciones en vivo por WebSocket.

---

## 🧪 Ejecución del Clúster, Laboratorio de Calidad 360° y Nube (Azure + Cloudflare)

### 1. Levantar el Clúster Completo de 6 Contenedores

```bash
cp .env.example .env
docker compose up --build -d --wait
```

### 2. Ejecutar Todas las Suites de Calidad 360° (Cobertura + E2E + UI/WCAG + OWASP + Spike + Failover)

```bash
bash tests/run-all-tests.sh
```

### 3. Exponer en Público con HTTPS/WSS vía Cloudflare o Aprovisionar VM en Microsoft Azure

- **Túnel HTTPS instantáneo con Cloudflare (sin configurar dominio previo):**
  ```bash
  bash deploy/azure/start-cloudflare-tunnel.sh
  ```
- **Guía y script automático para VM Ubuntu en Microsoft Azure (\$100 Student):** ver [`deploy/azure/README.md`](deploy/azure/README.md).

---

## 🧭 Diagrama Interactivo de Arquitectura

Para explorar la vista interactiva con zoom, trazabilidad de flujos y navegación por capas y componentes, abrir el archivo:
- [docs/02-arquitectura-software/livebid-arquitectura.html](docs/02-arquitectura-software/livebid-arquitectura.html)
