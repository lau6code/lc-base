# 06 · 系统设置

## 1. 模型

设置项由 `service/settings.AllSettingDefs()` 里的 **`SettingDef` 注册表**定义，这是**唯一真源**——
新增设置项只改这一处。前端与文档都是它的投影。

### 1.1 设置项定义

```go
type SettingDef struct {
    Key         string   // "logging.level"
    Type        string   // bool | int | string | duration | strings
    Default     any
    YAMLPath    []string // 配置文件里的路径，如 ["logging","level"]
    Tier        Tier     // T0 热生效 | T1 需重启
    Editable    bool     // false = 只读
    Min, Max    *int64
    Enum        []string
    MaxItems    int
    Secret      bool     // 密文项：落盘加密，API 响应不给值
    Description string
    Hint        string   // "为什么现在动不了"
}
```

### 1.2 生效级别

| 级别 | 含义 |
|---|---|
| **T0** | **热生效**——改完立即影响运行期行为，不需要重启 |
| **T1** | 需要重启实例才生效（设置页会标「待重启」） |

基座里的设置项绝大多数是 T0。日志的 `output` / `file.*` 也是 T0——
写入器可以在运行期重建（见 §4）。
例外是 HTTP 连接层的两项 `server.read_header_timeout_seconds` / `server.idle_timeout_seconds`：
它们要写进 `http.Server` 结构体字段，字段只在启动时被读一次，
运行期改字段有数据竞争，所以是真 T1——**不许谎标 T0**，
页面标了「立即生效」而行为没变，比不提供这项更糟。

### 1.3 四层优先级

```
环境变量  >  system_settings 表  >  /data/config/application.yaml  >  代码内置默认值
```

**运行时读的是内存快照**，不读表也不读文件。
设置页改动 → 写表 → 重建设置快照 → 立即生效。

⚠️ `system_settings.value` 存的是 **JSON 编码**的字符串。
读出来是 `any`：字符串 / 布尔 / 数组照旧，**数字是 `json.Number` 不是 `float64`**
（`json.Decoder` + `UseNumber()`，免得大整数被转成 `float64` 丢精度）。
⚠️ 所以消费方**不能**直接 `v.(float64)`——会 panic。
按 `SettingDef.Type` 声明的类型转（`json.Number` → `int64` / `float64`），
类型由设置项定义说了算，仓储层只管存取、不猜类型。

⚠️ **`LC_DATA_DIR` 的「整体重定位」只作用于代码内置默认值**：
默认路径是 `/data/...`，设了 `LC_DATA_DIR=/opt/lc` 时这些**默认值**跟着走，
但 **YAML / env 里显式写下的路径保持原样**——env 优先级最高，
被重定位改写等于「配了等于没配」。

### 1.4 env 钉死

被环境变量固定的设置项，在设置页和初始化向导里都是**只读**的，
并在 `SettingView.env_var` 里给出钉死它的变量名。

⚠️ 口径必须一致：设置页与向导用**同一份** `envOverrides` 映射（`config.EnvVarFor`）。
两处各写一份必然漂移——漏改一处，设置页就不再显示「这项被 env 钉死」，
改设置还会绕过 env 覆盖（env 优先级最高，改了也不生效）。

⚠️ **`LC_` 是保留前缀**：未在 `envOverrides` 表里的 `LC_` 开头环境变量一律**报错**，
不静默忽略。写错变量名（`LC_LOGGING_LEVL`）如果被忽略，就是「配了等于没配，没人看得出来」。

## 2. 设置项清单

下表是 `make check-settings-keys` 校验的**三方清单之一**。
新增/删除设置项必须同步：后端 `settings_defs.go`、前端 `SettingsView.vue` 的 `GROUPS`、本表。

