package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"

	"github.com/fxrl01/livebid-backend/internal/core/domain"
)

const emailOTPTTL = 15 * time.Minute

type AuthService struct {
	users           domain.UserRepository
	hasher          domain.PasswordHasher
	tokens          domain.TokenIssuer
	refreshTokens   domain.RefreshTokenStore
	mailer          domain.EmailSenderPort
	challengeSecret []byte
	appOrigin       string
	now             func() time.Time
}

type RegisterUserCmd struct {
	Name          string
	Email         string
	Password      string
	RequestedRole domain.UserRole
	DocumentID    string
	Phone         string
	WalletAddress string
}

type LoginCmd struct {
	Email    string
	Password string
}

type EmailVerificationDispatch struct {
	Enviado               bool   `json:"enviado"`
	ModoEntrega           string `json:"modo_entrega"`
	Proveedor             string `json:"proveedor,omitempty"`
	ExpiraEnMinutos       int    `json:"expira_en_minutos"`
	RequiereVerificacion  bool   `json:"requiere_verificacion"`
	AutoAccesoTrasValidar bool   `json:"auto_acceso_tras_validar"`
	CodigoAsistido        string `json:"codigo_asistido,omitempty"`
	EnlaceConfirmacion    string `json:"enlace_confirmacion,omitempty"`
}

type AuthResponse struct {
	AccessToken     string                 `json:"access_token,omitempty"`
	RefreshToken    string                 `json:"refresh_token,omitempty"`
	ExpiresAt       time.Time              `json:"expires_at,omitempty"`
	User            UserView               `json:"user,omitempty"`
	Requires2FA     bool                   `json:"requires_2fa,omitempty"`
	TwoFactorMethod domain.TwoFactorMethod `json:"metodo_2fa,omitempty"`
	ChallengeToken  string                 `json:"challenge_token,omitempty"`
	Message         string                 `json:"mensaje,omitempty"`
	CodigoAsistido  string                 `json:"codigo_asistido,omitempty"`
}

type VerifyEmailResult struct {
	Verified           bool       `json:"verificado"`
	AutoLoggedIn       bool       `json:"acceso_inmediato"`
	PendingKYCApproval bool       `json:"pendiente_aprobacion_admin,omitempty"`
	AccessToken        string     `json:"access_token,omitempty"`
	RefreshToken       string     `json:"refresh_token,omitempty"`
	ExpiresAt          *time.Time `json:"expires_at,omitempty"`
	User               UserView   `json:"user"`
}

type UserView struct {
	ID               string                     `json:"id"`
	Name             string                     `json:"name"`
	Email            string                     `json:"email"`
	Role             domain.UserRole            `json:"role"`
	RequestedRole    domain.UserRole            `json:"requested_role,omitempty"`
	Status           domain.UserStatus          `json:"status"`
	EmailVerified    bool                       `json:"email_verificado"`
	TwoFactorEnabled bool                       `json:"two_factor_enabled"`
	TwoFactorMethod  domain.TwoFactorMethod     `json:"two_factor_method,omitempty"`
	KYCApproved      bool                       `json:"kyc_aprobado"`
	DocumentID       string                     `json:"documento_identidad,omitempty"`
	Phone            string                     `json:"telefono,omitempty"`
	WalletAddress    string                     `json:"wallet_address,omitempty"`
	Bio              string                     `json:"bio,omitempty"`
	CreatedAt        time.Time                  `json:"created_at,omitempty"`
	Verification     *EmailVerificationDispatch `json:"verificacion_correo,omitempty"`
}

type UpdateProfileCmd struct {
	Name          string
	Phone         string
	DocumentID    string
	WalletAddress string
	Bio           string
}

type UpdateAuthPolicyCmd struct {
	RequireEmailVerification    *bool
	AutoActivateVerifiedBidders *bool
	AutoActivateVerifiedSellers *bool
}

type AdminCreateUserCmd struct {
	Name          string
	Email         string
	Password      string
	Role          domain.UserRole
	Status        domain.UserStatus
	EmailVerified *bool
	KYCApproved   *bool
	DocumentID    string
	Phone         string
	WalletAddress string
	Bio           string
}

type AdminUpdateUserCmd struct {
	Name          *string
	Email         *string
	NewPassword   *string
	Role          *domain.UserRole
	Status        *domain.UserStatus
	EmailVerified *bool
	KYCApproved   *bool
	DocumentID    *string
	Phone         *string
	WalletAddress *string
	Bio           *string
}

func NewAuthService(users domain.UserRepository, hasher domain.PasswordHasher, tokens domain.TokenIssuer, refreshTokens ...domain.RefreshTokenStore) *AuthService {
	var store domain.RefreshTokenStore
	if len(refreshTokens) > 0 {
		store = refreshTokens[0]
	}
	fallbackKey := make([]byte, 32)
	_, _ = rand.Read(fallbackKey)
	return &AuthService{
		users:           users,
		hasher:          hasher,
		tokens:          tokens,
		refreshTokens:   store,
		challengeSecret: fallbackKey,
		appOrigin:       "https://subastaslive.me",
		now:             time.Now,
	}
}

