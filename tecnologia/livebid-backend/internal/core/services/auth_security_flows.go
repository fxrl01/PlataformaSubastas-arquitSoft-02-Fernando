package services

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/fxrl01/livebid-backend/internal/core/domain"
)

const (
	passwordResetTTL      = 30 * time.Minute
	twoFactorChallengeTTL = 5 * time.Minute
	twoFactorEmailOTPTTL  = 10 * time.Minute
)

type PasswordResetDispatch struct {
	Enviado         bool   `json:"enviado"`
	ModoEntrega     string `json:"modo_entrega"`
	Proveedor       string `json:"proveedor,omitempty"`
	ExpiraEnMinutos int    `json:"expira_en_minutos"`
	Mensaje         string `json:"mensaje"`
	EnlaceAsistido  string `json:"enlace_asistido,omitempty"`
}

type TwoFactorSetupView struct {
	Metodo         domain.TwoFactorMethod `json:"metodo"`
	SecretManual   string                 `json:"secret_manual,omitempty"`
	OTPAuthURI     string                 `json:"otpauth_uri,omitempty"`
	QRSVGDataURL   string                 `json:"qr_svg_data_url,omitempty"`
	CodigoAsistido string                 `json:"codigo_asistido,omitempty"`
	ModoEntrega    string                 `json:"modo_entrega,omitempty"`
	Mensaje        string                 `json:"mensaje"`
}

func (s *AuthService) passwordFingerprint(passwordHash string) string {
	sum := sha256.Sum256([]byte(passwordHash))
	return hex.EncodeToString(sum[:8])
}

func (s *AuthService) sign2FAChallenge(user *domain.User, ttl time.Duration) string {
	expUnix := s.now().Add(ttl).Unix()
	payload := fmt.Sprintf("%s|%d|%s", user.ID, expUnix, s.passwordFingerprint(user.PasswordHash))
	payloadB64 := base64.RawURLEncoding.EncodeToString([]byte(payload))

	mac := hmac.New(sha256.New, s.challengeSecret)
	_, _ = mac.Write([]byte(payloadB64))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payloadB64 + "." + sig
}

func (s *AuthService) verify2FAChallenge(rawToken string) (string, string, error) {
	parts := strings.Split(strings.TrimSpace(rawToken), ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", domain.ErrInvalidTwoFactorCode
	}
	mac := hmac.New(sha256.New, s.challengeSecret)
	_, _ = mac.Write([]byte(parts[0]))
	expectedSig := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(expectedSig), []byte(parts[1])) != 1 {
		return "", "", domain.ErrInvalidTwoFactorCode
	}

	rawPayload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", "", domain.ErrInvalidTwoFactorCode
	}
	fields := strings.Split(string(rawPayload), "|")
	if len(fields) != 3 || fields[0] == "" {
		return "", "", domain.ErrInvalidTwoFactorCode
	}
	expUnix, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || s.now().Unix() > expUnix {
		return "", "", domain.ErrInvalidTwoFactorCode
	}
	return fields[0], fields[2], nil
}

func (s *AuthService) issueTwoFactorChallenge(ctx context.Context, user *domain.User) (AuthResponse, error) {
	challenge := s.sign2FAChallenge(user, twoFactorChallengeTTL)
	if user.TwoFactorMethod == domain.TwoFactorTOTP {
		return AuthResponse{
			Requires2FA:     true,
			TwoFactorMethod: domain.TwoFactorTOTP,
			ChallengeToken:  challenge,
			Message:         "Ingresa el código de 6 dígitos de tu aplicación autenticadora.",
		}, nil
	}

	otpCode, otpHash, err := generateSixDigitOTP()
	if err != nil {
		return AuthResponse{}, err
	}
	exp := s.now().Add(twoFactorEmailOTPTTL)
	if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
		if err := gov.SaveEmailOTP(ctx, user.ID, otpHash, exp); err != nil {
			return AuthResponse{}, err
		}
	} else {
		user.EmailOTPHash = otpHash
		user.EmailOTPExpiresAt = &exp
	}

	if s.mailer != nil {
		if recMailer, ok := s.mailer.(domain.AccountRecoveryEmailPort); ok {
			_, _ = recMailer.SendTwoFactorCode(ctx, user.Email, user.Name, otpCode)
		} else {
			_, _ = s.mailer.SendVerificationCode(ctx, user.Email, user.Name, otpCode)
		}
	}

	assist := ""
	if s.mailer == nil || !s.mailer.IsConfigured() {
		assist = otpCode
	}

	return AuthResponse{
		Requires2FA:     true,
		TwoFactorMethod: domain.TwoFactorEmail,
		ChallengeToken:  challenge,
		Message:         "Enviamos un código de seguridad 2FA de 6 dígitos a tu correo electrónico.",
		CodigoAsistido:  assist,
	}, nil
}

