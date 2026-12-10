package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/fxrl01/livebid-backend/internal/adapters/security"
	"github.com/fxrl01/livebid-backend/internal/core/domain"
	"github.com/fxrl01/livebid-backend/internal/core/services"
)

type AuthHandler struct {
	auth *services.AuthService
}

func NewAuthHandler(auth *services.AuthService) *AuthHandler {
	return &AuthHandler{auth: auth}
}

type authContextKey struct{}

type AuthenticatedUser struct {
	ID   string          `json:"id"`
	Role domain.UserRole `json:"role"`
}

func RequireAuth(issuer *security.JWTIssuer, users domain.UserRepository, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "Bearer "
		header := r.Header.Get("Authorization")
		if len(header) <= len(prefix) || header[:len(prefix)] != prefix {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}
		claims, err := issuer.Verify(header[len(prefix):])
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid authentication token"})
			return
		}
		user, err := users.FindByID(r.Context(), claims.UserID)
		if err != nil || user.Status != domain.UserActive || user.Role != claims.Role {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid authentication token"})
			return
		}
		ctx := context.WithValue(r.Context(), authContextKey{}, AuthenticatedUser{ID: user.ID, Role: user.Role})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func CurrentUser(r *http.Request) (AuthenticatedUser, bool) {
	user, ok := r.Context().Value(authContextKey{}).(AuthenticatedUser)
	return user, ok
}

