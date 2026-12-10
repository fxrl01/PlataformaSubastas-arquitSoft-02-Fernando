package persistence

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/fxrl01/livebid-backend/internal/core/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresUserRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresUserRepository(pool *pgxpool.Pool) *PostgresUserRepository {
	return &PostgresUserRepository{pool: pool}
}

const userSelectColumns = `
	SELECT id, nombre, email, password_hash, rol,
		COALESCE(rol_solicitado, rol), estado,
		COALESCE(email_verificado, false), COALESCE(email_otp_hash, ''), email_otp_expires_at,
		COALESCE(password_reset_hash, ''), password_reset_expires_at,
		COALESCE(two_factor_enabled, false), COALESCE(two_factor_method, ''), COALESCE(two_factor_secret, ''),
		COALESCE(kyc_aprobado, false),
		COALESCE(documento_identidad, ''), COALESCE(telefono, ''), COALESCE(wallet_address, ''),
		COALESCE(bio, ''),
		created_at, updated_at
	FROM usuarios`

func (r *PostgresUserRepository) FindByEmail(ctx context.Context, email string) (*domain.User, error) {
	query := userSelectColumns + ` WHERE email = $1`
	user, err := scanUser(r.pool.QueryRow(ctx, query, email))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user by email: %w", err)
	}
	return user, nil
}

func (r *PostgresUserRepository) FindByID(ctx context.Context, id string) (*domain.User, error) {
	query := userSelectColumns + ` WHERE id = $1`
	user, err := scanUser(r.pool.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user by id: %w", err)
	}
	return user, nil
}

func (r *PostgresUserRepository) ListUsers(ctx context.Context, status domain.UserStatus, role domain.UserRole) ([]*domain.User, error) {
	query := userSelectColumns + ` WHERE ($1 = '' OR estado = $1) AND ($2 = '' OR rol = $2) ORDER BY created_at DESC`
	rows, err := r.pool.Query(ctx, query, string(status), string(role))
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	var result []*domain.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user row: %w", err)
		}
		result = append(result, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user rows: %w", err)
	}
	return result, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(row rowScanner) (*domain.User, error) {
	user := &domain.User{}
	var methodRaw string
	err := row.Scan(
		&user.ID,
		&user.Name,
		&user.Email,
		&user.PasswordHash,
		&user.Role,
		&user.RequestedRole,
		&user.Status,
		&user.EmailVerified,
		&user.EmailOTPHash,
		&user.EmailOTPExpiresAt,
		&user.PasswordResetHash,
		&user.PasswordResetExpiresAt,
		&user.TwoFactorEnabled,
		&methodRaw,
		&user.TwoFactorSecret,
		&user.KYCApproved,
		&user.DocumentID,
		&user.Phone,
		&user.WalletAddress,
		&user.Bio,
		&user.CreatedAt,
		&user.UpdatedAt,
	)
	user.TwoFactorMethod = domain.TwoFactorMethod(methodRaw)
	return user, err
}

func (r *PostgresUserRepository) Save(ctx context.Context, user *domain.User) error {
	requestedRole := user.RequestedRole
	if requestedRole == "" {
		requestedRole = user.Role
	}
	const query = `
		INSERT INTO usuarios
			(id, nombre, email, password_hash, rol, rol_solicitado, estado,
			 email_verificado, email_otp_hash, email_otp_expires_at,
			 password_reset_hash, password_reset_expires_at,
			 two_factor_enabled, two_factor_method, two_factor_secret,
			 kyc_aprobado, documento_identidad, telefono, wallet_address, bio, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22)`

	_, err := r.pool.Exec(ctx, query,
		user.ID, user.Name, user.Email, user.PasswordHash,
		user.Role, requestedRole, user.Status,
		user.EmailVerified, user.EmailOTPHash, user.EmailOTPExpiresAt,
		user.PasswordResetHash, user.PasswordResetExpiresAt,
		user.TwoFactorEnabled, string(user.TwoFactorMethod), user.TwoFactorSecret,
		user.KYCApproved, user.DocumentID, user.Phone, user.WalletAddress, user.Bio,
		user.CreatedAt, user.UpdatedAt,
	)
	if err != nil {
		var constraintErr *pgconn.PgError
		if errors.As(err, &constraintErr) && constraintErr.Code == "23505" {
			return domain.ErrUserAlreadyExists
		}
		return fmt.Errorf("save user: %w", err)
	}
	return nil
}

func (r *PostgresUserRepository) UpdateStatus(ctx context.Context, id string, status domain.UserStatus) error {
	kyc := status == domain.UserActive
	return r.UpdateKYCAndStatus(ctx, id, status, kyc)
}

