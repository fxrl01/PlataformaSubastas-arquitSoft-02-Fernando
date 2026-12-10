package domain

import (
	"errors"
	"net/mail"
	"strings"
	"time"
)

type UserRole string

const (
	RoleBidder     UserRole = "POSTOR"
	RoleSeller     UserRole = "VENDEDOR"
	RoleAuctioneer UserRole = "MARTILLERO"
	RoleAdmin      UserRole = "ADMIN"
)

func IsValidRole(role UserRole) bool {
	switch role {
	case RoleBidder, RoleSeller, RoleAuctioneer, RoleAdmin:
		return true
	default:
		return false
	}
}

// IsPublicRegistrableRole restringe el auto-registro público exclusivamente a POSTOR y VENDEDOR.
// Los roles institucionales (MARTILLERO y ADMIN) solo pueden ser designados por un Administrador.
func IsPublicRegistrableRole(role UserRole) bool {
	return role == RoleBidder || role == RoleSeller
}

type UserStatus string

const (
	UserPending   UserStatus = "PENDIENTE"
	UserActive    UserStatus = "ACTIVO"
	UserSuspended UserStatus = "SUSPENDIDO"
	UserBlocked   UserStatus = "BLOQUEADO"
)

type TwoFactorMethod string

const (
	TwoFactorNone  TwoFactorMethod = ""
	TwoFactorTOTP  TwoFactorMethod = "TOTP"
	TwoFactorEmail TwoFactorMethod = "EMAIL"
)

func IsValidTwoFactorMethod(m TwoFactorMethod) bool {
	return m == TwoFactorTOTP || m == TwoFactorEmail
}

func IsValidUserStatus(status UserStatus) bool {
	switch status {
	case UserPending, UserActive, UserSuspended, UserBlocked:
		return true
	default:
		return false
	}
}

var (
	ErrInvalidEmail               = errors.New("domain: correo electrónico inválido")
	ErrDisposableEmail            = errors.New("domain: no se permiten correos temporales o desechables")
	ErrInvalidPassword            = errors.New("domain: contraseña inválida")
	ErrInvalidUser                = errors.New("domain: usuario inválido")
	ErrInvalidRole                = errors.New("domain: rol de usuario inválido")
	ErrInvalidUserStatus          = errors.New("domain: estado de usuario inválido")
	ErrUserAlreadyExists          = errors.New("domain: usuario ya registrado")
	ErrUserNotFound               = errors.New("domain: usuario no encontrado")
	ErrInvalidCredentials         = errors.New("domain: credenciales inválidas")
	ErrEmailNotVerified           = errors.New("domain: correo electrónico pendiente de verificación")
	ErrAccountPendingApproval     = errors.New("domain: cuenta pendiente de aprobación administrativa")
	ErrInvalidVerificationCode    = errors.New("domain: código de verificación inválido o expirado")
	ErrUserNotActive              = errors.New("domain: usuario suspendido o bloqueado")
	ErrUserHasActivity            = errors.New("domain: el usuario posee historial de pujas, garantías o subastas")
	ErrCannotDeleteProtectedAdmin = errors.New("domain: cuenta administrativa protegida contra baja o degradación")
	ErrRefreshTokenInvalid        = errors.New("domain: refresh token inválido")
	ErrInvalidResetToken          = errors.New("domain: enlace de recuperación inválido o expirado")
	ErrInvalidTwoFactorCode       = errors.New("domain: código de seguridad 2FA inválido o expirado")
	ErrTwoFactorNotSetup          = errors.New("domain: inicia primero la configuración de 2FA antes de confirmar")
)

var disposableEmailDomains = map[string]struct{}{
	"mailinator.com":    {},
	"yopmail.com":       {},
	"tempmail.com":      {},
	"temp-mail.org":     {},
	"10minutemail.com":  {},
	"guerrillamail.com": {},
	"trashmail.com":     {},
	"sharklasers.com":   {},
	"dispostable.com":   {},
	"fakeinbox.com":     {},
}

// ValidateEmailAddress valida sintaxis RFC 5322, dominio con TLD real y bloquea dominios desechables.
func ValidateEmailAddress(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if len(email) < 6 || len(email) > 150 || strings.ContainsAny(email, " \t\r\n<>") {
		return "", ErrInvalidEmail
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || strings.ToLower(parsed.Address) != email {
		return "", ErrInvalidEmail
	}
	atIdx := strings.LastIndexByte(email, '@')
	host := email[atIdx+1:]
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return "", ErrInvalidEmail
	}
	for _, lbl := range labels {
		if len(lbl) == 0 || strings.HasPrefix(lbl, "-") || strings.HasSuffix(lbl, "-") {
			return "", ErrInvalidEmail
		}
		for i := 0; i < len(lbl); i++ {
			ch := lbl[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return "", ErrInvalidEmail
			}
		}
	}
	tld := labels[len(labels)-1]
	if len(tld) < 2 {
		return "", ErrInvalidEmail
	}
	for i := 0; i < len(tld); i++ {
		if tld[i] < 'a' || tld[i] > 'z' {
			return "", ErrInvalidEmail
		}
	}
	if _, blocked := disposableEmailDomains[host]; blocked {
		return "", ErrDisposableEmail
	}
	return email, nil
}

// AuthGovernancePolicy define las políticas dinámicas de verificación de correo y auto-acceso controladas por ADMIN.
type AuthGovernancePolicy struct {
	RequireEmailVerification    bool      `json:"require_email_verification"`
	AutoActivateVerifiedBidders bool      `json:"auto_activate_verified_bidders"`
	AutoActivateVerifiedSellers bool      `json:"auto_activate_verified_sellers"`
	SMTPConfigured              bool      `json:"smtp_configured"`
	SMTPHost                    string    `json:"smtp_host,omitempty"`
	UpdatedAt                   time.Time `json:"updated_at,omitempty"`
}

func DefaultAuthGovernancePolicy() AuthGovernancePolicy {
	return AuthGovernancePolicy{
		RequireEmailVerification:    true,
		AutoActivateVerifiedBidders: true,
		AutoActivateVerifiedSellers: true,
	}
}

type User struct {
	ID                     string
	Name                   string
	Email                  string
	PasswordHash           string
	Role                   UserRole
	RequestedRole          UserRole
	Status                 UserStatus
	EmailVerified          bool
	EmailOTPHash           string
	EmailOTPExpiresAt      *time.Time
	PasswordResetHash      string
	PasswordResetExpiresAt *time.Time
	TwoFactorEnabled       bool
	TwoFactorMethod        TwoFactorMethod
	TwoFactorSecret        string
	KYCApproved            bool
	DocumentID             string
	Phone                  string
	WalletAddress          string
	Bio                    string
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

func NewUser(id, name, email, passwordHash string, now time.Time) (*User, error) {
	normalizedEmail, err := ValidateEmailAddress(email)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" || passwordHash == "" {
		return nil, ErrInvalidUser
	}
	return &User{
		ID:            id,
		Name:          strings.TrimSpace(name),
		Email:         normalizedEmail,
		PasswordHash:  passwordHash,
		Role:          RoleBidder,
		RequestedRole: RoleBidder,
		Status:        UserPending,
		EmailVerified: false,
		KYCApproved:   false,
		CreatedAt:     now,
		UpdatedAt:     now,
	}, nil
}