// VerifyLogin2FA valida el desafío de segundo factor (App Autenticadora TOTP o Correo) y emite la sesión JWT.
func (s *AuthService) VerifyLogin2FA(ctx context.Context, challengeToken, rawCode string) (AuthResponse, error) {
	userID, pwdSig, err := s.verify2FAChallenge(challengeToken)
	if err != nil {
		return AuthResponse{}, domain.ErrInvalidTwoFactorCode
	}
	code := strings.TrimSpace(rawCode)
	if !isSixDigits(code) {
		return AuthResponse{}, domain.ErrInvalidTwoFactorCode
	}

	user, err := s.users.FindByID(ctx, userID)
	if err != nil || user == nil || user.Status != domain.UserActive || !user.TwoFactorEnabled {
		return AuthResponse{}, domain.ErrInvalidTwoFactorCode
	}
	if s.passwordFingerprint(user.PasswordHash) != pwdSig {
		return AuthResponse{}, domain.ErrInvalidTwoFactorCode
	}

	switch user.TwoFactorMethod {
	case domain.TwoFactorTOTP:
		if user.TwoFactorSecret == "" || !VerifyTOTPCode(user.TwoFactorSecret, code, s.now()) {
			return AuthResponse{}, domain.ErrInvalidTwoFactorCode
		}
	case domain.TwoFactorEmail:
		now := s.now()
		if user.EmailOTPHash == "" || user.EmailOTPExpiresAt == nil || !now.Before(*user.EmailOTPExpiresAt) {
			return AuthResponse{}, domain.ErrInvalidTwoFactorCode
		}
		if subtle.ConstantTimeCompare([]byte(user.EmailOTPHash), []byte(hashOTPCode(code))) != 1 {
			return AuthResponse{}, domain.ErrInvalidTwoFactorCode
		}
		if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
			_ = gov.SaveEmailOTP(ctx, user.ID, "", now)
		} else {
			user.EmailOTPHash = ""
			user.EmailOTPExpiresAt = nil
		}
	default:
		return AuthResponse{}, domain.ErrInvalidTwoFactorCode
	}

	return s.issueAuthResponse(ctx, user)
}

// RequestPasswordReset genera un enlace único temporal (30 min, sin códigos) para cambio de contraseña.
func (s *AuthService) RequestPasswordReset(ctx context.Context, rawEmail string) (PasswordResetDispatch, error) {
	email, err := domain.ValidateEmailAddress(rawEmail)
	if err != nil {
		return PasswordResetDispatch{}, domain.ErrInvalidEmail
	}

	genericMsg := "Si el correo está registrado, enviamos un enlace seguro para cambiar tu contraseña."
	provider := "SANDBOX_ASISTIDO"
	mode := "SANDBOX_ASISTIDO"
	if s.mailer != nil {
		provider = s.mailer.ProviderSummary()
		if s.mailer.IsConfigured() {
			mode = "SMTP"
		}
	}

	user, err := s.users.FindByEmail(ctx, email)
	if errors.Is(err, domain.ErrUserNotFound) || user == nil {
		// Respuesta anti-enumeración OWASP: no revela si el correo existe o no
		return PasswordResetDispatch{
			Enviado:         true,
			ModoEntrega:     mode,
			Proveedor:       provider,
			ExpiraEnMinutos: 30,
			Mensaje:         genericMsg,
		}, nil
	}
	if err != nil {
		return PasswordResetDispatch{}, err
	}

	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return PasswordResetDispatch{}, err
	}
	rawToken := hex.EncodeToString(tokenBytes)
	resetHash := hashOTPCode(rawToken)
	exp := s.now().Add(passwordResetTTL)

	if sec, ok := s.users.(domain.UserSecurityRepository); ok {
		if err := sec.SavePasswordResetToken(ctx, user.ID, resetHash, exp); err != nil {
			return PasswordResetDispatch{}, err
		}
	} else {
		user.PasswordResetHash = resetHash
		user.PasswordResetExpiresAt = &exp
	}

	relativeLink := "/?reset_token=" + rawToken
	fullLink := strings.TrimRight(s.appOrigin, "/") + relativeLink
	sentOK := true
	if s.mailer != nil {
		if recMailer, ok := s.mailer.(domain.AccountRecoveryEmailPort); ok {
			m, sendErr := recMailer.SendPasswordResetLink(ctx, user.Email, user.Name, fullLink)
			if sendErr != nil {
				sentOK = false
				mode = "SMTP_ERROR"
			} else {
				mode = m
			}
		}
	}

	assistedLink := ""
	if s.mailer == nil || !s.mailer.IsConfigured() {
		assistedLink = relativeLink
	}

	return PasswordResetDispatch{
		Enviado:         sentOK,
		ModoEntrega:     mode,
		Proveedor:       provider,
		ExpiraEnMinutos: 30,
		Mensaje:         genericMsg,
		EnlaceAsistido:  assistedLink,
	}, nil
}

