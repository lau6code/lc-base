// Package token 是用户令牌的签发、改范围与吊销；令牌只存散列，范围按读/写分开，吊销即刻生效。

package token

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// ExpiryPolicy 支持永久有效、指定 expires_at（unix 秒）或都不给走默认 TTL；两者同时给是矛盾请求。
type ExpiryPolicy struct {
	NeverExpires bool
	ExpiresAt    *int64
}

type UserTokenService struct {
	db     *store.DB
	ttl    func() time.Duration
	logger *slog.Logger
}

type UserTokenOptions struct {
	// TTL 传 nil 时用 DefaultUserTokenTTL。
	TTL    func() time.Duration
	Logger *slog.Logger
}

const DefaultUserTokenTTL = 30 * 24 * time.Hour

func NewUserTokenService(db *store.DB, o UserTokenOptions) *UserTokenService {
	ttl := o.TTL
	if ttl == nil {
		ttl = func() time.Duration { return DefaultUserTokenTTL }
	}
	return &UserTokenService{db: db, ttl: ttl, logger: o.Logger}
}

func (s *UserTokenService) TTL() time.Duration {
	return tokenTTL(s.ttl, DefaultUserTokenTTL)
}

// Create 生成一枚新令牌，原始令牌只此一次可见：库里只存 SHA-256 散列，泄露也无法还原；scope 建完不能改。
func (s *UserTokenService) Create(ctx context.Context, userID int64, name, scope string, policy ExpiryPolicy, actorID *int64) (string, *domain.UserToken, error) {
	name, err := validateTokenName(name)
	if err != nil {
		return "", nil, err
	}
	if err := validateTokenScope(scope); err != nil {
		return "", nil, err
	}
	expiresAt, err := s.resolveExpiry(policy)
	if err != nil {
		return "", nil, err
	}
	raw, hash, prefix, err := crypto.GenerateUserToken()
	if err != nil {
		return "", nil, err
	}
	tok := &domain.UserToken{
		UserID:      userID,
		Name:        name,
		TokenHash:   hash,
		TokenPrefix: prefix,
		Scope:       scope,
		ExpiresAt:   expiresAt,
	}
	if err := s.db.CreateUserToken(ctx, tok, actorID); err != nil {
		return "", nil, fmt.Errorf("写用户令牌: %w", err)
	}
	// 读回来而不是自己拼：操作者列只有库里那一版才有。
	saved, err := s.db.UserTokenByHash(ctx, hash)
	if err != nil {
		return "", nil, fmt.Errorf("读回新建的令牌 %d: %w", tok.ID, err)
	}
	return raw, saved, nil
}

func (s *UserTokenService) resolveExpiry(policy ExpiryPolicy) (*int64, error) {
	return resolveTokenExpiry(policy, s.TTL())
}

// SetExpiry 只改失效时间、不动散列，令牌本体不变。
func (s *UserTokenService) SetExpiry(ctx context.Context, id, userID int64, policy ExpiryPolicy, actorID *int64) error {
	expiresAt, err := s.resolveExpiry(policy)
	if err != nil {
		return err
	}
	if err := s.db.SetUserTokenExpiry(ctx, id, userID, expiresAt, actorID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return faults.ErrInvalidToken
		}
		return fmt.Errorf("改令牌 %d 的失效时间: %w", id, err)
	}
	return nil
}

func (s *UserTokenService) List(ctx context.Context, userID int64) ([]domain.UserToken, error) {
	toks, err := s.db.ListUserTokens(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("列用户 %d 的令牌: %w", userID, err)
	}
	return toks, nil
}

func (s *UserTokenService) Revoke(ctx context.Context, id, userID int64) error {
	if err := s.db.DeleteUserToken(ctx, id, userID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return faults.ErrInvalidToken
		}
		return fmt.Errorf("吊销令牌 %d: %w", id, err)
	}
	return nil
}

// RevokeAll 吊销某用户的全部令牌，用于封禁、删号、改密后清除凭据。
func (s *UserTokenService) RevokeAll(ctx context.Context, userID int64) (int64, error) {
	n, err := s.db.DeleteUserTokensOfUser(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("吊销用户 %d 的全部令牌: %w", userID, err)
	}
	return n, nil
}

// Verify 校验用户令牌，令牌不存在、已过期或属主被禁用一律 faults.ErrInvalidToken，不区分原因以免泄露可用性信息。
func (s *UserTokenService) Verify(ctx context.Context, raw string) (*domain.User, *domain.UserToken, error) {
	if !crypto.IsUserToken(raw) {
		return nil, nil, faults.ErrInvalidToken
	}
	hash := crypto.HashUserToken(raw)
	tok, err := s.db.UserTokenByHash(ctx, hash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, faults.ErrInvalidToken
		}
		return nil, nil, fmt.Errorf("读用户令牌: %w", err)
	}
	user, err := s.db.UserByID(ctx, tok.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, faults.ErrInvalidToken
		}
		return nil, nil, fmt.Errorf("读令牌属主 %d: %w", tok.UserID, err)
	}
	if user.Disabled {
		return nil, nil, faults.ErrInvalidToken
	}
	if tok.ExpiresAt != nil && *tok.ExpiresAt <= time.Now().Unix() {
		return nil, nil, faults.ErrInvalidToken
	}
	// 最近使用时间只是观测数据，写失败不影响鉴权结论，但必须记日志而非静默。
	if err := s.db.TouchUserToken(ctx, tok.ID, time.Now().Unix(), &tok.UserID); err != nil && s.logger != nil {
		s.logger.Warn("更新用户令牌最近使用时间失败", "err", err, "token_id", tok.ID)
	}
	return user, tok, nil
}

// resolveTokenExpiry 返回 nil 表示永久有效（落 NULL）；永久必须由用户显式选择，不给参数走系统默认 TTL，否则会意外发出永不过期的凭据。
func resolveTokenExpiry(policy ExpiryPolicy, ttl time.Duration) (*int64, error) {
	if policy.NeverExpires && policy.ExpiresAt != nil {
		return nil, fmt.Errorf("%w: 不能同时指定失效时间和永久有效", faults.ErrInvalidUserInput)
	}
	if policy.NeverExpires {
		return nil, nil
	}
	now := store.Now()
	if policy.ExpiresAt == nil {
		// 系统默认：从现在起算一个 TTL。
		v := now + int64(ttl/time.Second)
		return &v, nil
	}
	if *policy.ExpiresAt <= now {
		return nil, fmt.Errorf("%w: 失效时间必须晚于当前时间", faults.ErrInvalidUserInput)
	}
	v := *policy.ExpiresAt
	return &v, nil
}

// tokenTTL 在接线缺失或取到非正数时用默认值：有效期为 0 等于一出生就作废。
func tokenTTL(fn func() time.Duration, def time.Duration) time.Duration {
	if fn == nil {
		return def
	}
	d := fn()
	if d <= 0 {
		return def
	}
	return d
}

func validateTokenScope(scope string) error {
	switch scope {
	case domain.TokenScopeReadOnly, domain.TokenScopeReadWrite:
		return nil
	}
	return fmt.Errorf("%w: 只能是 readonly 或 readwrite，收到 %q", faults.ErrInvalidTokenScope, scope)
}

func validateTokenName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: 不能为空", faults.ErrInvalidTokenName)
	}
	if len(name) > 64 {
		return "", fmt.Errorf("%w: 不能超过 64 个字符", faults.ErrInvalidTokenName)
	}
	return name, nil
}
