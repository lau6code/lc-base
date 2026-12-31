package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/cache"
	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/ldap"
	"github.com/lau6code/lc-base/apps/api/internal/log"
	"github.com/lau6code/lc-base/apps/api/internal/server"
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
	"github.com/lau6code/lc-base/apps/api/internal/web"
)

type app struct {
	dataDir     string
	version     string
	cfg         *config.Config
	logger      *log.Logger
	db          *store.DB
	cache       *cacheHandle
	settings    *servicesettings.SettingsManager
	credentials *servicecredentials.Service
	auth        *serviceauth.AuthService
	guard       *serviceauth.LoginGuard
	sessions    *servicesession.SessionService
	tokens      *servicetoken.UserTokenService
	users       *serviceuser.UserService
	setup       *servicesetup.SetupService
	audit       *serviceaudit.AuditService
	files       *servicefile.FileService
	migrator    *storage.Migrator
	keys        *crypto.PasswordKeyStore
	metrics     *metrics.Collector
	server      *server.App

	migrateMu sync.Mutex
	// migrateTarget 记录最近一次迁移的目标参数，供阶段 2 回写设置；加锁只为读写不互踩。
	migrateTarget storage.Options
}

// 组装运行时。日志器依赖设置快照，而快照依赖数据库与设置管理器，
// 所以先用 logProxy 占位，建好设置管理器后再切真日志器；
// 未初始化的实例也要能起服务进入 /setup 向导。
func build(dataDir, version string) (*app, error) {
	cfg, err := config.Load(dataDir)
	if err != nil {
		return nil, err
	}
	// 配置层已经处理过 LC_DATA_DIR 的重定位：路径一律以 cfg.DataDir 为准。
	dataDir = cfg.DataDir

	db, err := openDB(cfg)
	if err != nil {
		return nil, err
	}

	// app 须先建起来：设置管理器要拿缓存热切换钩子（app 的方法，用 app.cache 与 app.keys 搬私钥）。
	// 方法值绑定指针，取时未装完没关系，真正调用时已装好。
	a := &app{
		dataDir: dataDir,
		version: version,
		cfg:     cfg,
		db:      db,
	}

	settings, logger, err := a.initSettingsAndLogger(dataDir)
	if err != nil {
		return nil, err
	}
	a.settings = settings
	a.logger = logger

	// 数据库语句/事务超时逐操作从设置快照现取（T0 热生效）。
	db.SetTimeoutProvider(func() (time.Duration, time.Duration) {
		s := settings.Snapshot()
		return time.Duration(s.Database.QueryTimeoutSeconds) * time.Second,
			time.Duration(s.Database.TxTimeoutSeconds) * time.Second
	})

	cacheHandle, err := a.initCacheAndKeys(dataDir, logger)
	if err != nil {
		return nil, err
	}

	a.initAuthStack(logger, cacheHandle)

	files := a.initFiles(logger)

	avatar, icons := a.initMediaServices(files, logger)

	a.initSetup(dataDir)

	audit, err := serviceaudit.NewAuditService(serviceaudit.AuditServiceOptions{
		DB:         a.db,
		Logger:     logger.Logger,
		RetainDays: func() int { return a.settings.Snapshot().Audit.RetainDays },
	})
	if err != nil {
		return nil, err
	}
	a.audit = audit

	a.initMigrator(logger)

	twofactor := a.initTwoFactor(cacheHandle, logger)

	passwordReset := a.initPasswordReset(cacheHandle, logger)

	if err := a.initMetrics(logger); err != nil {
		return nil, err
	}

	if err := a.initServer(cfg, logger, cacheHandle, avatar, icons, twofactor, passwordReset); err != nil {
		return nil, err
	}
	a.audit.StartRetention()
	a.metrics.Start()
	return a, nil
}