func (s *AuthService) WithChallengeSecret(secret string) *AuthService {
	if trimmed := strings.TrimSpace(secret); trimmed != "" {
		sum := sha256.Sum256([]byte("livebid:2fa:" + trimmed))
		s.challengeSecret = sum[:]
	}
	return s
}

func (s *AuthService) WithAppOrigin(domainOrOrigin string) *AuthService {
	d := strings.TrimSpace(domainOrOrigin)
	if d != "" {
		if strings.HasPrefix(d, "http://") || strings.HasPrefix(d, "https://") {
			s.appOrigin = strings.TrimRight(d, "/")
		} else if strings.HasPrefix(d, "localhost") || strings.HasPrefix(d, "127.0.0.1") {
			s.appOrigin = "http://" + strings.TrimRight(d, "/")
		} else {
			s.appOrigin = "https://" + strings.TrimRight(d, "/")
		}
	}
	return s
}

func (s *AuthService) WithEmailVerification(mailer domain.EmailSenderPort) *AuthService {
	s.mailer = mailer
	return s
}

func (s *AuthService) getPolicy(ctx context.Context) domain.AuthGovernancePolicy {
	policy := domain.DefaultAuthGovernancePolicy()
	if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
		if stored, err := gov.GetAuthPolicy(ctx); err == nil {
			policy = stored
		}
	}
	if s.mailer != nil {
		policy.SMTPConfigured = s.mailer.IsConfigured()
		policy.SMTPHost = s.mailer.ProviderSummary()
	}
	return policy
}

func generateSixDigitOTP() (string, string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", "", err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	sum := sha256.Sum256([]byte(code))
	return code, hex.EncodeToString(sum[:]), nil
}

