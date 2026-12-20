package webapp

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/ldap"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

// WriteLDAPProbeError 把 LDAP 认证测试的失败分成四类（凭据无效 / 目录不可达 / 配置不合法 / 其余失败），各回各的错误码。
// 对外只给分类与固定文案：LDAP 错误原文含 DN 与过滤串，只进日志；兜底类不能用 setup_probe_failed，该码的契约是连后端原因一起显示。
func (a *App) WriteLDAPProbeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ldap.ErrInvalidCredentials):
		WriteError(w, http.StatusBadRequest, ErrCodeSetupLDAPCredentialInvalid,
			"LDAP 账号或口令不正确")
	case errors.Is(err, ldap.ErrInvalidConfig):
		WriteError(w, http.StatusBadRequest, ErrCodeSetupLDAPConfigInvalid,
			"LDAP 配置不合法（user_segment 必须且只能含一个 {0}）")
	case errors.Is(err, ldap.ErrUnavailable):
		WriteError(w, http.StatusBadRequest, ErrCodeSetupLDAPUnreachable,
			"LDAP 目录不可达")
	case errors.Is(err, ldap.ErrAttributesUnavailable):
		// 认证过了但没法确定用户的目录属性（目录 ACL 限制，或目录里有多条同名条目）。
		WriteError(w, http.StatusBadRequest, ErrCodeSetupLDAPFailed,
			"LDAP 认证成功，但没能确定用户的目录属性")
	default:
		WriteError(w, http.StatusBadRequest, ErrCodeSetupLDAPFailed,
			"LDAP 探测失败")
	}
	a.Logger.Error("LDAP 探测失败",
		"path", r.URL.Path, "request_id", RequestIDFrom(r.Context()), "err", err)
}

// 解开新凭据的加密信封：绑定标识用服务端自己算的那个；顺序为解密 → 比 username → 抢 nonce，
// 抢在前面会被伪造信封烧掉合法 nonce。
func (a *App) DecryptCredentialEnvelope(
	r *http.Request,
	env *crypto.PasswordEnvelope,
	bindLabel string,
) (string, error) {
	if a.Keys == nil {
		// 缺密钥库是明确的配置错误，不能当明文放行。
		return "", NewHTTPError(http.StatusInternalServerError, ErrCodePasswordKeystoreMissing,
			"口令加密密钥库未初始化", errPasswordKeyStoreMissing)
	}
	payload, err := a.Keys.Decrypt(*env, bindLabel, time.Now())
	if err != nil {
		// 对外一律笼统 400：不区分「信封坏了」与「密钥不对」，避免 oracle。
		a.Logger.Warn("凭据信封解密失败", "err", err, "request_id", RequestIDFrom(r.Context()))
		return "", NewHTTPError(http.StatusBadRequest, ErrCodePasswordEnvelopeInvalid,
			"口令信封无效", err)
	}
	if payload.Username != bindLabel {
		a.Logger.Warn("凭据信封里的绑定标识与目标字段不一致", "request_id", RequestIDFrom(r.Context()))
		return "", NewHTTPError(http.StatusBadRequest, ErrCodePasswordEnvelopeInvalid,
			"口令信封无效", errPasswordUsernameMismatch)
	}
	if err := a.ClaimPasswordNonce(r.Context(), env.Nonce); err != nil {
		return "", err
	}
	if strings.TrimSpace(payload.Password) == "" {
		return "", NewHTTPError(http.StatusBadRequest, ErrCodeInvalidRequest, "加密凭据不能为空", nil)
	}
	return payload.Password, nil
}
func (a *App) WriteProbeFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	reason, isProbe, kind := faults.ServiceProbeFailure(err)
	if !isProbe {
		return false
	}
	switch {
	case errors.Is(kind, faults.ErrDatabaseAuthFailed):
		WriteErrorDetails(w, http.StatusBadRequest, ErrCodeDatabaseAuthFailed,
			"数据库认证失败：用户名或口令不对", reason)
	case errors.Is(kind, faults.ErrDatabaseUnreachable):
		WriteErrorDetails(w, http.StatusBadRequest, ErrCodeDatabaseUnreachable, "连不上数据库", reason)
	case errors.Is(kind, faults.ErrRedisAuthFailed):
		WriteErrorDetails(w, http.StatusBadRequest, ErrCodeRedisAuthFailed,
			"Redis 认证失败：口令不对", reason)
	case errors.Is(kind, faults.ErrRedisUnreachable):
		WriteErrorDetails(w, http.StatusBadRequest, ErrCodeRedisUnreachable, "连不上 Redis", reason)
	case errors.Is(kind, faults.ErrS3AuthFailed):
		WriteErrorDetails(w, http.StatusBadRequest, ErrCodeStorageS3AuthFailed,
			"对象存储认证失败：access key 或 secret key 不对", reason)
	case errors.Is(kind, faults.ErrS3Unreachable):
		WriteErrorDetails(w, http.StatusBadRequest, ErrCodeStorageS3Unreachable,
			"连不上对象存储", reason)
	case errors.Is(kind, faults.ErrMailAuthFailed):
		WriteErrorDetails(w, http.StatusBadRequest, ErrCodeMailAuthFailed,
			"邮件服务器认证失败：账号或口令不对", reason)
	case errors.Is(kind, faults.ErrMailUnreachable):
		WriteErrorDetails(w, http.StatusBadRequest, ErrCodeMailUnreachable,
			"连不上邮件服务器", reason)
	case errors.Is(kind, faults.ErrMailSendFailed):
		WriteErrorDetails(w, http.StatusBadRequest, ErrCodeMailSendFailed,
			"测试邮件发送失败", reason)
	default:
		// 探测确实失败了，但类别认不出：不能说成「参数不合法」，那是把未知故障说成用户填错。
		a.Logger.Error("探测失败但错误类别未识别",
			"path", r.URL.Path, "request_id", RequestIDFrom(r.Context()), "err", err)
		WriteErrorDetails(w, http.StatusInternalServerError, ErrCodeInternal,
			"服务端内部错误", reason)
	}
	return true
}

