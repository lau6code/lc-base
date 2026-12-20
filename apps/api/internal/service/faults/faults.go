// Package faults 是服务层错误哨兵与探测失败分类的唯一来源；调用方一律用 errors.Is 判定，不比对文案。

package faults

import (
	"errors"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

// ErrInvalidCredentials 表示凭据无效；对外不区分「用户不存在」与「口令错误」，否则等于开放账号枚举接口。
var ErrInvalidCredentials = errors.New("invalid credentials")

// ErrDisabled 包装 ErrInvalidCredentials，使禁用账号与口令错返回同形响应，避免账号存在性探测；审计区分禁用用 errors.Is(err, ErrDisabled)。错误文本不能原样回给客户端。
var ErrDisabled = fmt.Errorf("%w: 账号已禁用", ErrInvalidCredentials)

// ErrAuthUnavailable 表示认证后端不可用（LDAP 连不上）；只有 ErrInvalidCredentials 计入登录失败退避/锁定，目录抖动不能把 LDAP 账号锁死。
var ErrAuthUnavailable = errors.New("认证服务不可用")

var ErrOldPasswordMismatch = errors.New("old password mismatch")

// ErrPasswordChangedRevokeFailed 表示口令已改但吊销旧令牌失败，调用方必须把这个状态与改密失败分开处理。
var ErrPasswordChangedRevokeFailed = errors.New("口令已修改，但吊销令牌失败")

var ErrPasswordNotLocal = errors.New("password is managed by the directory")

// LDAPPasswordSentinel 是 LDAP 账号的本地口令占位符，不与任何真实口令相等，bcrypt 校验必然失败；建 LDAP 账号必须以它作为 password_hash。
const LDAPPasswordSentinel = "!no-local-password!"

// LocalPasswordCost 必须与 dummyHash 的 cost 一致，否则「用户不存在」与「口令错」的响应时间差出数量级且静默破坏时序均衡。
const LocalPasswordCost = bcrypt.DefaultCost

var (
	ErrAvatarTooLarge    = errors.New("头像文件过大")
	ErrAvatarInvalidType = errors.New("头像必须是 PNG / JPEG / GIF / WebP 图片")
	ErrAvatarNotFound    = errors.New("该用户没有头像")
)
var ErrCredentialKeyUnavailable = errors.New("配置凭据密钥不可用")
var ErrCredentialBackupUnreadable = errors.New("备份配置读不回来")

// ErrTargetNotEmpty 在迁移覆盖前必须由管理员确认。
var ErrTargetNotEmpty = errors.New("目标库里已经有数据")
var ErrInvalidConnParams = errors.New("连接参数不合法")

var ErrDriverNotSupported = errors.New("当前后端不支持改连接参数")
var ErrDatabaseUnreachable = errors.New("连不上数据库")
var ErrDatabaseAuthFailed = errors.New("数据库认证失败")
var ErrRedisUnreachable = errors.New("连不上 Redis")
var ErrRedisAuthFailed = errors.New("redis 认证失败")
var ErrS3Unreachable = errors.New("连不上对象存储")
var ErrS3AuthFailed = errors.New("对象存储认证失败")
var ErrMailUnreachable = errors.New("连不上邮件服务器")
var ErrMailAuthFailed = errors.New("邮件服务器认证失败")

// ErrMailSendFailed 表示连上并认证通过但邮件发不出去。
var ErrMailSendFailed = errors.New("测试邮件发送失败")

var ErrFileNotFound = errors.New("文件不存在")

// ErrFileForbidden 表示操作者无权操作该文件（删除仅限本人或管理员）。
var ErrFileForbidden = errors.New("无权操作该文件")

// ErrLoginLocked 包装 ErrInvalidCredentials，HTTP 层单独映射成 login_locked 提示。
var ErrLoginLocked = fmt.Errorf("%w: 账号处于锁定期", ErrInvalidCredentials)

var ErrMigrationTargetIsSource = errors.New("源与目标一致")

// ErrEmptyPassword 单独区分：空口令写进库里等于账号锁死。
var ErrEmptyPassword = errors.New("新口令不能为空")
var ErrPasswordNotCompliant = errors.New("口令长度不合规（须为 8..72 字节）")

// ErrInvalidSession 表示会话无效（不存在、过期、已轮换、已吊销或属主已禁用）。
var ErrInvalidSession = errors.New("invalid session")

// ErrSessionUnavailable 表示会话依赖的存储出错，调用方必须回 5xx 而不是按未登录处理。
var ErrSessionUnavailable = errors.New("会话存储不可用")

// ErrUnknownSetting 表示设置项不存在（常见于老实例表里的残留行）。
var ErrUnknownSetting = errors.New("未知的设置项")
var ErrSettingReadOnly = errors.New("设置项只读，不可修改")
var ErrSettingEnvPinned = errors.New("设置项由环境变量固定，无法修改")

// ErrInvalidSettingValue 表示设置项的值不合法；HTTP 层据此映射为 400，与数据库写失败的 500 区分开。
var ErrInvalidSettingValue = errors.New("设置项的值不合法")

// ErrCacheSwitchHookMissing 表示缺少缓存热切换钩子却要切后端；不能推迟到重启：redis 里没有口令加密私钥会生成新私钥，kid 变更导致全体客户端解不开信封。
var ErrCacheSwitchHookMissing = errors.New("没有配置缓存热切换钩子")

// ErrCacheSwitchFailed 表示设置已落库但运行期缓存切换失败（表里新值、运行期旧后端的分裂状态，必须报给调用方）。
var ErrCacheSwitchFailed = errors.New("设置已落库但运行期切换失败")

// ErrConfigExportFailed 表示设置已生效但写回配置文件失败，运行期与表里已是新值，不能报保存成功。
var ErrConfigExportFailed = errors.New("设置已生效但写配置文件失败")

// ErrInvalidRollbackTarget 表示回滚目标不是本配置文件的可用备份，属于客户端参数错误。
var ErrInvalidRollbackTarget = errors.New("回滚目标不合法")
var (
	// 已初始化后 setup 端点必须整体关闭，否则就是一条能连任意目标库的探测面。
	ErrSetupAlreadyDone        = errors.New("实例已初始化，不能重复执行初始化")
	ErrBadBootstrapToken       = errors.New("引导令牌不匹配")
	ErrBadBootstrapTokenFormat = errors.New("引导令牌格式非法（长度须为 16..128 个字符）")
	// 事务已提交但运行期配置未重建，不能报成功。
	ErrSetupConfigReloadFailed = errors.New("初始化已提交，但运行期配置重建失败，需要重启实例才能让新配置生效")
	// 与参数不合法分开：HTTP 层回 setup_probe_failed，前端才能显示真实原因。
	ErrProbeFailed = errors.New("连通性测试失败")
	// 与 ErrProbeFailed 分开：入参不合法回 400 invalid_request，否则真实原因被语言包文案盖掉。
	ErrInvalidProbeInput = errors.New("连通性测试参数不合法")
)
var ErrSiteIconTooLarge = errors.New("图标文件过大")
var ErrSiteIconInvalidType = errors.New("图标必须是 PNG / ICO / JPEG / GIF / WebP / SVG 图片")
var ErrSiteIconNotFound = errors.New("没有自定义图标")

// ErrInvalidToken 表示令牌无效、已过期或已被吊销。
var ErrInvalidToken = errors.New("invalid token")

// ErrInvalidTokenName 让 HTTP 层把不合法的名称映射为 400 而不是 500。
var ErrInvalidTokenName = errors.New("令牌名称不合法")

// ErrInvalidTokenScope 没有默认值：不传 scope 就报错，避免用户以为建了只读令牌却拿到可写凭据。
var ErrInvalidTokenScope = errors.New("令牌权限范围不合法")
var (
	ErrTwoFAUnavailable = errors.New("二次认证服务不可用")
	ErrEmailMissing     = errors.New("该账号未配置邮箱，无法使用邮件二次认证")
	ErrInvalidCode      = errors.New("验证码不正确")
	// ErrCodeExpired 也用于试错次数耗尽。
	ErrCodeExpired = errors.New("验证码已作废，请重新登录")
	// ErrChallengeInvalid 覆盖不存在、已用掉或已过期。
	ErrChallengeInvalid = errors.New("二次认证会话无效或已过期")
	ErrNotBound         = errors.New("尚未绑定认证器")
)

var ErrUserNotFound = errors.New("用户不存在")

var ErrLastAdmin = errors.New("不能操作最后一个启用的管理员")

// ErrCannotDeleteSelf 表示不能删除自己，避免管理员误删后无人可恢复。
var ErrCannotDeleteSelf = errors.New("不能删除自己")

// ErrCannotChangeOwnRoles 表示不能调整自己的角色，避免自我提权或把自己锁在门外。
var ErrCannotChangeOwnRoles = errors.New("不能调整自己的角色")

// ErrCannotChangeOwnStatus 表示不能修改自己的启用/禁用状态，避免把自己锁在门外。
var ErrCannotChangeOwnStatus = errors.New("不能禁用或启用自己")

// ErrCannotResetOwnLoginFailures 表示不能重置自己的登录失败计数，避免自己给自己解锁。
var ErrCannotResetOwnLoginFailures = errors.New("不能重置自己的登录失败计数")

// ErrUserNotLocal 表示 LDAP 影子账号的口令在目录里，本地列不可改。
var ErrUserNotLocal = errors.New("账号口令由目录管理，不支持本地重置")

// ErrCannotResetAdminPassword 表示管理员口令只能本人修改，保留管理员间相互约束。
var ErrCannotResetAdminPassword = errors.New("管理员口令只能由本人修改")

// ErrTokensUnavailable 表示令牌服务未接线；重置口令必须吊销旧令牌，不能假装成功。
var ErrTokensUnavailable = errors.New("令牌服务未接线，无法吊销令牌")

// ErrSessionsUnavailable 表示会话服务未接线；禁用账号或重置二次认证必须吊销 Web 会话，不能假装成功。
var ErrSessionsUnavailable = errors.New("会话服务未接线，无法吊销会话")

// ErrUnknownRole 表示角色键不存在；静默忽略会让调用方误以为角色已设置。
var ErrUnknownRole = errors.New("未知角色")

var ErrTwoFANotBound = errors.New("该用户没有绑定认证器")

var ErrInvalidUserInput = errors.New("用户参数不合法")

// ErrInvalidTwoFAPolicy 单独作哨兵，让管理员看到具体的策略校验失败原因。
var ErrInvalidTwoFAPolicy = errors.New("二次认证策略不合法")

// ErrTwoFAPolicyEmailMissing 单独作哨兵，与取值非法区分（没有邮箱 vs 取值不认识）。
var ErrTwoFAPolicyEmailMissing = errors.New("该用户没有邮箱，不能强制邮件二次认证")

// ErrPasswordResetInvalid 合并「重置码不对」与「账号不可重置」，避免确认端点被用来探测账号是否存在。
var ErrPasswordResetInvalid = errors.New("重置码不正确或账号不可重置")

// ErrPasswordResetExpired 表示重置码过期、被覆盖或试错次数耗尽，让用户重新申请而不是重输。
var ErrPasswordResetExpired = errors.New("重置码已过期或已作废")

// ErrPasswordResetMailFailed 是服务故障，对所有用户名返回同一个错，与账号是否存在无关。
var ErrPasswordResetMailFailed = errors.New("重置邮件发送失败")

// ErrPasswordResetUnavailable 表示重置流程依赖的缓存未接线。
var ErrPasswordResetUnavailable = errors.New("口令重置服务不可用")