// initSettingsAndLogger 建设置管理器与日志器；两者互为依赖（见 build）。
func (a *app) initSettingsAndLogger(dataDir string) (*servicesettings.SettingsManager, *log.Logger, error) {
	proxy := newLogProxy()
	// 文件不存在不算故障（未初始化实例尚无密钥）；存在但读不出则是故障。
	secretsKey, err := loadSecretsKey(dataDir)
	if err != nil {
		return nil, nil, err
	}
	settings, err := servicesettings.NewSettingsManager(servicesettings.SettingsOptions{
		DB: a.db,
		// 设置管理器按 env > 表 > base > 默认重叠；EnvPinned 独立查 env，不依赖 base。
		Base:     a.cfg,
		YAMLPath: config.ConfigPath(dataDir),
		Logger:   slog.New(proxy),
		// 必须传：设置页改 cache.driver 靠它热切换并搬私钥，缺失时切缓存报错。
		PrepareCacheSwitch: a.prepareCacheSwitch,
		// 连接池参数是热生效设置项：每次快照更新后把池参数套到当前数据库句柄上。
		OnSnapshotChange: a.applyDatabasePool,
		Secrets:          secretsKey,
	})
	if err != nil {
		return nil, nil, err
	}

	logger, err := log.New(logOptions(settings.Snapshot().Logging))
	if err != nil {
		return nil, nil, err
	}
	proxy.set(logger.Logger.Handler())
	return settings, logger, nil
}

func (a *app) initCacheAndKeys(dataDir string, logger *log.Logger) (*cacheHandle, error) {
	cacheBackend, err := cache.New(cacheOptions(a.settings.Snapshot().Cache))
	if err != nil {
		return nil, err
	}
	cacheHandle := newCacheHandle(cacheBackend)
	a.cache = cacheHandle

	keys, err := crypto.NewPasswordKeyStore(crypto.PasswordKeyOptions{
		PrivatePath: config.PasswordKeyPath(dataDir),
		Cache:       cacheHandle,
	})
	if err != nil {
		return nil, err
	}
	a.keys = keys
	if keys.GeneratedNew() {
		// 故意的降级：权威源无私钥时生成新钥匙，kid 变化会让旧客户端解不开信封；
		// 首次启动也走这条路，但漏报代价大于多报，照报由运维判断。日志里不得出现私钥或口令明文。
		logger.Logger.Warn("口令加密私钥缺失，已生成新密钥；旧 kid 失效，客户端需重新拉取公钥",
			"kid", keys.KID())
	}
	return cacheHandle, nil
}

func (a *app) initAuthStack(logger *log.Logger, cacheHandle *cacheHandle) {
	tokens := servicetoken.NewUserTokenService(a.db, servicetoken.UserTokenOptions{
		TTL: func() time.Duration {
			return time.Duration(a.settings.Snapshot().Core.UserTokenTTLSeconds) * time.Second
		},
		Logger: logger.Logger,
	})
	a.tokens = tokens

	sessions := servicesession.NewSessionService(servicesession.SessionServiceOptions{
		DB:    a.db,
		Cache: cacheHandle.get,
		TTL: func() time.Duration {
			return time.Duration(a.settings.Snapshot().Core.JWTTTLSeconds) * time.Second
		},
		RenewThreshold: func() time.Duration {
			return time.Duration(a.settings.Snapshot().Core.JWTRenewThresholdSeconds) * time.Second
		},
		AllowMultiSession: func() bool { return a.settings.Snapshot().Access.AllowMultiSession },
	})
	a.sessions = sessions

	guard := serviceauth.NewLoginGuard(
		cacheHandle.get,
		func() int { return a.settings.Snapshot().Access.LoginFailLimit },
		func() time.Duration {
			return time.Duration(a.settings.Snapshot().Access.LoginLockSeconds) * time.Second
		},
		logger.Logger,
	)
	a.guard = guard

	a.users = serviceuser.NewUserService(a.db, serviceuser.UserServiceOptions{
		Tokens:   tokens,
		Sessions: sessions,
		Guard:    guard,
		Logger:   logger.Logger,
	})

	a.auth = serviceauth.NewAuthService(a.db, serviceauth.AuthOptions{
		// LDAP 是 T0 热生效设置，认证器必须跟着设置快照走，启动时冻住就成假开关。
		LDAP: func() ldap.Authenticator {
			s := a.settings.Snapshot()
			if !s.LDAP.Enabled {
				return nil
			}
			return ldap.New(ldap.Config{
				URL:         s.LDAP.URL,
				DC:          s.LDAP.DC,
				UserSegment: s.LDAP.UserSegment,
				StartTLS:    s.LDAP.StartTLS,
				Timeout:     time.Duration(s.LDAP.TimeoutSec) * time.Second,
			})
		},
		LDAPEnabled: func() bool { return a.settings.Snapshot().LDAP.Enabled },
		AllowCreate: func() bool { return a.settings.Snapshot().LDAP.AllowCreate },
		Guard:       guard,
		// 必须传：改密靠它吊销用户的全部令牌，缺失时改密失败（ErrTokensUnavailable）。
		Tokens: tokens,
		// 必须传：改密后要删掉该用户的会话密钥包，缺失时改密失败（ErrSessionsUnavailable）。
		Sessions: sessions,
		Logger:   logger.Logger,
	})
}