// 把 LDAP 探测错误映射成对外响应：目录不可达与凭据不对要分开。
func (a *App) WriteLDAPConnProbeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, faults.ErrInvalidConnParams):
		WriteError(w, http.StatusBadRequest, ErrCodeInvalidRequest, err.Error())
	case errors.Is(err, ldap.ErrInvalidCredentials), errors.Is(err, ldap.ErrUnavailable),
		errors.Is(err, ldap.ErrInvalidConfig),
		errors.Is(err, ldap.ErrAttributesUnavailable),
		errors.Is(err, faults.ErrProbeFailed):
		a.WriteLDAPProbeError(w, r, err)
	default:
		a.WriteConnWriteError(w, r, err)
	}
}

// 把服务层错误映射成对外响应：探测失败按类别分开，参数错回 400。
func (a *App) WriteConnWriteError(w http.ResponseWriter, r *http.Request, err error) {
	if a.WriteProbeFailure(w, r, err) {
		return
	}
	switch {
	case errors.Is(err, faults.ErrInvalidConnParams), errors.Is(err, faults.ErrDriverNotSupported):
		WriteErrorDetails(w, http.StatusBadRequest, ErrCodeInvalidRequest, "请求参数不合法", err.Error())
	case errors.Is(err, faults.ErrCredentialKeyUnavailable):
		WriteError(w, http.StatusInternalServerError, ErrCodeCredentialKeyUnavailable,
			"配置凭据密钥不可用，无法生成密文")
	case errors.Is(err, faults.ErrCredentialBackupUnreadable):
		WriteError(w, http.StatusInternalServerError, ErrCodeCredentialBackupUnreadable,
			"备份配置读不回来，无法改写")
	default:
		// 认不出的错误不能伪造成「参数不合法」：那是把服务端故障说成用户填错。
		// 错误原文可能带绝对路径与内部结构，只进日志，不回给调用方。
		a.Logger.Error("调整备份配置失败",
			"path", r.URL.Path, "request_id", RequestIDFrom(r.Context()), "err", err)
		WriteError(w, http.StatusInternalServerError, ErrCodeInternal, "服务端内部错误")
	}
}
