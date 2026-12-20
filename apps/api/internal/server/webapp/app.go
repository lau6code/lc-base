package webapp

import (
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/lau6code/lc-base/apps/api/internal/cache"
	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/log"
	serviceaudit "github.com/lau6code/lc-base/apps/api/internal/service/audit"
	serviceauth "github.com/lau6code/lc-base/apps/api/internal/service/auth"
	servicecredentials "github.com/lau6code/lc-base/apps/api/internal/service/credentials"
	servicefile "github.com/lau6code/lc-base/apps/api/internal/service/file"
	"github.com/lau6code/lc-base/apps/api/internal/service/metrics"
	"github.com/lau6code/lc-base/apps/api/internal/service/passwordreset"
	servicesession "github.com/lau6code/lc-base/apps/api/internal/service/session"
	servicesettings "github.com/lau6code/lc-base/apps/api/internal/service/settings"
	servicesetup "github.com/lau6code/lc-base/apps/api/internal/service/setup"
	servicetoken "github.com/lau6code/lc-base/apps/api/internal/service/token"
	servicetwofactor "github.com/lau6code/lc-base/apps/api/internal/service/twofactor"
	serviceuser "github.com/lau6code/lc-base/apps/api/internal/service/user"
	"github.com/lau6code/lc-base/apps/api/internal/storage"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

type Options struct {
	// 可空 → 用到它的端点回 503。
	DB *store.DB

	// 必填：每个请求都要解析当前用户。
	Auth *serviceauth.AuthService

	Sessions *servicesession.SessionService

	// 可空 → 用户管理端点回 503。
	Users *serviceuser.UserService

	// 可空 → 依赖它的端点回 503。
	Guard *serviceauth.LoginGuard

	// 必填：缺失会让 Bearer 认证静默退化成 401。
	Tokens *servicetoken.UserTokenService

	Settings *servicesettings.SettingsManager

	// 必填：登录流程靠它判断是否需二次认证。
	TwoFactor *servicetwofactor.TwoFactor

	PasswordReset *passwordreset.Service

	// 必填：requireSetupDone 每个 /api/v1 请求都要用它。
	Setup *servicesetup.SetupService

	// 必填：写请求必须落操作审计，缺失时不能静默跳过。
	Audit *serviceaudit.AuditService

	Credentials *servicecredentials.Service

	// 可空 → 文件端点回 503。
	Files *servicefile.FileService

	// 可空 → 头像端点回 503。
	Avatar *servicefile.AvatarService

	// 可空 → 图标端点回 503。
	Icons *servicefile.SiteIconService

	// 可空 → 存储管理端点回 503。
	Migrator *storage.Migrator

	// 缺了不能降级成当明文放行（等于静默关闭加密传输），回 500 + password_keystore_missing。
	Keys *crypto.PasswordKeyStore

	// 缺了不能降级成不查重放：缓存不可用必须 fail-closed 拒绝，否则时间窗内可无限重放信封。
	Cache cache.Cache

	// 为空时用 slog.Default()。
	Logger *slog.Logger

	// 构建版本号（链接器注入）。
	Version string

	// 文档链接；空串表示不展示文档入口。
	DocsURL string

	// 为空 → 静态资源端点回 404。
	StaticFS fs.FS

	// 留空时 ListenAndServe 必须显式传地址。
	ListenAddr string

	// 可空 → 运行指标端点回 503。
	Metrics *metrics.Collector

	// 可空 → 实时日志端点回 503。
	LogHub *log.Hub

	// 留空时用默认值；只来自配置文件，不是设置项。
	CookieName string

	// 回滚配置后用它重启进程：数据库连接、缓存、存储、邮件等启动期依赖只有重启才会读到回滚后的配置；
	// 缺失时回滚端点回 500，不报假成功。
	Restart func()
}

// App 是 HTTP 层运行时，字段导出供各业务域包取自己需要的依赖。
type App struct {
	DB *store.DB

	Auth *serviceauth.AuthService

	Guard *serviceauth.LoginGuard

	Sessions *servicesession.SessionService

	Users *serviceuser.UserService

	Tokens *servicetoken.UserTokenService

	TwoFactor *servicetwofactor.TwoFactor

	// New 已校验非空，缺了不会到这里。
	PasswordReset *passwordreset.Service

	Settings *servicesettings.SettingsManager

	Setup *servicesetup.SetupService

	Audit *serviceaudit.AuditService

	Credentials *servicecredentials.Service

	Files *servicefile.FileService

	Avatar *servicefile.AvatarService

	Icons *servicefile.SiteIconService

	Migrator *storage.Migrator

	Keys *crypto.PasswordKeyStore

	Cache cache.Cache

	Logger *slog.Logger

	Version string

	DocsURL string

	StaticFS fs.FS

	CookieName string

	ListenAddr string

	Metrics *metrics.Collector

	LogHub *log.Hub

	Restart func()
}

// 只校验每个请求都要用的依赖（Auth/Tokens/Settings/Setup/TwoFactor），
// 其余可空，缺了由用到它们的端点回 503/500，而不是崩在 nil 指针上。
func New(o Options) (*App, error) {
	if o.Auth == nil {
		return nil, fmt.Errorf("HTTP 层缺少认证服务")
	}
	if o.Sessions == nil {
		return nil, fmt.Errorf("HTTP 层缺少会话服务")
	}
	if o.Tokens == nil {
		return nil, fmt.Errorf("HTTP 层缺少用户令牌服务")
	}
	if o.Settings == nil {
		return nil, fmt.Errorf("HTTP 层缺少设置管理器")
	}
	if o.Setup == nil {
		return nil, fmt.Errorf("HTTP 层缺少初始化向导服务")
	}
	if o.TwoFactor == nil {
		return nil, fmt.Errorf("HTTP 层缺少二次认证服务")
	}
	if o.PasswordReset == nil {
		return nil, fmt.Errorf("HTTP 层缺少口令重置服务")
	}
	if o.Audit == nil {
		return nil, fmt.Errorf("HTTP 层缺少操作审计服务")
	}
	if o.Credentials == nil {
		return nil, fmt.Errorf("HTTP 层缺少备份凭据服务")
	}
	logger := o.Logger
	if logger == nil {
		logger = slog.Default()
	}
	cookieName := o.CookieName
	if cookieName == "" {
		cookieName = config.Default().Session.CookieName
	}
	return &App{
		DB:            o.DB,
		Auth:          o.Auth,
		Guard:         o.Guard,
		Sessions:      o.Sessions,
		Users:         o.Users,
		Tokens:        o.Tokens,
		TwoFactor:     o.TwoFactor,
		PasswordReset: o.PasswordReset,
		Settings:      o.Settings,
		Setup:         o.Setup,
		Audit:         o.Audit,
		Credentials:   o.Credentials,
		Files:         o.Files,
		Avatar:        o.Avatar,
		Icons:         o.Icons,
		Migrator:      o.Migrator,
		Keys:          o.Keys,
		Cache:         o.Cache,
		Logger:        logger,
		Version:       o.Version,
		DocsURL:       o.DocsURL,
		StaticFS:      o.StaticFS,
		CookieName:    cookieName,
		ListenAddr:    o.ListenAddr,
		Metrics:       o.Metrics,
		LogHub:        o.LogHub,
		Restart:       o.Restart,
	}, nil
}