func (a *app) initFiles(logger *log.Logger) *servicefile.FileService {
	files := servicefile.NewFileService(servicefile.FileServiceOptions{
		DB: a.db,
		Storage: func() storage.Storage {
			s := a.settings.Snapshot()
			st, err := storageByName(s, a.db, s.Storage.Driver, logger.Logger)
			if err != nil {
				// 返回 nil 让文件服务报"存储后端为空"，调用方看得到失败，不静默丢文件。
				logger.Logger.Error("构造当前存储后端失败", "driver", s.Storage.Driver, "err", err)
				return nil
			}
			return st
		},
		ByBackend: func(backend string) (storage.Storage, error) {
			// 找不到后端必须报错，不能回退到当前后端：两边 key 空间不同，回退会变成 404。
			return storageByName(a.settings.Snapshot(), a.db, backend, logger.Logger)
		},
		Logger: logger.Logger,
	})
	a.files = files
	return files
}

func (a *app) initMediaServices(files *servicefile.FileService, logger *log.Logger) (*servicefile.AvatarService, *servicefile.SiteIconService) {
	avatar := servicefile.NewAvatarService(servicefile.AvatarServiceOptions{
		DB:     a.db,
		Files:  files,
		Logger: logger.Logger,
	})
	icons := servicefile.NewSiteIconService(servicefile.SiteIconServiceOptions{
		DB:     a.db,
		Files:  files,
		Logger: logger.Logger,
	})
	return avatar, icons
}

func (a *app) initSetup(dataDir string) *servicesetup.SetupService {
	setup := servicesetup.NewSetupService(servicesetup.SetupDeps{
		DB: a.db,
		// 向导提交后靠设置管理器重建快照。
		Settings: a.settings,
		YAMLPath: config.ConfigPath(dataDir),
		// 向导提交时由引导令牌派生并落盘配置凭据密钥。
		SecretsKeyPath: config.SecretsKeyPath(dataDir),
		// 缓存热切换钩子，私钥搬运见 reloadCache。
		ReloadCache: a.reloadCache,
	})
	a.setup = setup
	return setup
}

func (a *app) initMigrator(logger *log.Logger) *storage.Migrator {
	migrator := storage.NewMigrator(storage.MigratorDeps{
		DB: a.db,
		Current: func(backend string) (storage.Storage, error) {
			return storageByName(a.settings.Snapshot(), a.db, backend, logger.Logger)
		},
		Target: func(opts storage.Options) (storage.Storage, error) {
			// 记住目标参数供阶段 2 写进设置表，否则配置里缺该后端的参数。
			a.migrateMu.Lock()
			a.migrateTarget = opts
			a.migrateMu.Unlock()
			return storage.New(opts)
		},
		SwitchDriver: a.switchStorageDriver,
		// 只扫配置得出来的后端：未配 bucket 的 s3 构造不出来，硬扫会让清理端点失败。
		PurgeDrivers: purgeDrivers(a.settings.Snapshot()),
		Logger:       logger.Logger,
	})
	a.migrator = migrator
	return migrator
}

func (a *app) initTwoFactor(cacheHandle *cacheHandle, logger *log.Logger) *servicetwofactor.TwoFactor {
	return servicetwofactor.NewTwoFactor(servicetwofactor.TwoFactorDeps{
		DB:       a.db,
		Cache:    cacheHandle.get,
		Settings: a.settings,
		Logger:   logger.Logger,
	})
}

