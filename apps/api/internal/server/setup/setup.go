package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
	servicesetup "github.com/lau6code/lc-base/apps/api/internal/service/setup"
)

// handleSetupStatus 返回初始化向导的状态（公开端点：不能有密文，service 层已处理）。
func (h *Handlers) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	st, err := h.Setup.Status(r.Context())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, st)
}

// SetupRequest 是初始化向导的提交请求体；管理员口令走加密信封（前端先 GET /api/v1/auth/pubkey 拿公钥）。
type SetupRequest struct {
	BootstrapToken   string                   `json:"bootstrap_token"`
	PublicURL        string                   `json:"public_url"`
	AdminUsername    string                   `json:"admin_username"`
	AdminDisplayName string                   `json:"admin_display_name"`
	AdminEmail       string                   `json:"admin_email"`
	AdminPassword    json.RawMessage          `json:"admin_password"`
	Envelope         *crypto.PasswordEnvelope `json:"envelope"`
	// Kid / Epk / Nonce / Ct 是平铺在请求体里的信封字段。
	Kid      string                       `json:"kid"`
	Epk      string                       `json:"epk"`
	Nonce    string                       `json:"nonce"`
	Ct       string                       `json:"ct"`
	Database *webapp.SetupDatabaseRequest `json:"database"`
	Cache    *webapp.SetupCacheRequest    `json:"cache"`
	Storage  *webapp.SetupStorageRequest  `json:"storage"`
	LDAP     *webapp.SetupLDAPRequest     `json:"ldap"`
	Mail     *webapp.SetupMailRequest     `json:"mail"`
}

// 解析口令来源：认 admin_password 对象/明文、envelope、顶层平铺四种写法；认多种写法不等于都放行，由 ResolvePassword 按 mode 判定。
func (r SetupRequest) passwordSource() (*crypto.PasswordEnvelope, *string, error) {
	if r.Envelope != nil {
		return r.Envelope, nil, nil
	}
	if r.Kid != "" || r.Epk != "" || r.Nonce != "" || r.Ct != "" {
		return &crypto.PasswordEnvelope{Kid: r.Kid, Epk: r.Epk, Nonce: r.Nonce, Ct: r.Ct}, nil, nil
	}
	raw := strings.TrimSpace(string(r.AdminPassword))
	if raw == "" {
		return nil, nil, nil
	}
	if strings.HasPrefix(raw, "{") {
		var env crypto.PasswordEnvelope
		if err := json.Unmarshal(r.AdminPassword, &env); err != nil {
			return nil, nil, fmt.Errorf("admin_password 不是合法的加密信封: %w", err)
		}
		return &env, nil, nil
	}
	var s string
	if err := json.Unmarshal(r.AdminPassword, &s); err != nil {
		return nil, nil, fmt.Errorf("admin_password 既不是字符串也不是加密信封对象")
	}
	return nil, &s, nil
}

func (h *Handlers) handleSetupSubmit(w http.ResponseWriter, r *http.Request) {
	var req SetupRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	adminUsername := strings.TrimSpace(req.AdminUsername)
	if adminUsername == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少管理员用户名")
		return
	}
	// 管理员口令走同一个闸门（webapp.ResolvePassword）：不许在这里静默降级成「两种都收」。
	envelope, plaintext, err := req.passwordSource()
	if err != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
		return
	}
	pair, err := h.ResolvePassword(r.Context(), webapp.PasswordInput{
		Username:  adminUsername,
		Plaintext: plaintext,
		Envelope:  envelope,
	})
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	// 「已初始化」检查必须排在 service 层令牌校验之前，否则「已初始化 + 错令牌」会回 401
	// 而不是 409 setup_already_done；又必须排在 webapp.ResolvePassword 之后，让重放守卫先拦下重放的信封。
	if !h.SetupAvailable(w, r) {
		return
	}
	in, err := h.SetupInput(r, req, adminUsername, pair.Password)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	result, err := h.Setup.Submit(r.Context(), in)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, result)
}

