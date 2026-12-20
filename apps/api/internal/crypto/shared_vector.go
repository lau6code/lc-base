package crypto

// 共享协议向量的 Go 侧校验：前后端读同一份向量，逐字节比密文才能发现键顺序漂移。
import (
	"crypto/ecdh"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type sharedVector struct {
	ServerPrivateKeyHex string `json:"serverPrivateKeyHex"`
	ServerPublicB64     string `json:"serverPublicB64"`
	EskHex              string `json:"eskHex"`
	EpkB64              string `json:"epkB64"`
	NonceB64            string `json:"nonceB64"`
	Kid                 string `json:"kid"`
	Username            string `json:"username"`
	Password            string `json:"password"`
	OldPassword         string `json:"oldPassword"`
	Ts                  int64  `json:"ts"`

	// 明文 JSON 原文，只作为键顺序的人读契约留档。
	PlaintextLogin  string `json:"plaintextLogin"`
	PlaintextChange string `json:"plaintextChange"`

	CtLogin  string `json:"ctLogin"`
	CtChange string `json:"ctChange"`
}

// 校验向量文件与 Go 侧加密实现一致。
func VerifySharedVector(path string) error {
	v, err := loadSharedVector(path)
	if err != nil {
		return err
	}

	// 输入项先自洽：公钥必须由私钥导出、epk 必须由 esk 导出。
	want, err := deriveVector(v)
	if err != nil {
		return err
	}
	if want.ServerPublicB64 != v.ServerPublicB64 {
		return fmt.Errorf("服务端公钥 = %s，期望 %s（文件里的公钥与私钥对不上）", v.ServerPublicB64, want.ServerPublicB64)
	}
	if want.EpkB64 != v.EpkB64 {
		return fmt.Errorf("临时公钥 epk = %s，期望 %s（文件里的 epk 与 esk 对不上）", v.EpkB64, want.EpkB64)
	}

	// 逐字节比密文：键顺序漂移在这里被挡住。
	if want.CtLogin != v.CtLogin {
		return fmt.Errorf("登录密文 = %s，期望 %s\n"+
			"（明文的键顺序或加密参数与后端不一致——JSON 解析与顺序无关，"+
			"顺序错了照样能解密，但两侧的密文从此不同）",
			v.CtLogin, want.CtLogin)
	}
	if want.CtChange != v.CtChange {
		return fmt.Errorf("改密密文 = %s，期望 %s\n"+
			"（改密明文的 old_password 字段名或顺序与后端不一致）",
			v.CtChange, want.CtChange)
	}

	// 明文原文留档：键顺序在这里看得见。
	loginPlain, err := openPlaintext(v, v.CtLogin)
	if err != nil {
		return err
	}
	if loginPlain != v.PlaintextLogin {
		return fmt.Errorf("登录明文 = %s，期望 %s", loginPlain, v.PlaintextLogin)
	}
	changePlain, err := openPlaintext(v, v.CtChange)
	if err != nil {
		return err
	}
	if changePlain != v.PlaintextChange {
		return fmt.Errorf("改密明文 = %s，期望 %s", changePlain, v.PlaintextChange)
	}

	return verifyDecryptPath(v)
}

// 重算派生值并写回向量文件。
func RewriteSharedVector(path string) error {
	v, err := loadSharedVector(path)
	if err != nil {
		return err
	}
	derived, err := deriveVector(v)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(derived, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化向量: %w", err)
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("写向量文件 %s: %w", path, err)
	}
	return nil
}

// 走生产解密路径：old_password 字段错一个字母这里就解不出来。
func verifyDecryptPath(v sharedVector) error {
	privBytes, err := hex.DecodeString(v.ServerPrivateKeyHex)
	if err != nil {
		return fmt.Errorf("解析服务端私钥: %w", err)
	}
	priv, err := ecdh.X25519().NewPrivateKey(privBytes)
	if err != nil {
		return fmt.Errorf("载入服务端私钥: %w", err)
	}
	now := time.UnixMilli(v.Ts)

	login, err := DecryptPassword(priv, v.Kid, PasswordEnvelope{
		Kid:   v.Kid,
		Epk:   v.EpkB64,
		Nonce: v.NonceB64,
		Ct:    v.CtLogin,
	}, v.Username, now)
	if err != nil {
		return fmt.Errorf("解密共享向量（登录）: %w", err)
	}
	if login.Username != v.Username {
		return fmt.Errorf("用户名 = %q, 期望 %q", login.Username, v.Username)
	}
	if login.Password != v.Password {
		return fmt.Errorf("口令 = %q, 期望 %q", login.Password, v.Password)
	}
	if login.Ts != v.Ts {
		return fmt.Errorf("ts = %d, 期望 %d", login.Ts, v.Ts)
	}
	if login.OldPassword != "" {
		return fmt.Errorf("登录场景不该带老口令: %q", login.OldPassword)
	}

	change, err := DecryptPassword(priv, v.Kid, PasswordEnvelope{
		Kid:   v.Kid,
		Epk:   v.EpkB64,
		Nonce: v.NonceB64,
		Ct:    v.CtChange,
	}, v.Username, now)
	if err != nil {
		return fmt.Errorf("解密共享向量（改密）: %w", err)
	}
	if change.Password != v.Password {
		return fmt.Errorf("新口令 = %q, 期望 %q", change.Password, v.Password)
	}
	if change.OldPassword != v.OldPassword {
		return fmt.Errorf("老口令 = %q, 期望 %q", change.OldPassword, v.OldPassword)
	}
	return nil
}

func loadSharedVector(path string) (sharedVector, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return sharedVector{}, fmt.Errorf("读向量文件 %s: %w", path, err)
	}
	var v sharedVector
	if err := json.Unmarshal(b, &v); err != nil {
		return sharedVector{}, fmt.Errorf("解析向量文件 %s: %w", path, err)
	}
	return v, nil
}