func hashOTPCode(code string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

func isSixDigits(code string) bool {
	if len(code) != 6 {
		return false
	}
	for i := 0; i < 6; i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

func (s *AuthService) Register(ctx context.Context, cmd RegisterUserCmd) (UserView, error) {
	email, err := domain.ValidateEmailAddress(cmd.Email)
	if err != nil {
		return UserView{}, err
	}
	if len(cmd.Password) < 8 {
		return UserView{}, domain.ErrInvalidPassword
	}
	if cmd.RequestedRole != "" && !domain.IsPublicRegistrableRole(cmd.RequestedRole) {
		return UserView{}, domain.ErrInvalidRole
	}
	if _, err := s.users.FindByEmail(ctx, email); err == nil {
		return UserView{}, domain.ErrUserAlreadyExists
	} else if !errors.Is(err, domain.ErrUserNotFound) && err != nil {
		return UserView{}, err
	}
	hash, err := s.hasher.Hash(cmd.Password)
	if err != nil {
		return UserView{}, err
	}
	idBytes := make([]byte, 12)
	if _, err := rand.Read(idBytes); err != nil {
		return UserView{}, err
	}
	now := s.now()
	user, err := domain.NewUser("usr_"+hex.EncodeToString(idBytes), cmd.Name, email, hash, now)
	if err != nil {
		return UserView{}, err
	}
	if cmd.RequestedRole != "" {
		user.RequestedRole = cmd.RequestedRole
	}
	user.DocumentID = strings.TrimSpace(cmd.DocumentID)
	user.Phone = strings.TrimSpace(cmd.Phone)
	user.WalletAddress = strings.TrimSpace(cmd.WalletAddress)

	var verificationMeta *EmailVerificationDispatch
	if s.mailer != nil {
		policy := s.getPolicy(ctx)
		autoAccess := (user.RequestedRole == domain.RoleBidder && policy.AutoActivateVerifiedBidders) ||
			(user.RequestedRole == domain.RoleSeller && policy.AutoActivateVerifiedSellers)

		if !policy.RequireEmailVerification && autoAccess {
			user.Status = domain.UserActive
			user.Role = user.RequestedRole
			user.EmailVerified = true
			user.KYCApproved = true
			verificationMeta = &EmailVerificationDispatch{
				Enviado:               false,
				ModoEntrega:           "EXENTO_POR_POLITICA",
				RequiereVerificacion:  false,
				AutoAccesoTrasValidar: true,
			}
		} else {
			otpCode, otpHash, otpErr := generateSixDigitOTP()
			if otpErr != nil {
				return UserView{}, otpErr
			}
			exp := now.Add(emailOTPTTL)
			user.EmailOTPHash = otpHash
			user.EmailOTPExpiresAt = &exp

			mode, sendErr := s.mailer.SendVerificationCode(ctx, user.Email, user.Name, otpCode)
			assistCode := ""
			confirmLink := ""
			if !s.mailer.IsConfigured() {
				assistCode = otpCode
				confirmLink = fmt.Sprintf("/?verify_email=%s&code=%s", url.QueryEscape(user.Email), url.QueryEscape(otpCode))
			} else if sendErr != nil {
				mode = "SMTP_ERROR"
			}
			verificationMeta = &EmailVerificationDispatch{
				Enviado:               sendErr == nil,
				ModoEntrega:           mode,
				Proveedor:             s.mailer.ProviderSummary(),
				ExpiraEnMinutos:       15,
				RequiereVerificacion:  policy.RequireEmailVerification,
				AutoAccesoTrasValidar: autoAccess,
				CodigoAsistido:        assistCode,
				EnlaceConfirmacion:    confirmLink,
			}
		}
	}

	if err := s.users.Save(ctx, user); err != nil {
		return UserView{}, err
	}
	view := toUserView(user)
	view.Verification = verificationMeta
	return view, nil
}

func (s *AuthService) VerifyEmailCode(ctx context.Context, rawEmail, rawCode string) (VerifyEmailResult, error) {
	email, err := domain.ValidateEmailAddress(rawEmail)
	if err != nil {
		return VerifyEmailResult{}, domain.ErrInvalidEmail
	}
	code := strings.TrimSpace(rawCode)
	if !isSixDigits(code) {
		return VerifyEmailResult{}, domain.ErrInvalidVerificationCode
	}
	user, err := s.users.FindByEmail(ctx, email)
	if err != nil || user == nil {
		return VerifyEmailResult{}, domain.ErrInvalidVerificationCode
	}
	now := s.now()
	if user.EmailOTPHash == "" || user.EmailOTPExpiresAt == nil || !now.Before(*user.EmailOTPExpiresAt) {
		return VerifyEmailResult{}, domain.ErrInvalidVerificationCode
	}
	candidateHash := hashOTPCode(code)
	if subtle.ConstantTimeCompare([]byte(user.EmailOTPHash), []byte(candidateHash)) != 1 {
		return VerifyEmailResult{}, domain.ErrInvalidVerificationCode
	}

	policy := s.getPolicy(ctx)
	reqRole := user.RequestedRole
	if reqRole == "" {
		reqRole = user.Role
	}
	newStatus := user.Status
	newRole := user.Role
	newKYC := user.KYCApproved

	if user.Status == domain.UserPending {
		if reqRole == domain.RoleBidder && policy.AutoActivateVerifiedBidders {
			newStatus = domain.UserActive
			newRole = domain.RoleBidder
			newKYC = true
		} else if reqRole == domain.RoleSeller && policy.AutoActivateVerifiedSellers {
			newStatus = domain.UserActive
			newRole = domain.RoleSeller
			newKYC = true
		}
	}

	if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
		if err := gov.MarkEmailVerified(ctx, user.ID, newStatus, newRole, newKYC); err != nil {
			return VerifyEmailResult{}, err
		}
	} else {
		if adminRepo, ok := s.users.(domain.AdminUserRepository); ok {
			if newRole != user.Role {
				_ = adminRepo.UpdateRole(ctx, user.ID, newRole)
			}
			_ = adminRepo.UpdateKYCAndStatus(ctx, user.ID, newStatus, newKYC)
		} else if newStatus != user.Status {
			_ = s.users.UpdateStatus(ctx, user.ID, newStatus)
		}
	}

	user.EmailVerified = true
	user.EmailOTPHash = ""
	user.EmailOTPExpiresAt = nil
	user.Status = newStatus
	user.Role = newRole
	user.RequestedRole = newRole
	user.KYCApproved = newKYC
	if refreshed, rErr := s.users.FindByID(ctx, user.ID); rErr == nil && refreshed != nil {
		user = refreshed
	}

	if user.Status == domain.UserActive {
		authResp, err := s.issueAuthResponse(ctx, user)
		if err != nil {
			return VerifyEmailResult{}, err
		}
		exp := authResp.ExpiresAt
		return VerifyEmailResult{
			Verified:     true,
			AutoLoggedIn: true,
			AccessToken:  authResp.AccessToken,
			RefreshToken: authResp.RefreshToken,
			ExpiresAt:    &exp,
			User:         authResp.User,
		}, nil
	}

	return VerifyEmailResult{
		Verified:           true,
		AutoLoggedIn:       false,
		PendingKYCApproval: true,
		User:               toUserView(user),
	}, nil
}

func (s *AuthService) ResendVerificationCode(ctx context.Context, rawEmail string) (EmailVerificationDispatch, error) {
	email, err := domain.ValidateEmailAddress(rawEmail)
	if err != nil {
		return EmailVerificationDispatch{}, domain.ErrInvalidEmail
	}
	user, err := s.users.FindByEmail(ctx, email)
	if err != nil || user == nil {
		return EmailVerificationDispatch{}, domain.ErrUserNotFound
	}
	return s.dispatchOTPForUser(ctx, user, false)
}

func (s *AuthService) AdminSendVerificationCode(ctx context.Context, targetUserID string) (EmailVerificationDispatch, error) {
	user, err := s.users.FindByID(ctx, targetUserID)
	if err != nil || user == nil {
		return EmailVerificationDispatch{}, domain.ErrUserNotFound
	}
	return s.dispatchOTPForUser(ctx, user, true)
}

func (s *AuthService) dispatchOTPForUser(ctx context.Context, user *domain.User, includeAdminAssistCode bool) (EmailVerificationDispatch, error) {
	otpCode, otpHash, err := generateSixDigitOTP()
	if err != nil {
		return EmailVerificationDispatch{}, err
	}
	exp := s.now().Add(emailOTPTTL)
	if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
		if err := gov.SaveEmailOTP(ctx, user.ID, otpHash, exp); err != nil {
			return EmailVerificationDispatch{}, err
		}
	} else {
		user.EmailOTPHash = otpHash
		user.EmailOTPExpiresAt = &exp
	}

	mode := "SANDBOX_ASISTIDO"
	provider := "SANDBOX_ASISTIDO"
	sentOK := true
	if s.mailer != nil {
		provider = s.mailer.ProviderSummary()
		m, sendErr := s.mailer.SendVerificationCode(ctx, user.Email, user.Name, otpCode)
		if sendErr != nil {
			sentOK = false
		} else {
			mode = m
		}
	}

	policy := s.getPolicy(ctx)
	reqRole := user.RequestedRole
	if reqRole == "" {
		reqRole = user.Role
	}
	autoAccess := (reqRole == domain.RoleBidder && policy.AutoActivateVerifiedBidders) ||
		(reqRole == domain.RoleSeller && policy.AutoActivateVerifiedSellers)

	assistCode := ""
	confirmLink := ""
	if includeAdminAssistCode || s.mailer == nil || !s.mailer.IsConfigured() {
		assistCode = otpCode
		confirmLink = fmt.Sprintf("/?verify_email=%s&code=%s", url.QueryEscape(user.Email), url.QueryEscape(otpCode))
	}

	return EmailVerificationDispatch{
		Enviado:               sentOK,
		ModoEntrega:           mode,
		Proveedor:             provider,
		ExpiraEnMinutos:       15,
		RequiereVerificacion:  policy.RequireEmailVerification,
		AutoAccesoTrasValidar: autoAccess,
		CodigoAsistido:        assistCode,
		EnlaceConfirmacion:    confirmLink,
	}, nil
}