// 把提交里的连接参数解析成 SetupInput；口令与云存储凭据在这里就地解密，解析失败必须整体失败，不许带半截参数往下走。
func (h *Handlers) SetupInput(
	r *http.Request, req SetupRequest, adminUsername, adminPassword string,
) (servicesetup.SetupInput, error) {
	in := servicesetup.SetupInput{
		BootstrapToken:   req.BootstrapToken,
		PublicURL:        req.PublicURL,
		AdminUsername:    adminUsername,
		AdminDisplayName: req.AdminDisplayName,
		AdminEmail:       req.AdminEmail,
		AdminPassword:    adminPassword,
	}
	if req.Database != nil {
		dbInput, err := h.SetupDatabaseInput(r, req.Database)
		if err != nil {
			return servicesetup.SetupInput{}, err
		}
		in.Database = &dbInput
	}
	if req.Cache != nil {
		cacheCfg, err := h.SetupCacheInput(r, req.Cache)
		if err != nil {
			return servicesetup.SetupInput{}, err
		}
		in.Cache = &cacheCfg
	}
	if req.Storage != nil {
		storageCfg, err := h.SetupStorageInput(r, req.Storage)
		if err != nil {
			return servicesetup.SetupInput{}, err
		}
		in.Storage = &storageCfg
	}
	if req.LDAP != nil {
		// 提交路径不解析也不接收 LDAP 测试账号与测试口令：service 层没有它们的消费点，
		// 解析了等于凭一个提交里毫无用途的口令把整个提交拒掉。
		in.LDAP = &servicesegment.LDAPInput{
			Enabled:     req.LDAP.Enabled,
			URL:         req.LDAP.URL,
			DC:          req.LDAP.DC,
			UserSegment: req.LDAP.UserSegment,
			StartTLS:    req.LDAP.StartTLS,
			AllowCreate: req.LDAP.AllowCreate,
			TimeoutSec:  req.LDAP.TimeoutSec,
		}
	}
	if req.Mail != nil {
		mailCfg, err := h.SetupMailInput(r, req.Mail)
		if err != nil {
			return servicesetup.SetupInput{}, err
		}
		in.Mail = &mailCfg
	}
	return in, nil
}

func (h *Handlers) SetupMailInput(
	r *http.Request, mailReq *webapp.SetupMailRequest,
) (servicesegment.MailInput, error) {
	mi := mailReq.MailInput()
	password, err := h.ResolveSetupMailPassword(r.Context(),
		mailReq.SMTPPassword, mailReq.SMTPPasswordEnvelope)
	if err != nil {
		return servicesegment.MailInput{}, err
	}
	mi.SMTPPassword = password
	return mi, nil
}

func (h *Handlers) SetupDatabaseInput(
	r *http.Request, db *webapp.SetupDatabaseRequest,
) (servicesegment.DatabaseInput, error) {
	dbPassword, err := h.ResolveSetupDatabasePassword(r.Context(),
		db.Driver, db.Username, db.Password, db.PasswordEnvelope)
	if err != nil {
		return servicesegment.DatabaseInput{}, err
	}
	return servicesegment.DatabaseInput{
		Driver:     db.Driver,
		SQLitePath: db.SQLitePath,
		Host:       db.Host,
		Port:       db.Port,
		Username:   db.Username,
		Password:   dbPassword,
		Name:       db.Name,
		Schema:     db.Schema,
		SSLMode:    db.SSLMode,
	}, nil
}

func (h *Handlers) SetupCacheInput(r *http.Request, cache *webapp.SetupCacheRequest) (servicesegment.CacheInput, error) {
	ci := cache.CacheInput()
	redisPassword, err := h.ResolveSetupRedisPassword(r.Context(),
		cache.Redis.Password, cache.Redis.PasswordEnvelope)
	if err != nil {
		return servicesegment.CacheInput{}, err
	}
	ci.Redis.Password = redisPassword
	return ci, nil
}

func (h *Handlers) SetupStorageInput(
	r *http.Request, storage *webapp.SetupStorageRequest,
) (servicesegment.StorageInput, error) {
	si := storage.StorageInput()
	accessKey, secretKey, err := h.ResolveSetupS3Credentials(r.Context(),
		storage.S3.AccessKey, storage.S3.AccessKeyEnvelope,
		storage.S3.SecretKey, storage.S3.SecretKeyEnvelope)
	if err != nil {
		return servicesegment.StorageInput{}, err
	}
	si.S3.AccessKey = accessKey
	si.S3.SecretKey = secretKey
	return si, nil
}

type SetupTestRequest struct {
	BootstrapToken string `json:"bootstrap_token"`
}