| Key | 类型 | 默认值 | 级别 | 可编辑 | 环境变量 | 说明 |
|---|---|---|---|---|---|---|
| `core.system_title` | string | `lc-base` | T0 | 是 | `LC_SYSTEM_TITLE` | 界面上显示的系统标题（顶栏品牌、浏览器标签页标题）。**非空** |
| `core.public_url` | string | `http://localhost:8082` | T0 | 是 | `LC_PUBLIC_URL` | 外部访问根 URL |
| `core.jwt_ttl_seconds` | int | `21600` | T0 | 是 | `LC_JWT_TTL_SECONDS` | Web 会话 JWT 有效期（秒，默认 6 小时）。范围 300..2592000 |
| `core.jwt_renew_threshold_seconds` | int | `1800` | T0 | 是 | `LC_JWT_RENEW_THRESHOLD_SECONDS` | JWT 剩余有效期低于该值（秒，默认 30 分钟）时，任意请求都会触发续签。必须小于 JWT 有效期 |
| `core.session_cookie_secure` | string | `auto` | T0 | 是 | `LC_SESSION_COOKIE_SECURE` | Cookie 的 Secure 属性。`auto`\|`true`\|`false` |
| `core.user_token_ttl_seconds` | int | `2592000` | T0 | 是 | `LC_USER_TOKEN_TTL_SECONDS` | 用户令牌的**默认**有效期（秒，默认 30 天）。范围 300..2592000 |
| `core.max_upload_bytes` | int | `104857600` | T0 | 是 | `LC_MAX_UPLOAD_BYTES` | 单个上传文件的大小上限（字节，默认 100 MiB）。超出回 `413 文件过大`。范围 1048576..1073741824 |
| `core.max_json_body_bytes` | int | `33554432` | T0 | 是 | `LC_MAX_JSON_BODY_BYTES` | JSON 请求体的上限（字节，默认 32 MiB）。超出回 `413 请求体过大`。范围 65536..1073741824 |
| `server.read_header_timeout_seconds` | int | `15` | **T1** | 是 | `LC_SERVER_READ_HEADER_TIMEOUT_SECONDS` | 请求头的读取时限（秒），挡慢速头攻击。**需重启生效**。范围 1..300 |
| `server.idle_timeout_seconds` | int | `120` | **T1** | 是 | `LC_SERVER_IDLE_TIMEOUT_SECONDS` | 空闲连接的保留时长（秒）。**需重启生效**。范围 1..86400 |
| `server.request_timeout_seconds` | int | `600` | T0 | 是 | `LC_SERVER_REQUEST_TIMEOUT_SECONDS` | 单个请求从进入到响应完成的总时长上限（秒，默认 600）。超时的请求回 `504 请求处理超时`。范围 1..86400 |
| `access.login_fail_limit` | int | `5` | T0 | 是 | `LC_LOGIN_FAIL_LIMIT` | 连续登录失败多少次后开始退避。范围 1..100 |
| `access.login_lock_seconds` | int | `300` | T0 | 是 | `LC_LOGIN_LOCK_SECONDS` | 退避锁定时长的**上限**（秒）。实际锁定时长按失败次数指数增长（60s 起步、每次翻倍），到达上限即封顶。范围 60..86400 |
| `access.allow_multi_session` | bool | `true` | T0 | 是 | `LC_ALLOW_MULTI_SESSION` | 是否允许同一账号多端同时登录。关闭后新登录会把该账号其他已登录会话挤下线 |
| `password_transport.mode` | string | `required` | T0 | 是 | `LC_PASSWORD_MODE` | 口令传输模式。`plaintext`\|`required` |
| `logging.level` | string | `info` | T0 | 是 | `LC_LOGGING_LEVEL` | 日志级别。`debug`\|`info`\|`warn`\|`warning`\|`error`（`warning` 是 `warn` 的别名） |
| `logging.output` | string | `both` | T0 | 是 | `LC_LOGGING_OUTPUT` | 日志输出目标。`console`\|`file`\|`both` |
| `logging.file.enabled` | bool | `true` | T0 | 是 | `LC_LOGGING_FILE_ENABLED` | 是否允许写文件日志。`output` 含 `file` 时必须为 true |
| `logging.file.dir` | string | `/data/logs` | T0 | 是 | `LC_LOGGING_FILE_DIR` | 日志目录 |
| `logging.file.filename` | string | `lc-base.log` | T0 | 是 | `LC_LOGGING_FILE_FILENAME` | 日志文件名。实际落盘带日期后缀 |
| `logging.file.max_size_mb` | int | `64` | T0 | 是 | `LC_LOGGING_FILE_MAX_SIZE_MB` | 单文件大小上限（MB），超出即滚动。范围 1..4096 |
| `logging.file.rotate` | string | `daily` | T0 | 是 | `LC_LOGGING_FILE_ROTATE` | 滚动方式。`daily`（按天）\|`size`（只按大小） |
| `logging.file.retain_days` | int | `7` | T0 | 是 | `LC_LOGGING_FILE_RETAIN_DAYS` | 日志保留天数，超期文件被删除。范围 1..365 |
| `audit.retain_days` | int | `7` | T0 | 是 | `LC_AUDIT_RETAIN_DAYS` | 操作审计事件保留天数，超期记录被删除。范围 1..365 |
| `cache.driver` | string | `local` | T0 | 是 | `LC_CACHE_DRIVER` | 缓存后端。`local`\|`redis`。改它会热切换运行期缓存后端，并搬运口令加密私钥 |
| `cache.local.max_entries` | int | `10000` | T0 | 是 | `LC_CACHE_LOCAL_MAX_ENTRIES` | 进程内缓存条目上限。范围 100..1000000 |
| `cache.redis.host` | string | `` | T0 | 是 | `LC_REDIS_HOST` | Redis 主机（IP 或域名） |
| `cache.redis.port` | int | `6379` | T0 | 是 | `LC_REDIS_PORT` | Redis 端口。范围 1..65535 |
| `cache.redis.password` | string | `` | T0 | 是 | `LC_REDIS_PASSWORD` | Redis 口令。**密文存储，API 响应不给值**（见 §3.3） |
| `cache.redis.db` | int | `0` | T0 | 是 | `LC_REDIS_DB` | Redis 数据库编号。范围 0..1023 |
| `cache.redis.prefix` | string | `lc:` | T0 | 是 | `LC_REDIS_PREFIX` | Redis 键前缀 |
| `cache.redis.pool_size` | int | `0` | T0 | 是 | `LC_REDIS_POOL_SIZE` | Redis 连接池基础连接数（0=跟随 go-redis 默认 10×CPU 核数）。范围 0..10000 |
| `cache.redis.min_idle_conns` | int | `0` | T0 | 是 | `LC_REDIS_MIN_IDLE_CONNS` | Redis 连接池最小空闲连接数。`pool_size>0` 时不得大于它；`max_active_conns>0` 时不得大于它。范围 0..10000 |
| `cache.redis.max_active_conns` | int | `0` | T0 | 是 | `LC_REDIS_MAX_ACTIVE_CONNS` | Redis 连接池最大活跃连接数（硬上限，0=不限制）。范围 0..10000 |
| `cache.redis.pool_timeout_seconds` | int | `3` | T0 | 是 | `LC_REDIS_POOL_TIMEOUT_SECONDS` | 从连接池取连接的等待上限（秒，默认 3）。范围 1..300 |
| `cache.redis.conn_max_lifetime_seconds` | int | `0` | T0 | 是 | `LC_REDIS_CONN_MAX_LIFETIME_SECONDS` | Redis 连接最大存活时间（秒，0=不限制）。范围 0..86400 |
| `cache.redis.conn_max_idle_time_seconds` | int | `3600` | T0 | 是 | `LC_REDIS_CONN_MAX_IDLE_TIME_SECONDS` | Redis 连接最大空闲时间（秒，默认 3600 即 60 分钟，0=不限制）。范围 0..86400 |
| `storage.driver` | string | `local` | T0 | 否 | `LC_STORAGE_DRIVER` | 文件存储后端。`local`\|`db`\|`s3`。**不可编辑**：换后端必须走迁移端点，迁移成功时自动切换 |
| `storage.local.root` | string | `/data/files` | T0 | 是 | `LC_STORAGE_LOCAL_ROOT` | local 后端的根目录 |
| `storage.s3.endpoint` | string | `` | T0 | 是 | `LC_S3_ENDPOINT` | S3 端点。scheme 决定是否走 HTTPS |
| `storage.s3.region` | string | `us-east-1` | T0 | 是 | `LC_S3_REGION` | S3 区域 |
| `storage.s3.bucket` | string | `` | T0 | 是 | `LC_S3_BUCKET` | S3 桶名 |
| `storage.s3.access_key` | string | `` | T0 | 是 | `LC_S3_ACCESS_KEY` | Access Key。**密文存储，API 响应不给值**（见 §3.3） |
| `storage.s3.secret_key` | string | `` | T0 | 是 | `LC_S3_SECRET_KEY` | Secret Key。**密文存储，API 响应不给值**（见 §3.3） |
| `storage.s3.path_style` | bool | `true` | T0 | 是 | `LC_S3_PATH_STYLE` | MinIO 必须 true；AWS S3 通常 false |
| `ldap.enabled` | bool | `false` | T0 | 是 | `LC_LDAP_ENABLED` | 启用 LDAP 认证。关闭后已有 LDAP 账号将无法登录 |
| `ldap.url` | string | `` | T0 | 是 | `LC_LDAP_URL` | `ldap://host:389` 或 `ldaps://host:636` |
| `ldap.dc` | string | `` | T0 | 是 | `LC_LDAP_DC` | 如 `dc=example,dc=com` |
| `ldap.user_segment` | string | `uid={0},ou=people` | T0 | 是 | `LC_LDAP_USER_SEGMENT` | 必须且只能包含**一个** `{0}` 占位符 |
| `ldap.start_tls` | bool | `false` | T0 | 是 | `LC_LDAP_START_TLS` | `ldap://` 时是否升级 TLS。为 false 且用 `ldap://` 时口令明文传输，由管理员按目录服务器的能力决定 |
| `ldap.allow_create` | bool | `true` | T0 | 是 | `LC_LDAP_ALLOW_CREATE` | 首次 bind 成功是否自动建影子账号 |
| `ldap.timeout_sec` | int | `5` | T0 | 是 | `LC_LDAP_TIMEOUT_SEC` | dial + bind 超时（秒）。范围 1..60 |
| `database.driver` | string | `sqlite` | T0 | **否** | `LC_DB_DRIVER` | 数据库后端。初始化后锁定——换库要走迁移，不是改个设置就能换的 |
| `database.query_timeout_seconds` | int | `60` | T0 | 是 | `LC_DB_QUERY_TIMEOUT_SECONDS` | 单条 SQL 语句的时限（秒，默认 60）。范围 1..3600 |
| `database.tx_timeout_seconds` | int | `600` | T0 | 是 | `LC_DB_TX_TIMEOUT_SECONDS` | 整个事务的时限（秒，默认 600），从 BEGIN 起算。范围 1..86400 |
| `database.max_open_conns` | int | `50` | T0 | 是 | `LC_DB_MAX_OPEN_CONNS` | 连接池最大打开连接数（默认 50；sqlite 强制 1）。范围 1..1000 |
| `database.max_idle_conns` | int | `10` | T0 | 是 | `LC_DB_MAX_IDLE_CONNS` | 连接池最大空闲连接数（默认 10；不得大于 `max_open_conns`；sqlite 强制 1）。范围 0..1000 |
| `database.conn_max_lifetime_seconds` | int | `3600` | T0 | 是 | `LC_DB_CONN_MAX_LIFETIME_SECONDS` | 连接最大存活时间（秒，默认 3600 即 60 分钟，0=不限制）。范围 0..86400 |
| `database.conn_max_idle_time_seconds` | int | `0` | T0 | 是 | `LC_DB_CONN_MAX_IDLE_TIME_SECONDS` | 连接最大空闲时间（秒，0=不限制）。范围 0..86400 |
| `twofactor.mode` | string | `none` | T0 | 是 | `LC_TWOFACTOR_MODE` | 登录二次认证模式。`none`\|`mfa`\|`email`。用户不能自己改——要放行某个人由管理员在用户管理页指定 |
| `twofactor.email_code_ttl_seconds` | int | `300` | T0 | 是 | `LC_TWOFACTOR_EMAIL_CODE_TTL_SECONDS` | 邮件二次认证验证码的有效期（秒，默认 5 分钟）。范围 60..3600 |
| `mail.smtp_host` | string | `` | T0 | 是 | `LC_MAIL_SMTP_HOST` | SMTP 主机（IP 或域名） |
| `mail.smtp_port` | int | `587` | T0 | 是 | `LC_MAIL_SMTP_PORT` | SMTP 端口。范围 1..65535 |
| `mail.smtp_username` | string | `` | T0 | 是 | `LC_MAIL_SMTP_USERNAME` | SMTP 账号。留空表示不做 SMTP 认证 |
| `mail.smtp_password` | string | `` | T0 | 是 | `LC_MAIL_SMTP_PASSWORD` | SMTP 口令。**密文存储，API 响应不给值**（见 §3.3） |
| `mail.smtp_security` | string | `starttls` | T0 | 是 | `LC_MAIL_SMTP_SECURITY` | SMTP 传输安全。`none`\|`starttls`\|`tls`（465 隐式 TLS） |
| `mail.from_address` | string | `` | T0 | 是 | `LC_MAIL_FROM_ADDRESS` | 发件人地址 |
| `ops.metrics_interval_seconds` | int | `30` | T0 | 是 | `LC_OPS_METRICS_INTERVAL_SECONDS` | 运行指标采样间隔（秒，默认 30）。范围 10..3600 |
| `ops.metrics_retention_days` | int | `7` | T0 | 是 | `LC_OPS_METRICS_RETENTION_DAYS` | 运行指标保留天数，超期记录被删除。范围 1..365 |

