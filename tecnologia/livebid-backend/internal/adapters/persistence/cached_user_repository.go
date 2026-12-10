package persistence

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/fxrl01/livebid-backend/internal/core/domain"
	"github.com/redis/go-redis/v9"
)

const userCacheInvalidateChannel = "livebid:cache:user:invalidate"

type cachedUserEntry struct {
	user      domain.User
	expiresAt time.Time
}

// CachedUserRepository decora un domain.UserRepository con caché TTL en memoria
// e invalidación distribuida vía Redis Pub/Sub entre réplicas horizontales.
type CachedUserRepository struct {
	mu          sync.RWMutex
	inner       domain.UserRepository
	ttl         time.Duration
	entries     map[string]cachedUserEntry
	now         func() time.Time
	redisClient *redis.Client
}

// WithRedisInvalidation habilita la propagación multi-instancia de invalidación RBAC/KYC.
func (r *CachedUserRepository) WithRedisInvalidation(ctx context.Context, client *redis.Client) *CachedUserRepository {
	if client == nil {
		return r
	}
	r.redisClient = client
	go func() {
		pubsub := client.Subscribe(ctx, userCacheInvalidateChannel)
		defer func() { _ = pubsub.Close() }()
		ch := pubsub.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				if id := strings.TrimSpace(msg.Payload); id != "" {
					r.invalidateLocal(id)
				}
			}
		}
	}()
	return r
}

func NewCachedUserRepository(inner domain.UserRepository, ttl time.Duration) *CachedUserRepository {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &CachedUserRepository{
		inner:   inner,
		ttl:     ttl,
		entries: make(map[string]cachedUserEntry),
		now:     time.Now,
	}
}

func (r *CachedUserRepository) FindByEmail(ctx context.Context, email string) (*domain.User, error) {
	return r.inner.FindByEmail(ctx, email)
}

func (r *CachedUserRepository) FindByID(ctx context.Context, id string) (*domain.User, error) {
	now := r.now()
	r.mu.RLock()
	entry, ok := r.entries[id]
	r.mu.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		copyUser := entry.user
		return &copyUser, nil
	}

	user, err := r.inner.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	r.entries[id] = cachedUserEntry{
		user:      *user,
		expiresAt: now.Add(r.ttl),
	}
	r.mu.Unlock()

	copyUser := *user
	return &copyUser, nil
}

func (r *CachedUserRepository) ListUsers(ctx context.Context, status domain.UserStatus, role domain.UserRole) ([]*domain.User, error) {
	if adminRepo, ok := r.inner.(domain.AdminUserRepository); ok {
		return adminRepo.ListUsers(ctx, status, role)
	}
	return []*domain.User{}, nil
}

func (r *CachedUserRepository) Save(ctx context.Context, user *domain.User) error {
	if err := r.inner.Save(ctx, user); err != nil {
		return err
	}
	if user != nil {
		r.Invalidate(user.ID)
	}
	return nil
}

func (r *CachedUserRepository) UpdateStatus(ctx context.Context, id string, status domain.UserStatus) error {
	if err := r.inner.UpdateStatus(ctx, id, status); err != nil {
		return err
	}
	r.Invalidate(id)
	return nil
}

func (r *CachedUserRepository) UpdateKYCAndStatus(ctx context.Context, id string, status domain.UserStatus, kycApproved bool) error {
	if adminRepo, ok := r.inner.(domain.AdminUserRepository); ok {
		if err := adminRepo.UpdateKYCAndStatus(ctx, id, status, kycApproved); err != nil {
			return err
		}
		r.Invalidate(id)
		return nil
	}
	return r.UpdateStatus(ctx, id, status)
}

func (r *CachedUserRepository) UpdateRole(ctx context.Context, id string, role domain.UserRole) error {
	if adminRepo, ok := r.inner.(domain.AdminUserRepository); ok {
		if err := adminRepo.UpdateRole(ctx, id, role); err != nil {
			return err
		}
		r.Invalidate(id)
		return nil
	}
	return nil
}

func (r *CachedUserRepository) UpdateProfile(ctx context.Context, id, name, phone, documentID, walletAddress, bio string) error {
	if updater, ok := r.inner.(domain.UserProfileUpdater); ok {
		if err := updater.UpdateProfile(ctx, id, name, phone, documentID, walletAddress, bio); err != nil {
			return err
		}
		r.Invalidate(id)
	}
	return nil
}