func RequireRoles(roles ...domain.UserRole) func(http.Handler) http.Handler {
	allowed := make(map[domain.UserRole]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := CurrentUser(r)
			if !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
				return
			}
			if _, ok := allowed[user.Role]; !ok {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "insufficient permissions"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type registerRequest struct {
	Name          string          `json:"name"`
	Email         string          `json:"email"`
	Password      string          `json:"password"`
	RequestedRole domain.UserRole `json:"rol_solicitado,omitempty"`
	DocumentID    string          `json:"documento_identidad,omitempty"`
	Phone         string          `json:"telefono,omitempty"`
	WalletAddress string          `json:"wallet_address,omitempty"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type verifyEmailRequest struct {
	Email string `json:"email"`
	Code  string `json:"codigo"`
}

type resendVerificationRequest struct {
	Email string `json:"email"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type updateRoleRequest struct {
	Role domain.UserRole `json:"rol"`
}

type updateStatusRequest struct {
	Status      domain.UserStatus `json:"estado"`
	KYCApproved *bool             `json:"kyc_aprobado,omitempty"`
}

type updatePolicyRequest struct {
	RequireEmailVerification    *bool `json:"require_email_verification,omitempty"`
	AutoActivateVerifiedBidders *bool `json:"auto_activate_verified_bidders,omitempty"`
	AutoActivateVerifiedSellers *bool `json:"auto_activate_verified_sellers,omitempty"`
}

type forgotPasswordRequest struct {
	Email string `json:"email"`
}

type resetPasswordRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

type verifyLogin2FARequest struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"codigo"`
}

type setup2FARequest struct {
	Method domain.TwoFactorMethod `json:"metodo"`
}

type enable2FARequest struct {
	Method domain.TwoFactorMethod `json:"metodo"`
	Code   string                 `json:"codigo"`
}

type disable2FARequest struct {
	Password string `json:"password"`
}

type adminCreateUserRequest struct {
	Name          string            `json:"name"`
	Email         string            `json:"email"`
	Password      string            `json:"password"`
	Role          domain.UserRole   `json:"rol"`
	Status        domain.UserStatus `json:"estado,omitempty"`
	EmailVerified *bool             `json:"email_verificado,omitempty"`
	KYCApproved   *bool             `json:"kyc_aprobado,omitempty"`
	DocumentID    string            `json:"documento_identidad,omitempty"`
	Phone         string            `json:"telefono,omitempty"`
	WalletAddress string            `json:"wallet_address,omitempty"`
	Bio           string            `json:"bio,omitempty"`
}

type adminUpdateUserRequest struct {
	Name          *string            `json:"name,omitempty"`
	Email         *string            `json:"email,omitempty"`
	NewPassword   *string            `json:"password,omitempty"`
	Role          *domain.UserRole   `json:"rol,omitempty"`
	Status        *domain.UserStatus `json:"estado,omitempty"`
	EmailVerified *bool              `json:"email_verificado,omitempty"`
	KYCApproved   *bool              `json:"kyc_aprobado,omitempty"`
	DocumentID    *string            `json:"documento_identidad,omitempty"`
	Phone         *string            `json:"telefono,omitempty"`
	WalletAddress *string            `json:"wallet_address,omitempty"`
	Bio           *string            `json:"bio,omitempty"`
}

func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	var request registerRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	user, err := h.auth.Register(r.Context(), services.RegisterUserCmd{
		Name:          request.Name,
		Email:         request.Email,
		Password:      request.Password,
		RequestedRole: domain.UserRole(strings.ToUpper(strings.TrimSpace(string(request.RequestedRole)))),
		DocumentID:    request.DocumentID,
		Phone:         request.Phone,
		WalletAddress: request.WalletAddress,
	})
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, user)
}

func (h *AuthHandler) VerifyEmail(w http.ResponseWriter, r *http.Request) {
	var request verifyEmailRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	result, err := h.auth.VerifyEmailCode(r.Context(), request.Email, request.Code)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *AuthHandler) ResendVerification(w http.ResponseWriter, r *http.Request) {
	var request resendVerificationRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	dispatch, err := h.auth.ResendVerificationCode(r.Context(), request.Email)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dispatch)
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var request loginRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	response, err := h.auth.Login(r.Context(), services.LoginCmd{
		Email: request.Email, Password: request.Password,
	})
	if err != nil {
		if errors.Is(err, domain.ErrEmailNotVerified) {
			dispatch, _ := h.auth.ResendVerificationCode(r.Context(), request.Email)
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error":               "email_not_verified",
				"message":             "Enviamos un código de 6 dígitos a tu correo para confirmar tu cuenta e ingresar.",
				"verificacion_correo": dispatch,
			})
			return
		}
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *AuthHandler) VerifyLogin2FA(w http.ResponseWriter, r *http.Request) {
	var req verifyLogin2FARequest
	if !decodeJSON(w, r, &req) {
		return
	}
	response, err := h.auth.VerifyLogin2FA(r.Context(), req.ChallengeToken, req.Code)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *AuthHandler) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req forgotPasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	dispatch, err := h.auth.RequestPasswordReset(r.Context(), req.Email)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dispatch)
}

func (h *AuthHandler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	var req resetPasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := h.auth.ResetPasswordWithToken(r.Context(), req.Token, req.NewPassword); err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"actualizado": true,
		"message":     "Tu contraseña ha sido actualizada correctamente. Ya puedes iniciar sesión.",
	})
}

func (h *AuthHandler) Setup2FA(w http.ResponseWriter, r *http.Request) {
	actor, ok := CurrentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var req setup2FARequest
	if !decodeJSON(w, r, &req) {
		return
	}
	method := domain.TwoFactorMethod(strings.ToUpper(strings.TrimSpace(string(req.Method))))
	view, err := h.auth.BeginTwoFactorSetup(r.Context(), actor.ID, method)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *AuthHandler) Enable2FA(w http.ResponseWriter, r *http.Request) {
	actor, ok := CurrentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var req enable2FARequest
	if !decodeJSON(w, r, &req) {
		return
	}
	method := domain.TwoFactorMethod(strings.ToUpper(strings.TrimSpace(string(req.Method))))
	updated, err := h.auth.EnableTwoFactor(r.Context(), actor.ID, method, req.Code)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *AuthHandler) Disable2FA(w http.ResponseWriter, r *http.Request) {
	actor, ok := CurrentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var req disable2FARequest
	if !decodeJSON(w, r, &req) {
		return
	}
	updated, err := h.auth.DisableTwoFactor(r.Context(), actor.ID, req.Password)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	var request refreshRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	response, err := h.auth.Refresh(r.Context(), request.RefreshToken)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid refresh token"})
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *AuthHandler) GetAuthPolicy(w http.ResponseWriter, r *http.Request) {
	policy, err := h.auth.GetGovernancePolicy(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (h *AuthHandler) UpdateAuthPolicy(w http.ResponseWriter, r *http.Request) {
	var req updatePolicyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	policy, err := h.auth.UpdateGovernancePolicy(r.Context(), services.UpdateAuthPolicyCmd{
		RequireEmailVerification:    req.RequireEmailVerification,
		AutoActivateVerifiedBidders: req.AutoActivateVerifiedBidders,
		AutoActivateVerifiedSellers: req.AutoActivateVerifiedSellers,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (h *AuthHandler) AdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req adminCreateUserRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	created, err := h.auth.AdminCreateUser(r.Context(), services.AdminCreateUserCmd{
		Name:          req.Name,
		Email:         req.Email,
		Password:      req.Password,
		Role:          domain.UserRole(strings.ToUpper(strings.TrimSpace(string(req.Role)))),
		Status:        domain.UserStatus(strings.ToUpper(strings.TrimSpace(string(req.Status)))),
		EmailVerified: req.EmailVerified,
		KYCApproved:   req.KYCApproved,
		DocumentID:    req.DocumentID,
		Phone:         req.Phone,
		WalletAddress: req.WalletAddress,
		Bio:           req.Bio,
	})
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *AuthHandler) AdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := CurrentUser(r)
	var req adminUpdateUserRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	var normRole *domain.UserRole
	if req.Role != nil {
		rVal := domain.UserRole(strings.ToUpper(strings.TrimSpace(string(*req.Role))))
		normRole = &rVal
	}
	var normStatus *domain.UserStatus
	if req.Status != nil {
		sVal := domain.UserStatus(strings.ToUpper(strings.TrimSpace(string(*req.Status))))
		normStatus = &sVal
	}
	updated, err := h.auth.AdminUpdateUser(r.Context(), actor.ID, r.PathValue("id"), services.AdminUpdateUserCmd{
		Name:          req.Name,
		Email:         req.Email,
		NewPassword:   req.NewPassword,
		Role:          normRole,
		Status:        normStatus,
		EmailVerified: req.EmailVerified,
		KYCApproved:   req.KYCApproved,
		DocumentID:    req.DocumentID,
		Phone:         req.Phone,
		WalletAddress: req.WalletAddress,
		Bio:           req.Bio,
	})
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *AuthHandler) AdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := CurrentUser(r)
	if err := h.auth.AdminDeleteUser(r.Context(), actor.ID, r.PathValue("id")); err != nil {
		writeAuthError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AuthHandler) AdminSendVerification(w http.ResponseWriter, r *http.Request) {
	dispatch, err := h.auth.AdminSendVerificationCode(r.Context(), r.PathValue("id"))
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dispatch)
}

func (h *AuthHandler) ActivateUser(w http.ResponseWriter, r *http.Request) {
	if err := h.auth.ActivateUser(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AuthHandler) ListUsers(w http.ResponseWriter, r *http.Request) {
	statusFilter := domain.UserStatus(strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("estado"))))
	roleFilter := domain.UserRole(strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("rol"))))

	users, err := h.auth.ListUsers(r.Context(), statusFilter, roleFilter)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidRole) || errors.Is(err, domain.ErrInvalidUserStatus) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (h *AuthHandler) UpdateUserRole(w http.ResponseWriter, r *http.Request) {
	var request updateRoleRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	role := domain.UserRole(strings.ToUpper(strings.TrimSpace(string(request.Role))))
	updated, err := h.auth.UpdateUserRole(r.Context(), r.PathValue("id"), role)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidRole) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid user role"})
			return
		}
		if errors.Is(err, domain.ErrUserNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *AuthHandler) UpdateUserStatus(w http.ResponseWriter, r *http.Request) {
	var request updateStatusRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	status := domain.UserStatus(strings.ToUpper(strings.TrimSpace(string(request.Status))))
	updated, err := h.auth.UpdateUserStatus(r.Context(), r.PathValue("id"), status, request.KYCApproved)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidUserStatus) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid user status"})
			return
		}
		if errors.Is(err, domain.ErrUserNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

type updateProfileRequest struct {
	Name          string `json:"name,omitempty"`
	Phone         string `json:"telefono,omitempty"`
	DocumentID    string `json:"documento_identidad,omitempty"`
	WalletAddress string `json:"wallet_address,omitempty"`
	Bio           string `json:"bio,omitempty"`
}

func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	user, ok := CurrentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	if h.auth != nil {
		if profile, err := h.auth.GetProfile(r.Context(), user.ID); err == nil {
			writeJSON(w, http.StatusOK, profile)
			return
		}
	}
	writeJSON(w, http.StatusOK, user)
}

func (h *AuthHandler) UpdateMe(w http.ResponseWriter, r *http.Request) {
	user, ok := CurrentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var req updateProfileRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if h.auth == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "profile service unavailable"})
		return
	}
	updated, err := h.auth.UpdateProfile(r.Context(), user.ID, services.UpdateProfileCmd{
		Name:          req.Name,
		Phone:         req.Phone,
		DocumentID:    req.DocumentID,
		WalletAddress: req.WalletAddress,
		Bio:           req.Bio,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not update profile"})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if r.Body == nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return false
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return false
	}
	return true
}

func writeAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrDisposableEmail):
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "disposable_email_not_allowed",
			"message": "No se permiten dominios de correo temporal o desechable; usa un correo real.",
		})
	case errors.Is(err, domain.ErrInvalidEmail):
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid_email",
			"message": "Ingresa una dirección de correo electrónico válida (ejemplo: nombre@dominio.com).",
		})
	case errors.Is(err, domain.ErrInvalidVerificationCode):
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid_verification_code",
			"message": "El código de 6 dígitos es incorrecto o expiró. Solicita un nuevo código e inténtalo otra vez.",
		})
	case errors.Is(err, domain.ErrInvalidResetToken):
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid_reset_token",
			"message": "El enlace de recuperación es inválido, ya fue utilizado o expiró. Solicita un nuevo enlace.",
		})
	case errors.Is(err, domain.ErrInvalidTwoFactorCode):
		writeJSON(w, http.StatusUnauthorized, map[string]string{
			"error":   "invalid_2fa_code",
			"message": "El código de verificación en dos pasos (2FA) es incorrecto o expiró.",
		})
	case errors.Is(err, domain.ErrTwoFactorNotSetup):
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "two_factor_not_setup",
			"message": "Inicia primero la configuración del método 2FA antes de confirmar el código.",
		})
	case errors.Is(err, domain.ErrInvalidUser), errors.Is(err, domain.ErrInvalidPassword),
		errors.Is(err, domain.ErrInvalidRole), errors.Is(err, domain.ErrInvalidUserStatus):
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid registration data",
			"message": "Verifica que todos los campos obligatorios y la contraseña (mínimo 8 caracteres) sean válidos.",
		})
	case errors.Is(err, domain.ErrUserAlreadyExists):
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":   "user already registered",
			"message": "Ya existe una cuenta registrada con ese correo electrónico.",
		})
	case errors.Is(err, domain.ErrUserHasActivity):
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":   "user_has_activity",
			"message": "No se puede eliminar un usuario con historial de pujas, garantías o subastas; usa Suspender o Bloquear.",
		})
	case errors.Is(err, domain.ErrCannotDeleteProtectedAdmin):
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error":   "protected_admin_account",
			"message": "La cuenta principal de Administración o tu propia sesión activa está protegida contra baja o degradación.",
		})
	case errors.Is(err, domain.ErrEmailNotVerified):
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error":   "email_not_verified",
			"message": "Enviamos un código de 6 dígitos a tu correo para confirmar tu cuenta e ingresar.",
		})
	case errors.Is(err, domain.ErrAccountPendingApproval):
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error":   "account_pending_kyc",
			"message": "Tu correo ya está verificado. Tu solicitud de rol está pendiente de aprobación por Administración.",
		})
	case errors.Is(err, domain.ErrUserNotActive):
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error":   "account_suspended",
			"message": "Tu cuenta se encuentra suspendida o bloqueada por Administración.",
		})
	case errors.Is(err, domain.ErrUserNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{
			"error":   "user not found",
			"message": "No encontramos una cuenta asociada a ese identificador o correo.",
		})
	case errors.Is(err, domain.ErrInvalidCredentials):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
