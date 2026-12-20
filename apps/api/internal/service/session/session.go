// Package session 是会话 JWT 的签发、校验、续签与吊销：短期 JWT 加服务端吊销表，吊销立即失效。

package session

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
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/cache"
	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

const (
	cacheKeySessionEpochPrefix  = "jwt-session-epoch:"
	cacheKeyActiveSessionPrefix = "jwt-active-session:"

	sessionSecretBytes = 32
	sessionIDBytes     = 16
	jwtIDBytes         = 16
	sessionEpochBytes  = 16
)

type SessionServiceOptions struct {
	DB                *store.DB
	Cache             func() cache.Cache
	TTL               func() time.Duration
	RenewThreshold    func() time.Duration
	AllowMultiSession func() bool
	// Now 可空，默认 time.Now；测试用它控制过期与续签阈值。
	Now func() time.Time
}

// SessionService 签发并校验 Web 会话 JWT：签名密钥按会话存在缓存，续签与登出都会轮换/删除对应密钥。
type SessionService struct {
	db                *store.DB
	cacheFn           func() cache.Cache
	ttl               func() time.Duration
	renewThreshold    func() time.Duration
	allowMultiSession func() bool
	nowFn             func() time.Time
}

func NewSessionService(o SessionServiceOptions) *SessionService {
	return &SessionService{
		db:                o.DB,
		cacheFn:           o.Cache,
		ttl:               o.TTL,
		renewThreshold:    o.RenewThreshold,
		allowMultiSession: o.AllowMultiSession,
		nowFn:             o.Now,
	}
}

func (s *SessionService) now() time.Time {
	if s.nowFn == nil {
		return time.Now()
	}
	return s.nowFn()
}

// SessionAuth 是校验结果；RenewedToken 非空表示已轮换密钥并签发新 token，调用方须写回 Cookie。
type SessionAuth struct {
	User         *domain.User
	RenewedToken string
	RenewedTTL   time.Duration
}

func (s *SessionService) config() (ttl, threshold time.Duration, err error) {
	if s.ttl == nil || s.renewThreshold == nil {
		return 0, 0, errors.New("会话有效期配置未接线")
	}
	ttl = s.ttl()
	threshold = s.renewThreshold()
	if ttl <= 0 {
		return 0, 0, fmt.Errorf("core.jwt_ttl_seconds 的值非法: %s", ttl)
	}
	if threshold <= 0 || threshold >= ttl {
		return 0, 0, fmt.Errorf("core.jwt_renew_threshold_seconds 必须大于 0 且小于有效时长（实际 %s，时长 %s）",
			threshold, ttl)
	}
	return ttl, threshold, nil
}

func (s *SessionService) cache() (cache.Cache, error) {
	if s.cacheFn == nil {
		return nil, fmt.Errorf("%w: 缓存未接线", faults.ErrSessionUnavailable)
	}
	c := s.cacheFn()
	if c == nil {
		return nil, fmt.Errorf("%w: 缓存为空", faults.ErrSessionUnavailable)
	}
	return c, nil
}

func (s *SessionService) multiSessionAllowed() bool {
	if s.allowMultiSession == nil {
		return true
	}
	return s.allowMultiSession()
}

// Issue 签发新会话 token；单端模式下清空该用户的密钥包，并把活跃 sid 指向新会话。
func (s *SessionService) Issue(ctx context.Context, userID int64, passwordHash string) (string, time.Duration, error) {
	ttl, _, err := s.config()
	if err != nil {
		return "", 0, err
	}
	c, err := s.cache()
	if err != nil {
		return "", 0, err
	}
	sid, err := randomHex(sessionIDBytes)
	if err != nil {
		return "", 0, fmt.Errorf("生成会话 sid: %w", err)
	}
	secret, err := randomBytes(sessionSecretBytes)
	if err != nil {
		return "", 0, fmt.Errorf("生成会话密钥: %w", err)
	}
	epoch, err := s.ensureEpoch(ctx, c, userID)
	if err != nil {
		return "", 0, err
	}
	multi := s.multiSessionAllowed()
	now := s.now()
	// 清包与写新会话条目合成一次读改写，避免中间被插入时留下不该存在的会话密钥。
	if err := updateSecretBundle(ctx, c, userID, ttl, now, func(bundle secretBundle) (secretBundle, error) {
		if !multi {
			// 单端模式整包清空，避免多端模式残留的密钥在切回多端后复活。
			bundle = secretBundle{}
		}
		bundle[sid] = secretEntry{Secret: encodeSecret(secret), ExpiresAt: now.Add(ttl).Unix()}
		return bundle, nil
	}); err != nil {
		return "", 0, err
	}
	if !multi {
		if err := c.Set(ctx, activeSessionKey(userID), []byte(sid), ttl); err != nil {
			return "", 0, fmt.Errorf("%w: 写活跃会话: %v", faults.ErrSessionUnavailable, err)
		}
	}
	token, err := signSessionWithSID(secret, userID, sid, epoch, passwordHash, ttl, now)
	if err != nil {
		return "", 0, err
	}
	return token, ttl, nil
}

