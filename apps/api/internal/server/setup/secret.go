package setup

import (
	"context"
	"net/http"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
)

// setup 段秘密的绑定标识（信封的 username，参与 HKDF 派生）。
// 这些常量前后端必须一致：算错会报「口令信封无效」。
const (
	// sqlite 没有账号可绑，用固定常量。
	SetupBindLabelDatabase = "setup:database"
	// Redis 没有账号可绑，用固定常量。
	SetupBindLabelCacheRedis = "setup:cache.redis"
	// 不能绑 access_key 自己：绑定标识必须在解密前确定，而 access_key 正是要解密才知道的值。
	SetupBindLabelS3AccessKey = "setup:storage.s3.access_key"
	// SMTP 口令不绑某个账号，用固定常量。
	SetupBindLabelMail = "setup:mail.smtp_password"
)

// ResolveSetupSecret 解析 setup 段里的一个秘密：明文或信封都行，放行哪一种由 webapp.ResolvePassword 闸门决定。
// 两个都没给不报错：「没填」（保留当前值 / 走环境变量）与「填了空」（显式清空）靠 provided 区分。
func (h *Handlers) ResolveSetupSecret(
	ctx context.Context, bindLabel string, plaintext *string, env *crypto.PasswordEnvelope,
) (string, bool, error) {
	if plaintext == nil && env == nil {
		return "", false, nil
	}
	// 绑定标识先 trim 再判空与传参：两端口径不一致时带空格的标识解不开，且只报「口令信封无效」。
	bindLabel = strings.TrimSpace(bindLabel)
	if bindLabel == "" {
		return "", false, webapp.NewHTTPError(http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"缺少绑定标识", nil)
	}
	pair, err := h.ResolvePassword(ctx, webapp.PasswordInput{
		Username:  bindLabel,
		Plaintext: plaintext,
		Envelope:  env,
	})
	if err != nil {
		return "", false, err
	}
	return pair.Password, true, nil
}

// 返回数据库口令的绑定标识：mysql / postgres 用数据库用户名；sqlite 没有账号，用固定常量。
func SetupDatabaseBindLabel(driver, username string) (string, error) {
	if strings.TrimSpace(driver) == "sqlite" {
		return SetupBindLabelDatabase, nil
	}
	u := strings.TrimSpace(username)
	if u == "" {
		return "", webapp.NewHTTPError(http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"数据库口令需要数据库用户名作为绑定标识（database.username）", nil)
	}
	return u, nil
}

// 解析 SMTP 口令（明文或信封）；返回 nil = 没给（探测时回退到当前生效值）。
func (h *Handlers) ResolveSetupMailPassword(
	ctx context.Context, plaintext *string, env *crypto.PasswordEnvelope,
) (*string, error) {
	if plaintext == nil && env == nil {
		return nil, nil
	}
	password, provided, err := h.ResolveSetupSecret(ctx, SetupBindLabelMail, plaintext, env)
	if err != nil {
		return nil, err
	}
	if !provided {
		return nil, nil
	}
	return servicesegment.StrPtr(password), nil
}
