package services_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/fxrl01/livebid-backend/internal/core/domain"
	"github.com/fxrl01/livebid-backend/internal/core/services"
)

type authUserRepo struct {
	user *domain.User
}

func (r *authUserRepo) FindByEmail(_ context.Context, email string) (*domain.User, error) {
	if r.user == nil || r.user.Email != email {
		return nil, domain.ErrUserNotFound
	}
	return r.user, nil
}

func (r *authUserRepo) FindByID(_ context.Context, id string) (*domain.User, error) {
	if r.user == nil || r.user.ID != id {
		return nil, domain.ErrUserNotFound
	}
	return r.user, nil
}

func (r *authUserRepo) Save(_ context.Context, user *domain.User) error {
	r.user = user
	return nil
}

func (r *authUserRepo) UpdateStatus(_ context.Context, id string, status domain.UserStatus) error {
	if r.user == nil || r.user.ID != id {
		return domain.ErrUserNotFound
	}
	r.user.Status = status
	return nil
}

func (r *authUserRepo) ListUsers(_ context.Context, statusFilter domain.UserStatus, roleFilter domain.UserRole) ([]*domain.User, error) {
	if r.user == nil {
		return nil, nil
	}
	if roleFilter != "" && r.user.Role != roleFilter {
		return nil, nil
	}
	if statusFilter != "" && r.user.Status != statusFilter {
		return nil, nil
	}
	return []*domain.User{r.user}, nil
}

func (r *authUserRepo) UpdateRole(_ context.Context, id string, role domain.UserRole) error {
	if r.user == nil || r.user.ID != id {
		return domain.ErrUserNotFound
	}
	r.user.Role = role
	return nil
}

func (r *authUserRepo) UpdateKYCAndStatus(_ context.Context, id string, status domain.UserStatus, kycApproved bool) error {
	if r.user == nil || r.user.ID != id {
		return domain.ErrUserNotFound
	}
	r.user.Status = status
	r.user.KYCApproved = kycApproved
	return nil
}

func (r *authUserRepo) UpdatePasswordHash(_ context.Context, id string, passwordHash string) error {
	if r.user == nil || r.user.ID != id {
		return domain.ErrUserNotFound
	}
	r.user.PasswordHash = passwordHash
	return nil
}

type authHasher struct{}

func (authHasher) Hash(password string) (string, error) {
	if password == "" {
		return "", domain.ErrInvalidPassword
	}
	return "hash:" + password, nil
}

func (authHasher) Compare(hash, password string) error {
	if hash != "hash:"+password {
		return domain.ErrInvalidCredentials
	}
	return nil
}

type authTokenIssuer struct{}

func (authTokenIssuer) Issue(claims domain.TokenClaims, expiresAt time.Time) (string, error) {
	return claims.UserID + "|" + string(claims.Role) + "|" + expiresAt.UTC().Format(time.RFC3339), nil
}

type refreshStore struct {
	tokens map[string]string
}

func (s *refreshStore) Save(_ context.Context, tokenHash, userID string, _ time.Time) error {
	if s.tokens == nil {
		s.tokens = map[string]string{}
	}
	s.tokens[tokenHash] = userID
	return nil
}

func (s *refreshStore) Consume(_ context.Context, tokenHash string) (string, error) {
	userID, ok := s.tokens[tokenHash]
	if !ok {
		return "", domain.ErrRefreshTokenInvalid
	}
	delete(s.tokens, tokenHash)
	return userID, nil
}

func TestRegisterCreatesPendingBidderWithoutPasswordInView(t *testing.T) {
	repo := &authUserRepo{}
	service := services.NewAuthService(repo, authHasher{}, authTokenIssuer{})

	view, err := service.Register(context.Background(), services.RegisterUserCmd{
		Name: "Ana", Email: "ANA@example.com", Password: "secret123",
	})
	if err != nil {
		t.Fatalf("register failed: %v", err)
	}
	if view.Email != "ana@example.com" || view.Role != domain.RoleBidder || view.Status != domain.UserPending {
		t.Fatalf("unexpected user view: %+v", view)
	}
	if repo.user.PasswordHash == "secret" {
		t.Fatal("plaintext password was persisted")
	}
}