func (r *CachedUserRepository) UpdatePasswordHash(ctx context.Context, id, passwordHash string) error {
	if updater, ok := r.inner.(domain.PasswordHashUpdater); ok {
		if err := updater.UpdatePasswordHash(ctx, id, passwordHash); err != nil {
			return err
		}
		r.Invalidate(id)
	}
	return nil
}

func (r *CachedUserRepository) SaveEmailOTP(ctx context.Context, userID, otpHash string, expiresAt time.Time) error {
	if gov, ok := r.inner.(domain.UserGovernanceRepository); ok {
		if err := gov.SaveEmailOTP(ctx, userID, otpHash, expiresAt); err != nil {
			return err
		}
		r.Invalidate(userID)
	}
	return nil
}

func (r *CachedUserRepository) MarkEmailVerified(ctx context.Context, userID string, newStatus domain.UserStatus, newRole domain.UserRole, kycApproved bool) error {
	if gov, ok := r.inner.(domain.UserGovernanceRepository); ok {
		if err := gov.MarkEmailVerified(ctx, userID, newStatus, newRole, kycApproved); err != nil {
			return err
		}
		r.Invalidate(userID)
	}
	return nil
}

func (r *CachedUserRepository) AdminUpdateUser(ctx context.Context, userID string, params domain.AdminUpdateUserParams) error {
	if gov, ok := r.inner.(domain.UserGovernanceRepository); ok {
		if err := gov.AdminUpdateUser(ctx, userID, params); err != nil {
			return err
		}
		r.Invalidate(userID)
	}
	return nil
}

func (r *CachedUserRepository) DeleteUserWithoutHistory(ctx context.Context, userID string) error {
	if gov, ok := r.inner.(domain.UserGovernanceRepository); ok {
		if err := gov.DeleteUserWithoutHistory(ctx, userID); err != nil {
			return err
		}
		r.Invalidate(userID)
	}
	return nil
}

func (r *CachedUserRepository) GetAuthPolicy(ctx context.Context) (domain.AuthGovernancePolicy, error) {
	if gov, ok := r.inner.(domain.UserGovernanceRepository); ok {
		return gov.GetAuthPolicy(ctx)
	}
	return domain.DefaultAuthGovernancePolicy(), nil
}

func (r *CachedUserRepository) SaveAuthPolicy(ctx context.Context, policy domain.AuthGovernancePolicy) (domain.AuthGovernancePolicy, error) {
	if gov, ok := r.inner.(domain.UserGovernanceRepository); ok {
		return gov.SaveAuthPolicy(ctx, policy)
	}
	return policy, nil
}

func (r *CachedUserRepository) SavePasswordResetToken(ctx context.Context, userID, resetHash string, expiresAt time.Time) error {
	if sec, ok := r.inner.(domain.UserSecurityRepository); ok {
		if err := sec.SavePasswordResetToken(ctx, userID, resetHash, expiresAt); err != nil {
			return err
		}
		r.Invalidate(userID)
	}
	return nil
}

func (r *CachedUserRepository) FindByPasswordResetHash(ctx context.Context, resetHash string) (*domain.User, error) {
	if sec, ok := r.inner.(domain.UserSecurityRepository); ok {
		return sec.FindByPasswordResetHash(ctx, resetHash)
	}
	return nil, domain.ErrUserNotFound
}

func (r *CachedUserRepository) ConsumePasswordResetAndSetPassword(ctx context.Context, userID, newPasswordHash string) error {
	if sec, ok := r.inner.(domain.UserSecurityRepository); ok {
		if err := sec.ConsumePasswordResetAndSetPassword(ctx, userID, newPasswordHash); err != nil {
			return err
		}
		r.Invalidate(userID)
	}
	return nil
}

func (r *CachedUserRepository) SaveTwoFactorConfig(ctx context.Context, userID string, enabled bool, method domain.TwoFactorMethod, secret string) error {
	if sec, ok := r.inner.(domain.UserSecurityRepository); ok {
		if err := sec.SaveTwoFactorConfig(ctx, userID, enabled, method, secret); err != nil {
			return err
		}
		r.Invalidate(userID)
	}
	return nil
}

func (r *CachedUserRepository) Invalidate(id string) {
	r.invalidateLocal(id)
	if r.redisClient != nil && id != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_ = r.redisClient.Publish(ctx, userCacheInvalidateChannel, id).Err()
		cancel()
	}
}

func (r *CachedUserRepository) invalidateLocal(id string) {
	r.mu.Lock()
	delete(r.entries, id)
	r.mu.Unlock()
}