// Authenticate 校验 Cookie 里的 JWT；剩余有效期小于阈值时轮换该 sid 的密钥并返回新 token。
func (s *SessionService) Authenticate(ctx context.Context, raw string) (*SessionAuth, error) {
	return s.authenticate(ctx, raw, true)
}

// AuthenticateWithoutRenew 校验 JWT 但不轮换密钥；登出必须走这条路径，否则续签轮换后旧 token 验签失败，
// 密钥条目删不掉，接口却回 204。
func (s *SessionService) AuthenticateWithoutRenew(ctx context.Context, raw string) (*SessionAuth, error) {
	return s.authenticate(ctx, raw, false)
}

func (s *SessionService) authenticate(ctx context.Context, raw string, allowRenew bool) (*SessionAuth, error) {
	ttl, threshold, err := s.config()
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, faults.ErrInvalidSession
	}
	c, err := s.cache()
	if err != nil {
		return nil, err
	}
	unverified, err := crypto.ParseJWTUnverified(raw)
	if err != nil {
		return nil, faults.ErrInvalidSession
	}
	now := s.now()
	secret, ok, err := readSecret(ctx, c, unverified.Sub, unverified.Sid, now)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, faults.ErrInvalidSession
	}
	claims, err := crypto.VerifyJWT(raw, secret, now)
	if err != nil {
		return nil, faults.ErrInvalidSession
	}
	if err := s.checkEpoch(ctx, c, claims); err != nil {
		return nil, err
	}
	multi := s.multiSessionAllowed()
	if !multi {
		active, ok, err := c.Get(ctx, activeSessionKey(claims.Sub))
		if err != nil {
			return nil, fmt.Errorf("%w: 读活跃会话: %v", faults.ErrSessionUnavailable, err)
		}
		if !ok || string(active) != claims.Sid {
			return nil, faults.ErrInvalidSession
		}
	}
	u, err := s.db.UserByID(ctx, claims.Sub)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, faults.ErrInvalidSession
		}
		return nil, fmt.Errorf("读会话用户 %d: %w", claims.Sub, err)
	}
	if u.Disabled {
		return nil, faults.ErrInvalidSession
	}
	if subtle.ConstantTimeCompare([]byte(passwordFingerprint(secret, u.PasswordHash)), []byte(claims.Pwv)) != 1 {
		return nil, faults.ErrInvalidSession
	}
	auth := &SessionAuth{User: u}
	if !allowRenew {
		return auth, nil
	}
	remaining := time.Duration(claims.Exp-now.Unix()) * time.Second
	if remaining >= threshold {
		return auth, nil
	}
	renewed, err := s.renew(ctx, c, claims, u.PasswordHash, ttl, multi, now)
	if err != nil {
		return nil, err
	}
	auth.RenewedToken = renewed
	auth.RenewedTTL = ttl
	return auth, nil
}

func (s *SessionService) renew(
	ctx context.Context, c cache.Cache, claims *crypto.JWTClaims,
	passwordHash string, ttl time.Duration, multi bool, now time.Time,
) (string, error) {
	newSecret, err := randomBytes(sessionSecretBytes)
	if err != nil {
		return "", fmt.Errorf("生成续签密钥: %w", err)
	}
	// 续签只换密钥，sid 不变：包里该 sid 的条目被新密钥覆盖。
	if err := updateSecretBundle(ctx, c, claims.Sub, ttl, now, func(bundle secretBundle) (secretBundle, error) {
		if _, found := bundle[claims.Sid]; !found {
			// 期间这个会话已经被吊销，重新写回去等于把已吊销的会话复活。
			return nil, faults.ErrInvalidSession
		}
		// 新 token 的有效期是签发时刻起算，条目的到期时间跟着新的有效期走。
		bundle[claims.Sid] = secretEntry{Secret: encodeSecret(newSecret), ExpiresAt: now.Add(ttl).Unix()}
		return bundle, nil
	}); err != nil {
		return "", err
	}
	if !multi {
		if err := c.Set(ctx, activeSessionKey(claims.Sub), []byte(claims.Sid), ttl); err != nil {
			return "", fmt.Errorf("%w: 刷新活跃会话: %v", faults.ErrSessionUnavailable, err)
		}
	}
	token, err := signSessionWithSID(newSecret, claims.Sub, claims.Sid, claims.Ue, passwordHash, ttl, now)
	if err != nil {
		return "", err
	}
	return token, nil
}