// BootstrapAdmin garantiza que exista una cuenta ADMIN activa y sincronizada con ADMIN_BOOTSTRAP_EMAIL y ADMIN_BOOTSTRAP_PASSWORD.
func (s *AuthService) BootstrapAdmin(ctx context.Context, name, email, password string) (UserView, error) {
	email = strings.ToLower(strings.Trim(strings.TrimSpace(email), `"'`))
	password = strings.Trim(strings.TrimRight(password, "\r\n"), `"'`)
	if email == "" || len(password) < 8 {
		return UserView{}, domain.ErrInvalidUser
	}
	existing, err := s.users.FindByEmail(ctx, email)
	if errors.Is(err, domain.ErrUserNotFound) {
		// Si el propietario cambió ADMIN_BOOTSTRAP_EMAIL en .env, sincronizar sobre usr_admin_root existente
		if byRootID, idErr := s.users.FindByID(ctx, "usr_admin_root"); idErr == nil && byRootID != nil {
			existing = byRootID
			err = nil
		}
	}
	if err == nil && existing != nil {
		if s.hasher.Compare(existing.PasswordHash, password) != nil {
			if newHash, hErr := s.hasher.Hash(password); hErr == nil {
				if pwdRepo, ok := s.users.(domain.PasswordHashUpdater); ok {
					_ = pwdRepo.UpdatePasswordHash(ctx, existing.ID, newHash)
				}
				existing.PasswordHash = newHash
			}
		}
		if gov, ok := s.users.(domain.UserGovernanceRepository); ok &&
			(existing.Email != email || !existing.EmailVerified || existing.Role != domain.RoleAdmin || existing.Status != domain.UserActive || !existing.KYCApproved) {
			_ = gov.AdminUpdateUser(ctx, existing.ID, domain.AdminUpdateUserParams{
				Name:          existing.Name,
				Email:         email,
				Role:          domain.RoleAdmin,
				RequestedRole: domain.RoleAdmin,
				Status:        domain.UserActive,
				EmailVerified: true,
				KYCApproved:   true,
				DocumentID:    existing.DocumentID,
				Phone:         existing.Phone,
				WalletAddress: existing.WalletAddress,
				Bio:           existing.Bio,
			})
			existing.Email = email
			existing.EmailVerified = true
			existing.Role = domain.RoleAdmin
			existing.RequestedRole = domain.RoleAdmin
			existing.Status = domain.UserActive
			existing.KYCApproved = true
		} else if adminRepo, ok := s.users.(domain.AdminUserRepository); ok {
			if existing.Role != domain.RoleAdmin {
				_ = adminRepo.UpdateRole(ctx, existing.ID, domain.RoleAdmin)
				existing.Role = domain.RoleAdmin
			}
			if existing.Status != domain.UserActive || !existing.KYCApproved {
				_ = adminRepo.UpdateKYCAndStatus(ctx, existing.ID, domain.UserActive, true)
				existing.Status = domain.UserActive
				existing.KYCApproved = true
			}
			existing.Email = email
			existing.EmailVerified = true
		} else if existing.Status != domain.UserActive {
			_ = s.users.UpdateStatus(ctx, existing.ID, domain.UserActive)
			existing.Status = domain.UserActive
			existing.Email = email
			existing.EmailVerified = true
		}
		return toUserView(existing), nil
	}
	if !errors.Is(err, domain.ErrUserNotFound) && err != nil {
		return UserView{}, err
	}

	hash, err := s.hasher.Hash(password)
	if err != nil {
		return UserView{}, err
	}
	now := s.now()
	if strings.TrimSpace(name) == "" {
		name = "Administrador del Sistema"
	}
	adminUser, err := domain.NewUser("usr_admin_root", name, email, hash, now)
	if err != nil {
		return UserView{}, err
	}
	adminUser.Role = domain.RoleAdmin
	adminUser.RequestedRole = domain.RoleAdmin
	adminUser.Status = domain.UserActive
	adminUser.EmailVerified = true
	adminUser.KYCApproved = true

	if err := s.users.Save(ctx, adminUser); err != nil {
		return UserView{}, err
	}
	return toUserView(adminUser), nil
}