// 走生产代码路径重算派生值，避免重写算法后守门成摆设。
func deriveVector(v sharedVector) (sharedVector, error) {
	privBytes, err := hex.DecodeString(v.ServerPrivateKeyHex)
	if err != nil {
		return v, fmt.Errorf("解析服务端私钥: %w", err)
	}
	priv, err := ecdh.X25519().NewPrivateKey(privBytes)
	if err != nil {
		return v, fmt.Errorf("载入服务端私钥: %w", err)
	}
	eskBytes, err := hex.DecodeString(v.EskHex)
	if err != nil {
		return v, fmt.Errorf("解析临时私钥 esk: %w", err)
	}
	esk, err := ecdh.X25519().NewPrivateKey(eskBytes)
	if err != nil {
		return v, fmt.Errorf("载入临时私钥 esk: %w", err)
	}
	nonce, err := PasswordUnB64(v.NonceB64)
	if err != nil {
		return v, fmt.Errorf("解析 nonce: %w", err)
	}
	if len(nonce) != PasswordNonceSize {
		return v, fmt.Errorf("nonce 长度 = %d，期望 %d", len(nonce), PasswordNonceSize)
	}

	shared, err := esk.ECDH(priv.PublicKey())
	if err != nil {
		return v, fmt.Errorf("协商共享密钥: %w", err)
	}
	key, err := derivePasswordKey(shared, nonce, v.Username, v.Kid)
	if err != nil {
		return v, err
	}
	aead, err := newPasswordGCM(key)
	if err != nil {
		return v, err
	}

	seal := func(oldPassword string) (string, string, error) {
		payload := PasswordPayload{
			Username:    v.Username,
			Password:    v.Password,
			OldPassword: oldPassword,
			Ts:          v.Ts,
		}
		plaintext, err := json.Marshal(payload)
		if err != nil {
			return "", "", fmt.Errorf("序列化明文: %w", err)
		}
		ct, err := sealPasswordPayload(aead, nonce, payload)
		if err != nil {
			return "", "", err
		}
		return ct, string(plaintext), nil
	}

	ctLogin, plaintextLogin, err := seal("")
	if err != nil {
		return v, err
	}
	ctChange, plaintextChange, err := seal(v.OldPassword)
	if err != nil {
		return v, err
	}

	v.ServerPublicB64 = PasswordB64(priv.PublicKey().Bytes())
	v.EpkB64 = PasswordB64(esk.PublicKey().Bytes())
	v.CtLogin = ctLogin
	v.CtChange = ctChange
	v.PlaintextLogin = plaintextLogin
	v.PlaintextChange = plaintextChange
	return v, nil
}

func openPlaintext(v sharedVector, ctB64 string) (string, error) {
	privBytes, err := hex.DecodeString(v.ServerPrivateKeyHex)
	if err != nil {
		return "", fmt.Errorf("解析服务端私钥: %w", err)
	}
	priv, err := ecdh.X25519().NewPrivateKey(privBytes)
	if err != nil {
		return "", fmt.Errorf("载入服务端私钥: %w", err)
	}
	epkBytes, err := PasswordUnB64(v.EpkB64)
	if err != nil {
		return "", fmt.Errorf("解析临时公钥 epk: %w", err)
	}
	remote, err := ecdh.X25519().NewPublicKey(epkBytes)
	if err != nil {
		return "", fmt.Errorf("载入临时公钥 epk: %w", err)
	}
	nonce, err := PasswordUnB64(v.NonceB64)
	if err != nil {
		return "", fmt.Errorf("解析 nonce: %w", err)
	}
	ct, err := PasswordUnB64(ctB64)
	if err != nil {
		return "", fmt.Errorf("解析密文: %w", err)
	}
	shared, err := priv.ECDH(remote)
	if err != nil {
		return "", fmt.Errorf("协商共享密钥: %w", err)
	}
	key, err := derivePasswordKey(shared, nonce, v.Username, v.Kid)
	if err != nil {
		return "", err
	}
	aead, err := newPasswordGCM(key)
	if err != nil {
		return "", err
	}
	plaintext, err := aead.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", fmt.Errorf("解密共享向量: %w", err)
	}
	return string(plaintext), nil
}