### 2.0.1 二次认证与邮件

`twofactor.mode` 决定登录时要不要过第二道门：

- `none`：不做二次认证（默认）
- `mfa`：TOTP 认证器（用户在登录时绑定密钥）
- `email`：邮件验证码（发到用户的 `email` 字段）

⚠️ `none` 之外的两个模式是**强制**的：所有用户都要过第二道门，
用户自己没有"退出"这个选项——要放行某个人，由管理员在用户管理页
给他指定 `disabled`。登录流程的细节见 [04-auth.md](./04-auth.md) §5。

邮件通道的验证码有效期由 `twofactor.email_code_ttl_seconds` 决定（默认 300 秒）。
验证码与它的试错计数用同一个有效期，各自从写入缓存的时刻起算；
重新登录会拿到新码，同时清空试错计数。
邮件正文里写的有效期跟着配置走——写死「5 分钟」而配置不是 5 分钟，
用户会在码到期时以为邮件在骗人。

⚠️ 管理员可以为**单个用户**覆盖这个全局模式（用户管理页的「二次认证」列）：
强制走某个通道、或强制关闭。
这一层**优先于**这里的全局模式，见 [04-auth.md](./04-auth.md) §5.1。

⚠️ `mail.*` 这一段配置服务两类邮件，都是**用户主动触发**的：
登录时的邮件二次认证验证码，以及本地用户忘记口令时的重置验证码
（见 [09-password-reset.md](./09-password-reset.md)）。
它不负责通知类邮件。重置验证码的有效期与二次认证共用 `twofactor.email_code_ttl_seconds`，
不另设设置项。`mail.*` 配不完整时登录页不显示「忘记口令？」入口。
初始化向导的「邮件服务（可选）」步骤可以配置这六项，
不开启时保留原配置。