func (s *AuthService) Login(ctx context.Context, cmd LoginCmd) (AuthResponse, error) {
	user, err := s.users.FindByEmail(ctx, strings.ToLower(strings.TrimSpace(cmd.Email)))
	if err != nil || user == nil {
		return AuthResponse{}, domain.ErrInvalidCredentials
	}
	if err := s.hasher.Compare(user.PasswordHash, cmd.Password); err != nil {
		return AuthResponse{}, domain.ErrInvalidCredentials
	}

	if s.mailer != nil {
		policy := s.getPolicy(ctx)
		if policy.RequireEmailVerification && !user.EmailVerified && user.Role != domain.RoleAdmin {
			return AuthResponse{}, domain.ErrEmailNotVerified
		}
		if user.Status == domain.UserPending {
			return AuthResponse{}, domain.ErrAccountPendingApproval
		}
		if user.Status != domain.UserActive {
			return AuthResponse{}, domain.ErrUserNotActive
		}
	} else if user.Status != domain.UserActive {
		return AuthResponse{}, domain.ErrInvalidCredentials
	}

	if user.TwoFactorEnabled && domain.IsValidTwoFactorMethod(user.TwoFactorMethod) {
		return s.issueTwoFactorChallenge(ctx, user)
	}

	return s.issueAuthResponse(ctx, user)
}

func (s *AuthService) issueAuthResponse(ctx context.Context, user *domain.User) (AuthResponse, error) {
	expiresAt := s.now().Add(15 * time.Minute)
	token, err := s.tokens.Issue(domain.TokenClaims{UserID: user.ID, Role: user.Role}, expiresAt)
	if err != nil {
		return AuthResponse{}, err
	}
	response := AuthResponse{AccessToken: token, ExpiresAt: expiresAt, User: toUserView(user)}
	if s.refreshTokens != nil {
		refreshToken, err := s.createRefreshToken(ctx, user.ID)
		if err != nil {
			return AuthResponse{}, err
		}
		response.RefreshToken = refreshToken
	}
	return response, nil
}

func (s *AuthService) GetGovernancePolicy(ctx context.Context) (domain.AuthGovernancePolicy, error) {
	return s.getPolicy(ctx), nil
}

func (s *AuthService) UpdateGovernancePolicy(ctx context.Context, cmd UpdateAuthPolicyCmd) (domain.AuthGovernancePolicy, error) {
	current := s.getPolicy(ctx)
	if cmd.RequireEmailVerification != nil {
		current.RequireEmailVerification = *cmd.RequireEmailVerification
	}
	if cmd.AutoActivateVerifiedBidders != nil {
		current.AutoActivateVerifiedBidders = *cmd.AutoActivateVerifiedBidders
	}
	if cmd.AutoActivateVerifiedSellers != nil {
		current.AutoActivateVerifiedSellers = *cmd.AutoActivateVerifiedSellers
	}
	if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
		saved, err := gov.SaveAuthPolicy(ctx, current)
		if err != nil {
			return current, err
		}
		current = saved
	}
	if s.mailer != nil {
		current.SMTPConfigured = s.mailer.IsConfigured()
		current.SMTPHost = s.mailer.ProviderSummary()
	}
	return current, nil
}

