package webapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

type HTTPError struct {
	Status  int
	Code    string
	Message string
	Cause   error
}

func (e *HTTPError) Error() string { return e.Message }

func (e *HTTPError) Unwrap() error { return e.Cause }

func NewHTTPError(status int, code, message string, cause error) *HTTPError {
	return &HTTPError{Status: status, Code: code, Message: message, Cause: cause}
}

// 对外错误码（机器可读契约，前端据此分支、不解析 message，文案由前端语言包覆盖）。
const (
	// 登录失败的唯一对外码：「用户不存在」「口令错」「已禁用」「锁定」共用，分开会成为账号枚举接口。
	ErrCodeInvalidCredentials = "invalid_credentials"

	ErrCodeUnauthenticated = "unauthenticated"

	ErrCodeForbidden = "forbidden"

	ErrCodeNotFound = "not_found"

	ErrCodeInvalidRequest = "invalid_request"

	// 认证后端不可达也用它，不能回 401——否则用户以为口令错了反复重试。
	ErrCodeServiceUnavailable = "service_unavailable"

	// 登录失败退避把账号锁住：单独给文案，让用户知道该等一会儿而不是继续试口令。
	ErrCodeLoginLocked = "login_locked"

	ErrCodeInternal = "internal_error"

	ErrCodeTwoFANotBound = "twofa_not_bound"

	ErrCodeTwoFAInvalidCode = "twofa_invalid_code"

	ErrCodeTwoFAExpired = "twofa_expired"

	ErrCodeTwoFAPolicyInvalid = "twofa_policy_invalid"

	ErrCodeTwoFAPolicyEmailMissing = "twofa_policy_email_missing"

	ErrCodeTwoFAEmailMissing = "twofa_email_missing"

	// 上游 SMTP 失败用 502 而非 400：回 400 会让运维以为收件地址填错。
	ErrCodeTwoFAMailFailed = "twofa_mail_failed"

	// 重置码错与账号不可重置合成一个码：分开就成了账号枚举接口。
	ErrCodePasswordResetInvalid = "password_reset_invalid"

	// 与 invalid 分开，让界面能说「该重新申请」而不是「该重输」。
	ErrCodePasswordResetExpired = "password_reset_expired"

	// 上游 SMTP 失败用 502，回 400 会让用户以为用户名填错了。
	ErrCodePasswordResetMailFailed = "password_reset_mail_failed"

	// 测试邮件没有收件/发件地址；与 invalid_request 分开，避免指向地址格式。
	ErrCodeMailTestRecipientRequired = "mail_test_recipient_required"

	ErrCodeSetupRequired = "setup_required"

	ErrCodeSetupAlreadyDone = "setup_already_done"

	ErrCodeInvalidBootstrapToken = "invalid_bootstrap_token"

	// setup 连通性测试连不上目标；与 invalid_request 分开，否则真实原因被「参数不合法」盖掉。
	ErrCodeSetupProbeFailed = "setup_probe_failed"

	// LDAP 测试账号/口令错；与目录不可达分开——前者用户填错，后者服务故障。
	ErrCodeSetupLDAPCredentialInvalid = "setup_ldap_credential_invalid"

	ErrCodeSetupLDAPUnreachable = "setup_ldap_unreachable"

	// LDAP 配置不合法（user_segment 占位符错），不是凭据问题。
	ErrCodeSetupLDAPConfigInvalid = "setup_ldap_config_invalid"

	// LDAP 探测失败的兜底类（凭据无效/不可达/配置非法之外）；与 setup_probe_failed 分开，后者前端要显示后端真实诊断。
	ErrCodeSetupLDAPFailed = "setup_ldap_failed"

	// 密钥库缺失是明确配置错误，不能降级为当明文放行（等于静默关闭加密传输）。
	ErrCodePasswordKeystoreMissing = "password_keystore_missing"

	// 信封坏与密钥不对对外不区分，避免给攻击者 oracle。
	ErrCodePasswordEnvelopeInvalid = "password_envelope_invalid"

	ErrCodePasswordReplay = "password_replay"

	ErrCodePasswordCipherRejected = "password_cipher_rejected"

	ErrCodePasswordPlaintextRejected = "password_plaintext_rejected"

	ErrCodePasswordMissing = "password_missing"

	ErrCodeOldPasswordMismatch = "old_password_mismatch"

	ErrCodePasswordNotLocal = "password_not_local"

	// 口令已经改成，吊销会话或令牌没做完：调用方不该以为改密失败而重试（新口令已生效）。
	ErrCodePasswordChangedRevokeFailed = "password_changed_revoke_failed"

	ErrCodePasswordEmpty = "password_empty"

	ErrCodePasswordNotCompliant = "password_not_compliant"

	ErrCodeCannotResetAdminPassword = "cannot_reset_admin_password"

	ErrCodeCannotDeleteSelf = "cannot_delete_self"

	ErrCodeCannotChangeOwnRoles = "cannot_change_own_roles"

	ErrCodeCannotChangeOwnStatus = "cannot_change_own_status"

	ErrCodeCannotResetOwnLoginFailures = "cannot_reset_own_login_failures"

	ErrCodeLastAdmin = "last_admin"

	ErrCodeUserNotFound = "user_not_found"

	ErrCodeUsernameTaken = "username_taken"

	ErrCodeUnknownRole = "unknown_role"

	ErrCodeTokenNotFound = "token_not_found"

	ErrCodeUnknownSetting = "unknown_setting"

	ErrCodeEnvPinned = "env_pinned"

	ErrCodeSettingReadOnly = "setting_readonly"

	ErrCodeInvalidSettingValue = "invalid_setting_value"

	// 服务端密钥文件缺失或读不出，不是调用方填错。
	ErrCodeCredentialKeyUnavailable = "credential_key_unavailable"

	// 备份损坏/字段对不上/密文解不开，属数据问题，不是调用方填错。
	ErrCodeCredentialBackupUnreadable = "credential_backup_unreadable"

	// 连不上数据库（地址不通/服务没起），与认证失败要修的地方不同；驱动原文放 details 供界面显示。
	ErrCodeDatabaseUnreachable = "database_unreachable"

	ErrCodeDatabaseAuthFailed = "database_auth_failed"

	ErrCodeRedisUnreachable = "redis_unreachable"

	ErrCodeRedisAuthFailed = "redis_auth_failed"

	ErrCodeStorageS3Unreachable = "storage_s3_unreachable"

	ErrCodeStorageS3AuthFailed = "storage_s3_auth_failed"

	// 目标库里已经有数据，迁移要覆盖它：调用方得先让管理员确认再带 force 重来。
	ErrCodeTargetNotEmpty = "target_not_empty"

	// 迁移的源与目标是同一个地方：搬过去就是搬到自己，不允许。
	ErrCodeMigrationTargetIsSource = "migration_target_is_source"

	ErrCodeMailUnreachable = "mail_unreachable"

	ErrCodeMailAuthFailed = "mail_auth_failed"

	// 连上且认证通过但发送被拒，多为发件/收件地址问题，与连通性/认证失败分开。
	ErrCodeMailSendFailed = "mail_send_failed"

	ErrCodeFileNotFound = "file_not_found"

	ErrCodeFileForbidden = "file_forbidden"

	ErrCodeInvalidFilename = "invalid_filename"

	ErrCodePayloadTooLarge = "payload_too_large"

	ErrCodeSameStorageDriver = "same_storage_driver"

	ErrCodeStorageMigrateFailed = "storage_migrate_failed"

	// 「迁移数据」端点在搬数据这一步失败（建表、删表、复制数据）。
	ErrCodeMigrationFailed = "migration_failed"

	ErrCodeStoragePurgeFailed = "storage_purge_failed"

	ErrCodeInvalidTokenName = "invalid_token_name"

	ErrCodeInvalidTokenScope = "invalid_token_scope"

	ErrCodeTokenReadOnly = "token_readonly"

	ErrCodeMethodNotAllowed = "method_not_allowed"

	// 请求总时长超限：deadline 取消了下游操作（数据库等），调用方要能分清超时与内部错误。
	ErrCodeRequestTimeout = "request_timeout"

	ErrCodeAvatarTooLarge = "avatar_too_large"

	ErrCodeAvatarInvalidType = "avatar_invalid_type"

	ErrCodeAvatarNotFound = "avatar_not_found"

	ErrCodeSiteIconTooLarge = "site_icon_too_large"

	ErrCodeSiteIconInvalidType = "site_icon_invalid_type"
)