// ResolveSetupDatabasePassword 解析数据库口令（明文或信封）；返回 nil = 没给（保留当前值 / 走环境变量），
// 非 nil（含空串）= 显式给了。
func (h *Handlers) ResolveSetupDatabasePassword(
	ctx context.Context, driver, username string,
	plaintext *string, env *crypto.PasswordEnvelope,
) (*string, error) {
	if plaintext == nil && env == nil {
		return nil, nil
	}
	label, err := SetupDatabaseBindLabel(driver, username)
	if err != nil {
		return nil, err
	}
	password, provided, err := h.ResolveSetupSecret(ctx, label, plaintext, env)
	if err != nil {
		return nil, err
	}
	if !provided {
		return nil, nil
	}
	return servicesegment.StrPtr(password), nil
}

// ResolveSetupRedisPassword 解析 Redis 口令（明文或信封）；返回 nil = 没给（探测时回退到当前生效值）。
func (h *Handlers) ResolveSetupRedisPassword(
	ctx context.Context, plaintext *string, env *crypto.PasswordEnvelope,
) (*string, error) {
	if plaintext == nil && env == nil {
		return nil, nil
	}
	password, provided, err := h.ResolveSetupSecret(ctx, SetupBindLabelCacheRedis, plaintext, env)
	if err != nil {
		return nil, err
	}
	if !provided {
		return nil, nil
	}
	return servicesegment.StrPtr(password), nil
}

// ResolveSetupS3Credentials 解析 S3 的两把钥匙（明文或信封）。
// secret_key 的绑定标识是 access_key 的值：access_key 没给却给了 secret_key → 400（没有标识可绑）。
func (h *Handlers) ResolveSetupS3Credentials(
	ctx context.Context,
	accessPlaintext *string, accessEnv *crypto.PasswordEnvelope,
	secretPlaintext *string, secretEnv *crypto.PasswordEnvelope,
) (*string, *string, error) {
	if accessPlaintext == nil && accessEnv == nil &&
		secretPlaintext == nil && secretEnv == nil {
		return nil, nil, nil
	}
	accessKey, accessProvided, err := h.ResolveSetupSecret(ctx, SetupBindLabelS3AccessKey,
		accessPlaintext, accessEnv)
	if err != nil {
		return nil, nil, err
	}
	secretLabel := strings.TrimSpace(accessKey)
	if secretLabel == "" && (secretPlaintext != nil || secretEnv != nil) {
		return nil, nil, webapp.NewHTTPError(http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"填了 S3 密钥就必须填 access_key（它要作为绑定标识）", nil)
	}
	secretKey, secretProvided, err := h.ResolveSetupSecret(ctx, secretLabel,
		secretPlaintext, secretEnv)
	if err != nil {
		return nil, nil, err
	}
	var accessPtr, secretPtr *string
	if accessProvided {
		accessPtr = servicesegment.StrPtr(accessKey)
	}
	if secretProvided {
		secretPtr = servicesegment.StrPtr(secretKey)
	}
	return accessPtr, secretPtr, nil
}

// ResolveSetupLDAPPassword 解析 LDAP 测试口令（明文或信封）；绑定标识是测试账号（信封的 username）。
func (h *Handlers) ResolveSetupLDAPPassword(
	ctx context.Context, username string, plaintext *string, env *crypto.PasswordEnvelope,
) (string, bool, error) {
	return h.ResolveSetupSecret(ctx, strings.TrimSpace(username), plaintext, env)
}

func (h *Handlers) handleSetupTestDatabase(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SetupTestRequest
		webapp.SetupDatabaseRequest
	}
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, req.BootstrapToken) {
		return
	}
	password, err := h.ResolveSetupDatabasePassword(r.Context(),
		req.Driver, req.Username, req.Password, req.PasswordEnvelope)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	err = h.Setup.TestDatabase(r.Context(), servicesegment.DatabaseInput{
		Driver:     req.Driver,
		SQLitePath: req.SQLitePath,
		Host:       req.Host,
		Port:       req.Port,
		Username:   req.Username,
		Password:   password,
		Name:       req.Name,
		Schema:     req.Schema,
		SSLMode:    req.SSLMode,
	})
	if err != nil {
		h.WriteSetupTestError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": "数据库可用"})
}

func (h *Handlers) handleSetupTestCache(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SetupTestRequest
		webapp.SetupCacheRequest
	}
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, req.BootstrapToken) {
		return
	}
	password, err := h.ResolveSetupRedisPassword(r.Context(),
		req.Redis.Password, req.Redis.PasswordEnvelope)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	in := req.SetupCacheRequest.CacheInput()
	in.Redis.Password = password
	if err := h.Setup.TestCache(r.Context(), in); err != nil {
		h.WriteSetupTestError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": "缓存可用"})
}