### 2.1 只读项

`database.driver` 是**只读**的（`Editable: false`），`Hint` 写明原因：

> 切换数据库后端需要迁移全部数据并停机，本基座不提供数据库切换流程，database.driver 初始化后即锁定。

**只留现状，不留历史**——不要为了「以后也许要改」把它做成可编辑项，
那样用户改了却发现没生效，就是假开关。

### 2.2 两个特殊项：`cache.driver` 与 `storage.driver`

`cache.driver` **可编辑**，但它不是「改了下次重启才生效」的普通设置项：
改它会走**缓存热切换钩子**——运行期换成新的缓存后端，
并把口令加密私钥搬到新的权威源（Redis 模式下缓存是权威源，见 [04-auth.md](./04-auth.md) §6）。
不搬的后果是切到 Redis 后重启 → Redis 里没有私钥 → 生成新私钥 → `kid` 变 → 全体登录失败。

`storage.driver` **不可编辑**（`Editable: false`）：文件读写后端在启动时构造一次就固定了，
设置页改它不会切换运行期后端，只会让「设置说的后端」和「实际在用的后端」分叉。
换后端的唯一路径是迁移端点 `POST /api/v1/admin/storage/migrate`，
迁移的阶段 2 会在同一个事务里切 `storage.driver` 与 `files.backend`（见 [05-storage.md](./05-storage.md) §5）。

⚠️ 环境变量 `LC_STORAGE_DRIVER` 的钉住语义不变：`env > 表`，
运维用 env 指定后端是自己负责迁移，这条路径不经过设置页。

### 2.3 系统标题的作用范围

`core.system_title` 是**唯一**的系统标题来源（语言包里没有对应文案——
标题是「这个实例叫什么」，不是句子，不该被翻译）。

它生效在三处：

| 位置 | 怎么来的 |
|---|---|
| 浏览器标签页标题 | 服务端返回 `index.html` 时把标题写进 `<title>`；前端再按路由追加（`路由名 · 系统标题`） |
| 顶栏品牌 | 前端从 `index.html` 的 `<meta name="system-title">` 读出来 |
| 欢迎页副标题 | 同上，套进 `welcome.subtitle` 的 `{title}` 占位符 |

