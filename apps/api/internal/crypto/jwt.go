package crypto

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrInvalidJWT 覆盖格式、签名、算法与声明校验的全部失败，对外统一按凭据无效处理。
var ErrInvalidJWT = errors.New("invalid jwt")

const jwtAlgHS256 = "HS256"

// Web 会话 JWT 的声明集合。
// Pwv 是 HMAC(会话 secret, password_hash)，改密后旧 token 立即失效；
// Ue 是会话纪元，吊销全部会话时纪元键被删除，旧 token 比对纪元即失效。
type JWTClaims struct {
	Sub int64  `json:"sub"`
	Sid string `json:"sid"`
	Jti string `json:"jti"`
	Ue  string `json:"ue"`
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp"`
	Pwv string `json:"pwv"`
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

// 只在头部固定写 HS256，验签时也拒绝其它 alg，避免算法混淆。
func SignJWT(claims JWTClaims, secret []byte) (string, error) {
	if len(secret) == 0 {
		return "", fmt.Errorf("%w: 签名密钥为空", ErrInvalidJWT)
	}
	headerJSON, err := json.Marshal(jwtHeader{Alg: jwtAlgHS256, Typ: "JWT"})
	if err != nil {
		return "", fmt.Errorf("编码 JWT 头部: %w", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("编码 JWT 声明: %w", err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." +
		base64.RawURLEncoding.EncodeToString(claimsJSON)
	sig := jwtMAC(secret, signingInput)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// 只解出声明不做验签；调用方必须先从声明里取 Sid 查密钥，再用 VerifyJWT 验签。
func ParseJWTUnverified(token string) (*JWTClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("%w: JWT 段数不是 3", ErrInvalidJWT)
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("%w: 头部不是 base64url", ErrInvalidJWT)
	}
	var header jwtHeader
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return nil, fmt.Errorf("%w: 头部不是合法 JSON", ErrInvalidJWT)
	}
	if header.Alg != jwtAlgHS256 {
		return nil, fmt.Errorf("%w: 不支持的算法 %q", ErrInvalidJWT, header.Alg)
	}
	payloadJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("%w: 声明不是 base64url", ErrInvalidJWT)
	}
	var claims JWTClaims
	if err := json.Unmarshal(payloadJSON, &claims); err != nil {
		return nil, fmt.Errorf("%w: 声明不是合法 JSON", ErrInvalidJWT)
	}
	if claims.Sid == "" {
		return nil, fmt.Errorf("%w: 缺少 sid", ErrInvalidJWT)
	}
	return &claims, nil
}

// 校验 HS256 签名、必需声明与过期时间；过期判定为 exp <= now。
func VerifyJWT(token string, secret []byte, now time.Time) (*JWTClaims, error) {
	if len(secret) == 0 {
		return nil, fmt.Errorf("%w: 签名密钥为空", ErrInvalidJWT)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("%w: JWT 段数不是 3", ErrInvalidJWT)
	}
	claims, err := ParseJWTUnverified(token)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("%w: 签名不是 base64url", ErrInvalidJWT)
	}
	expected := jwtMAC(secret, parts[0]+"."+parts[1])
	if subtle.ConstantTimeCompare(sig, expected) != 1 {
		return nil, fmt.Errorf("%w: 签名不匹配", ErrInvalidJWT)
	}
	if claims.Sub <= 0 || claims.Jti == "" || claims.Ue == "" || claims.Pwv == "" || claims.Iat <= 0 || claims.Exp <= 0 {
		return nil, fmt.Errorf("%w: 声明不完整", ErrInvalidJWT)
	}
	if claims.Exp <= now.Unix() {
		return nil, fmt.Errorf("%w: 已过期", ErrInvalidJWT)
	}
	return claims, nil
}

func jwtMAC(secret []byte, signingInput string) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signingInput))
	return mac.Sum(nil)
}