func (s *AuthService) AdminCreateUser(ctx context.Context, cmd AdminCreateUserCmd) (UserView, error) {
	email, err := domain.ValidateEmailAddress(cmd.Email)
	if err != nil {
		return UserView{}, err
	}
	if len(cmd.Password) < 8 {
		return UserView{}, domain.ErrInvalidPassword
	}
	role := cmd.Role
	if role == "" {
		role = domain.RoleBidder
	}
	if !domain.IsValidRole(role) {
		return UserView{}, domain.ErrInvalidRole
	}
	status := cmd.Status
	if status == "" {
		status = domain.UserActive
	}
	if !domain.IsValidUserStatus(status) {
		return UserView{}, domain.ErrInvalidUserStatus
	}
	if _, err := s.users.FindByEmail(ctx, email); err == nil {
		return UserView{}, domain.ErrUserAlreadyExists
	} else if !errors.Is(err, domain.ErrUserNotFound) && err != nil {
		return UserView{}, err
	}

	hash, err := s.hasher.Hash(cmd.Password)
	if err != nil {
		return UserView{}, err
	}
	idBytes := make([]byte, 12)
	if _, err := rand.Read(idBytes); err != nil {
		return UserView{}, err
	}
	now := s.now()
	user, err := domain.NewUser("usr_"+hex.EncodeToString(idBytes), cmd.Name, email, hash, now)
	if err != nil {
		return UserView{}, err
	}
	user.Role = role
	user.RequestedRole = role
	user.Status = status
	user.EmailVerified = status == domain.UserActive
	if cmd.EmailVerified != nil {
		user.EmailVerified = *cmd.EmailVerified
	}
	user.KYCApproved = status == domain.UserActive
	if cmd.KYCApproved != nil {
		user.KYCApproved = *cmd.KYCApproved
	}
	user.DocumentID = strings.TrimSpace(cmd.DocumentID)
	user.Phone = strings.TrimSpace(cmd.Phone)
	user.WalletAddress = strings.TrimSpace(cmd.WalletAddress)
	user.Bio = strings.TrimSpace(cmd.Bio)

	var verificationMeta *EmailVerificationDispatch
	if !user.EmailVerified && s.mailer != nil {
		otpCode, otpHash, otpErr := generateSixDigitOTP()
		if otpErr == nil {
			exp := now.Add(emailOTPTTL)
			user.EmailOTPHash = otpHash
			user.EmailOTPExpiresAt = &exp
			mode, sendErr := s.mailer.SendVerificationCode(ctx, user.Email, user.Name, otpCode)
			verificationMeta = &EmailVerificationDispatch{
				Enviado:              sendErr == nil,
				ModoEntrega:          mode,
				Proveedor:            s.mailer.ProviderSummary(),
				ExpiraEnMinutos:      15,
				RequiereVerificacion: true,
				CodigoAsistido:       otpCode,
			}
		}
	}

	if err := s.users.Save(ctx, user); err != nil {
		return UserView{}, err
	}
	view := toUserView(user)
	view.Verification = verificationMeta
	return view, nil
}