// ErrUserServiceUnavailable 用 503 区分服务未接线与用户不存在（404）。
var ErrUserServiceUnavailable = errors.New("用户管理服务未接线")

type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code string `json:"code"`
	// Message 是默认文案，前端可用 code 覆盖成语言包里的说法。
	Message string `json:"message"`
	// Details 放附加信息；迁移失败必须同时给出 failed 数，否则调用方无从判断能否切后端。
	Details any `json:"details,omitempty"`
}

func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteErrorDetails(w, status, code, message, nil)
}

func WriteErrorDetails(w http.ResponseWriter, status int, code, message string, details any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(ErrorBody{Error: ErrorDetail{
		Code:    code,
		Message: message,
		Details: details,
	}}); err != nil {
		// 响应头已发出改不了状态码，至少留日志。
		slog.Error("写错误响应失败", "code", code, "status", status, "err", err)
	}
}

func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Error("写 JSON 响应失败", "status", status, "err", err)
	}
}

// DecodeJSON 按设置快照的 JSON 请求体上限包 MaxBytesReader；超出返回 *http.MaxBytesError（调用方映射 413），不静默截断。
func (a *App) DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, int64(a.Settings.Snapshot().Core.MaxJSONBodyBytes))
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

func IsPayloadTooLarge(err error) bool {
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
}