// Revoke 吊销当前会话：删除该 sid 的密钥使旧 token 立即失效，清理匹配的单端活跃记录。
// 密钥取不到或验签不过就什么都不做：吊销只认持有有效 token 的人。
func (s *SessionService) Revoke(ctx context.Context, raw string) error {
	if raw == "" {
		return nil
	}
	c, err := s.cache()
	if err != nil {
		return err
	}
	unverified, err := crypto.ParseJWTUnverified(raw)
	if err != nil {
		return nil
	}
	now := s.now()
	secret, ok, err := readSecret(ctx, c, unverified.Sub, unverified.Sid, now)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	claims, err := crypto.VerifyJWT(raw, secret, now)
	if err != nil {
		return nil
	}
	ttl, _, err := s.config()
	if err != nil {
		return err
	}
	if err := updateSecretBundle(ctx, c, claims.Sub, ttl, now, func(bundle secretBundle) (secretBundle, error) {
		delete(bundle, claims.Sid)
		return bundle, nil
	}); err != nil {
		return err
	}
	active, ok, err := c.Get(ctx, activeSessionKey(claims.Sub))
	if err != nil {
		return fmt.Errorf("%w: 读活跃会话: %v", faults.ErrSessionUnavailable, err)
	}
	if ok && string(active) == claims.Sid {
		if err := c.Delete(ctx, activeSessionKey(claims.Sub)); err != nil {
			return fmt.Errorf("%w: 删除活跃会话: %v", faults.ErrSessionUnavailable, err)
		}
	}
	return nil
}

// RevokeAll 让某用户的全部会话立即失效：删掉该用户的整个密钥包，再删用户纪元键。
// 密钥包是签名密钥本身，只删纪元键等于门锁换了、钥匙还挂在墙上。
func (s *SessionService) RevokeAll(ctx context.Context, userID int64) error {
	c, err := s.cache()
	if err != nil {
		return err
	}
	if err := c.Delete(ctx, userSecretsKey(userID)); err != nil {
		return fmt.Errorf("%w: 删除会话密钥包: %v", faults.ErrSessionUnavailable, err)
	}
	if err := c.Delete(ctx, epochKey(userID)); err != nil {
		return fmt.Errorf("%w: 删除会话纪元: %v", faults.ErrSessionUnavailable, err)
	}
	return nil
}

func (s *SessionService) checkEpoch(ctx context.Context, c cache.Cache, claims *crypto.JWTClaims) error {
	epoch, ok, err := c.Get(ctx, epochKey(claims.Sub))
	if err != nil {
		return fmt.Errorf("%w: 读会话纪元: %v", faults.ErrSessionUnavailable, err)
	}
	if !ok || subtle.ConstantTimeCompare(epoch, []byte(claims.Ue)) != 1 {
		return faults.ErrInvalidSession
	}
	return nil
}

func (s *SessionService) ensureEpoch(ctx context.Context, c cache.Cache, userID int64) (string, error) {
	key := epochKey(userID)
	epoch, ok, err := c.Get(ctx, key)
	if err != nil {
		return "", fmt.Errorf("%w: 读会话纪元: %v", faults.ErrSessionUnavailable, err)
	}
	if ok && len(epoch) > 0 {
		return string(epoch), nil
	}
	candidate, err := randomHex(sessionEpochBytes)
	if err != nil {
		return "", fmt.Errorf("生成会话纪元: %w", err)
	}
	created, err := c.SetNX(ctx, key, []byte(candidate), 0)
	if err != nil {
		return "", fmt.Errorf("%w: 创建会话纪元: %v", faults.ErrSessionUnavailable, err)
	}
	if created {
		return candidate, nil
	}
	epoch, ok, err = c.Get(ctx, key)
	if err != nil {
		return "", fmt.Errorf("%w: 读会话纪元: %v", faults.ErrSessionUnavailable, err)
	}
	if !ok || len(epoch) == 0 {
		return "", fmt.Errorf("%w: 会话纪元并发创建后仍缺失", faults.ErrSessionUnavailable)
	}
	return string(epoch), nil
}

func signSessionWithSID(secret []byte, userID int64, sid, epoch, passwordHash string, ttl time.Duration, now time.Time) (string, error) {
	jti, err := randomHex(jwtIDBytes)
	if err != nil {
		return "", fmt.Errorf("生成 jti: %w", err)
	}
	claims := crypto.JWTClaims{
		Sub: userID,
		Sid: sid,
		Jti: jti,
		Ue:  epoch,
		Iat: now.Unix(),
		Exp: now.Add(ttl).Unix(),
		Pwv: passwordFingerprint(secret, passwordHash),
	}
	token, err := crypto.SignJWT(claims, secret)
	if err != nil {
		return "", fmt.Errorf("签名会话 token: %w", err)
	}
	return token, nil
}

func passwordFingerprint(secret []byte, passwordHash string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("pwv\x00"))
	mac.Write([]byte(passwordHash))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func activeSessionKey(userID int64) string {
	return fmt.Sprintf("%s%d", cacheKeyActiveSessionPrefix, userID)
}
func epochKey(userID int64) string { return fmt.Sprintf("%s%d", cacheKeySessionEpochPrefix, userID) }

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

func randomHex(n int) (string, error) {
	b, err := randomBytes(n)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