func (s *AuthService) AdminUpdateUser(ctx context.Context, actorAdminID, targetUserID string, cmd AdminUpdateUserCmd) (UserView, error) {
	user, err := s.users.FindByID(ctx, targetUserID)
	if err != nil || user == nil {
		return UserView{}, domain.ErrUserNotFound
	}

	params := domain.AdminUpdateUserParams{
		Name:          user.Name,
		Email:         user.Email,
		Role:          user.Role,
		RequestedRole: user.RequestedRole,
		Status:        user.Status,
		EmailVerified: user.EmailVerified,
		KYCApproved:   user.KYCApproved,
		DocumentID:    user.DocumentID,
		Phone:         user.Phone,
		WalletAddress: user.WalletAddress,
		Bio:           user.Bio,
	}

	if cmd.Name != nil {
		trimmed := strings.TrimSpace(*cmd.Name)
		if trimmed == "" {
			return UserView{}, domain.ErrInvalidUser
		}
		params.Name = trimmed
	}
	if cmd.Email != nil {
		validEmail, eErr := domain.ValidateEmailAddress(*cmd.Email)
		if eErr != nil {
			return UserView{}, eErr
		}
		params.Email = validEmail
	}
	if cmd.Role != nil {
		if !domain.IsValidRole(*cmd.Role) {
			return UserView{}, domain.ErrInvalidRole
		}
		if (targetUserID == "usr_admin_root" || targetUserID == actorAdminID) && *cmd.Role != domain.RoleAdmin {
			return UserView{}, domain.ErrCannotDeleteProtectedAdmin
		}
		params.Role = *cmd.Role
		params.RequestedRole = *cmd.Role
	}
	if cmd.Status != nil {
		if !domain.IsValidUserStatus(*cmd.Status) {
			return UserView{}, domain.ErrInvalidUserStatus
		}
		if (targetUserID == "usr_admin_root" || targetUserID == actorAdminID) && *cmd.Status != domain.UserActive {
			return UserView{}, domain.ErrCannotDeleteProtectedAdmin
		}
		params.Status = *cmd.Status
	}
	if cmd.EmailVerified != nil {
		params.EmailVerified = *cmd.EmailVerified
	}
	if cmd.KYCApproved != nil {
		params.KYCApproved = *cmd.KYCApproved
	}
	if cmd.DocumentID != nil {
		params.DocumentID = strings.TrimSpace(*cmd.DocumentID)
	}
	if cmd.Phone != nil {
		params.Phone = strings.TrimSpace(*cmd.Phone)
	}
	if cmd.WalletAddress != nil {
		params.WalletAddress = strings.TrimSpace(*cmd.WalletAddress)
	}
	if cmd.Bio != nil {
		params.Bio = strings.TrimSpace(*cmd.Bio)
	}

	if cmd.NewPassword != nil && strings.TrimSpace(*cmd.NewPassword) != "" {
		if len(*cmd.NewPassword) < 8 {
			return UserView{}, domain.ErrInvalidPassword
		}
		newHash, hErr := s.hasher.Hash(*cmd.NewPassword)
		if hErr != nil {
			return UserView{}, hErr
		}
		if pwdRepo, ok := s.users.(domain.PasswordHashUpdater); ok {
			if err := pwdRepo.UpdatePasswordHash(ctx, targetUserID, newHash); err != nil {
				return UserView{}, err
			}
		}
		user.PasswordHash = newHash
	}

	if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
		if err := gov.AdminUpdateUser(ctx, targetUserID, params); err != nil {
			return UserView{}, err
		}
	} else if adminRepo, ok := s.users.(domain.AdminUserRepository); ok {
		_ = adminRepo.UpdateRole(ctx, targetUserID, params.Role)
		_ = adminRepo.UpdateKYCAndStatus(ctx, targetUserID, params.Status, params.KYCApproved)
	}

	if updated, uErr := s.users.FindByID(ctx, targetUserID); uErr == nil && updated != nil {
		return toUserView(updated), nil
	}

	user.Name = params.Name
	user.Email = params.Email
	user.Role = params.Role
	user.RequestedRole = params.RequestedRole
	user.Status = params.Status
	user.EmailVerified = params.EmailVerified
	user.KYCApproved = params.KYCApproved
	user.DocumentID = params.DocumentID
	user.Phone = params.Phone
	user.WalletAddress = params.WalletAddress
	user.Bio = params.Bio
	return toUserView(user), nil
}

func (s *AuthService) AdminDeleteUser(ctx context.Context, actorAdminID, targetUserID string) error {
	if targetUserID == "usr_admin_root" || targetUserID == actorAdminID {
		return domain.ErrCannotDeleteProtectedAdmin
	}
	if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
		return gov.DeleteUserWithoutHistory(ctx, targetUserID)
	}
	return domain.ErrUserNotFound
}

func (s *AuthService) ActivateUser(ctx context.Context, id string) error {
	user, err := s.users.FindByID(ctx, id)
	if err != nil {
		return err
	}
	targetRole := user.Role
	if user.RequestedRole != "" && user.RequestedRole != user.Role && user.RequestedRole != domain.RoleAdmin {
		targetRole = user.RequestedRole
	}
	if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
		return gov.MarkEmailVerified(ctx, id, domain.UserActive, targetRole, true)
	}
	if adminRepo, ok := s.users.(domain.AdminUserRepository); ok {
		if targetRole != user.Role {
			_ = adminRepo.UpdateRole(ctx, id, targetRole)
		}
		return adminRepo.UpdateKYCAndStatus(ctx, id, domain.UserActive, true)
	}
	return s.users.UpdateStatus(ctx, id, domain.UserActive)
}

func (s *AuthService) ListUsers(ctx context.Context, status domain.UserStatus, role domain.UserRole) ([]UserView, error) {
	if status != "" && !domain.IsValidUserStatus(status) {
		return nil, domain.ErrInvalidUserStatus
	}
	if role != "" && !domain.IsValidRole(role) {
		return nil, domain.ErrInvalidRole
	}
	adminRepo, ok := s.users.(domain.AdminUserRepository)
	if !ok {
		return []UserView{}, nil
	}
	users, err := adminRepo.ListUsers(ctx, status, role)
	if err != nil {
		return nil, err
	}
	views := make([]UserView, 0, len(users))
	for _, u := range users {
		views = append(views, toUserView(u))
	}
	return views, nil
}

