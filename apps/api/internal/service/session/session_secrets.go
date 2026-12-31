// 会话密钥包按用户归拢在一个缓存键里（sid → 密钥 + 单端活跃 sid），吊销全部会话时一次删除即可删干净。

package session

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/cache"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

const cacheKeyUserSecretsPrefix = "jwt-user-secrets:"

// errBundleRejected 标记密钥包内容不满足操作前提；不是存储故障，不该被包装成 503。
var errBundleRejected = errors.New("会话密钥包不满足操作前提")

// secretEntry 是单个会话的签名密钥条目；自带到期时间，整包 TTL 只是兜底。
type secretEntry struct {
	Secret    string `json:"secret"`
	ExpiresAt int64  `json:"expires_at"`
}

// secretBundle 是一个用户全部会话的签名密钥（sid → 条目）与单端活跃 sid；
// 活跃 sid 与条目同包存储，签发/登出时一次原子读改写即可同时生效。JSON 存储、密钥先 base64。
type secretBundle struct {
	ActiveSID string                 `json:"active_sid,omitempty"`
	Sessions  map[string]secretEntry `json:"sessions"`
}

func userSecretsKey(userID int64) string {
	return fmt.Sprintf("%s%d", cacheKeyUserSecretsPrefix, userID)
}

func encodeSecret(secret []byte) string { return base64.StdEncoding.EncodeToString(secret) }

func decodeSecret(encoded string) ([]byte, error) {
	secret, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("解码会话密钥: %w", err)
	}
	if len(secret) == 0 {
		return nil, errors.New("会话密钥为空")
	}
	return secret, nil
}

// updateSecretBundle 原子地读改写某个用户的密钥包；mutate 必须是纯函数，缓存后端检测到并发冲突时会重跑它，
// 因此随机值（sid、密钥）与 now 都必须在调用前取好。
func updateSecretBundle(
	ctx context.Context, c cache.Cache, userID int64, ttl time.Duration, now time.Time,
	mutate func(bundle *secretBundle) error,
) error {
	key := userSecretsKey(userID)
	err := c.Update(ctx, key, func(old []byte, ok bool) ([]byte, time.Duration, error) {
		bundle := secretBundle{Sessions: map[string]secretEntry{}}
		if ok && len(old) > 0 {
			if err := json.Unmarshal(old, &bundle); err != nil {
				return nil, 0, fmt.Errorf("解析会话密钥包 %q: %w", key, err)
			}
			if bundle.Sessions == nil {
				bundle.Sessions = map[string]secretEntry{}
			}
		}
		// 写回时顺带剔掉过期条目：它们已经用不上了，留着只会让包越来越大。
		for sid, entry := range bundle.Sessions {
			if entry.ExpiresAt <= now.Unix() {
				delete(bundle.Sessions, sid)
			}
		}
		if bundle.ActiveSID != "" {
			if _, found := bundle.Sessions[bundle.ActiveSID]; !found {
				bundle.ActiveSID = ""
			}
		}
		if err := mutate(&bundle); err != nil {
			return nil, 0, fmt.Errorf("%w: %w", errBundleRejected, err)
		}
		raw, err := json.Marshal(&bundle)
		if err != nil {
			return nil, 0, fmt.Errorf("序列化会话密钥包 %q: %w", key, err)
		}
		return raw, ttl, nil
	})
	if err == nil {
		return nil
	}
	if errors.Is(err, errBundleRejected) {
		return err
	}
	return fmt.Errorf("%w: 改写会话密钥包: %v", faults.ErrSessionUnavailable, err)
}

// readSecret 取某用户某 sid 的签名密钥与该包的活跃 sid；过期判定看条目自己的到期时间而非整包 TTL，否则持续登录会让旧密钥长期留着。
func readSecret(ctx context.Context, c cache.Cache, userID int64, sid string, now time.Time) ([]byte, string, bool, error) {
	key := userSecretsKey(userID)
	raw, ok, err := c.Get(ctx, key)
	if err != nil {
		return nil, "", false, fmt.Errorf("%w: 读会话密钥包: %v", faults.ErrSessionUnavailable, err)
	}
	if !ok || len(raw) == 0 {
		return nil, "", false, nil
	}
	var bundle secretBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return nil, "", false, fmt.Errorf("%w: 解析会话密钥包 %q: %v", faults.ErrSessionUnavailable, key, err)
	}
	entry, found := bundle.Sessions[sid]
	if !found {
		return nil, bundle.ActiveSID, false, nil
	}
	if entry.ExpiresAt <= now.Unix() {
		return nil, bundle.ActiveSID, false, nil
	}
	secret, err := decodeSecret(entry.Secret)
	if err != nil {
		return nil, "", false, fmt.Errorf("%w: 会话密钥包 %q 里的密钥损坏: %v", faults.ErrSessionUnavailable, key, err)
	}
	return secret, bundle.ActiveSID, true, nil
}