func TestRegisterRejectsDuplicateEmail(t *testing.T) {
	now := time.Now()
	existing, _ := domain.NewUser("usr-1", "Ana", "ana@example.com", "hash:secret123", now)
	service := services.NewAuthService(&authUserRepo{user: existing}, authHasher{}, authTokenIssuer{})

	_, err := service.Register(context.Background(), services.RegisterUserCmd{
		Name: "Otra", Email: "ana@example.com", Password: "secret123",
	})
	if !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Fatalf("expected duplicate error, got %v", err)
	}
}

func TestLoginRejectsInactiveUserWithoutRevealingStatus(t *testing.T) {
	now := time.Now()
	user, _ := domain.NewUser("usr-1", "Ana", "ana@example.com", "hash:secret123", now)
	service := services.NewAuthService(&authUserRepo{user: user}, authHasher{}, authTokenIssuer{})

	_, err := service.Login(context.Background(), services.LoginCmd{
		Email: "ana@example.com", Password: "secret123",
	})
	if !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("expected generic credentials error, got %v", err)
	}
}

func TestLoginIssuesTokenForActiveUser(t *testing.T) {
	now := time.Now()
	user, _ := domain.NewUser("usr-1", "Ana", "ana@example.com", "hash:secret123", now)
	user.Status = domain.UserActive
	service := services.NewAuthService(&authUserRepo{user: user}, authHasher{}, authTokenIssuer{})

	response, err := service.Login(context.Background(), services.LoginCmd{
		Email: "ana@example.com", Password: "secret123",
	})
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}
	if response.AccessToken == "" || response.User.ID != "usr-1" {
		t.Fatalf("unexpected login response: %+v", response)
	}
}

func TestRefreshTokenCanOnlyBeConsumedOnce(t *testing.T) {
	now := time.Now()
	user, _ := domain.NewUser("usr-1", "Ana", "ana@example.com", "hash:secret123", now)
	user.Status = domain.UserActive
	store := &refreshStore{}
	service := services.NewAuthService(&authUserRepo{user: user}, authHasher{}, authTokenIssuer{}, store)

	login, err := service.Login(context.Background(), services.LoginCmd{Email: user.Email, Password: "secret123"})
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}
	if login.RefreshToken == "" {
		t.Fatal("expected refresh token")
	}
	if _, err := service.Refresh(context.Background(), login.RefreshToken); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	hash := sha256.Sum256([]byte(login.RefreshToken))
	if _, err := store.Consume(context.Background(), hex.EncodeToString(hash[:])); err == nil {
		t.Fatal("refresh token was not revoked after use")
	}
}

func TestActivateUserChangesStatus(t *testing.T) {
	now := time.Now()
	user, _ := domain.NewUser("usr-1", "Ana", "ana@example.com", "hash:secret123", now)
	repo := &authUserRepo{user: user}
	service := services.NewAuthService(repo, authHasher{}, authTokenIssuer{})

	if err := service.ActivateUser(context.Background(), user.ID); err != nil {
		t.Fatalf("activation failed: %v", err)
	}
	if repo.user.Status != domain.UserActive {
		t.Fatalf("expected active status, got %s", repo.user.Status)
	}
}

func TestBootstrapAdminCreatesActiveAdminAndUpdatesRoleAndKYC(t *testing.T) {
	repo := &authUserRepo{}
	service := services.NewAuthService(repo, authHasher{}, authTokenIssuer{})

	if _, err := service.BootstrapAdmin(context.Background(), "Admin Root", "admin@livebid.pe", "AdminLiveBid2026!"); err != nil {
		t.Fatalf("bootstrap admin failed: %v", err)
	}
	if repo.user == nil || repo.user.Role != domain.RoleAdmin || repo.user.Status != domain.UserActive || !repo.user.KYCApproved {
		t.Fatalf("unexpected bootstrapped admin: %+v", repo.user)
	}

	view, err := service.UpdateUserRole(context.Background(), repo.user.ID, domain.RoleAuctioneer)
	if err != nil {
		t.Fatalf("update role failed: %v", err)
	}
	if view.Role != domain.RoleAuctioneer {
		t.Fatalf("expected role MARTILLERO, got %s", view.Role)
	}

	kycFalse := false
	statusView, err := service.UpdateUserStatus(context.Background(), repo.user.ID, domain.UserSuspended, &kycFalse)
	if err != nil {
		t.Fatalf("update status failed: %v", err)
	}
	if statusView.Status != domain.UserSuspended || statusView.KYCApproved {
		t.Fatalf("expected suspended status and kyc=false, got %+v", statusView)
	}

	users, err := service.ListUsers(context.Background(), domain.UserSuspended, domain.RoleAuctioneer)
	if err != nil || len(users) != 1 {
		t.Fatalf("expected 1 listed user, err=%v len=%d", err, len(users))
	}
}

