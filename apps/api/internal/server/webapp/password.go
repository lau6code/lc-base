package webapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/crypto"
)

// 口令传输模式（password_transport.mode）。
const (
	PasswordModePlaintext = "plaintext"
	PasswordModeRequired  = "required"
)

var (
	errPasswordKeyStoreMissing  = errors.New("口令加密密钥库未初始化")
	errPasswordUsernameMismatch = errors.New("口令信封里的用户名与请求体不一致")
	errPasswordNonceReplay      = errors.New("口令信封已被使用过")
)

// PasswordInput 是入口提供的口令来源；明文字段用指针以区分「没给」与「给了空串」。
type PasswordInput struct {
	Username     string
	Plaintext    *string
	OldPlaintext *string
	Envelope     *crypto.PasswordEnvelope
}

type PasswordPair struct {
	Password    string
	OldPassword string
}

// 按 password_transport.mode 解析口令来源（login / change-password / setup 共用）；
// 两种模式互斥，没有「都收」的中间态：那等于关掉加密传输却仍显示已启用。
func (a *App) ResolvePassword(ctx context.Context, in PasswordInput) (PasswordPair, error) {
	mode, err := a.PasswordMode()
	if err != nil {
		return PasswordPair{}, err
	}
	switch mode {
	case PasswordModePlaintext:
		if in.Envelope != nil {
			return PasswordPair{}, NewHTTPError(http.StatusBadRequest, ErrCodePasswordCipherRejected,
				"当前实例未启用口令加密，不接受加密信封", nil)
		}
		if in.Plaintext == nil {
			return PasswordPair{}, NewHTTPError(http.StatusBadRequest, ErrCodePasswordMissing,
				"缺少口令", nil)
		}
		return PasswordPair{Password: *in.Plaintext, OldPassword: DerefString(in.OldPlaintext)}, nil

	case PasswordModeRequired:
		if in.Plaintext != nil || in.OldPlaintext != nil {
			return PasswordPair{}, NewHTTPError(http.StatusBadRequest, ErrCodePasswordPlaintextRejected,
				"当前实例要求口令加密传输，不接受明文口令", nil)
		}
		if in.Envelope == nil {
			return PasswordPair{}, NewHTTPError(http.StatusBadRequest, ErrCodePasswordPlaintextRejected,
				"当前实例要求口令加密传输，请提交加密信封", nil)
		}

	default:
		return PasswordPair{}, NewHTTPError(http.StatusInternalServerError, ErrCodeInternal,
			"口令传输模式配置非法", fmt.Errorf("password_transport.mode 的值非法: %q", mode))
	}
	return a.DecryptPassword(ctx, in)
}

// 解开口令信封并校验；顺序固定为先解密 → 再比 username → 最后抢 nonce，
// 否则攻击者能用伪造信封烧掉合法用户的 nonce。
func (a *App) DecryptPassword(ctx context.Context, in PasswordInput) (PasswordPair, error) {
	if a.Keys == nil {
		// 缺密钥库是明确的配置错误，不能当明文放行（等于静默关掉加密传输）。
		return PasswordPair{}, NewHTTPError(http.StatusInternalServerError, ErrCodePasswordKeystoreMissing,
			"口令加密密钥库未初始化", errPasswordKeyStoreMissing)
	}
	if in.Username == "" {
		return PasswordPair{}, NewHTTPError(http.StatusBadRequest, ErrCodeInvalidRequest,
			"缺少用户名", nil)
	}
	payload, err := a.Keys.Decrypt(*in.Envelope, in.Username, time.Now())
	if err != nil {
		// 对外一律笼统 400：不区分「信封坏了」与「密钥不对」，避免给攻击者 oracle。
		a.Logger.Warn("口令信封解密失败", "err", err, "request_id", RequestIDFrom(ctx))
		return PasswordPair{}, NewHTTPError(http.StatusBadRequest, ErrCodePasswordEnvelopeInvalid,
			"口令信封无效", err)
	}
	// 明文里的 username 未被加密绑定校验过，必须与请求体一致，避免拿攻击者可控用户名查库。
	if payload.Username != in.Username {
		a.Logger.Warn("口令信封里的用户名与请求体不一致", "request_id", RequestIDFrom(ctx))
		return PasswordPair{}, NewHTTPError(http.StatusBadRequest, ErrCodePasswordEnvelopeInvalid,
			"口令信封无效", errPasswordUsernameMismatch)
	}
	if err := a.ClaimPasswordNonce(ctx, in.Envelope.Nonce); err != nil {
		return PasswordPair{}, err
	}
	pair := PasswordPair{Password: payload.Password}
	if payload.OldPassword != "" {
		pair.OldPassword = payload.OldPassword
	} else {
		pair.OldPassword = DerefString(in.OldPlaintext)
	}
	return pair, nil
}

// 抢占 nonce 防重放；fail-closed：缓存不可用时拒绝请求。
func (a *App) ClaimPasswordNonce(ctx context.Context, nonceB64 string) error {
	if a.Cache == nil {
		return NewHTTPError(http.StatusServiceUnavailable, ErrCodeServiceUnavailable,
			"重放防护不可用，请稍后重试", errCacheUnavailable)
	}
	key, err := crypto.PasswordNonceKey(nonceB64)
	if err != nil {
		return NewHTTPError(http.StatusBadRequest, ErrCodePasswordEnvelopeInvalid,
			"口令信封无效", err)
	}
	ok, err := a.Cache.SetNX(ctx, key, []byte("1"), crypto.PasswordNonceTTL)
	if err != nil {
		return NewHTTPError(http.StatusServiceUnavailable, ErrCodeServiceUnavailable,
			"重放防护不可用，请稍后重试", fmt.Errorf("占用口令 nonce: %w", err))
	}
	if !ok {
		return NewHTTPError(http.StatusBadRequest, ErrCodePasswordReplay,
			"口令信封已被使用过", errPasswordNonceReplay)
	}
	return nil
}

func (a *App) PasswordMode() (string, error) {
	mode := strings.TrimSpace(a.Settings.Snapshot().Password.Mode)
	switch mode {
	case PasswordModePlaintext, PasswordModeRequired:
		return mode, nil
	default:
		return "", fmt.Errorf("password_transport.mode 的值非法: %q", mode)
	}
}

func DerefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