⚠️ **标题要写进 HTML，不能只交给前端**：未登录时（登录页、初始化向导）
浏览器标签页标题来自这段 HTML，前端脚本此时还没接管——
只在前端赋值 = 未登录页面拿不到标题。

⚠️ **只有一处取值通道**：服务端注入 HTML、前端读 meta。
再加一个公开端点就多一条会漂移的取值路径。

⚠️ 标题是管理员填的自由文本，会进 HTML——服务端注入前必须转义
（`html.EscapeString`），否则就是一处存储型 XSS。

### 2.4 站点图标不是设置项

设置页上的「站点图标」区块**不是设置项**：图标是二进制资源，没有
「默认值 / 环境变量 / 生效级别」那套语义，所以它不进 `system_settings` 表，
也不在上表里——`make check-settings-keys` 校验的是设置项清单，图标不在其中。

图标走独立端点（见 [07-api.md](./07-api.md) §7.1）：

```
GET    /api/v1/site/icon        看当前状态（有没有自定义图标）
POST   /api/v1/site/icon        上传替换
DELETE /api/v1/site/icon        删掉，回到内置默认图标
```

⚠️ 图标必须在**未登录**页面也显示，所以它另有一个公开的读取端点
`GET /site-icon`（以及浏览器自己猜的 `/favicon.svg` / `/favicon.ico`）。

⚠️ **图标字节走文件存储服务**（存在 `files` 表里，后端由 `storage.driver` 决定），
与头像、普通文件同路——所以图标会跟着存储迁移一起搬。

### 2.5 设置页的只读 / 编辑状态

设置页有**只读**与**编辑**两种状态，**默认只读**：

- 只读：设置项控件、图标上传 / 恢复、配置备份 / 回滚全部不可用，
  也不显示「恢复默认」与测试邮件。
- 编辑：点「编辑」进入，出现「保存 / 取消」。保存成功后回到只读；
  取消时有未保存的改动会先确认，确认后丢弃草稿。
- 项本身的 `editable=false`（如 `database.driver`）在编辑状态下仍然不可改。

该状态只在前端，不是权限控制——后端接口照样按角色鉴权（见 §3）。

### 2.6 超时与请求体上限

这一节说明 `server.*` 与 `database.*` 六个超时/上限项的语义分层：

| 层 | 设置项 | 管什么 |
|---|---|---|
| HTTP 连接 | `server.read_header_timeout_seconds` / `server.idle_timeout_seconds` | TCP 层面：头读多慢算超时、连接空闲多久回收 |
| 单个请求 | `server.request_timeout_seconds` | 从请求进入到响应完成的总时长 |
| 单条语句 | `database.query_timeout_seconds` | 一条 SQL 的执行时间 |
| 整个事务 | `database.tx_timeout_seconds` | 从 BEGIN 到 COMMIT/ROLLBACK |

请求层与语句层是**叠加的 deadline**：请求中间件给每个请求的 context 套
`request_timeout_seconds` 的总时限，store 层再给每条语句、每个事务叠加各自的时限，
实际生效的是其中较小者——语句跑不完会在自己的时限先失败，
语句时限比请求时限长时由请求时限兜底。

请求超时**不掐断响应**：deadline 只取消下游操作（数据库、缓存等），
已被取消的操作以 `context.DeadlineExceeded` 冒出来，错误映射统一回
`504 请求处理超时`——失败必须可见，不许当 500 糊过去。
大文件上传/下载走同一个总时限（默认 600 秒对 100 MiB 的传输足够宽裕）；
真要更久由管理员调大该项，不为个别端点开豁免口子。

JSON 请求体上限 `core.max_json_body_bytes` 与上传上限 `core.max_upload_bytes`
是两套独立的上限：上传端点用自己的文件上限加 multipart 框架余量包体，
不走 JSON 上限——32 MiB 的 JSON 上限不会把 100 MiB 的上传压到 32 MiB。

两个字节上限项在设置页用「数值 + KB/MB/GB 档位」换算录入：
加载时自动选能整除当前值的最大档（104857600 → 100 MB），换档只改显示不改草稿，
草稿与提交值始终是字节——存储格式与 API 契约不变，单位只是录入辅助。
档位控件不夹取值（换档不能悄悄改限制），越界的字节值由后端范围校验拒绝。

store 层返回 `*sql.Rows` 给调用方流式消费的查询，其语句超时的 context
**不主动 cancel**（cancel 会杀死仍在迭代的行），超时定时器到期自动释放，
代价是每查询暂存一个定时器，这是刻意容忍的取舍；
单语句操作（Exec / QueryRow / Upsert）用完即 cancel。

### 2.7 连接池管理

数据库与 Redis 的连接池参数是可热改设置项（全部 T0）：

- **数据库**（`database.max_open_conns` / `max_idle_conns` / `conn_max_lifetime_seconds` /
  `conn_max_idle_time_seconds`）：默认 50 / 10 / 3600 / 0，对齐旧硬编码行为加宽松水位。
  `max_idle_conns` 不得大于 `max_open_conns`（`config.Validate` 校验，设置页非法组合回 400）。
  sqlite 只能单写者，`maxOpen` / `maxIdle` 仍强制 1（丢弃设置值），lifetime / idle time 照常生效。
  改任一项后通过设置管理器的「快照生效后」回调调用 `sql.DB` 的
  `SetMaxOpenConns` / `SetMaxIdleConns` / `SetConnMaxLifetime` / `SetConnMaxIdleTime` 立即生效；
  `store.DB` 记住池参数，换库 `SwitchTo` 重建连接池时沿用最新值。