func TestBootstrapAdminSyncsUpdatedPasswordHashAndRepairsStatus(t *testing.T) {
	repo := &authUserRepo{}
	service := services.NewAuthService(repo, authHasher{}, authTokenIssuer{})

	if _, err := service.BootstrapAdmin(context.Background(), "Admin Root", "admin@livebid.pe", "ClaveInicial2026!"); err != nil {
		t.Fatalf("initial bootstrap failed: %v", err)
	}

	// Simular cuenta degradada y cambio de ADMIN_BOOTSTRAP_PASSWORD en .env
	repo.user.Role = domain.RoleBidder
	repo.user.Status = domain.UserPending
	repo.user.KYCApproved = false

	view, err := service.BootstrapAdmin(context.Background(), "Admin Root", "admin@livebid.pe", "NuevaClaveAdmin2026!")
	if err != nil {
		t.Fatalf("re-bootstrap failed: %v", err)
	}
	if view.Role != domain.RoleAdmin || view.Status != domain.UserActive || !view.KYCApproved {
		t.Fatalf("expected restored active ADMIN view, got %+v", view)
	}

	if _, err := service.Login(context.Background(), services.LoginCmd{
		Email: "admin@livebid.pe", Password: "ClaveInicial2026!",
	}); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("expected old password to be rejected, got %v", err)
	}

	resp, err := service.Login(context.Background(), services.LoginCmd{
		Email: "admin@livebid.pe", Password: "NuevaClaveAdmin2026!",
	})
	if err != nil || resp.AccessToken == "" || resp.User.Role != domain.RoleAdmin {
		t.Fatalf("expected login with synced admin password to succeed, err=%v resp=%+v", err, resp)
	}

	// También debe sincronizar si el propietario cambia ADMIN_BOOTSTRAP_EMAIL sobre usr_admin_root existente
	renamedView, err := service.BootstrapAdmin(context.Background(), "Admin Root", "fernando.admin@livebid.pe", "ClavePersonal2026!")
	if err != nil || renamedView.Email != "fernando.admin@livebid.pe" {
		t.Fatalf("expected BootstrapAdmin to update usr_admin_root email, err=%v view=%+v", err, renamedView)
	}
	if _, err := service.Login(context.Background(), services.LoginCmd{
		Email: "fernando.admin@livebid.pe", Password: "ClavePersonal2026!",
	}); err != nil {
		t.Fatalf("expected login with updated admin email and password to succeed, got %v", err)
	}
}

type fakeEmailSender struct {
	configured bool
	lastEmail  string
	lastCode   string
}

func (f *fakeEmailSender) SendVerificationCode(_ context.Context, toEmail, _, code string) (string, error) {
	f.lastEmail = toEmail
	f.lastCode = code
	if f.configured {
		return "SMTP", nil
	}
	return "SANDBOX_ASISTIDO", nil
}

func (f *fakeEmailSender) IsConfigured() bool { return f.configured }
func (f *fakeEmailSender) ProviderSummary() string {
	if f.configured {
		return "SMTP (smtp.livebid.pe:587)"
	}
	return "SANDBOX_ASISTIDO"
}