func (s *AuthService) UpdateUserRole(ctx context.Context, id string, role domain.UserRole) (UserView, error) {
	if !domain.IsValidRole(role) {
		return UserView{}, domain.ErrInvalidRole
	}
	user, err := s.users.FindByID(ctx, id)
	if err != nil {
		return UserView{}, err
	}
	adminRepo, ok := s.users.(domain.AdminUserRepository)
	if !ok {
		user.Role = role
		return toUserView(user), nil
	}
	if err := adminRepo.UpdateRole(ctx, id, role); err != nil {
		return UserView{}, err
	}
	updated, err := s.users.FindByID(ctx, id)
	if err != nil {
		user.Role = role
		return toUserView(user), nil
	}
	return toUserView(updated), nil
}

func (s *AuthService) UpdateUserStatus(ctx context.Context, id string, status domain.UserStatus, kycApproved *bool) (UserView, error) {
	if !domain.IsValidUserStatus(status) {
		return UserView{}, domain.ErrInvalidUserStatus
	}
	user, err := s.users.FindByID(ctx, id)
	if err != nil {
		return UserView{}, err
	}
	approved := user.KYCApproved
	if kycApproved != nil {
		approved = *kycApproved
	} else if status == domain.UserActive {
		approved = true
	}

	if adminRepo, ok := s.users.(domain.AdminUserRepository); ok {
		if err := adminRepo.UpdateKYCAndStatus(ctx, id, status, approved); err != nil {
			return UserView{}, err
		}
	} else {
		if err := s.users.UpdateStatus(ctx, id, status); err != nil {
			return UserView{}, err
		}
	}
	updated, err := s.users.FindByID(ctx, id)
	if err != nil {
		user.Status = status
		user.KYCApproved = approved
		if status == domain.UserActive {
			user.EmailVerified = true
		}
		return toUserView(user), nil
	}
	return toUserView(updated), nil
}

func (s *AuthService) GetProfile(ctx context.Context, id string) (UserView, error) {
	user, err := s.users.FindByID(ctx, id)
	if err != nil {
		return UserView{}, err
	}
	return toUserView(user), nil
}

func (s *AuthService) UpdateProfile(ctx context.Context, id string, cmd UpdateProfileCmd) (UserView, error) {
	user, err := s.users.FindByID(ctx, id)
	if err != nil {
		return UserView{}, err
	}
	name := strings.TrimSpace(cmd.Name)
	if name == "" {
		name = user.Name
	}
	phone := strings.TrimSpace(cmd.Phone)
	doc := strings.TrimSpace(cmd.DocumentID)
	if doc == "" {
		doc = user.DocumentID
	}
	wallet := strings.TrimSpace(cmd.WalletAddress)
	bio := strings.TrimSpace(cmd.Bio)

	if updater, ok := s.users.(domain.UserProfileUpdater); ok {
		if err := updater.UpdateProfile(ctx, id, name, phone, doc, wallet, bio); err != nil {
			return UserView{}, err
		}
		if updated, err := s.users.FindByID(ctx, id); err == nil {
			return toUserView(updated), nil
		}
	}
	user.Name = name
	user.Phone = phone
	user.DocumentID = doc
	user.WalletAddress = wallet
	user.Bio = bio
	return toUserView(user), nil
}

func (s *AuthService) Refresh(ctx context.Context, rawToken string) (AuthResponse, error) {
	if s.refreshTokens == nil || rawToken == "" {
		return AuthResponse{}, domain.ErrRefreshTokenInvalid
	}
	hash := sha256.Sum256([]byte(rawToken))
	userID, err := s.refreshTokens.Consume(ctx, hex.EncodeToString(hash[:]))
	if err != nil {
		return AuthResponse{}, domain.ErrRefreshTokenInvalid
	}
	user, err := s.users.FindByID(ctx, userID)
	if err != nil || user.Status != domain.UserActive {
		return AuthResponse{}, domain.ErrRefreshTokenInvalid
	}
	return s.issueAuthResponse(ctx, user)
}

func (s *AuthService) createRefreshToken(ctx context.Context, userID string) (string, error) {
	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return "", err
	}
	raw := hex.EncodeToString(rawBytes)
	hash := sha256.Sum256([]byte(raw))
	expiresAt := s.now().Add(7 * 24 * time.Hour)
	if err := s.refreshTokens.Save(ctx, hex.EncodeToString(hash[:]), userID, expiresAt); err != nil {
		return "", err
	}
	return raw, nil
}

func toUserView(user *domain.User) UserView {
	return UserView{
		ID:               user.ID,
		Name:             user.Name,
		Email:            user.Email,
		Role:             user.Role,
		RequestedRole:    user.RequestedRole,
		Status:           user.Status,
		EmailVerified:    user.EmailVerified,
		TwoFactorEnabled: user.TwoFactorEnabled,
		TwoFactorMethod:  user.TwoFactorMethod,
		KYCApproved:      user.KYCApproved,
		DocumentID:       user.DocumentID,
		Phone:            user.Phone,
		WalletAddress:    user.WalletAddress,
		Bio:              user.Bio,
		CreatedAt:        user.CreatedAt,
	}
}