- **Redis**（`cache.redis.pool_size` / `min_idle_conns` / `max_active_conns` /
  `pool_timeout_seconds` / `conn_max_lifetime_seconds` / `conn_max_idle_time_seconds`）：
  默认 0（跟随 go-redis 默认 10×CPU 核数）/ 0 / 0（不限制）/ 3 秒 / 0（不限制）/ 3600 秒（60 分钟）。
  `pool_size>0` 时 `min_idle_conns` 不得大于它；`max_active_conns>0` 时也不得大于它。
  `conn_max_idle_time_seconds=0` 表示不限制：go-redis 把 0 当作默认 30 分钟，故映射为 -1 关闭空闲回收。
  改池参数走现有缓存热切换（`CacheConfig.ConnChanged` 纳入池参数），准备段先探活，落库后重建客户端并切换。

设置项的默认值、范围与 `config.Validate` 的跨字段校验在 `config.DatabaseConfig` /
`config.RedisCache` 两处定义，新增池参数只改这两处加 `settings_defs.go` 的注册表——前端按
`database` / `cache` 分组与 int 控件自动渲染，不需要改前端代码。

## 3. 设置页的 API
| 端点 | 权限 | 说明 |
|---|---|---|
| `GET /api/v1/settings` | 登录 | 全部设置项视图（含来源、是否可编辑、约束） |
| `GET /api/v1/settings/{key}` | 登录 | 单项 |
| `PATCH /api/v1/settings` | 管理员 | 批量更新 |
| `POST /api/v1/settings/{key}/reset` | 管理员 | 恢复该项的默认值 |

### 3.1 设置项视图

该键在 `system_settings` 表里**有落库行**（`source` 为 `db` 或 `env`）时：

```jsonc
{
  "key": "logging.file.max_size_mb",
  "value": 64,
  "default": 64,
  "source": "db",             // env | db | yaml | default
  "tier": "T0",
  "editable": true,
  "env_var": "LC_LOGGING_FILE_MAX_SIZE_MB", // 该键注册的环境变量名
  "type": "int",
  "constraints": { "min": 1, "max": 4096 },
  "description": "单文件大小上限（MB），超出即滚动",
  "updated_at": 1795835000,
  "updated_by": 1,            // 操作者 user_id
  "updated_by_name": "admin"  // 由仓储层 JOIN users 带出
}
```

该键在表里**没有落库行**时（`source` 为 `env` / `yaml` / `default` 三者之一：
被环境变量钉死且表里无行 → `env`；配置文件改过 → `yaml`；与内置默认值相同 → `default`），
`updated_at` / `updated_by` / `updated_by_name` **三个字段整个不出现**：

```jsonc
{
  "key": "logging.file.max_size_mb",
  "value": 64,
  "default": 64,
  "source": "default",
  "tier": "T0",
  "editable": true,
  "env_var": "LC_LOGGING_FILE_MAX_SIZE_MB",
  "type": "int",
  "constraints": { "min": 1, "max": 4096 },
  "description": "单文件大小上限（MB），超出即滚动"
}
```

⚠️ **`updated_by` 是 user_id**（`system_settings.updated_by` 外键），不是用户名；用户名在 `updated_by_name`。

⚠️ **空值一律是「字段不出现」，不是 `null` / 空串**：`SettingView` 上
`updated_at` / `updated_by` / `updated_by_name` / `env_var` / `type` / `enum` / `constraints` /
`description` / `hint` / `secret` / `configured` 全带 `omitempty`，
nil 指针、0、空串、空切片都会被整个省略。

- `updated_at` / `updated_by` / `updated_by_name`：只在表里有该键的落库行时才填
  （`View()` 里 `if s, ok := rows[def.Key]; ok`）；无操作者时 `updated_by` 是 nil → 字段不出现。
- `env_var`：该键在 `config.EnvVarFor` 里注册的环境变量名，**与是否被 env 钉死无关**；没注册则不出现。
- `enum`：该键的 `SettingDef.Enum` 非空时出现（枚举取值集合，如
  `logging.file.rotate` 的 `["daily","size"]`），空则不出现。
- `hint`：该键的 `SettingDef.Hint` 非空时出现；注册表里只给不可编辑的项填，
  用来说明「为什么现在动不了」。

⚠️ **`source` 是 `env` 时照样可能带 `updated_by`**：`effectiveValue` 的判定顺序是
env > 表 > 配置文件 > 内置默认值，被 env 钉死的键**可以有落库行**，
此时 `source` 是 `env` 而 `updated_*` 仍然出现。
只有 `yaml` / `default` 才保证表里没有落库行。

⚠️ 设置页视图**不返回** `created_at` / `created_by` / `created_by_name`。
`system_settings` 表里**有** `created_at` / `created_by` 列（见 [03-data-model.md](./03-data-model.md) §2.5），
`SettingView` 结构体里没有对应字段。

密文项（`Secret: true`）多两个字段，且 `value` 恒为空串：

```jsonc
{
  "key": "storage.s3.secret_key",
  "value": "",               // 密文项永远不给值
  "secret": true,
  "configured": true         // 当前有值
}
```

`source` 让用户看清「这个值现在到底是谁说了算」——
env > db > yaml > default，页面上要把来源标出来。

### 3.2 批量更新的语义

`PATCH /api/v1/settings` 的 body：

```jsonc
{ "logging.file.max_size_mb": 128, "logging.level": "debug" }
```