// initPasswordReset 建自助重置口令服务；必须在 initAuthStack 之后调用，
// 它要用登录守卫、会话服务与令牌服务。
func (a *app) initPasswordReset(cacheHandle *cacheHandle, logger *log.Logger) *passwordreset.Service {
	return passwordreset.New(passwordreset.Options{
		DB:       a.db,
		Cache:    cacheHandle.get,
		Settings: a.settings,
		Guard:    a.guard,
		Sessions: a.sessions,
		Tokens:   a.tokens,
		Logger:   logger.Logger,
	})
}

func (a *app) initServer(
	cfg *config.Config,
	logger *log.Logger,
	cacheHandle *cacheHandle,
	avatar *servicefile.AvatarService,
	icons *servicefile.SiteIconService,
	twofactor *servicetwofactor.TwoFactor,
	passwordReset *passwordreset.Service,
) error {
	a.credentials = servicecredentials.NewService(a.settings, a.db, logger.Logger)

	httpApp, err := server.New(server.Options{
		DB:            a.db,
		Auth:          a.auth,
		Guard:         a.guard,
		Sessions:      a.sessions,
		TwoFactor:     twofactor,
		PasswordReset: passwordReset,
		Users:         a.users,
		Tokens:        a.tokens,
		Settings:      a.settings,
		Credentials:   a.credentials,
		Setup:         a.setup,
		Audit:         a.audit,
		Files:         a.files,
		Avatar:        avatar,
		Icons:         icons,
		// 三个存储管理端点依赖 Migrator。
		Migrator: a.migrator,
		// 口令信封解密要 Keys；缺了不能降级成明文放行。
		Keys: a.keys,
		// nonce 去重要 Cache；缺了不能降级成不查重放。
		Cache:      cacheHandle,
		Logger:     logger.Logger,
		Version:    a.version,
		DocsURL:    a.cfg.Core.DocsURL,
		StaticFS:   web.FS(),
		ListenAddr: cfg.Server.ListenAddr,
		CookieName: cfg.Session.CookieName,
		Metrics:    a.metrics,
		LogHub:     logger.Hub(),
		Restart:    a.restartInstance,
	})
	if err != nil {
		return err
	}
	a.server = httpApp
	return nil
}

// 采样间隔与保留期取设置快照，改完立即生效。
func (a *app) initMetrics(logger *log.Logger) error {
	collector, err := metrics.NewCollector(metrics.Options{
		DB:     a.db,
		Logger: logger.Logger,
		Snapshot: func() *config.Config {
			return a.settings.Snapshot()
		},
	})
	if err != nil {
		return err
	}
	a.metrics = collector
	return nil
}

// 让进程自己退出，由容器编排重新拉起：数据库、缓存、存储、邮件都按启动配置构造，
// 只有重启才读到回滚后的配置文件；退出走 SIGTERM，与外部停止信号同一条优雅关闭路径。
func (a *app) restartInstance() {
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		// 发不出信号就只能靠运维手动重启；必须留痕，否则"重启成功"了却没人知道实例没起来。
		a.logger.Logger.Error("发送退出信号失败，需要手动重启实例", "err", err)
	}
}

// close 释放运行期资源；关闭失败一律返回错误，调用方要能知道没关干净。
func (a *app) close() error {
	if a == nil {
		return nil
	}
	var errs []error
	if a.audit != nil {
		a.audit.Stop()
	}
	if a.metrics != nil {
		a.metrics.Stop()
	}
	if a.cache != nil {
		if err := a.cache.close(); err != nil {
			errs = append(errs, fmt.Errorf("关闭缓存: %w", err))
		}
	}
	if a.db != nil {
		if err := a.db.Close(); err != nil {
			errs = append(errs, fmt.Errorf("关闭数据库: %w", err))
		}
	}
	if a.logger != nil && a.logger.Closer != nil {
		if err := a.logger.Closer.Close(); err != nil {
			errs = append(errs, fmt.Errorf("关闭日志器: %w", err))
		}
	}
	return joinErrs(errs)
}