// ResetPasswordWithToken consume el enlace único de recuperación y establece la nueva contraseña.
func (s *AuthService) ResetPasswordWithToken(ctx context.Context, rawToken, newPassword string) error {
	token := strings.TrimSpace(rawToken)
	if len(token) < 32 {
		return domain.ErrInvalidResetToken
	}
	if len(newPassword) < 8 {
		return domain.ErrInvalidPassword
	}

	targetHash := hashOTPCode(token)
	var user *domain.User
	if sec, ok := s.users.(domain.UserSecurityRepository); ok {
		u, err := sec.FindByPasswordResetHash(ctx, targetHash)
		if err != nil || u == nil {
			return domain.ErrInvalidResetToken
		}
		user = u
	} else if adminRepo, ok := s.users.(domain.AdminUserRepository); ok {
		all, _ := adminRepo.ListUsers(ctx, "", "")
		for _, candidate := range all {
			if candidate != nil && subtle.ConstantTimeCompare([]byte(candidate.PasswordResetHash), []byte(targetHash)) == 1 {
				user = candidate
				break
			}
		}
	}
	if user == nil || user.PasswordResetHash == "" || user.PasswordResetExpiresAt == nil || !s.now().Before(*user.PasswordResetExpiresAt) {
		return domain.ErrInvalidResetToken
	}
	if subtle.ConstantTimeCompare([]byte(user.PasswordResetHash), []byte(targetHash)) != 1 {
		return domain.ErrInvalidResetToken
	}

	newPwdHash, err := s.hasher.Hash(newPassword)
	if err != nil {
		return err
	}

	if sec, ok := s.users.(domain.UserSecurityRepository); ok {
		return sec.ConsumePasswordResetAndSetPassword(ctx, user.ID, newPwdHash)
	}
	if pwdRepo, ok := s.users.(domain.PasswordHashUpdater); ok {
		_ = pwdRepo.UpdatePasswordHash(ctx, user.ID, newPwdHash)
	}
	user.PasswordHash = newPwdHash
	user.PasswordResetHash = ""
	user.PasswordResetExpiresAt = nil
	user.EmailVerified = true
	return nil
}

// BeginTwoFactorSetup inicia la configuración opcional de 2FA (TOTP con QR local o EMAIL) desde Mi Perfil.
func (s *AuthService) BeginTwoFactorSetup(ctx context.Context, userID string, method domain.TwoFactorMethod) (TwoFactorSetupView, error) {
	if !domain.IsValidTwoFactorMethod(method) {
		return TwoFactorSetupView{}, domain.ErrInvalidTwoFactorCode
	}
	user, err := s.users.FindByID(ctx, userID)
	if err != nil || user == nil {
		return TwoFactorSetupView{}, domain.ErrUserNotFound
	}

	if method == domain.TwoFactorTOTP {
		secret, err := GenerateTOTPSecret()
		if err != nil {
			return TwoFactorSetupView{}, err
		}
		keepEnabled := user.TwoFactorEnabled
		keepMethod := user.TwoFactorMethod
		if sec, ok := s.users.(domain.UserSecurityRepository); ok {
			if err := sec.SaveTwoFactorConfig(ctx, user.ID, keepEnabled, keepMethod, secret); err != nil {
				return TwoFactorSetupView{}, err
			}
		} else {
			user.TwoFactorSecret = secret
		}

		uri := BuildOTPAuthURI("LiveBid", user.Email, secret)
		qrDataURL, err := RenderQRCodeSVGDataURL(uri)
		if err != nil {
			return TwoFactorSetupView{}, err
		}
		return TwoFactorSetupView{
			Metodo:       domain.TwoFactorTOTP,
			SecretManual: FormatTOTPSecretHuman(secret),
			OTPAuthURI:   uri,
			QRSVGDataURL: qrDataURL,
			Mensaje:      "Escanea el código QR con Google Authenticator o Authy e ingresa el código de 6 dígitos para activar 2FA.",
		}, nil
	}

	// Método EMAIL
	otpCode, otpHash, err := generateSixDigitOTP()
	if err != nil {
		return TwoFactorSetupView{}, err
	}
	exp := s.now().Add(twoFactorEmailOTPTTL)
	if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
		if err := gov.SaveEmailOTP(ctx, user.ID, otpHash, exp); err != nil {
			return TwoFactorSetupView{}, err
		}
	} else {
		user.EmailOTPHash = otpHash
		user.EmailOTPExpiresAt = &exp
	}

	mode := "SANDBOX_ASISTIDO"
	if s.mailer != nil {
		if recMailer, ok := s.mailer.(domain.AccountRecoveryEmailPort); ok {
			if m, sErr := recMailer.SendTwoFactorCode(ctx, user.Email, user.Name, otpCode); sErr == nil {
				mode = m
			}
		} else if m, sErr := s.mailer.SendVerificationCode(ctx, user.Email, user.Name, otpCode); sErr == nil {
			mode = m
		}
	}
	assist := ""
	if s.mailer == nil || !s.mailer.IsConfigured() {
		assist = otpCode
	}

	return TwoFactorSetupView{
		Metodo:         domain.TwoFactorEmail,
		CodigoAsistido: assist,
		ModoEntrega:    mode,
		Mensaje:        "Enviamos un código de 6 dígitos a tu correo para confirmar y activar 2FA.",
	}, nil
}