- **只接受 `SettingDef` 里注册过的键**——未注册的键报 `400`，不静默忽略。
- 值必须过该键的约束（类型 / min / max / enum / maxItems），不合法报 `400` 并说明哪个键不合法。
- **被 env 钉死的键拒绝修改**（`409` + 指出是哪个环境变量）。
- 整个 body 在**一个事务**里落库：要么全成功，要么全不生效。
- 落库后重建设置快照，并让受影响的组件（日志写入器、缓存客户端、存储后端）重建。

### 3.3 密文项

`Secret: true` 的项（`cache.redis.password`、`storage.s3.access_key`、`storage.s3.secret_key`）
加上配置文件专有路径 `database.password`：

- **落盘一律加密**：`system_settings` 表里的行与 `application.yaml` 里的字段都写成
  `enc:v1:<base64(nonce||ciphertext)>`（AES-256-GCM，AAD 绑定位置）。
  运行期内存里始终是明文——它必须能被读回来连接后端。
- **密钥**由初始化时的引导令牌派生（HKDF-SHA256），落在 `<dataDir>/config/secrets.key`（0600）；
  之后进程启动只读这个文件。详见 [02-setup.md](./02-setup.md) §4.1。
- **API 响应不给值**：`value` 恒为空串，只给 `configured`（当前是否有值）。
- **提交空串 = 不改**。要清空一项凭据用 `POST /api/v1/settings/{key}/reset`。

⚠️ **初始化向导也走同一套**：`password_transport.mode` 这个闸门管的是**所有**口令的传输形态，
不止登录口令。向导的数据库口令、Redis 口令、S3 两把钥匙、LDAP 测试口令
都收「明文字段 / 信封字段」二选一，字段名与绑定标识见
[02-setup.md](./02-setup.md) §5.1.1 / §5.2 / §5.3 / §5.4.1。

⚠️ **不兼容明文**：凭据字段出现非 `enc:v1:` 的非空值，加载即失败
（配置层 `config.Load` 与设置层读表都会报错，错误信息不含值）。
升级到本版本的实例必须清空数据目录重新初始化。

⚠️ 环境变量提供的凭据保持明文（env 不落盘，不在加密范围内）。

⚠️ **凭据换了怎么办**（数据库 / 缓存 / 存储 / 邮件的用户迁移）：这些字段不接受明文。
运维用**备份配置调整**把新凭据写进**备份配置**——端点见
[07-api.md](./07-api.md) §10。备份配置调整**不碰生效配置**：
口令写错的后果是服务起不来，必须留「先改备份、再回滚切换」这一层保险；
要切换，在 §5 的回滚里把那份备份换成当前配置。

⚠️ 新口令在**浏览器里加密成信封**才发出去（同登录口令那套协议，
见 [04-auth.md](./04-auth.md) §9.2）：明文不经过网络，也不进服务端日志。

⚠️ **没有「只换一个凭据字段」的操作**：换数据库口令、Redis 口令、
S3 两把钥匙、SMTP 口令，都走备份配置调整里对应的**那一段**——
只填凭据、其余字段留空（留空 = 沿用备份里的现值）即可，
照样是整组提交、写之前一起探测。
单独换字段这条路会死在「用旧口令探测新地址」上。

⚠️ **连接参数不是密文凭据**：`database.username` / `host` / `port` / `name` /
`schema` / `ssl_mode`、`cache.redis.*`、`storage.s3.*`、`mail.*`、`ldap.*`
都是明文配置字段，改它们走备份配置调整对应的端点
（`database-into-backup` / `cache-into-backup` / `storage-into-backup` /
`mail-into-backup` / `ldap-into-backup`，见 [07-api.md](./07-api.md) §10.1–§10.5）：
整段配置一次提交，写之前先校验/探测，测不通就不写（LDAP 校验收参，
真实认证由测试连接端点验证）。
口令与密钥本身仍然是**密文**落盘（`enc:v1:`），只是走同一次写入。

⚠️ **这几类的连接参数同时也是设置项**（`cache.redis.*` / `storage.s3.*` / `mail.*` / `ldap.*`），
而设置表里的值**优先于配置文件**（§1.3）：表里已有行的键，写进备份配置的值本来会被表盖住。
回滚会**清掉这五段的表行**（§5），所以回滚后备份里的值会生效，代价是设置页里这几段的改动被丢掉。
服务端把"表里已有值"的键列在响应的 `warnings` 里，界面要显示出来——
不说出来就是「回滚时悄悄丢了用户在设置页改过的值」。

⚠️ 设置表里的密文项（`cache.redis.password`、`storage.s3.*`）**不在**备份配置调整里：
表里的值优先级高于配置文件，改了立刻生效；要改表里的值，用设置页（`PATCH /api/v1/settings`）。
回滚到含新凭据的备份时，这些行会被清掉，改用备份里的密文。

⚠️ **改完连接参数还要搬数据**：新目标（新数据库、新存储目录或桶）一开始是空的，
回滚过去实例会对着空库或空目录。备份配置调整页的「迁移数据」把当前实例的真实数据
搬一份到那个新目标（数据库整库复制、存储对象按同一个键复制），**生效实例的数据不动**；
目标库已有数据时要先确认，确认后服务端删掉目标库的所有表重建再同步。
端点见 [07-api.md](./07-api.md) §10.7。

## 4. 日志设置的具体行为

### 4.1 输出目标

| 值 | 行为 |
|---|---|
| `console` | 仅 stdout。容器日志采集拿得到 |
| `file` | 仅写文件。**长期留存的排障档案** |
| `both`（默认） | 两者都写 |