// 按配置打开数据库。配置用结构化参数而非 DSN（口令单独加密，主机与库名明文便于排查）；
// sqlite 不加 busy_timeout，因为强制单连接，对写锁竞争不生效。
func openDB(cfg *config.Config) (*store.DB, error) {
	target := store.Target{
		Driver: cfg.Database.Driver,
		Params: store.ConnParams{
			Host:     cfg.Database.Host,
			Port:     cfg.Database.Port,
			Username: cfg.Database.Username,
			Password: cfg.Database.Password,
			Name:     cfg.Database.Name,
			Schema:   cfg.Database.Schema,
			SSLMode:  cfg.Database.SSLMode,
		},
		SQLitePath:  cfg.Database.SQLitePath,
		TablePrefix: cfg.Database.TablePrefix,
	}
	if cfg.Database.Driver == "sqlite" {
		// sqlite 不会自建库文件目录，否则驱动报 "unable to open database file"。
		dir := filepath.Dir(cfg.Database.SQLitePath)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("创建数据库目录 %s: %w", dir, err)
		}
	}
	db, err := store.Open(target, databasePoolOptions(cfg.Database))
	if err != nil {
		return nil, err
	}
	return db, nil
}

func databasePoolOptions(c config.DatabaseConfig) store.PoolOptions {
	return store.PoolOptions{
		MaxOpen:         c.MaxOpenConns,
		MaxIdle:         c.MaxIdleConns,
		ConnMaxLifetime: time.Duration(c.ConnMaxLifetimeSeconds) * time.Second,
		ConnMaxIdleTime: time.Duration(c.ConnMaxIdleTimeSeconds) * time.Second,
	}
}

// 把设置快照里的连接池参数热应用到当前数据库句柄。
func (a *app) applyDatabasePool(cfg *config.Config) {
	a.db.SetPool(databasePoolOptions(cfg.Database))
}

// 日志配置取自设置快照而非 config.Default()，用户的日志设置必须生效。
func logOptions(c config.LoggingConfig) log.Options {
	return log.Options{
		Level:  c.Level,
		Output: c.Output,
		File: log.FileOptions{
			Enabled:    c.File.Enabled,
			Dir:        c.File.Dir,
			Filename:   c.File.Filename,
			MaxSizeMB:  c.File.MaxSizeMB,
			Rotate:     c.File.Rotate,
			RetainDays: c.File.RetainDays,
		},
	}
}

func cacheOptions(c config.CacheConfig) cache.Options {
	return cache.Options{
		Driver:     c.Driver,
		MaxEntries: c.Local.MaxEntries,
		Redis: cache.RedisOptions{
			Host:            c.Redis.Host,
			Port:            c.Redis.Port,
			Password:        c.Redis.Password,
			DB:              c.Redis.DB,
			Prefix:          c.Redis.Prefix,
			TLS:             c.Redis.TLS,
			DialTimeout:     c.Redis.DialTimeout,
			ReadTimeout:     c.Redis.ReadTimeout,
			PoolSize:        c.Redis.PoolSize,
			MinIdleConns:    c.Redis.MinIdleConns,
			MaxActiveConns:  c.Redis.MaxActiveConns,
			PoolTimeout:     time.Duration(c.Redis.PoolTimeoutSeconds) * time.Second,
			ConnMaxLifetime: time.Duration(c.Redis.ConnMaxLifetimeSeconds) * time.Second,
			ConnMaxIdleTime: redisConnMaxIdleTime(c.Redis.ConnMaxIdleTimeSeconds),
		},
	}
}

// redisConnMaxIdleTime 把 0=不限制映射为 go-redis 的 -1：go-redis 把 0 当成默认 30 分钟，-1 才关闭空闲回收。
func redisConnMaxIdleTime(seconds int) time.Duration {
	if seconds == 0 {
		return -1
	}
	return time.Duration(seconds) * time.Second
}