func CurrentUser(ctx context.Context) *domain.User {
	u, _ := ctx.Value(ctxKeyUser{}).(*domain.User)
	return u
}

// 角色每次从库里读（改了立刻生效），不采信会话里那份。
func (a *App) UserWithRoles(ctx context.Context, u *domain.User) (*domain.User, error) {
	if a.DB != nil {
		keys, err := a.DB.UserRoleKeys(ctx, u.ID)
		if err != nil {
			return nil, fmt.Errorf("查用户 %d 的角色: %w", u.ID, err)
		}
		out := *u
		out.Roles = keys
		return &out, nil
	}
	if a.Users != nil {
		return a.Users.Get(ctx, u.ID)
	}
	return nil, ErrUserServiceUnavailable
}

// 错误一律用 errors.Is 判定、绝不比对文本：漏判会让「禁用账号」与「口令错」文案不同，形成账号枚举 oracle。
type errorResponse struct {
	sentinel error
	status   int
	code     string
	message  string
	// useErrMessage 为 true 时用 err.Error()（校验类错误的理由要点名具体键，不含数据库细节）。
	useErrMessage bool
}

// 顺序有意义：先匹配先生效。
var errorResponses = []errorResponse{
	// 服务没接线是服务端故障（503），不是用户不存在（404）。
	{ErrUserServiceUnavailable, http.StatusServiceUnavailable, ErrCodeServiceUnavailable, "用户管理服务不可用", false},
	// 锁定期单独回码，必须排在 ErrInvalidCredentials 前面（ErrLoginLocked 包装了它），否则「口令错误」会让人反复重试。
	{faults.ErrLoginLocked, http.StatusUnauthorized, ErrCodeLoginLocked, "登录锁定中，请稍后再试", false},
	// ErrDisabled 与口令错对外必须完全一样：两者都是「凭据无效」，不区分才能防账号枚举。
	{faults.ErrInvalidCredentials, http.StatusUnauthorized, ErrCodeInvalidCredentials, "用户名或密码错误", false},
	// 503 而非 401：目录不可达是服务端故障，回 401 会让用户反复重试密码。
	{faults.ErrAuthUnavailable, http.StatusServiceUnavailable, ErrCodeServiceUnavailable, "认证服务暂时不可用", false},
	{faults.ErrOldPasswordMismatch, http.StatusUnauthorized, ErrCodeOldPasswordMismatch, "旧口令不正确", false},
	{faults.ErrPasswordNotLocal, http.StatusConflict, ErrCodePasswordNotLocal, "该账号的口令由目录管理，不能在本地修改", false},
	{faults.ErrEmptyPassword, http.StatusBadRequest, ErrCodePasswordEmpty, "新口令不能为空", false},
	{faults.ErrPasswordNotCompliant, http.StatusBadRequest, ErrCodePasswordNotCompliant, "新口令长度不合规（须为 8..72 字节）", false},
	{faults.ErrUserNotFound, http.StatusNotFound, ErrCodeUserNotFound, "用户不存在", false},
	{faults.ErrTwoFANotBound, http.StatusConflict, ErrCodeTwoFANotBound, "该用户没有绑定认证器", false},
	{faults.ErrLastAdmin, http.StatusConflict, ErrCodeLastAdmin, "不能操作最后一个启用的管理员", false},
	{faults.ErrCannotDeleteSelf, http.StatusBadRequest, ErrCodeCannotDeleteSelf, "不能删除自己", false},
	{faults.ErrCannotChangeOwnRoles, http.StatusBadRequest, ErrCodeCannotChangeOwnRoles, "不能调整自己的角色", false},
	{faults.ErrCannotChangeOwnStatus, http.StatusBadRequest, ErrCodeCannotChangeOwnStatus, "不能禁用或启用自己", false},
	{faults.ErrCannotResetOwnLoginFailures, http.StatusBadRequest, ErrCodeCannotResetOwnLoginFailures, "不能重置自己的登录失败计数", false},
	{faults.ErrUserNotLocal, http.StatusConflict, ErrCodePasswordNotLocal, "该账号的口令由目录管理，不能在本地重置", false},
	{faults.ErrCannotResetAdminPassword, http.StatusConflict, ErrCodeCannotResetAdminPassword, "管理员口令只能由本人修改", false},
	// 口令已改但会话或令牌没吊销干净：必须排在 ErrSessionsUnavailable / ErrSessionUnavailable 前面。
	{faults.ErrPasswordChangedRevokeFailed, http.StatusInternalServerError, ErrCodePasswordChangedRevokeFailed,
		"口令已修改，但部分会话或令牌未失效，请重新登录", false},
	// 令牌服务没接线 → 吊销没做成，不能当成功。
	{faults.ErrTokensUnavailable, http.StatusServiceUnavailable, ErrCodeServiceUnavailable, "令牌服务不可用", false},
	// 会话服务没接线或缓存不可用 → 会话校验/吊销没做成，不能按未登录或成功兜底。
	{faults.ErrSessionsUnavailable, http.StatusServiceUnavailable, ErrCodeServiceUnavailable, "会话服务不可用", false},
	{faults.ErrSessionUnavailable, http.StatusServiceUnavailable, ErrCodeServiceUnavailable, "会话服务暂时不可用", false},
	{faults.ErrInvalidTokenName, http.StatusBadRequest, ErrCodeInvalidTokenName, "令牌名称不合法", false},
	// 权限范围只能显式给 readonly / readwrite，没有默认值。
	{faults.ErrInvalidTokenScope, http.StatusBadRequest, ErrCodeInvalidTokenScope, "令牌权限范围只能是 readonly 或 readwrite", false},
	{faults.ErrInvalidSettingValue, http.StatusBadRequest, ErrCodeInvalidSettingValue, "", true},
	{faults.ErrSettingReadOnly, http.StatusConflict, ErrCodeSettingReadOnly, "设置项只读，不可修改", false},
	{faults.ErrSettingEnvPinned, http.StatusConflict, ErrCodeEnvPinned, "设置项由环境变量固定，无法修改", false},
	{faults.ErrConfigExportFailed, http.StatusInternalServerError, ErrCodeInternal,
		"设置已生效，但写配置文件失败", false},
	// 回滚目标由客户端给：路径越界、文件名不合规、备份内容起不来都是 400，原因照实回。
	{faults.ErrInvalidRollbackTarget, http.StatusBadRequest, ErrCodeInvalidRequest, "", true},
	// 配置已写盘但运行期缓存切换失败：分裂状态必须让调用方看见。
	{faults.ErrCacheSwitchFailed, http.StatusInternalServerError, ErrCodeInternal,
		"配置已生效，但运行期缓存后端切换失败", false},
	{faults.ErrInvalidToken, http.StatusNotFound, ErrCodeTokenNotFound, "令牌不存在", false},
	{faults.ErrInvalidSession, http.StatusUnauthorized, ErrCodeUnauthenticated, "请先登录", false},
	{faults.ErrUnknownSetting, http.StatusBadRequest, ErrCodeUnknownSetting, "未知的设置项", false},
	{faults.ErrUnknownRole, http.StatusBadRequest, ErrCodeUnknownRole, "未知的角色", false},
	// 两条二次认证策略错误排在 ErrInvalidUserInput 前，界面才能说出具体哪一条。
	{faults.ErrInvalidTwoFAPolicy, http.StatusBadRequest, ErrCodeTwoFAPolicyInvalid,
		"二次认证策略取值非法", false},
	{faults.ErrTwoFAPolicyEmailMissing, http.StatusBadRequest, ErrCodeTwoFAPolicyEmailMissing,
		"该用户没有邮箱，不能强制邮件二次认证", false},
	{faults.ErrPasswordResetInvalid, http.StatusBadRequest, ErrCodePasswordResetInvalid,
		"重置码不正确或该账号不能通过邮件重置口令", false},
	{faults.ErrPasswordResetExpired, http.StatusBadRequest, ErrCodePasswordResetExpired,
		"重置码已过期，请重新申请", false},
	{faults.ErrPasswordResetMailFailed, http.StatusBadGateway, ErrCodePasswordResetMailFailed,
		"重置邮件发送失败", false},
	{faults.ErrPasswordResetUnavailable, http.StatusServiceUnavailable, ErrCodeServiceUnavailable,
		"口令重置服务暂时不可用", false},
	{faults.ErrInvalidUserInput, http.StatusBadRequest, ErrCodeInvalidRequest, "用户参数不合法", false},
	{faults.ErrFileNotFound, http.StatusNotFound, ErrCodeFileNotFound, "文件不存在", false},
	{faults.ErrFileForbidden, http.StatusForbidden, ErrCodeFileForbidden, "无权操作该文件", false},
	{faults.ErrAvatarTooLarge, http.StatusRequestEntityTooLarge, ErrCodeAvatarTooLarge, "头像文件过大", false},
	{faults.ErrAvatarInvalidType, http.StatusBadRequest, ErrCodeAvatarInvalidType, "头像必须是 PNG / JPEG / GIF / WebP 图片", false},
	{faults.ErrAvatarNotFound, http.StatusNotFound, ErrCodeAvatarNotFound, "该用户没有头像", false},
	{faults.ErrSiteIconTooLarge, http.StatusRequestEntityTooLarge, ErrCodeSiteIconTooLarge, "图标文件过大", false},
	{faults.ErrSiteIconInvalidType, http.StatusBadRequest, ErrCodeSiteIconInvalidType,
		"图标必须是 PNG / ICO / JPEG / GIF / WebP / SVG 图片", false},
	{faults.ErrSetupAlreadyDone, http.StatusConflict, ErrCodeSetupAlreadyDone, "实例已初始化", false},
	{faults.ErrBadBootstrapToken, http.StatusUnauthorized, ErrCodeInvalidBootstrapToken, "引导令牌不匹配", false},
	{faults.ErrBadBootstrapTokenFormat, http.StatusBadRequest, ErrCodeInvalidBootstrapToken, "引导令牌格式非法", false},
	{faults.ErrSetupConfigReloadFailed, http.StatusInternalServerError, ErrCodeInternal,
		"初始化已提交，但运行期配置重建失败，需要重启实例", false},
	{store.ErrInvalidValue, http.StatusBadRequest, ErrCodeInvalidRequest, "请求参数不合法", false},
	{store.ErrNotFound, http.StatusNotFound, ErrCodeNotFound, "资源不存在", false},
}