// 把连通性测试失败映射成对外响应：参数不合法 → 400 invalid_request；连不上目标 → 400 setup_probe_failed（message 带真实原因）；
// 内部故障 → 500，不能报成 invalid_request（否则把「服务端出问题」说成「你填错了」）。
func (h *Handlers) WriteSetupTestError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, faults.ErrProbeFailed):
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeSetupProbeFailed, err.Error())
	case errors.Is(err, faults.ErrInvalidProbeInput):
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
	default:
		h.WriteErrorFor(w, r, err)
	}
}

// 测文件存储连通性；软失败：连不上时回 ok=false + 原因，不阻断向导（setup 所在管理网可能访问不到对象存储，而运行期网络是通的）。
func (h *Handlers) handleSetupTestStorage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SetupTestRequest
		webapp.SetupStorageRequest
	}
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, req.BootstrapToken) {
		return
	}
	accessKey, secretKey, err := h.ResolveSetupS3Credentials(r.Context(),
		req.S3.AccessKey, req.S3.AccessKeyEnvelope,
		req.S3.SecretKey, req.S3.SecretKeyEnvelope)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	in := req.SetupStorageRequest.StorageInput()
	in.S3.AccessKey = accessKey
	in.S3.SecretKey = secretKey
	res, err := h.Setup.TestStorage(r.Context(), in)
	if err != nil {
		h.WriteSetupTestError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, res)
}

// 用向导里的邮件参数真实发一封测试邮件；硬失败：配了邮件服务却发不出信，登录的邮件验证码就发不出去。
func (h *Handlers) handleSetupTestMail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SetupTestRequest
		webapp.SetupMailRequest
		// 只用于该端点，不落库、不进配置。
		Recipient string `json:"recipient"`
	}
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, req.BootstrapToken) {
		return
	}
	if strings.TrimSpace(req.Recipient) == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"缺少测试收件人（recipient）")
		return
	}
	in := req.SetupMailRequest.MailInput()
	password, err := h.ResolveSetupMailPassword(r.Context(),
		req.SMTPPassword, req.SMTPPasswordEnvelope)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	in.SMTPPassword = password
	if err := h.Setup.TestMail(r.Context(), in, req.Recipient); err != nil {
		if h.WriteProbeFailure(w, r, err) {
			return
		}
		h.WriteSetupTestError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": "测试邮件已发送"})
}

// 用一个真实账号跑一次登录 bind；硬失败：测不通就是登不上，向导必须挡住。
func (h *Handlers) handleSetupTestLDAP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SetupTestRequest
		webapp.SetupLDAPRequest
	}
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, req.BootstrapToken) {
		return
	}
	// 测试账号必填：只测连通性测不出「口令不对」「DN 拼错」「目录里没这个账号」。
	if strings.TrimSpace(req.TestUsername) == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少 LDAP 测试账号（test_username）")
		return
	}
	// 目录地址必填：空地址是请求没填全，不是探测失败，落到兜底码会把「你少填了」说成「LDAP 探测失败」。
	if strings.TrimSpace(req.URL) == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少 LDAP 目录地址（url）")
		return
	}
	password, provided, err := h.ResolveSetupLDAPPassword(r.Context(),
		req.TestUsername, req.Password, req.Envelope)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	if !provided {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少 LDAP 测试口令")
		return
	}
	// 空口令同样算「没填」：过不了 bind，报成凭据无效会让人以为口令填错了。
	if password == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "LDAP 测试口令不能为空")
		return
	}
	err = h.Setup.TestLDAP(r.Context(), servicesegment.LDAPInput{
		Enabled:      req.Enabled,
		URL:          req.URL,
		DC:           req.DC,
		UserSegment:  req.UserSegment,
		StartTLS:     req.StartTLS,
		AllowCreate:  req.AllowCreate,
		TimeoutSec:   req.TimeoutSec,
		TestUsername: req.TestUsername,
		TestPassword: password,
	})
	if err != nil {
		h.WriteLDAPProbeError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": "LDAP 账号认证通过"})
}

// 向导预填用的数据库连接信息；不含口令（DSN 里带着数据库口令，回给客户端等于泄密）。
type SetupDatabaseInfo struct {
	Driver      string `json:"driver"`
	SQLitePath  string `json:"sqlite_path,omitempty"`
	Host        string `json:"host,omitempty"`
	Port        string `json:"port,omitempty"`
	Username    string `json:"username,omitempty"`
	Name        string `json:"name,omitempty"`
	Schema      string `json:"schema,omitempty"`
	SSLMode     string `json:"ssl_mode,omitempty"`
	TablePrefix string `json:"table_prefix,omitempty"`
}

