package crypto

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// 让认证路径先看前缀决定走令牌还是会话。
const TokenPrefix = "lc_"

// 返回原始令牌、散列与展示前缀；原始令牌只出现这一次。
func GenerateUserToken() (raw, hash, prefix string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", "", fmt.Errorf("生成用户令牌: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(b)
	raw = TokenPrefix + encoded
	hash = HashUserToken(raw)
	prefix = TokenPrefix + encoded[:6]
	return raw, hash, prefix, nil
}

// 用 SHA-256 而不是 bcrypt：令牌是 256 bit 随机数且每次 API 调用都要算，慢散列会打垮吞吐。
func HashUserToken(raw string) string {
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:])
}

func IsUserToken(raw string) bool {
	return strings.HasPrefix(raw, TokenPrefix)
}