// storageOptionsFor 按配置构造指定驱动名的存储后端选项；
// 驱动名可能是当前驱动之外的（迁移期间旧后端文件还在），必须能按名取任意后端。
func storageOptionsFor(cfg *config.Config, db *store.DB, driver string, logger *slog.Logger) storage.Options {
	switch driver {
	case "db":
		// db 后端把字节存 file_contents 表，句柄即入口层的 store.DB。
		return storage.Options{
			Driver: driver,
			DB:     storage.DBOptions{DB: db},
		}
	case "s3":
		return storage.Options{
			Driver: driver,
			Logger:   logger,
			S3: storage.S3Options{
				Endpoint:  cfg.Storage.S3.Endpoint,
				Region:    cfg.Storage.S3.Region,
				Bucket:    cfg.Storage.S3.Bucket,
				AccessKey: cfg.Storage.S3.AccessKey,
				SecretKey: cfg.Storage.S3.SecretKey,
				PathStyle: cfg.Storage.S3.PathStyle,
				// endpoint 带 scheme 时以 scheme 为准，不带时用此值（按 http 处理）。
				Secure: strings.HasPrefix(strings.TrimSpace(cfg.Storage.S3.Endpoint), "https://"),
			},
		}
	default:
		return storage.Options{
			Driver: driver,
			Local:  storage.LocalOptions{Root: cfg.Storage.Local.Root},
		}
	}
}

// storageByName 找不到对应后端时必须报错，不能回退到当前后端（两边 key 空间不同）。
func storageByName(cfg *config.Config, db *store.DB, driver string, logger *slog.Logger) (storage.Storage, error) {
	opts := storageOptionsFor(cfg, db, driver, logger)
	st, err := storage.New(opts)
	if err != nil {
		return nil, fmt.Errorf("构造 %s 存储后端: %w", driver, err)
	}
	return st, nil
}

// 只列配置得出来的后端：未配 bucket 的 s3 构造不出来，硬列会让清理端点失败。
func purgeDrivers(cfg *config.Config) []string {
	drivers := []string{"local", "db"}
	if cfg.Storage.S3.Bucket != "" {
		drivers = append(drivers, "s3")
	}
	return drivers
}

// 可选探活接口：进程内缓存不存在"连不上"，不实现就跳过。
type cachePinger interface {
	Ping(ctx context.Context) error
}

// 准备缓存后端切换：私钥必须搬到新权威源（redis 模式缓存为权威源，local 模式文件为权威源），
// 否则重启后换 kid、全体登录失败；准备段只建后端并探活，搬运与切换在设置落库后的提交段做。
func (a *app) prepareCacheSwitch(cfg *config.Config) (servicesettings.CacheSwitchPlan, error) {
	fresh, err := cache.New(cacheOptions(cfg.Cache))
	if err != nil {
		return servicesettings.CacheSwitchPlan{}, fmt.Errorf("构造缓存后端: %w", err)
	}
	// redis 是懒连接，必须显式探活：连不上要在落库前失败，否则重启后 kid 会变。
	if p, ok := fresh.(cachePinger); ok {
		if err := p.Ping(context.Background()); err != nil {
			if cerr := fresh.Close(); cerr != nil {
				a.logger.Logger.Error("关闭未启用的缓存后端失败", "err", cerr)
			}
			return servicesettings.CacheSwitchPlan{}, fmt.Errorf("探活缓存后端 %s: %w", fresh.Driver(), err)
		}
	}
	swapped := false
	closed := false
	// 关闭还没启用的新后端；redis 重复 Close 会报错，用 closed 记住。
	closeFresh := func() error {
		if swapped || closed {
			return nil
		}
		closed = true
		return fresh.Close()
	}
	return servicesettings.CacheSwitchPlan{
		Commit: func() error {
			if err := a.movePasswordKey(context.Background(), fresh); err != nil {
				if cerr := closeFresh(); cerr != nil {
					a.logger.Logger.Error("关闭未启用的缓存后端失败", "err", cerr)
				}
				return err
			}
			old := a.cache.swap(fresh)
			swapped = true
			if old != nil {
				if err := old.Close(); err != nil {
					a.logger.Logger.Error("关闭旧缓存后端失败", "err", err)
				}
			}
			a.logger.Logger.Info("缓存后端已切换", "driver", fresh.Driver())
			return nil
		},
		Discard: closeFresh,
	}, nil
}

