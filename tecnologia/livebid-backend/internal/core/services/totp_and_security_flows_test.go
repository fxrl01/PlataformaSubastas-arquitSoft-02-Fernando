package services_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fxrl01/livebid-backend/internal/adapters/notifications"
	"github.com/fxrl01/livebid-backend/internal/core/domain"
	"github.com/fxrl01/livebid-backend/internal/core/services"
)

func TestTOTPGenerationVerificationAndLocalQRCodeSVG(t *testing.T) {
	secret, err := services.GenerateTOTPSecret()
	if err != nil || len(secret) < 26 {
		t.Fatalf("expected >=26 char Base32 TOTP secret, len=%d err=%v", len(secret), err)
	}
	human := services.FormatTOTPSecretHuman(secret)
	if !strings.Contains(human, " ") {
		t.Fatalf("expected grouped human secret, got %q", human)
	}

	now := time.Unix(1_735_000_000, 0)
	codeNow, err := services.GenerateTOTPCodeAt(secret, now)
	if err != nil || len(codeNow) != 6 {
		t.Fatalf("expected 6-digit TOTP code, got %q err=%v", codeNow, err)
	}
	if !services.VerifyTOTPCode(secret, codeNow, now) {
		t.Fatal("expected current TOTP code to verify")
	}
	// Tolerancia de ±1 ventana de 30s (RFC 6238 §5.2)
	if !services.VerifyTOTPCode(secret, codeNow, now.Add(25*time.Second)) {
		t.Fatal("expected TOTP code to verify within +30s drift window")
	}
	if services.VerifyTOTPCode(secret, codeNow, now.Add(120*time.Second)) {
		t.Fatal("expected TOTP code from 2 minutes ago to be rejected")
	}

	uri := services.BuildOTPAuthURI("LiveBid", "postor.seguro@subastaslive.me", secret)
	if !strings.HasPrefix(uri, "otpauth://totp/") || !strings.Contains(uri, "issuer=LiveBid") {
		t.Fatalf("unexpected otpauth URI: %s", uri)
	}
	qrDataURL, err := services.RenderQRCodeSVGDataURL(uri)
	if err != nil || !strings.HasPrefix(qrDataURL, "data:image/svg+xml;base64,") {
		t.Fatalf("expected base64 SVG QR data URL, err=%v url=%q", err, qrDataURL)
	}
	rawSVG, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(qrDataURL, "data:image/svg+xml;base64,"))
	if err != nil || !strings.Contains(string(rawSVG), "<svg") || !strings.Contains(string(rawSVG), "<path") {
		t.Fatalf("invalid decoded QR SVG: err=%v svg=%s", err, string(rawSVG))
	}
}