容器内以 PID 1 直接运行，stdout/stderr 由 docker 日志驱动轮转，
所以文件日志的定位是**长期留存的排障档案**，不是容器日志的替代品。

`output` 含 `file` 而 `file.enabled=false` → **启动失败**（配置自相矛盾，不能默默忽略文件日志）。

### 4.2 轮转

| `rotate` | 文件名形态 |
|---|---|
| `daily`（默认） | `lc-base.2026-11-28.log`；单日内超出 `max_size_mb` 再按 `.001` / `.002` 序号滚 |
| `size` | `lc-base.log` 起步，每次触发递增 `.001`、`.002`……（不嵌日期） |

### 4.3 保留期清理

- 判据是**文件名里的日期**（daily 模式），不是文件 mtime——
  容器重建 / 备份恢复都会改 mtime，用 mtime 会把昨天的日志误判成过期。
- size 模式没有日期，退回 mtime 判据。
- 解析不出日期的一律判为**未过期**——宁可多留一个文件，也别误删当前在写的。
- 文件名只有日期，保留到当天结束。
- 清理协程每 24 小时跑一次，构造时先跑一次。

### 4.4 热生效

| 改的设置项 | 生效方式 |
|---|---|
| 日志级别 | `slog.LevelVar.Set` —— **原子**，不重建 handler、不重建写入器 |
| 日志输出目标 / 文件相关项 | 重建文件写入器 → 关旧文件 → 换新文件 |

⚠️ 重建写入器时关旧文件失败**不拦**轮转（新文件才是接下来要写的地方），
但必须留一条日志——否则旧文件的句柄就这么漏了，日志里查不到。

> ⚠️ 本节刻意**不写设置项键**在第一列：`check-settings-keys.mjs` 按
> 「第一列是 `key` 形式」解析 §2 的清单表。第一列写成键名会被误当成清单项。

## 5. 配置备份与回滚

配置备份与回滚的**界面入口在系统运维页**（`/system/ops`），端点仍是下面这三个。

| 端点 | 权限 | 说明 |
|---|---|---|
| `POST /api/v1/config/export` | 管理员 | 把当前生效配置写回 `application.yaml`（写前把原文件存成备份）；系统运维页上这个按钮叫「备份当前配置」 |
| `GET /api/v1/config/backups` | 管理员 | 列出历史备份 |
| `POST /api/v1/config/rollback` | 管理员 | 回滚到某个备份，成功后重启实例 |

回滚**要求系统管理员**：它会覆盖配置文件，等于把运行期配置换回旧值——不是普通用户该有的权限。

回滚做三件事，顺序固定：

1. **先校验再动现状**：备份必须是本配置文件的备份，能严格读回来，并且 `config.Validate` 通过。
   一份起不来的配置不能覆盖现行配置——回滚会重启实例，坏配置就是反复重启。
2. **清空服务段的设置表行**：`database.*` / `cache.*` / `storage.*` / `mail.*` / `ldap.*` 这五段在
   配置文件里也有，而表里的行优先级高于文件（§1.3）。不清掉，用户在设置页改过的连接参数会
   盖住回滚进来的值，界面显示"已回滚"却没有一处真正生效。其它分组的行不动（回滚不该改掉用户在
   设置页做过的与这五段无关的修改），初始化标记之类的非配置键也不动。
3. **重启实例**：数据库连接、监听地址、缓存后端实例都按启动时的配置构造，只有重启才会读到
   回滚后的 `application.yaml`。进程用 SIGTERM 走同一条优雅关闭路径，由容器编排
   （`restart: unless-stopped`）重新拉起。响应先写回客户端再发退出信号，否则前端只会看到连接断开。

⚠️ **回滚前要切缓存后端**：`cache.driver` / `cache.redis.*` 变了，私钥必须搬到新权威源
（§2.2），所以回滚会走与设置页保存同一套缓存热切换：准备段先探活（探不通就不覆盖配置），
落盘后提交段搬私钥 + 换后端。不搬的话重启后 kid 变化，全体登录失败。

⚠️ **回滚不写回**：与「保存后同步写回 `application.yaml`」相反，回滚**不**把生效配置再写一遍——
写回会把 env 覆盖后的值写进文件，回滚的语义就没了。

设置页保存（`PATCH /api/v1/settings`）与恢复默认（`POST /api/v1/settings/{key}/reset`）
成功后都会把当前生效配置同步写回 `application.yaml`（凭据仍以密文落盘），
保证配置文件不会停留在旧值。写配置文件失败时返回 500：「设置已生效，但写配置文件失败」，不报假成功。

`application.yaml` 每次写之前先备份到 `application.yaml.bak.<年月日时分秒>`，保留最近 10 份。

⚠️ 备份文件名里的时间戳**要人类可读**（`20261211120000`）：运维在文件列表里
要能一眼看出备份是什么时候的。同一秒里的多次备份加序号后缀
（`.2` / `.3` ……）——不加序号会互相覆盖，「保留最近 10 份」就只剩 1 份。

## 6. 设置项的守门

`make check-settings-keys` 比对三处清单：

1. 后端 `apps/api/internal/service/settings/settings_defs.go` 的 `AllSettingDefs()`
2. 前端 `apps/web/src/views/admin/SettingsView.vue` 的 `GROUPS`
3. 本文档 §2 的表格

漏一处 = 设置页上少一个入口（或文档与实现对不上），而**两边都不会报错**。