// 初始化向导用的缓存切换钩子，与设置页共用 prepareCacheSwitch。
func (a *app) reloadCache(cfg *config.Config) error {
	plan, err := a.prepareCacheSwitch(cfg)
	if err != nil {
		return err
	}
	return plan.Commit()
}

// 把口令加密私钥搬到新权威源（redis 写缓存，local 写回文件）；不搬会在重启后换 kid 导致全体登录失败。
func (a *app) movePasswordKey(ctx context.Context, fresh cache.Cache) error {
	if fresh == nil {
		return fmt.Errorf("搬运口令加密私钥: 新缓存后端为空")
	}
	switch fresh.Driver() {
	case "redis":
		if err := a.keys.SeedCache(ctx, fresh); err != nil {
			return fmt.Errorf("口令加密私钥搬进 redis: %w", err)
		}
		return nil
	default:
		if err := a.keys.PersistPrivate(config.PasswordKeyPath(a.dataDir)); err != nil {
			return fmt.Errorf("口令加密私钥写回文件: %w", err)
		}
		return nil
	}
}

// 存储迁移阶段 2 的回调：文件行与 storage.driver 须同事务提交，提交后必须刷新快照，否则新文件仍写旧后端。
func (a *app) switchStorageDriver(ctx context.Context, driver string, updates map[int64]string, actorID *int64) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil {
			a.logger.Logger.Error("回滚存储后端切换事务失败", "err", rbErr)
		}
	}()
	for fileID, key := range updates {
		if err := tx.MigrateFileBackend(ctx, fileID, driver, key, actorID); err != nil {
			return fmt.Errorf("迁移文件 %d 的后端: %w", fileID, err)
		}
	}
	if err := tx.UpsertSetting(ctx, "storage.driver", driver, actorID); err != nil {
		return fmt.Errorf("写 storage.driver 设置项: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交存储后端切换事务: %w", err)
	}

	// storage.driver 是只读项，已在上面事务写表；Apply 拒绝写它，硬塞会让迁移失败。
	patch := map[string]any{}
	a.migrateMu.Lock()
	target := a.migrateTarget
	a.migrateMu.Unlock()
	if driver == "local" && target.Local.Root != "" {
		patch["storage.local.root"] = target.Local.Root
	}
	if driver == "s3" {
		if v := strings.TrimSpace(target.S3.Endpoint); v != "" {
			patch["storage.s3.endpoint"] = v
		}
		if v := strings.TrimSpace(target.S3.Region); v != "" {
			patch["storage.s3.region"] = v
		}
		if v := strings.TrimSpace(target.S3.Bucket); v != "" {
			patch["storage.s3.bucket"] = v
		}
		if v := target.S3.AccessKey; v != "" {
			patch["storage.s3.access_key"] = v
		}
		if v := target.S3.SecretKey; v != "" {
			patch["storage.s3.secret_key"] = v
		}
		patch["storage.s3.path_style"] = target.S3.PathStyle
	}
	if len(patch) == 0 {
		// 没有参数要改（如切到 db）：用 Refresh 而非 SetBase(当前快照)，否则破坏"恢复默认"的基线。
		// Apply 会自己写回配置文件；Refresh 不写，需要单独导出。
		if err := a.settings.Refresh(); err != nil {
			return fmt.Errorf("存储后端已切换，但运行期配置快照刷新失败: %w", err)
		}
		if err := a.settings.Export(); err != nil {
			return fmt.Errorf("存储后端已切换，但写配置文件失败: %w", err)
		}
		return nil
	}
	if _, err := a.settings.Apply(ctx, patch, actorID); err != nil {
		// 事务已提交但快照或配置文件没同步，必须报出，不能报假成功。
		return fmt.Errorf("存储后端已切换，但应用配置失败: %w", err)
	}
	return nil
}

// 可热切换的缓存句柄，把调用转发给当前后端；切换后 nonce 去重与登录退避计数立即跟到新后端。
type cacheHandle struct {
	mu sync.RWMutex
	c  cache.Cache
}

func newCacheHandle(c cache.Cache) *cacheHandle {
	return &cacheHandle{c: c}
}