func TestPasswordResetMagicLinkAndDualMethodOptional2FA(t *testing.T) {
	ctx := context.Background()
	repo := &authUserRepo{}
	sandboxMailer := notifications.NewSMTPMailer(notifications.SMTPConfig{AppDomain: "subastaslive.me"})
	service := services.NewAuthService(repo, authHasher{}, authTokenIssuer{}).
		WithEmailVerification(sandboxMailer).
		WithChallengeSecret("unit-test-jwt-secret-32-bytes-key").
		WithAppOrigin("subastaslive.me")

	// 1. Registrar y confirmar correo (incluye enlace de 1 clic en modo asistido)
	reg, err := service.Register(ctx, services.RegisterUserCmd{
		Name: "Elena Segura", Email: "elena.segura@livebid.pe", Password: "InitialPassword1!", RequestedRole: domain.RoleBidder,
	})
	if err != nil {
		t.Fatalf("register failed: %v", err)
	}
	if reg.Verification == nil || !strings.Contains(reg.Verification.EnlaceConfirmacion, "verify_email=") {
		t.Fatalf("expected 1-click confirmation link in assisted dispatch, got %+v", reg.Verification)
	}
	verified, err := service.VerifyEmailCode(ctx, "elena.segura@livebid.pe", reg.Verification.CodigoAsistido)
	if err != nil || !verified.AutoLoggedIn {
		t.Fatalf("verify email failed: err=%v res=%+v", err, verified)
	}

	// 2. Recuperación de contraseña con Link Único (anti-enumeración + uso único sin códigos)
	unknownDispatch, err := service.RequestPasswordReset(ctx, "noexiste@livebid.pe")
	if err != nil || !unknownDispatch.Enviado || unknownDispatch.EnlaceAsistido != "" {
		t.Fatalf("expected anti-enumeration response without assisted link for unknown user, got %+v err=%v", unknownDispatch, err)
	}

	resetDispatch, err := service.RequestPasswordReset(ctx, "elena.segura@livebid.pe")
	if err != nil || !strings.HasPrefix(resetDispatch.EnlaceAsistido, "/?reset_token=") {
		t.Fatalf("expected password reset link, got %+v err=%v", resetDispatch, err)
	}
	rawResetToken := strings.TrimPrefix(resetDispatch.EnlaceAsistido, "/?reset_token=")

	if err := service.ResetPasswordWithToken(ctx, rawResetToken, "NuevaClaveSegura2!"); err != nil {
		t.Fatalf("reset password with valid link token failed: %v", err)
	}
	// Reutilizar el mismo enlace debe fallar (single-use token)
	if err := service.ResetPasswordWithToken(ctx, rawResetToken, "OtraClave999!"); !errors.Is(err, domain.ErrInvalidResetToken) {
		t.Fatalf("expected ErrInvalidResetToken on reused token, got %v", err)
	}
	// La contraseña antigua ya no funciona y la nueva sí
	if _, err := service.Login(ctx, services.LoginCmd{Email: "elena.segura@livebid.pe", Password: "InitialPassword1!"}); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("expected old password to be rejected, got %v", err)
	}
	loginOK, err := service.Login(ctx, services.LoginCmd{Email: "elena.segura@livebid.pe", Password: "NuevaClaveSegura2!"})
	if err != nil || loginOK.Requires2FA || loginOK.AccessToken == "" {
		t.Fatalf("expected normal login without 2FA before opt-in, err=%v resp=%+v", err, loginOK)
	}

	// 3. Activar 2FA Opcional Método 1: App Autenticadora (TOTP QR)
	totpSetup, err := service.BeginTwoFactorSetup(ctx, verified.User.ID, domain.TwoFactorTOTP)
	if err != nil || totpSetup.QRSVGDataURL == "" || totpSetup.SecretManual == "" {
		t.Fatalf("BeginTwoFactorSetup TOTP failed: err=%v view=%+v", err, totpSetup)
	}
	totpCode, err := services.GenerateTOTPCodeAt(totpSetup.SecretManual, time.Now())
	if err != nil {
		t.Fatalf("generate TOTP from manual secret failed: %v", err)
	}
	enabledView, err := service.EnableTwoFactor(ctx, verified.User.ID, domain.TwoFactorTOTP, totpCode)
	if err != nil || !enabledView.TwoFactorEnabled || enabledView.TwoFactorMethod != domain.TwoFactorTOTP {
		t.Fatalf("EnableTwoFactor TOTP failed: err=%v view=%+v", err, enabledView)
	}

	challengeResp, err := service.Login(ctx, services.LoginCmd{Email: "elena.segura@livebid.pe", Password: "NuevaClaveSegura2!"})
	if err != nil || !challengeResp.Requires2FA || challengeResp.AccessToken != "" || challengeResp.ChallengeToken == "" {
		t.Fatalf("expected 2FA TOTP challenge without access_token, err=%v resp=%+v", err, challengeResp)
	}
	if _, err := service.VerifyLogin2FA(ctx, challengeResp.ChallengeToken, "000000"); totpCode != "000000" && !errors.Is(err, domain.ErrInvalidTwoFactorCode) {
		t.Fatalf("expected ErrInvalidTwoFactorCode for wrong TOTP, got %v", err)
	}
	finalLogin, err := service.VerifyLogin2FA(ctx, challengeResp.ChallengeToken, totpCode)
	if err != nil || finalLogin.AccessToken == "" || finalLogin.Requires2FA {
		t.Fatalf("expected full JWT session after valid TOTP 2FA, err=%v resp=%+v", err, finalLogin)
	}

	// Desactivar 2FA exige la contraseña actual
	if _, err := service.DisableTwoFactor(ctx, verified.User.ID, "ClaveIncorrecta!"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials when disabling 2FA with wrong password, got %v", err)
	}
	disabledView, err := service.DisableTwoFactor(ctx, verified.User.ID, "NuevaClaveSegura2!")
	if err != nil || disabledView.TwoFactorEnabled {
		t.Fatalf("DisableTwoFactor failed: err=%v view=%+v", err, disabledView)
	}

	// 4. Activar 2FA Opcional Método 2: Código 2FA por Correo Electrónico
	emailSetup, err := service.BeginTwoFactorSetup(ctx, verified.User.ID, domain.TwoFactorEmail)
	if err != nil || len(emailSetup.CodigoAsistido) != 6 {
		t.Fatalf("BeginTwoFactorSetup EMAIL failed: err=%v view=%+v", err, emailSetup)
	}
	emailEnabled, err := service.EnableTwoFactor(ctx, verified.User.ID, domain.TwoFactorEmail, emailSetup.CodigoAsistido)
	if err != nil || !emailEnabled.TwoFactorEnabled || emailEnabled.TwoFactorMethod != domain.TwoFactorEmail {
		t.Fatalf("EnableTwoFactor EMAIL failed: err=%v view=%+v", err, emailEnabled)
	}
	emailChallenge, err := service.Login(ctx, services.LoginCmd{Email: "elena.segura@livebid.pe", Password: "NuevaClaveSegura2!"})
	if err != nil || !emailChallenge.Requires2FA || emailChallenge.TwoFactorMethod != domain.TwoFactorEmail || len(emailChallenge.CodigoAsistido) != 6 {
		t.Fatalf("expected EMAIL 2FA login challenge, err=%v resp=%+v", err, emailChallenge)
	}
	emailFinalLogin, err := service.VerifyLogin2FA(ctx, emailChallenge.ChallengeToken, emailChallenge.CodigoAsistido)
	if err != nil || emailFinalLogin.AccessToken == "" {
		t.Fatalf("expected JWT session after EMAIL 2FA code, err=%v resp=%+v", err, emailFinalLogin)
	}
	// Código 2FA por correo es de un solo uso
	if _, err := service.VerifyLogin2FA(ctx, emailChallenge.ChallengeToken, emailChallenge.CodigoAsistido); !errors.Is(err, domain.ErrInvalidTwoFactorCode) {
		t.Fatalf("expected used EMAIL 2FA code to be rejected on replay, got %v", err)
	}
}
