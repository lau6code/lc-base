// Package totp 实现 RFC 6238 的 TOTP，只用标准库。
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultPeriod = 30 * time.Second
	DefaultDigits = 6
	// 20 字节 = 160 位，RFC 4226 对 HMAC-SHA1 的推荐值。
	secretBytes = 20
	// 再宽就等于把爆破窗口放大 3 倍。
	windowSteps = 1
)

var base32Enc = base32.StdEncoding.WithPadding(base32.NoPadding)

func GenerateSecret() (string, error) {
	buf := make([]byte, secretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成 TOTP 密钥: %w", err)
	}
	return base32Enc.EncodeToString(buf), nil
}

// 按给定时刻算验证码：Validate 的对偶，用来造向量。
func CodeAt(secret string, t time.Time) (string, error) {
	key, err := decodeSecret(secret)
	if err != nil {
		return "", err
	}
	counter := uint64(t.Unix()) / uint64(DefaultPeriod/time.Second)
	return hotp(key, counter), nil
}

// 校验验证码，接受当前时间步 ±windowSteps 个窗口。
func Validate(secret, code string, now time.Time) (bool, error) {
	key, err := decodeSecret(secret)
	if err != nil {
		return false, err
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return false, nil
	}
	counter := int64(now.Unix()) / int64(DefaultPeriod/time.Second)
	for delta := int64(-windowSteps); delta <= windowSteps; delta++ {
		step := counter + delta
		if step < 0 {
			continue
		}
		if hmac.Equal([]byte(hotp(key, uint64(step))), []byte(code)) {
			return true, nil
		}
	}
	return false, nil
}

func hotp(key []byte, counter uint64) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	mod := uint32(1)
	for i := 0; i < DefaultDigits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", DefaultDigits, value%mod)
}

func decodeSecret(secret string) ([]byte, error) {
	s := strings.TrimSpace(secret)
	if s == "" {
		return nil, fmt.Errorf("TOTP 密钥为空")
	}
	key, err := base32Enc.DecodeString(strings.ToUpper(s))
	if err != nil {
		return nil, fmt.Errorf("TOTP 密钥不是合法 base32: %w", err)
	}
	if len(key) == 0 {
		return nil, fmt.Errorf("TOTP 密钥为空")
	}
	return key, nil
}

// 手工拼参数：url.Values.Encode 会按字母序排序，而 secret 应在最前面。
func OTPAuthURI(issuer, account, secret string) string {
	return fmt.Sprintf("otpauth://totp/%s?secret=%s&issuer=%s&algorithm=SHA1&digits=%d&period=%d",
		url.PathEscape(issuer+":"+account),
		url.QueryEscape(secret),
		url.QueryEscape(issuer),
		DefaultDigits,
		int(DefaultPeriod/time.Second),
	)
}