func TestEmailValidationOTPVerificationAndAdminGovernance(t *testing.T) {
	ctx := context.Background()
	repo := &authUserRepo{}
	mailer := &fakeEmailSender{configured: true}
	service := services.NewAuthService(repo, authHasher{}, authTokenIssuer{}).WithEmailVerification(mailer)

	// 1. Rechazo de correo malformado y de correo desechable
	if _, err := service.Register(ctx, services.RegisterUserCmd{
		Name: "Invalido", Email: "sin-tld@localhost", Password: "Password123!",
	}); !errors.Is(err, domain.ErrInvalidEmail) {
		t.Fatalf("expected ErrInvalidEmail, got %v", err)
	}
	if _, err := service.Register(ctx, services.RegisterUserCmd{
		Name: "Desechable", Email: "fake@yopmail.com", Password: "Password123!",
	}); !errors.Is(err, domain.ErrDisposableEmail) {
		t.Fatalf("expected ErrDisposableEmail, got %v", err)
	}
	for _, forbiddenRole := range []domain.UserRole{domain.RoleAuctioneer, domain.RoleAdmin} {
		if _, err := service.Register(ctx, services.RegisterUserCmd{
			Name: "Intento Escalar", Email: "escalar@livebid.pe", Password: "Password123!", RequestedRole: forbiddenRole,
		}); !errors.Is(err, domain.ErrInvalidRole) {
			t.Fatalf("expected ErrInvalidRole for public self-registration with %s, got %v", forbiddenRole, err)
		}
	}

	// 2. Registro de POSTOR con SMTP configurado: no filtra codigo_asistido en JSON público y bloquea login antes de validar OTP
	regView, err := service.Register(ctx, services.RegisterUserCmd{
		Name: "Valeria Postora", Email: "valeria@livebid.pe", Password: "Password123!", RequestedRole: domain.RoleBidder,
	})
	if err != nil {
		t.Fatalf("register failed: %v", err)
	}
	if regView.EmailVerified || regView.Verification == nil || regView.Verification.CodigoAsistido != "" {
		t.Fatalf("unexpected verification metadata when SMTP configured: %+v", regView.Verification)
	}
	if len(mailer.lastCode) != 6 {
		t.Fatalf("expected 6-digit OTP sent to mailer, got %q", mailer.lastCode)
	}

	if _, err := service.Login(ctx, services.LoginCmd{
		Email: "valeria@livebid.pe", Password: "Password123!",
	}); !errors.Is(err, domain.ErrEmailNotVerified) {
		t.Fatalf("expected ErrEmailNotVerified before OTP check, got %v", err)
	}

	if _, err := service.VerifyEmailCode(ctx, "valeria@livebid.pe", "000000"); err != nil && mailer.lastCode == "000000" {
		t.Fatalf("unexpected failure for matching code: %v", err)
	} else if mailer.lastCode != "000000" && !errors.Is(err, domain.ErrInvalidVerificationCode) {
		t.Fatalf("expected ErrInvalidVerificationCode for wrong OTP, got %v", err)
	}

	// 3. Validar OTP real -> activa automáticamente al POSTOR e inicia sesión inmediata
	verifyRes, err := service.VerifyEmailCode(ctx, "valeria@livebid.pe", mailer.lastCode)
	if err != nil {
		t.Fatalf("verify email code failed: %v", err)
	}
	if !verifyRes.Verified || !verifyRes.AutoLoggedIn || verifyRes.AccessToken == "" || verifyRes.User.Status != domain.UserActive {
		t.Fatalf("expected immediate auto-login for verified bidder, got %+v", verifyRes)
	}

	// 4. Gobernanza Admin: alta directa de actor MARTILLERO y protección de cuenta raíz
	adminRepo := &authUserRepo{}
	adminSvc := services.NewAuthService(adminRepo, authHasher{}, authTokenIssuer{}).WithEmailVerification(mailer)
	createdActor, err := adminSvc.AdminCreateUser(ctx, services.AdminCreateUserCmd{
		Name:     "Martillero Colegiado",
		Email:    "martillero.oficial@livebid.pe",
		Password: "Martillero2026!",
		Role:     domain.RoleAuctioneer,
		Status:   domain.UserActive,
	})
	if err != nil || createdActor.Role != domain.RoleAuctioneer || !createdActor.EmailVerified {
		t.Fatalf("expected active verified MARTILLERO, err=%v view=%+v", err, createdActor)
	}

	newRole := domain.RoleSeller
	updatedActor, err := adminSvc.AdminUpdateUser(ctx, "usr_admin_root", createdActor.ID, services.AdminUpdateUserCmd{
		Role: &newRole,
	})
	if err != nil || updatedActor.Role != domain.RoleSeller {
		t.Fatalf("expected updated role VENDEDOR, err=%v view=%+v", err, updatedActor)
	}

	if err := adminSvc.AdminDeleteUser(ctx, "usr_admin_root", "usr_admin_root"); !errors.Is(err, domain.ErrCannotDeleteProtectedAdmin) {
		t.Fatalf("expected ErrCannotDeleteProtectedAdmin on root delete, got %v", err)
	}
}