// EnableTwoFactor confirma el código inicial de 6 dígitos y deja activo 2FA en la cuenta del usuario.
func (s *AuthService) EnableTwoFactor(ctx context.Context, userID string, method domain.TwoFactorMethod, rawCode string) (UserView, error) {
	if !domain.IsValidTwoFactorMethod(method) {
		return UserView{}, domain.ErrInvalidTwoFactorCode
	}
	code := strings.TrimSpace(rawCode)
	if !isSixDigits(code) {
		return UserView{}, domain.ErrInvalidTwoFactorCode
	}
	user, err := s.users.FindByID(ctx, userID)
	if err != nil || user == nil {
		return UserView{}, domain.ErrUserNotFound
	}

	secretToSave := ""
	switch method {
	case domain.TwoFactorTOTP:
		if strings.TrimSpace(user.TwoFactorSecret) == "" {
			return UserView{}, domain.ErrTwoFactorNotSetup
		}
		if !VerifyTOTPCode(user.TwoFactorSecret, code, s.now()) {
			return UserView{}, domain.ErrInvalidTwoFactorCode
		}
		secretToSave = user.TwoFactorSecret
	case domain.TwoFactorEmail:
		now := s.now()
		if user.EmailOTPHash == "" || user.EmailOTPExpiresAt == nil || !now.Before(*user.EmailOTPExpiresAt) {
			return UserView{}, domain.ErrInvalidTwoFactorCode
		}
		if subtle.ConstantTimeCompare([]byte(user.EmailOTPHash), []byte(hashOTPCode(code))) != 1 {
			return UserView{}, domain.ErrInvalidTwoFactorCode
		}
		if gov, ok := s.users.(domain.UserGovernanceRepository); ok {
			_ = gov.SaveEmailOTP(ctx, user.ID, "", now)
		} else {
			user.EmailOTPHash = ""
			user.EmailOTPExpiresAt = nil
		}
	}

	if sec, ok := s.users.(domain.UserSecurityRepository); ok {
		if err := sec.SaveTwoFactorConfig(ctx, user.ID, true, method, secretToSave); err != nil {
			return UserView{}, err
		}
		if refreshed, rErr := s.users.FindByID(ctx, user.ID); rErr == nil && refreshed != nil {
			return toUserView(refreshed), nil
		}
	}
	user.TwoFactorEnabled = true
	user.TwoFactorMethod = method
	user.TwoFactorSecret = secretToSave
	return toUserView(user), nil
}

// DisableTwoFactor desactiva 2FA previa validación de la contraseña actual del usuario.
func (s *AuthService) DisableTwoFactor(ctx context.Context, userID, currentPassword string) (UserView, error) {
	user, err := s.users.FindByID(ctx, userID)
	if err != nil || user == nil {
		return UserView{}, domain.ErrUserNotFound
	}
	if err := s.hasher.Compare(user.PasswordHash, currentPassword); err != nil {
		return UserView{}, domain.ErrInvalidCredentials
	}

	if sec, ok := s.users.(domain.UserSecurityRepository); ok {
		if err := sec.SaveTwoFactorConfig(ctx, user.ID, false, domain.TwoFactorNone, ""); err != nil {
			return UserView{}, err
		}
		if refreshed, rErr := s.users.FindByID(ctx, user.ID); rErr == nil && refreshed != nil {
			return toUserView(refreshed), nil
		}
	}
	user.TwoFactorEnabled = false
	user.TwoFactorMethod = domain.TwoFactorNone
	user.TwoFactorSecret = ""
	return toUserView(user), nil
}