func (h *Handlers) handleSetupDatabase(w http.ResponseWriter, r *http.Request) {
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, r.URL.Query().Get("bootstrap_token")) {
		return
	}
	cfg := h.Settings.Snapshot()
	info := SetupDatabaseInfo{Driver: cfg.Database.Driver, TablePrefix: cfg.Database.TablePrefix}
	switch cfg.Database.Driver {
	case "sqlite":
		info.SQLitePath = cfg.Database.SQLitePath
	default:
		info.Host = cfg.Database.Host
		info.Port = cfg.Database.Port
		info.Username = cfg.Database.Username
		info.Name = cfg.Database.Name
		info.Schema = cfg.Database.Schema
		info.SSLMode = cfg.Database.SSLMode
	}
	webapp.WriteJSON(w, http.StatusOK, info)
}

// 向导预填用的存储配置，不含凭据；嵌套形状必须与前端 SetupStorageInfo 一致（前端按 local.root 取值）。
type SetupStorageInfo struct {
	Driver string `json:"driver"`
	Local  struct {
		Root string `json:"root,omitempty"`
	} `json:"local"`
	S3 struct {
		Endpoint  string `json:"endpoint,omitempty"`
		Region    string `json:"region,omitempty"`
		Bucket    string `json:"bucket,omitempty"`
		PathStyle bool   `json:"path_style"`
	} `json:"s3"`
}

// 向导预填用的邮件服务配置（不含口令）。
type SetupMailInfo struct {
	SMTPHost     string `json:"smtp_host,omitempty"`
	SMTPPort     int    `json:"smtp_port"`
	SMTPUsername string `json:"smtp_username,omitempty"`
	SMTPSecurity string `json:"smtp_security,omitempty"`
	FromAddress  string `json:"from_address,omitempty"`
}

func (h *Handlers) handleSetupMail(w http.ResponseWriter, r *http.Request) {
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, r.URL.Query().Get("bootstrap_token")) {
		return
	}
	cfg := h.Settings.Snapshot()
	webapp.WriteJSON(w, http.StatusOK, SetupMailInfo{
		SMTPHost:     cfg.Mail.SMTPHost,
		SMTPPort:     cfg.Mail.SMTPPort,
		SMTPUsername: cfg.Mail.SMTPUsername,
		SMTPSecurity: cfg.Mail.SMTPSecurity,
		FromAddress:  cfg.Mail.FromAddress,
	})
}

func (h *Handlers) handleSetupStorage(w http.ResponseWriter, r *http.Request) {
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, r.URL.Query().Get("bootstrap_token")) {
		return
	}
	cfg := h.Settings.Snapshot()
	info := SetupStorageInfo{Driver: cfg.Storage.Driver}
	info.Local.Root = cfg.Storage.Local.Root
	info.S3.Endpoint = cfg.Storage.S3.Endpoint
	info.S3.Region = cfg.Storage.S3.Region
	info.S3.Bucket = cfg.Storage.S3.Bucket
	info.S3.PathStyle = cfg.Storage.S3.PathStyle
	webapp.WriteJSON(w, http.StatusOK, info)
}

// BootstrapTokenOK 校验引导令牌；不通过时写响应并返回 false。
// 令牌校验只有一份实现（servicesetup.SetupService.VerifyBootstrapToken），HTTP 层不能自己再写摘要算法。
func (h *Handlers) BootstrapTokenOK(w http.ResponseWriter, r *http.Request, raw string) bool {
	if raw == "" {
		// 空令牌是「没给凭证」，不是「凭证给错了」：回 401。
		webapp.WriteError(w, http.StatusUnauthorized, webapp.ErrCodeInvalidBootstrapToken, "缺少引导令牌")
		return false
	}
	if err := h.Setup.VerifyBootstrapToken(r.Context(), raw); err != nil {
		h.WriteErrorFor(w, r, err)
		return false
	}
	return true
}

// 判定 setup 端点当前是否可用（= 未初始化），已初始化 → 409；
// 这些端点能连任意目标，只在未初始化时开放，否则就是长期可用的探测面。
func (h *Handlers) SetupAvailable(w http.ResponseWriter, r *http.Request) bool {
	initialized, err := h.Initialized(r.Context())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return false
	}
	if initialized {
		webapp.WriteError(w, http.StatusConflict, webapp.ErrCodeSetupAlreadyDone, "实例已初始化，setup 端点已关闭")
		return false
	}
	return true
}