func (r *PostgresUserRepository) UpdateKYCAndStatus(ctx context.Context, id string, status domain.UserStatus, kycApproved bool) error {
	autoVerifyEmail := status == domain.UserActive
	result, err := r.pool.Exec(ctx,
		`UPDATE usuarios
		 SET estado = $1,
		     kyc_aprobado = $2,
		     email_verificado = (email_verificado OR $3),
		     updated_at = CURRENT_TIMESTAMP
		 WHERE id = $4`,
		string(status), kycApproved, autoVerifyEmail, id,
	)
	if err != nil {
		return fmt.Errorf("update user kyc and status: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *PostgresUserRepository) UpdateRole(ctx context.Context, id string, role domain.UserRole) error {
	result, err := r.pool.Exec(ctx,
		`UPDATE usuarios SET rol = $1, rol_solicitado = $1, updated_at = CURRENT_TIMESTAMP WHERE id = $2`,
		role, id,
	)
	if err != nil {
		return fmt.Errorf("update user role: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *PostgresUserRepository) UpdateProfile(ctx context.Context, id, name, phone, documentID, walletAddress, bio string) error {
	result, err := r.pool.Exec(ctx,
		`UPDATE usuarios
		 SET nombre = $1, telefono = $2, documento_identidad = $3, wallet_address = $4, bio = $5, updated_at = CURRENT_TIMESTAMP
		 WHERE id = $6`,
		name, phone, documentID, walletAddress, bio, id,
	)
	if err != nil {
		return fmt.Errorf("update user profile: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *PostgresUserRepository) UpdatePasswordHash(ctx context.Context, id, passwordHash string) error {
	result, err := r.pool.Exec(ctx,
		`UPDATE usuarios SET password_hash = $1, updated_at = CURRENT_TIMESTAMP WHERE id = $2`,
		passwordHash, id,
	)
	if err != nil {
		return fmt.Errorf("update user password hash: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *PostgresUserRepository) SaveEmailOTP(ctx context.Context, userID, otpHash string, expiresAt time.Time) error {
	result, err := r.pool.Exec(ctx,
		`UPDATE usuarios
		 SET email_otp_hash = $1, email_otp_expires_at = $2, updated_at = CURRENT_TIMESTAMP
		 WHERE id = $3`,
		otpHash, expiresAt, userID,
	)
	if err != nil {
		return fmt.Errorf("save email otp: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *PostgresUserRepository) MarkEmailVerified(ctx context.Context, userID string, newStatus domain.UserStatus, newRole domain.UserRole, kycApproved bool) error {
	result, err := r.pool.Exec(ctx,
		`UPDATE usuarios
		 SET email_verificado = TRUE,
		     email_otp_hash = '',
		     email_otp_expires_at = NULL,
		     estado = $1,
		     rol = $2,
		     rol_solicitado = $2,
		     kyc_aprobado = $3,
		     updated_at = CURRENT_TIMESTAMP
		 WHERE id = $4`,
		newStatus, newRole, kycApproved, userID,
	)
	if err != nil {
		return fmt.Errorf("mark email verified: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *PostgresUserRepository) AdminUpdateUser(ctx context.Context, userID string, p domain.AdminUpdateUserParams) error {
	result, err := r.pool.Exec(ctx,
		`UPDATE usuarios
		 SET nombre = $1,
		     email = $2,
		     rol = $3,
		     rol_solicitado = $4,
		     estado = $5,
		     email_verificado = $6,
		     kyc_aprobado = $7,
		     documento_identidad = $8,
		     telefono = $9,
		     wallet_address = $10,
		     bio = $11,
		     updated_at = CURRENT_TIMESTAMP
		 WHERE id = $12`,
		p.Name, p.Email, p.Role, p.RequestedRole, p.Status,
		p.EmailVerified, p.KYCApproved, p.DocumentID, p.Phone, p.WalletAddress, p.Bio, userID,
	)
	if err != nil {
		var constraintErr *pgconn.PgError
		if errors.As(err, &constraintErr) && constraintErr.Code == "23505" {
			return domain.ErrUserAlreadyExists
		}
		return fmt.Errorf("admin update user: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *PostgresUserRepository) DeleteUserWithoutHistory(ctx context.Context, userID string) error {
	if userID == "usr_admin_root" {
		return domain.ErrCannotDeleteProtectedAdmin
	}
	var hasActivity bool
	const checkQuery = `
		SELECT EXISTS (SELECT 1 FROM pujas WHERE postor_id = $1)
		    OR EXISTS (SELECT 1 FROM garantias WHERE postor_id = $1)
		    OR EXISTS (SELECT 1 FROM subastas WHERE vendedor_id = $1 OR martillero_id = $1 OR postor_lider_id = $1)`
	if err := r.pool.QueryRow(ctx, checkQuery, userID).Scan(&hasActivity); err != nil {
		return fmt.Errorf("check user activity before delete: %w", err)
	}
	if hasActivity {
		return domain.ErrUserHasActivity
	}

	result, err := r.pool.Exec(ctx, `DELETE FROM usuarios WHERE id = $1`, userID)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *PostgresUserRepository) GetAuthPolicy(ctx context.Context) (domain.AuthGovernancePolicy, error) {
	p := domain.DefaultAuthGovernancePolicy()
	err := r.pool.QueryRow(ctx,
		`SELECT require_email_verification, auto_activate_verified_bidders, auto_activate_verified_sellers, updated_at
		 FROM configuracion_auth_politica WHERE id = 1`,
	).Scan(&p.RequireEmailVerification, &p.AutoActivateVerifiedBidders, &p.AutoActivateVerifiedSellers, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DefaultAuthGovernancePolicy(), nil
	}
	if err != nil {
		return domain.DefaultAuthGovernancePolicy(), fmt.Errorf("get auth policy: %w", err)
	}
	return p, nil
}

func (r *PostgresUserRepository) SaveAuthPolicy(ctx context.Context, p domain.AuthGovernancePolicy) (domain.AuthGovernancePolicy, error) {
	err := r.pool.QueryRow(ctx,
		`INSERT INTO configuracion_auth_politica
		   (id, require_email_verification, auto_activate_verified_bidders, auto_activate_verified_sellers, updated_at)
		 VALUES (1, $1, $2, $3, CURRENT_TIMESTAMP)
		 ON CONFLICT (id) DO UPDATE SET
		   require_email_verification = EXCLUDED.require_email_verification,
		   auto_activate_verified_bidders = EXCLUDED.auto_activate_verified_bidders,
		   auto_activate_verified_sellers = EXCLUDED.auto_activate_verified_sellers,
		   updated_at = CURRENT_TIMESTAMP
		 RETURNING updated_at`,
		p.RequireEmailVerification, p.AutoActivateVerifiedBidders, p.AutoActivateVerifiedSellers,
	).Scan(&p.UpdatedAt)
	if err != nil {
		return p, fmt.Errorf("save auth policy: %w", err)
	}
	return p, nil
}

func (r *PostgresUserRepository) SavePasswordResetToken(ctx context.Context, userID, resetHash string, expiresAt time.Time) error {
	result, err := r.pool.Exec(ctx,
		`UPDATE usuarios
		 SET password_reset_hash = $1, password_reset_expires_at = $2, updated_at = CURRENT_TIMESTAMP
		 WHERE id = $3`,
		resetHash, expiresAt, userID,
	)
	if err != nil {
		return fmt.Errorf("save password reset token: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *PostgresUserRepository) FindByPasswordResetHash(ctx context.Context, resetHash string) (*domain.User, error) {
	if resetHash == "" {
		return nil, domain.ErrUserNotFound
	}
	query := userSelectColumns + ` WHERE password_reset_hash = $1`
	user, err := scanUser(r.pool.QueryRow(ctx, query, resetHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user by password reset hash: %w", err)
	}
	return user, nil
}

func (r *PostgresUserRepository) ConsumePasswordResetAndSetPassword(ctx context.Context, userID, newPasswordHash string) error {
	result, err := r.pool.Exec(ctx,
		`UPDATE usuarios
		 SET password_hash = $1,
		     password_reset_hash = '',
		     password_reset_expires_at = NULL,
		     email_verificado = TRUE,
		     updated_at = CURRENT_TIMESTAMP
		 WHERE id = $2`,
		newPasswordHash, userID,
	)
	if err != nil {
		return fmt.Errorf("consume password reset token: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *PostgresUserRepository) SaveTwoFactorConfig(ctx context.Context, userID string, enabled bool, method domain.TwoFactorMethod, secret string) error {
	result, err := r.pool.Exec(ctx,
		`UPDATE usuarios
		 SET two_factor_enabled = $1,
		     two_factor_method = $2,
		     two_factor_secret = $3,
		     updated_at = CURRENT_TIMESTAMP
		 WHERE id = $4`,
		enabled, string(method), secret, userID,
	)
	if err != nil {
		return fmt.Errorf("save two factor config: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}