func (a *App) WriteErrorFor(w http.ResponseWriter, r *http.Request, err error) {
	var herr *HTTPError
	if errors.As(err, &herr) {
		WriteError(w, herr.Status, herr.Code, herr.Message)
		return
	}
	// 请求总时长超限（中间件 deadline / 语句超时都会以它冒出来）：504 让调用方分清超时与内部错误。
	if errors.Is(err, context.DeadlineExceeded) {
		WriteError(w, http.StatusGatewayTimeout, ErrCodeRequestTimeout, "请求处理超时")
		return
	}
	for _, m := range errorResponses {
		if !errors.Is(err, m.sentinel) {
			continue
		}
		message := m.message
		if m.useErrMessage {
			message = err.Error()
		}
		WriteError(w, m.status, m.code, message)
		return
	}
	a.Logger.Error("请求处理失败",
		"path", r.URL.Path, "request_id", RequestIDFrom(r.Context()), "err", err)
	WriteError(w, http.StatusInternalServerError, ErrCodeInternal, "服务端内部错误")
}

func (a *App) WriteDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	if IsPayloadTooLarge(err) {
		WriteError(w, http.StatusRequestEntityTooLarge, ErrCodePayloadTooLarge, "请求体过大")
		return
	}
	a.Logger.Debug("请求体解析失败", "path", r.URL.Path, "err", err)
	WriteError(w, http.StatusBadRequest, ErrCodeInvalidRequest, "请求体不是合法的 JSON")
}
