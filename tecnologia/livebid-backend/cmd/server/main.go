package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fxrl01/livebid-backend/internal/adapters/ai"
	"github.com/fxrl01/livebid-backend/internal/adapters/handlers"
	"github.com/fxrl01/livebid-backend/internal/adapters/notifications"
	"github.com/fxrl01/livebid-backend/internal/adapters/payments"
	"github.com/fxrl01/livebid-backend/internal/adapters/persistence"
	"github.com/fxrl01/livebid-backend/internal/adapters/realtime"
	"github.com/fxrl01/livebid-backend/internal/adapters/security"
	"github.com/fxrl01/livebid-backend/internal/adapters/web3"
	"github.com/fxrl01/livebid-backend/internal/core/domain"
	"github.com/fxrl01/livebid-backend/internal/core/services"
	"github.com/redis/go-redis/v9"
)

func main() {
	log.Println("=================================================================")
	log.Println(" LIVEBID — REALTIME CORE ENGINE (Go 1.23+ Clean Architecture)")
	log.Println(" Optimizado para Microsoft Azure + Cloudflare Edge (2,000+ Usuarios, < 30 MB RAM)")
	log.Println("=================================================================")

	// 1. Conexión a PostgreSQL (Pool configurado + soporte Read Replica) y migración idempotente de esquema
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is required")
	}
	poolOpts := persistence.DefaultPoolOptionsFromEnv()
	dbCtx, dbCancel := context.WithTimeout(context.Background(), 5*time.Second)
	pool, err := persistence.NewPostgresPool(dbCtx, databaseURL, poolOpts)
	dbCancel()
	if err != nil {
		log.Fatalf("open database pool: %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(context.Background()); err != nil {
		log.Fatalf("ping database: %v", err)
	}
	if err := persistence.EnsureSchema(context.Background(), pool); err != nil {
		log.Printf("advertencia en migración automática de esquema: %v", err)
	}

	readPool := pool
	readReplicaEnabled := false
	if readURL := os.Getenv("READ_DATABASE_URL"); readURL != "" && readURL != databaseURL {
		rCtx, rCancel := context.WithTimeout(context.Background(), 5*time.Second)
		if rp, rErr := persistence.NewPostgresPool(rCtx, readURL, poolOpts); rErr == nil {
			if pErr := rp.Ping(context.Background()); pErr == nil {
				readPool = rp
				readReplicaEnabled = true
				defer rp.Close()
				log.Println("Read Replica PostgreSQL conectada para consultas de catálogo/auditoría")
			} else {
				rp.Close()
				log.Printf("advertencia: READ_DATABASE_URL no responde (%v), usando pool principal", pErr)
			}
		} else {
			log.Printf("advertencia: no se pudo abrir READ_DATABASE_URL (%v), usando pool principal", rErr)
		}
		rCancel()
	}

	// 2. Conexión a Redis (Locks Atómicos + Pub/Sub + Caché Distribuida, Pool alta concurrencia)
	redisClient := redis.NewClient(&redis.Options{
		Addr:         redisAddr(os.Getenv("REDIS_URL")),
		PoolSize:     envInt("REDIS_POOL_SIZE", 128),
		MinIdleConns: envInt("REDIS_MIN_IDLE_CONNS", 16),
	})
	defer redisClient.Close()
	if err := redisClient.Ping(context.Background()).Err(); err != nil {
		log.Fatalf("ping redis: %v", err)
	}

	// 3. Seguridad, Repositorios, Caché Distribuida e Invalidación Multi-Instancia
	cacheCtx, cancelCache := context.WithCancel(context.Background())
	defer cancelCache()

	jwtIssuer, err := security.NewJWTIssuer(os.Getenv("JWT_SECRET"))
	if err != nil {
		log.Fatalf("configure jwt: %v", err)
	}
	userRepository := persistence.NewCachedUserRepository(
		persistence.NewPostgresUserRepository(pool),
		30*time.Second,
	).WithRedisInvalidation(cacheCtx, redisClient)
	auctionTTL := time.Duration(envInt("AUCTION_CACHE_TTL_SEC", 15)) * time.Second
	pgAuctionRepo := persistence.NewPostgresAuctionRepositoryWithReadPool(pool, readPool)
	auctionRepository := persistence.NewCachedAuctionRepository(
		pgAuctionRepo,
		persistence.NewRedisDistributedCache(redisClient),
		auctionTTL,
	)
	bidRepository := persistence.NewPostgresBidRepositoryWithReadPool(pool, readPool)
	guaranteeRepository := persistence.NewPostgresGuaranteeRepository(pool)
	bidLock := persistence.NewRedisBidLock(redisClient)
	bidNotifier := realtime.NewRedisBidNotifier(redisClient)

	// 4. Gateway Multi-Modelo de IA + Circuit Breaker + Detector Asíncrono + Capa Web3
	failThreshold := envInt("CIRCUIT_BREAKER_FAIL_THRESHOLD", 3)
	cbTimeout := time.Duration(envInt("CIRCUIT_BREAKER_TIMEOUT_MS", 2000)) * time.Millisecond
	geminiProvider := ai.NewGeminiRiskAdapter(os.Getenv("GEMINI_API_KEY"))
	geminiAssistant := ai.NewGeminiAssistant(os.Getenv("GEMINI_API_KEY"))
	riskBreaker := ai.NewCircuitBreakerIA(geminiProvider, failThreshold, 3*time.Second, cbTimeout)

	aiRouter := ai.NewMultiModelRouter("gemini-2.5-flash", riskBreaker, time.Minute)
	aiRouter.RegisterModel("gemini-2.5-pro-forensic", riskBreaker)
	fraudDetector := ai.NewAsyncFraudDetector(aiRouter)

	chainID := int64(envInt("WEB3_CHAIN_ID", 8453))
	escrowContract := os.Getenv("WEB3_ESCROW_CONTRACT")
	eip712Verifier := web3.NewEIP712Verifier(chainID, escrowContract)
	blockchainEscrow := web3.NewEVMEscrowAdapter(chainID, escrowContract, os.Getenv("WEB3_RPC_URL"))
	stripeGateway := payments.NewStripeAdapter(
		os.Getenv("STRIPE_SECRET_KEY"),
		os.Getenv("STRIPE_PUBLISHABLE_KEY"),
		os.Getenv("STRIPE_WEBHOOK_SECRET"),
	)
	guaranteeRepository.WithPaymentGateway(stripeGateway)

	// 5. Servicios de Aplicación, Despachador de Correo OTP y Bootstrap Seguro de Administrador
	smtpMailer := notifications.NewSMTPMailer(notifications.SMTPConfig{
		Host:        os.Getenv("SMTP_HOST"),
		Port:        envStr("SMTP_PORT", "587"),
		Username:    os.Getenv("SMTP_USER"),
		Password:    os.Getenv("SMTP_PASS"),
		FromAddress: os.Getenv("SMTP_FROM"),
		AppDomain:   envStr("PUBLIC_APP_DOMAIN", "subastaslive.me"),
	})
	authService := services.NewAuthService(
		userRepository,
		security.NewBcryptHasher(12),
		jwtIssuer,
		persistence.NewPostgresRefreshTokenStore(pool),
	).WithEmailVerification(smtpMailer).
		WithChallengeSecret(os.Getenv("JWT_SECRET")).
		WithAppOrigin(envStr("PUBLIC_APP_DOMAIN", "subastaslive.me"))
	appEnv := strings.ToLower(strings.TrimSpace(envStr("APP_ENV", "development")))
	adminEmail := envStr("ADMIN_BOOTSTRAP_EMAIL", "admin@livebid.pe")
	adminPass := envStr("ADMIN_BOOTSTRAP_PASSWORD", "AdminLiveBid2026!")
	if appEnv == "production" && adminPass == "AdminLiveBid2026!" {
		log.Println("AVISO SEGURIDAD: APP_ENV=production usa contraseña inicial por defecto; se recomienda personalizar ADMIN_BOOTSTRAP_PASSWORD en .env.")
	}
	if adminView, err := authService.BootstrapAdmin(context.Background(), "Administrador General LiveBid", adminEmail, adminPass); err != nil {
		log.Printf("advertencia en bootstrap de admin: %v", err)
	} else {
		log.Printf("Cuenta ADMIN verificada y activa: %s (ID: %s)", adminView.Email, adminView.ID)
	}

	catalogService := services.NuevoAuctionCatalogServiceConGarantiasYNotificador(
		auctionRepository,
		guaranteeRepository,
		bidNotifier,
	).WithWeb3Settlement(bidRepository, blockchainEscrow)
	bidService := services.NewAuctionBidServiceWithNotifierAndGuarantee(
		auctionRepository,
		bidRepository,
		bidLock,
		bidNotifier,
		guaranteeRepository,
	).WithWeb3Verifier(eip712Verifier).WithFraudTelemetry(fraudDetector)
	guaranteeService := services.NewGuaranteeService(auctionRepository, guaranteeRepository, aiRouter).
		WithBlockchainEscrow(blockchainEscrow).
		WithPaymentGateway(stripeGateway)
	bidHistoryService := services.NewBidHistoryService(auctionRepository, bidRepository)
	web3AuditService := services.NewWeb3AuditService(auctionRepository, bidRepository)
	agentDelegationService := services.NewAgentDelegationService(auctionRepository, bidService)

	authHandler := handlers.NewAuthHandler(authService)
	auctionHandler := handlers.NewAuctionHandler(catalogService, web3AuditService)
	bidHandler := handlers.NewBidHandler(bidService)
	bidHistoryHandler := handlers.NewBidHistoryHandler(bidHistoryService)
	guaranteeHandler := handlers.NewGuaranteeHandler(guaranteeService)
	agentAIHandler := handlers.NewAgentAIHandler(agentDelegationService, aiRouter, riskBreaker, fraudDetector).
		WithAssistant(geminiAssistant, auctionRepository)
	socialRepo := persistence.NewPostgresSocialRepository(pool, readPool)
	socialHandler := handlers.NewSocialHandler(socialRepo, userRepository).
		WithRoomRealtime(auctionRepository, bidNotifier)
	webSocketHandler := realtime.NewWebSocketHandler(jwtIssuer, userRepository, auctionRepository, redisClient)

	authLimiter := security.NewIPRateLimiter(envInt("AUTH_RATE_LIMIT_PER_MIN", 90), time.Minute)
	aiLimiter := security.NewIPRateLimiter(envInt("AI_RATE_LIMIT_PER_MIN", 60), time.Minute)

	// 6. Router HTTP estándar de Go
	mux := http.NewServeMux()

	instanceID := envStr("INSTANCE_ID", "livebid-api-primary")
	publicDir := resolvePublicDir()
	if publicDir != "" {
		fileServer := withStaticCache(http.FileServer(http.Dir(publicDir)))
		mux.Handle("GET /{$}", fileServer)
		mux.Handle("GET /index.html", fileServer)
		mux.Handle("GET /styles.css", fileServer)
		mux.Handle("GET /app.js", fileServer)
		mux.Handle("GET /favicon.svg", fileServer)
		mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/favicon.svg", http.StatusMovedPermanently)
		})
	}

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-LiveBid-Instance", instanceID)
		w.WriteHeader(http.StatusOK)
		resp := fmt.Sprintf(`{"status":"UP","instance":"%s","engine":"Go 1.23","architecture":"Clean/Hexagonal","cache":"redis-aside","read_replica":%t,"circuit_breaker_ia":"%s","active_ai_model":"%s","web3_chain_id":%d}`,
			instanceID, readReplicaEnabled, riskBreaker.State(), aiRouter.ActiveModel(), chainID)
		_, _ = w.Write([]byte(resp))
	})

	// Documentación Interactiva OpenAPI 3.0 / Swagger UI (desactivada por defecto en producción salvo SWAGGER_ENABLED=true)
	defaultSwagger := "true"
	if appEnv == "production" {
		defaultSwagger = "false"
	}
	if strings.EqualFold(envStr("SWAGGER_ENABLED", defaultSwagger), "true") {
		handlers.RegisterSwaggerRoutes(mux)
	}

	// Autenticación, Verificación de Correo OTP, Recuperación por Enlace, 2FA Opcional y Perfil
	mux.HandleFunc("POST /api/v1/auth/register", authLimiter.Wrap(authHandler.Register))
	mux.HandleFunc("POST /api/v1/auth/verify-email", authLimiter.Wrap(authHandler.VerifyEmail))
	mux.HandleFunc("POST /api/v1/auth/resend-verification", authLimiter.Wrap(authHandler.ResendVerification))
	mux.HandleFunc("POST /api/v1/auth/forgot-password", authLimiter.Wrap(authHandler.ForgotPassword))
	mux.HandleFunc("POST /api/v1/auth/reset-password", authLimiter.Wrap(authHandler.ResetPassword))
	mux.HandleFunc("POST /api/v1/auth/login", authLimiter.Wrap(authHandler.Login))
	mux.HandleFunc("POST /api/v1/auth/login/2fa", authLimiter.Wrap(authHandler.VerifyLogin2FA))
	mux.HandleFunc("POST /api/v1/auth/refresh", authLimiter.Wrap(authHandler.Refresh))
	mux.Handle("GET /api/v1/auth/me", handlers.RequireAuth(jwtIssuer, userRepository, http.HandlerFunc(authHandler.Me)))
	mux.Handle("PATCH /api/v1/auth/me", handlers.RequireAuth(jwtIssuer, userRepository, http.HandlerFunc(authHandler.UpdateMe)))
	mux.Handle("POST /api/v1/auth/2fa/setup", handlers.RequireAuth(jwtIssuer, userRepository, http.HandlerFunc(authHandler.Setup2FA)))
	mux.Handle("POST /api/v1/auth/2fa/enable", handlers.RequireAuth(jwtIssuer, userRepository, http.HandlerFunc(authHandler.Enable2FA)))
	mux.Handle("POST /api/v1/auth/2fa/disable", handlers.RequireAuth(jwtIssuer, userRepository, http.HandlerFunc(authHandler.Disable2FA)))

	// Muro Social Abierto y Vitrina Pública Sanitizada de Vendedores
	mux.HandleFunc("GET /api/v1/social/posts", socialHandler.ListPosts)
	mux.Handle("POST /api/v1/social/posts", handlers.RequireAuth(jwtIssuer, userRepository, http.HandlerFunc(socialHandler.CreatePost)))
	mux.Handle("POST /api/v1/social/posts/{id}/like", handlers.RequireAuth(jwtIssuer, userRepository, http.HandlerFunc(socialHandler.LikePost)))
	mux.Handle("POST /api/v1/social/posts/{id}/comentarios", handlers.RequireAuth(jwtIssuer, userRepository, http.HandlerFunc(socialHandler.AddComment)))
	mux.HandleFunc("GET /api/v1/vendedores/{id}/vitrina", socialHandler.GetSellerStorefront)

	// Gobernanza RBAC, Política de Correo y Administración Integral de Actores (Rol ADMIN)
	mux.Handle("GET /api/v1/admin/auth-policy",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin)(http.HandlerFunc(authHandler.GetAuthPolicy))))
	mux.Handle("PATCH /api/v1/admin/auth-policy",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin)(http.HandlerFunc(authHandler.UpdateAuthPolicy))))
	mux.Handle("GET /api/v1/admin/users",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin)(http.HandlerFunc(authHandler.ListUsers))))
	mux.Handle("POST /api/v1/admin/users",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin)(http.HandlerFunc(authHandler.AdminCreateUser))))
	mux.Handle("PATCH /api/v1/admin/users/{id}",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin)(http.HandlerFunc(authHandler.AdminUpdateUser))))
	mux.Handle("DELETE /api/v1/admin/users/{id}",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin)(http.HandlerFunc(authHandler.AdminDeleteUser))))
	mux.Handle("POST /api/v1/admin/users/{id}/send-verification",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin)(http.HandlerFunc(authHandler.AdminSendVerification))))
	mux.Handle("PATCH /api/v1/admin/users/{id}/activate",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin)(http.HandlerFunc(authHandler.ActivateUser))))
	mux.Handle("PATCH /api/v1/admin/users/{id}/role",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin)(http.HandlerFunc(authHandler.UpdateUserRole))))
	mux.Handle("PATCH /api/v1/admin/users/{id}/status",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin)(http.HandlerFunc(authHandler.UpdateUserStatus))))
	mux.Handle("PATCH /api/v1/admin/ia/modelo",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAdmin, domain.RoleAuctioneer)(http.HandlerFunc(agentAIHandler.SwitchModel))))

	// Catálogo de Subastas, Encargado Oficial, Ficha del Lote y Ciclo de Vida
	mux.HandleFunc("GET /api/v1/subastas", auctionHandler.List)
	mux.HandleFunc("GET /api/v1/subastas/{id}", auctionHandler.Get)
	mux.HandleFunc("GET /api/v1/subastas/{id}/pujas", bidHistoryHandler.List)
	mux.HandleFunc("GET /api/v1/subastas/{id}/auditoria-web3", auctionHandler.AuditWeb3)
	mux.HandleFunc("GET /api/v1/subastas/{id}/inteligencia-ia", agentAIHandler.IntelligenceReport)
	mux.HandleFunc("POST /api/v1/ia/asistente", aiLimiter.Wrap(agentAIHandler.AssistantChat))
	mux.HandleFunc("GET /api/v1/subastas/{id}/mensajes", socialHandler.ListRoomMessages)
	mux.Handle("POST /api/v1/subastas/{id}/mensajes",
		handlers.RequireAuth(jwtIssuer, userRepository, http.HandlerFunc(socialHandler.PostRoomMessage)))
	mux.Handle("POST /api/v1/subastas",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleSeller, domain.RoleAuctioneer, domain.RoleAdmin)(http.HandlerFunc(auctionHandler.Create))))
	mux.Handle("PUT /api/v1/subastas/{id}/encargado",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleSeller, domain.RoleAuctioneer, domain.RoleAdmin)(http.HandlerFunc(auctionHandler.UpdateEncargado))))
	mux.Handle("PUT /api/v1/subastas/{id}/detalles-lote",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleSeller, domain.RoleAuctioneer, domain.RoleAdmin)(http.HandlerFunc(auctionHandler.UpdateDetallesLote))))
	mux.Handle("PATCH /api/v1/subastas/{id}/activate",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAuctioneer, domain.RoleAdmin)(http.HandlerFunc(auctionHandler.Activate))))
	mux.Handle("POST /api/v1/subastas/{id}/activar",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAuctioneer, domain.RoleAdmin)(http.HandlerFunc(auctionHandler.Activate))))
	mux.Handle("PATCH /api/v1/subastas/{id}/countdown",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAuctioneer, domain.RoleAdmin)(http.HandlerFunc(auctionHandler.StartCountdown))))
	mux.Handle("POST /api/v1/subastas/{id}/conteo",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAuctioneer, domain.RoleAdmin)(http.HandlerFunc(auctionHandler.StartCountdown))))
	mux.Handle("PATCH /api/v1/subastas/{id}/close",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAuctioneer, domain.RoleAdmin)(http.HandlerFunc(auctionHandler.Close))))
	mux.Handle("POST /api/v1/subastas/{id}/cerrar",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleAuctioneer, domain.RoleAdmin)(http.HandlerFunc(auctionHandler.Close))))

	// Pujas, Garantías (Stripe PaymentIntents Hold) y Agentes Autónomos de IA
	mux.Handle("POST /api/v1/subastas/{id}/pujas",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleBidder, domain.RoleAdmin)(http.HandlerFunc(bidHandler.Place))))
	mux.Handle("GET /api/v1/subastas/{id}/garantias/me",
		handlers.RequireAuth(jwtIssuer, userRepository,
			http.HandlerFunc(guaranteeHandler.GetMyGuarantee)))
	mux.Handle("POST /api/v1/subastas/{id}/garantias/stripe-intent",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleBidder, domain.RoleAdmin)(http.HandlerFunc(guaranteeHandler.PrepareStripeIntent))))
	mux.Handle("POST /api/v1/subastas/{id}/garantias",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleBidder, domain.RoleAdmin)(http.HandlerFunc(guaranteeHandler.Create))))
	mux.HandleFunc("POST /api/v1/webhooks/stripe", guaranteeHandler.StripeWebhook)
	mux.Handle("POST /api/v1/subastas/{id}/agentes-ia/delegar",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleBidder, domain.RoleAdmin)(http.HandlerFunc(agentAIHandler.Delegate))))
	mux.Handle("POST /api/v1/subastas/{id}/agentes-ia/auto-puja",
		handlers.RequireAuth(jwtIssuer, userRepository,
			handlers.RequireRoles(domain.RoleBidder, domain.RoleAdmin)(http.HandlerFunc(agentAIHandler.AutoBid))))
	mux.Handle("GET /ws/subastas/{id}", webSocketHandler)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           security.WithSecurityHeadersAndBodyLimit(mux, instanceID, os.Getenv("CORS_ALLOWED_ORIGIN"), 2<<20),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// 7. Reconciliación inicial y Scheduler de Cierre Automático
	schedulerContext, cancelScheduler := context.WithCancel(context.Background())
	defer cancelScheduler()
	if closed, err := catalogService.CerrarVencidas(schedulerContext, time.Now()); err != nil {
		log.Printf("advertencia al reconciliar subastas vencidas al inicio: %v", err)
	} else if closed > 0 {
		log.Printf("Reconciliación inicial: %d subasta(s) vencida(s) cerrada(s) y liquidada(s)", closed)
	}
	go services.NewAuctionScheduler(catalogService, 10*time.Second).Run(schedulerContext)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf(" Servidor HTTP escuchando en http://localhost:%s\n", port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Error en servidor: %v", err)
		}
	}()

	<-stop
	log.Println("Señal de apagado recibida. Cerrando conexiones limpiamente...")

	ctxShutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cancelScheduler()

	if err := server.Shutdown(ctxShutdown); err != nil {
		log.Fatalf("Error durante shutdown: %v", err)
	}

	log.Println(" Servidor LiveBid cerrado exitosamente.")
}

func withCORS(next http.Handler) http.Handler {
	instanceID := envStr("INSTANCE_ID", "livebid-api-primary")
	return security.WithSecurityHeadersAndBodyLimit(next, instanceID, os.Getenv("CORS_ALLOWED_ORIGIN"), 2<<20)
}

func withStaticCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		next.ServeHTTP(w, r)
	})
}

func redisAddr(rawURL string) string {
	if rawURL == "" {
		return "localhost:6379"
	}
	const prefix = "redis://"
	if len(rawURL) >= len(prefix) && rawURL[:len(prefix)] == prefix {
		return rawURL[len(prefix):]
	}
	return rawURL
}

func envInt(key string, fallback int) int {
	val := os.Getenv(key)
	if val == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(val)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func envStr(key, fallback string) string {
	val := os.Getenv(key)
	if val == "" {
		return fallback
	}
	return val
}

func resolvePublicDir() string {
	candidates := []string{
		"/app/public",
		"public",
		filepath.Join("..", "boilerplate-clean-arquitecture", "public"),
	}
	for _, dir := range candidates {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	return ""
}