func (h *cacheHandle) get() cache.Cache {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.c
}

func (h *cacheHandle) swap(c cache.Cache) cache.Cache {
	h.mu.Lock()
	defer h.mu.Unlock()
	old := h.c
	h.c = c
	return old
}

func (h *cacheHandle) close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.c == nil {
		return nil
	}
	err := h.c.Close()
	h.c = nil
	return err
}

func (h *cacheHandle) Get(ctx context.Context, key string) ([]byte, bool, error) {
	c := h.get()
	if c == nil {
		return nil, false, fmt.Errorf("缓存后端未初始化")
	}
	return c.Get(ctx, key)
}

func (h *cacheHandle) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	c := h.get()
	if c == nil {
		return fmt.Errorf("缓存后端未初始化")
	}
	return c.Set(ctx, key, value, ttl)
}

func (h *cacheHandle) SetNX(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	c := h.get()
	if c == nil {
		return false, fmt.Errorf("缓存后端未初始化")
	}
	return c.SetNX(ctx, key, value, ttl)
}

func (h *cacheHandle) Delete(ctx context.Context, key string) error {
	c := h.get()
	if c == nil {
		return fmt.Errorf("缓存后端未初始化")
	}
	return c.Delete(ctx, key)
}

// 转发给当前后端完成原子读改写；此处用 Get + Set 拼会丢更新。
func (h *cacheHandle) Update(ctx context.Context, key string, fn func(old []byte, ok bool) ([]byte, time.Duration, error)) error {
	c := h.get()
	if c == nil {
		return fmt.Errorf("缓存后端未初始化")
	}
	return c.Update(ctx, key, fn)
}

func (h *cacheHandle) Close() error { return h.close() }

func (h *cacheHandle) Driver() string {
	c := h.get()
	if c == nil {
		return ""
	}
	return c.Driver()
}

// 先占位、后接真身的 slog.Handler，用来解开日志器与设置管理器的循环依赖；真身到位前交给 slog.Default()。
type logProxy struct {
	mu       sync.RWMutex
	h        slog.Handler
	fallback slog.Handler
}

func newLogProxy() *logProxy {
	return &logProxy{fallback: slog.Default().Handler()}
}

func (p *logProxy) set(h slog.Handler) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.h = h
}

func (p *logProxy) handler() slog.Handler {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.h != nil {
		return p.h
	}
	return p.fallback
}

func (p *logProxy) Enabled(ctx context.Context, level slog.Level) bool {
	return p.handler().Enabled(ctx, level)
}

func (p *logProxy) Handle(ctx context.Context, r slog.Record) error {
	return p.handler().Handle(ctx, r)
}

func (p *logProxy) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &logProxyChild{parent: p, attrs: append([]slog.Attr(nil), attrs...)}
}

func (p *logProxy) WithGroup(name string) slog.Handler {
	return &logProxyChild{parent: p, groups: []string{name}}
}

type logProxyChild struct {
	parent *logProxy
	attrs  []slog.Attr
	groups []string
}

func (c *logProxyChild) Enabled(ctx context.Context, level slog.Level) bool {
	return c.parent.Enabled(ctx, level)
}

func (c *logProxyChild) Handle(ctx context.Context, r slog.Record) error {
	h := c.parent.handler()
	if len(c.attrs) > 0 {
		h = h.WithAttrs(c.attrs)
	}
	for _, g := range c.groups {
		h = h.WithGroup(g)
	}
	return h.Handle(ctx, r)
}

func (c *logProxyChild) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &logProxyChild{
		parent: c.parent,
		attrs:  append(append([]slog.Attr(nil), c.attrs...), attrs...),
		groups: c.groups,
	}
}

func (c *logProxyChild) WithGroup(name string) slog.Handler {
	return &logProxyChild{
		parent: c.parent,
		attrs:  c.attrs,
		groups: append(append([]string(nil), c.groups...), name),
	}
}

func joinErrs(errs []error) error {
	var out error
	for _, err := range errs {
		if err == nil {
			continue
		}
		if out == nil {
			out = err
			continue
		}
		out = fmt.Errorf("%w; %w", out, err)
	}
	return out
}
