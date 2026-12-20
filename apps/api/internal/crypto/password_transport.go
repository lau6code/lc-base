// 口令传输应用层加密：临时 X25519 + HKDF-SHA256（info 为 username 在前 kid 在后）
// + AES-256-GCM；前端 passwordCrypto.ts 必须逐字复刻（base64url 无填充、nonce 16 字节、ts unix 毫秒）。
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	PasswordAlg             = "X25519-HKDF-SHA256-AESGCM"
	PasswordNonceSize       = 16
	PasswordTimestampWindow = 60 * time.Second
	// 必须 ≥ 2×时间窗，否则窗口内的一部分重放会漏掉。
	PasswordNonceTTL = 120 * time.Second
)

// 错误只给服务端看：对外一律是笼统的 400，不区分信封坏了和密钥不对，避免 oracle。
var (
	ErrPasswordEnvelope  = errors.New("口令加密信封不合法")
	ErrPasswordDecrypt   = errors.New("口令解密失败")
	ErrPasswordTimestamp = errors.New("口令时间戳超出允许窗口")
)

type PasswordEnvelope struct {
	Kid   string `json:"kid"`
	Epk   string `json:"epk"`
	Nonce string `json:"nonce"`
	Ct    string `json:"ct"`
}

type PasswordPayload struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	OldPassword string `json:"old_password,omitempty"`
	Ts          int64  `json:"ts"`
}

// 拼接顺序 username 在前、kid 在后，前后端必须一致。
func PasswordKDFInfo(username, kid string) string {
	return "lc-base password v1 | " + username + kid
}

func PasswordB64(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

func PasswordUnB64(s string) ([]byte, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("%w: base64url 解码失败", ErrPasswordEnvelope)
	}
	return b, nil
}

func PasswordNonceKey(nonceB64 string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(nonceB64)
	if err != nil {
		return "", fmt.Errorf("%w: nonce 不是合法的 base64url", ErrPasswordEnvelope)
	}
	if len(raw) != PasswordNonceSize {
		return "", fmt.Errorf("%w: nonce 长度不对", ErrPasswordEnvelope)
	}
	return CacheKeyPasswordNoncePrefix + hex.EncodeToString(raw), nil
}

func derivePasswordKey(shared, nonce []byte, username, kid string) ([]byte, error) {
	key, err := hkdf.Key(sha256.New, shared, nonce, PasswordKDFInfo(username, kid), 32)
	if err != nil {
		return nil, fmt.Errorf("派生口令密钥: %w", err)
	}
	return key, nil
}

// 这里是 16 字节而不是 GCM 常见的 12 字节。
func newPasswordGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("创建 AES 密钥: %w", err)
	}
	return cipher.NewGCMWithNonceSize(block, PasswordNonceSize)
}

// 客户端侧算法，放在这里是为了让测试能构造合法信封。
func EncryptPassword(serverPub []byte, kid, username, password, oldPassword string, ts time.Time) (PasswordEnvelope, error) {
	remote, err := ecdh.X25519().NewPublicKey(serverPub)
	if err != nil {
		return PasswordEnvelope{}, fmt.Errorf("服务端公钥不合法: %w", err)
	}
	esk, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return PasswordEnvelope{}, fmt.Errorf("生成临时密钥对: %w", err)
	}
	shared, err := esk.ECDH(remote)
	if err != nil {
		return PasswordEnvelope{}, fmt.Errorf("ECDH 失败: %w", err)
	}
	nonce := make([]byte, PasswordNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return PasswordEnvelope{}, fmt.Errorf("生成 nonce: %w", err)
	}
	key, err := derivePasswordKey(shared, nonce, username, kid)
	if err != nil {
		return PasswordEnvelope{}, err
	}
	aead, err := newPasswordGCM(key)
	if err != nil {
		return PasswordEnvelope{}, err
	}
	ct, err := sealPasswordPayload(aead, nonce, PasswordPayload{
		Username:    username,
		Password:    password,
		OldPassword: oldPassword,
		Ts:          ts.UnixMilli(),
	})
	if err != nil {
		return PasswordEnvelope{}, err
	}
	return PasswordEnvelope{
		Kid:   kid,
		Epk:   PasswordB64(esk.PublicKey().Bytes()),
		Nonce: PasswordB64(nonce),
		Ct:    ct,
	}, nil
}

// 字段顺序固定为 username / password / old_password / ts；错了仍能解密，但共享向量按字节比对会失效。
func sealPasswordPayload(aead cipher.AEAD, nonce []byte, payload PasswordPayload) (string, error) {
	plaintext, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("序列化口令明文: %w", err)
	}
	defer clear(plaintext)
	return PasswordB64(aead.Seal(nil, nonce, plaintext, nil)), nil
}

// username 参与 HKDF info 派生，密文与用户名绑定；失败只返回 ErrPasswordEnvelope / ErrPasswordDecrypt / ErrPasswordTimestamp。
func DecryptPassword(
	priv *ecdh.PrivateKey,
	kid string,
	env PasswordEnvelope,
	username string,
	now time.Time,
) (PasswordPayload, error) {
	if env.Kid == "" || env.Epk == "" || env.Nonce == "" || env.Ct == "" {
		return PasswordPayload{}, fmt.Errorf("%w: 字段缺失", ErrPasswordEnvelope)
	}
	if env.Kid != kid {
		return PasswordPayload{}, fmt.Errorf("%w: 未知 kid", ErrPasswordDecrypt)
	}
	epkBytes, err := PasswordUnB64(env.Epk)
	if err != nil {
		return PasswordPayload{}, err
	}
	if len(epkBytes) != 32 {
		return PasswordPayload{}, fmt.Errorf("%w: epk 长度不对", ErrPasswordEnvelope)
	}
	nonce, err := PasswordUnB64(env.Nonce)
	if err != nil {
		return PasswordPayload{}, err
	}
	if len(nonce) != PasswordNonceSize {
		return PasswordPayload{}, fmt.Errorf("%w: nonce 长度不对", ErrPasswordEnvelope)
	}
	ct, err := PasswordUnB64(env.Ct)
	if err != nil {
		return PasswordPayload{}, err
	}
	remote, err := ecdh.X25519().NewPublicKey(epkBytes)
	if err != nil {
		return PasswordPayload{}, fmt.Errorf("%w: epk 不是合法的 X25519 公钥", ErrPasswordEnvelope)
	}
	shared, err := priv.ECDH(remote)
	if err != nil {
		return PasswordPayload{}, fmt.Errorf("%w: ECDH 失败", ErrPasswordDecrypt)
	}
	key, err := derivePasswordKey(shared, nonce, username, kid)
	if err != nil {
		return PasswordPayload{}, err
	}
	aead, err := newPasswordGCM(key)
	if err != nil {
		return PasswordPayload{}, err
	}
	plaintext, err := aead.Open(nil, nonce, ct, nil)
	if err != nil {
		return PasswordPayload{}, fmt.Errorf("%w: GCM 认证失败", ErrPasswordDecrypt)
	}
	defer clear(plaintext)
	var payload PasswordPayload
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		return PasswordPayload{}, fmt.Errorf("%w: 明文不是合法 JSON", ErrPasswordEnvelope)
	}
	delta := now.UnixMilli() - payload.Ts
	if delta < -PasswordTimestampWindow.Milliseconds() || delta > PasswordTimestampWindow.Milliseconds() {
		return PasswordPayload{}, fmt.Errorf("%w: ts 超出 ±%s 窗口", ErrPasswordTimestamp, PasswordTimestampWindow)
	}
	return payload, nil
}
