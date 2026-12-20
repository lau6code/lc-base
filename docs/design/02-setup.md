# 02 · 初始化向导

## 1. 状态机

```
       ┌──────────────┐   POST /setup    ┌────────────────┐
       │  未初始化     │ ───────────────► │   已初始化      │
       │  /setup 可用  │                  │  /setup 返回 409│
       └──────────────┘                  └────────────────┘
              ▲                                    │
              │ setup reset（清标记 + 删管理员）    │
              └────────────────────────────────────┘
```

判定依据是 `system_settings` 表里的**显式标记** `system.initialized`，不是「users 表为空」——
接了 LDAP 后，第一个目录用户登录就会让 users 表非空，用表空判断会导致实例永远卡在「无法初始化」。

**表不存在 = 一定没初始化过**，不是错误：目标库还没建表时，这个判断必须返回「未初始化」，
让向导继续走下去把表建出来。否则用户看到的是一句莫名其妙的
「连接失败：relation "system_settings" does not exist」——连接明明是通的，缺的是表。

`setup reset` 与启动分流的细节见 §9 / §10。

## 2. 目标

新实例启动后，管理员打开浏览器走完六步，实例就绪：

1. **数据库** —— sqlite / mysql / postgres
2. **缓存** —— 进程内 / Redis
3. **文件存储** —— 本地文件 / 数据库 / 对象存储
4. **LDAP 认证** —— 可选
5. **邮件服务** —— 可选
6. **管理员账号** —— 用户名 / 显示名 / 邮箱 / 口令

## 3. 端点

| 端点 | 鉴权 | 说明 |
|---|---|---|
| `GET /setup/status` | 公开 | 引导状态（是否已初始化、哪些项被 env 钉死、生效值） |
| `POST /setup` | 引导令牌 | 提交初始化 |
| `POST /setup/test/database` | 引导令牌 | 数据库连通性测试 |
| `POST /setup/test/cache` | 引导令牌 | 缓存连通性测试 |
| `POST /setup/test/storage` | 引导令牌 | 存储连通性测试 |
| `POST /setup/test/ldap` | 引导令牌 | LDAP 连通性测试 |
| `POST /setup/test/mail` | 引导令牌 | 邮件服务连通性测试（真实发一封测试邮件） |
| `GET /setup/database` | 引导令牌 | 数据库连接信息（预填用，**不含口令**） |
| `GET /setup/storage` | 引导令牌 | 存储配置（预填用，**不含凭据**） |
| `GET /setup/mail` | 引导令牌 | 邮件服务配置（预填用，**不含口令**） |

⚠️ 这些端点只在**未初始化**时可用（handler → service 双重校验）：
它们能连任意目标，留着就是长期可用的探测面。已初始化后一律返回 `409`。

## 4. 引导令牌

初始化阶段还没有任何配置文件，服务端**没有可预发的令牌**。
所以令牌由**客户端**生成并随请求带来：

- 首次初始化：库里没有令牌 → 校验**格式**后存下来
- 重新初始化（`setup reset` 之后）：库里已有令牌 → 必须**匹配**

```go
raw     = 客户端生成的 16..128 位随机串
库里的  = sha256(raw) 的 hex
```

**库里只存摘要，不存明文**——数据库被读走也不等于拿到可直接使用的凭证。

请求里没带令牌、或令牌不对 → `401`。

### 4.1 令牌派生配置密钥

引导令牌同时是**配置凭据的密钥来源**（见 [06-settings.md](./06-settings.md) §3.3）：

```
key = HKDF-SHA256(ikm = 令牌明文, salt/info = 固定常量)[:32]
```

- 初始化提交时派生并写到 `<dataDir>/config/secrets.key`（0600）。
  派生是确定性的：同一个令牌重复初始化得到同一把密钥。
- 之后进程启动**只读这个文件**，不再需要令牌明文。
- 已存在的密钥文件与本次派生的密钥不一致 → **中止初始化**：
  覆盖它会让已写出的密文全部解不开，而后果要到下次启动才暴露。
- 密钥文件缺失、损坏，或凭据字段里是明文 → 启动失败（fail-closed，不兜底）。

## 5. 六步的字段

### 5.1 数据库

```jsonc
{
  "driver": "sqlite",        // sqlite | mysql | postgres
  "sqlite_path": "/data/db/lc-base.db",
  "host": "", "port": "", "username": "", "password": "",
  "password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
  "name": "",                // 库名
  "schema": "",              // 仅 postgres：search_path；mysql 里库名即 schema
  "ssl_mode": "",            // 仅 postgres
  "table_prefix": ""         // 表名前缀：原样拼在表名前，空串 = 无前缀
}
```

#### 5.1.1 口令的两种形态与绑定标识

⚠️ `password` 与 `password_envelope` **二选一**，放行哪一种由**口令传输模式闸门**
（`password_transport.mode`，见 [04-auth.md](./04-auth.md) §5.5）决定：

| mode | 收什么 | 收到另一种时 |
|---|---|---|
| `plaintext` | 只收 `password`（明文） | 400 `password_cipher_rejected` |
| `required` | 只收 `password_envelope`（信封） | 400 `password_plaintext_rejected` |

信封的**绑定标识**（信封明文里的 `username`，参与 HKDF 派生）：

| driver | 绑定标识 |
|---|---|
| `sqlite` | 常量 `setup:database`（sqlite 没有账号可绑） |
| `mysql` / `postgres` | trim 后的 `database.username`（为空 → 400 `invalid_request`） |

⚠️ 绑定标识算错的表现是**解不开**（`口令信封无效`），不是静默失败——
前后端必须算出同一个值。

**「没填」与「填了空」是两件事**：请求里**没有** `password` 字段（也没有信封）
= 没填 → 保留当前值 / 走环境变量；给了 `password: ""` = 显式给了一个空口令。

入参是**结构化**的，不接受整条连接串——两套拼法写在前端就是两处坑。
建连的活儿在 `store` 层（有驱动依赖的一侧）：入参是 `store.Target`，
mysql 走 `mysql.NewConnector`（凭据是结构体字段，不经过 DSN 语法），
postgres 走 URL（pgx 的 database/sql 入口只收连接串）。

sqlite 用 `sqlite_path`；mysql / postgres 用 host/port/username/password/name。

`table_prefix` 是表名前缀，三个驱动统一生效：trim 后可为空（空串 = 无前缀），
非空必须匹配 `^[A-Za-z][A-Za-z0-9_]{0,31}$`（字母开头，只许字母/数字/下划线，最多 32 字符）；
**原样拼接**，不自动补 `_`（填 `lc_` 得到 `lc_users`，填 `lc` 得到 `lcusers`）。
物理表名 = `table_prefix` + 逻辑表名（`schema_migrations` 同样带前缀）。
锚点表 `lc_meta` 固定不带前缀、记录实际使用的前缀，配置与记录不符时拒绝启动；
规则与表清单见 [03-data-model.md](./03-data-model.md) §2。

⚠️ **配置里也不存 DSN**：`application.yaml` 的 `database` 段存的是同一组结构化字段
（`host` / `port` / `username` / `password` / `name` / `schema` / `ssl_mode`），
整条链路不拼 DSN。**只有 `database.password` 是密文凭据**
（见 [06-settings.md](./06-settings.md) §3.3），主机 / 端口 / 用户名 / 库名保持明文，
排查连接问题时看得见。

### 5.2 缓存

```jsonc
{
  "driver": "local",         // local | redis
  "local": { "max_entries": 10000 },
  "redis": {
    "host": "", "port": "6379", "password": "", "prefix": "lc:",
    "password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
    "db": null               // ← 指针：0 是合法编号，"没填"与"填了 0"必须分得开
  }
}
```

⚠️ Redis 口令的两种形态与闸门同 §5.1.1（`password` / `password_envelope` 二选一）。
绑定标识是**常量** `setup:cache.redis`（Redis 没有账号可绑）。

入参是**结构化**的：`host` 与 `port` 分开收，不接受整条 `host:port`——
端口必须是 1..65535 的整数（服务层 `redisHostPort` 点名报错），
前端只负责让用户分开填。口径与 §5.1 的数据库段一致。

配置与设置项同样**不存整条地址**：`application.yaml` 的 `cache.redis` 段与设置项
都是 `cache.redis.host` / `cache.redis.port` 两项，`internal/cache` 建连时才用
`net.JoinHostPort` 拼出 go-redis 要的地址。

⚠️ 选 `redis` 时 `db` **必填**，没有默认 0：共享 Redis 上 db 0 常常是别的应用在用，
默默用 0 等于把密钥写进别人的库。所以**报错**，不兜底。
向导界面预填 **1**（避免用户顺手用 0）；预填只是界面默认值，清空仍等于「没填」，后端照样拒。

### 5.3 文件存储

```jsonc
{
  "driver": "local",         // local | db | s3
  "local": { "root": "/data/files" },
  "s3": {
    "endpoint": "", "region": "", "bucket": "",
    "path_style": true,
    "access_key": "", "secret_key": "",   // 留空 = 走环境变量
    "access_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
    "secret_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
  }
}
```

⚠️ S3 两把钥匙的两种形态与闸门同 §5.1.1（明文 `access_key` / `secret_key`
与信封 `access_key_envelope` / `secret_key_envelope` 二选一）。

绑定标识与处理顺序：

| 秘密 | 绑定标识 |
|---|---|
| `access_key` | 常量 `setup:storage.s3.access_key` |
| `secret_key` | **解开后的 access_key 的值**（trim 过） |

⚠️ `access_key` 的信封**不能绑 access_key 自己**：绑定标识必须在解密**之前**确定，
而 access_key 的值正是要解密才知道的东西。所以顺序固定：**先 access_key，后 secret_key**。
只给了 `secret_key`（没给 `access_key`）→ 400 `invalid_request`（没有标识可绑）。

`secure` **不在向导里**——它由 endpoint 的 scheme 推导（`https` → true），
让用户再单独填一次就是两处可能打架的配置。

`local.root` 是**部署级**的事（数据卷挂在哪），向导里给默认值，用户可改。

### 5.4 LDAP

```jsonc
{
  "enabled": false,
  "url": "ldap://host:389",  // 或 ldaps://host:636
  "dc": "dc=example,dc=com",
  "user_segment": "uid={0},ou=people",   // 必须且只能含一个 {0} 占位符
  "start_tls": false,                    // ldap:// 时是否升级 TLS；目录不支持加密就保持 false
  "allow_create": true,      // 首次 bind 成功是否自动建影子账号
  "timeout_sec": 5
}
```

⚠️ LDAP **关着**时，细节字段在向导里是**看不见**的（模板按 `enabled` 展开）——用户没机会改它们。
不写、不报：拿看不见的字段去覆盖生效值，还报成「向导里的值被忽略」，都是噪声。

⚠️ 文本字段**空串不抹掉已有值**：否则会出现「向导没法完成初始化」——
env 把 LDAP 打开了（`LC_LDAP_ENABLED=true`），URL 却来自配置文件——
向导里没填 URL（空串）就把配置文件里的 URL 抹了，紧接着的校验报「启用 LDAP 时 url 不能为空」，初始化直接卡死。

空串只意味着「我没填」，不意味着「把它清空」。要清空这些字段去设置页。

#### 5.4.1 测试专用字段（只在 `POST /setup/test/ldap`）

```jsonc
{
  "bootstrap_token": "…",
  // …上面对应的 LDAP 段字段…
  "test_username": "alice",     // ← 测试账号，必填；也是口令的绑定标识
  "password": "••••••••",        // 明文形态（mode=plaintext 时收）
  "envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }   // 信封形态
}
```

- `test_username` **必填**（trim 后非空），否则 400 `invalid_request`。
- `url` **必填**（trim 后非空）、测试口令**非空**，否则 400 `invalid_request`
  （参数不合法，不是 LDAP 探测失败）。
- 测试口令的两种形态与闸门同 §5.1.1；绑定标识是 **trim 后的 `test_username`**。
  ⚠️ LDAP 的信封字段叫 `envelope`（**不叫** `password_envelope`），它不与别的段共用一套字段名。
- ⚠️ 这两个字段**只用于该端点**：不落库、不进配置，`POST /setup` **忽略**它们
  （提交路径没有它们的消费点，解析了等于凭一个毫无用途的口令把整个提交拒掉）。

### 5.5 邮件服务（可选）

```jsonc
{
  "smtp_host": "smtp.example.com",
  "smtp_port": "587",
  "smtp_username": "noreply@example.com",
  "smtp_password": "",                                  // 明文形态；留空 = 不做认证 / 保留当前值
  "smtp_password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
  "smtp_security": "starttls",                         // none | starttls | tls
  "from_address": "noreply@example.com"
}
```

⚠️ 邮件服务**可选**：向导里的开关默认关闭，关闭时细节字段不可见、不提交 `mail` 段
（已有配置原样保留）；打开后 `smtp_host` / `smtp_port` / `smtp_security` / `from_address`
必填，`smtp_port` 为 1..65535 的整数。

⚠️ SMTP 口令的两种形态与闸门同 §5.1.1（`smtp_password` / `smtp_password_envelope` 二选一）。
绑定标识是**常量** `setup:mail.smtp_password`（SMTP 口令不绑某个账号）。

#### 5.5.1 测试专用字段（只在 `POST /setup/test/mail`）

```jsonc
{
  "bootstrap_token": "…",
  // …上面对应的邮件段字段（平铺在顶层）…
  "recipient": "admin@example.com"     // 测试收件人，必填
}
```

- `recipient` **必填**（trim 后非空），否则 400 `invalid_request`；**只用于该端点**，不落库、不进配置。
- 测试连接会**真实发一封测试邮件**（复用 `internal/mail` 的 `Send`），失败分类见 §6.2。

### 5.6 管理员账号

```jsonc
{
  "admin_username": "admin",
  "admin_display_name": "系统管理员",
  "admin_email": "admin@example.com",
  "admin_password": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
}
```

- 用户名：3..64 字符，字母/数字/下划线/点/连字符，首字符必须是字母或数字
- 显示名：1..64 字符
- 邮箱：可空；非空时必须含 `@` 且不含空白
- 口令：至少 8 字符（完整口径见 [04-auth.md](./04-auth.md) §9.1：非空 / 8..72 **字节**）

⚠️ `admin_password` **接受四种形态**（服务端 `setupRequest.passwordSource` 逐一识别）：

| 形态 | 写法 |
|---|---|
| ① 明文口令 | `"admin_password": "••••••••"` |
| ② 信封对象 | `"admin_password": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }` |
| ③ 顶层 `envelope` | `"envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }` |
| ④ 顶层平铺信封 | `"kid": "…", "epk": "…", "nonce": "…", "ct": "…"` |

⚠️ **认得多种写法 ≠ 都放行**：放行哪一种由**口令传输模式闸门**
（`password_transport.mode`，见 [04-auth.md](./04-auth.md) §5.5）决定：

| mode | 放行 |
|---|---|
| `plaintext` | 只放行明文（①），收到信封 → 400 `password_cipher_rejected` |
| `required` | 只放行信封（②③④），收到明文 → 400 `password_plaintext_rejected` |

⚠️ 形态①与②③④互斥，不要同时给。服务端识别优先级是
**顶层 `envelope` → 顶层平铺 `kid/epk/nonce/ct` → `admin_password`**：
`admin_password` 放字符串是明文形态，放对象是信封形态。
mode=required 时把明文放进 `admin_password` → 400 `password_plaintext_rejected`；
mode=plaintext 时给 ②③④ → 400 `password_cipher_rejected`。

**当前前端按 `password_transport.mode` 分叉**（见 `apps/web/src/views/SetupView.vue`）：
向导页先 `GET /api/v1/auth/pubkey` 拿公钥与模式——`mode=plaintext` 发明文（形态①），
其余发明封（形态②）。⚠️ 恒发明封会让 `plaintext` 模式的实例**永远初始化不了**
（服务端同一个闸门收到信封 → 400 `password_cipher_rejected`）。

## 6. 连通性测试

每步都有独立的测试端点，**先测通再提交**：

| 端点 | 测什么 | 失败处理 |
|---|---|---|
| `/setup/test/database` | 建连接 + 跑迁移（临时库） | **硬失败**——数据库连不上，初始化必然失败 |
| `/setup/test/cache` | Redis `PING` | **硬失败**——选了 redis 却连不上，重启后实例直接起不来。宁可现在失败，也不要留一个起不来的实例 |
| `/setup/test/storage` | local 建目录可写 / db 建表 / s3 写一个临时对象 → 读回 → 删掉 | **软失败**——给警告 + 允许继续。setup 所在的管理网可能访问不到对象存储，而运行期网络是通的 |
| `/setup/test/ldap` | 用测试账号 + 口令跑一次登录（bind + 读目录属性，与登录同一条路径） | **硬失败**——测不过去等于交付一个谁也登不上的实例 |
| `/setup/test/mail` | 用表单里的 SMTP 参数真实发一封测试邮件到 `recipient` | **硬失败**——发不出信等于登录的邮件验证码也发不出去 |

⚠️ `/setup/test/ldap` 的请求体带**测试专用**的 `test_username` + 口令（信封或明文），
这两个字段**只用于该端点**，不落库、不进配置。`/setup/test/mail` 同理带测试专用的
`recipient`，不落库、不进配置。

⚠️ 五个测试端点与提交端点收**同一种**凭据形态：明文字段或信封字段二选一，
由 `password_transport.mode` 闸门决定（§5.1.1）。绑定标识也一致——
测试端点算错绑定标识，同样表现为「口令信封无效」。

⚠️ **请求体的段字段位置不一样**：`POST /setup` 里四段**各包一层对象**
（`"database": {…}` / `"cache": {…}` / `"storage": {…}` / `"ldap": {…}`）；
四个**测试端点**里段字段**平铺在请求体顶层**（`"driver": …, "host": …` 直接铺开，
段内的 `local` / `redis` / `s3` 子对象仍保留嵌套）。两边形状不一样，别照抄。

### 6.1 存储测试的返回

```jsonc
{
  "ok": true,
  "detail": "对象存储可用",
  "latency_ms": 42,
  "warnings": ["endpoint 使用 http://，凭据以明文传输"]
}
```

`ok=false` = 后端不可用，真实原因写进 `warnings`；`warnings` 非空 = 能连上但有风险，不阻断。
⚠️ 存储探测是**软失败**：连不上回 `200` + `ok=false` + `warnings`，**不阻断向导**，
也**从不**回 `setup_probe_failed`（那个码只属于数据库 / 缓存探测）。只有参数不合法
（驱动非法、S3 凭据只给一半）才回 `400 invalid_request`。

### 6.2 硬失败端点的失败分类

`/setup/test/database` 与 `/setup/test/cache` 的失败分两类，对外 `error.code` **不同**：

| 失败 | `error.code` | 状态码 |
|---|---|---|
| 参数不合法（驱动非法、没填 `cache.redis.db`、地址为空） | `invalid_request` | 400 |
| 连不上目标（拨号失败 / 认证失败 / 超时） | `setup_probe_failed` | 400 |
| 内部故障（请求被取消、依赖出错） | `internal_error` | 500 |

⚠️ `setup_probe_failed` 的 `error.message` 带**真实原因**（如 `ping Redis 10.0.0.1:6379: dial tcp ...: connection refused`）。
前端按 code 翻语言包（见 [07-api.md](./07-api.md) §1），因此 `setup_probe_failed` 必须把 `error.message` 一并显示——
否则「Redis 连不上」会在界面上显示成「请求参数不合法」，真实原因被语言包覆盖掉。

`/setup/test/ldap` 的失败按**原因**分四类，各回各的 `error.code`（状态码都是 400）：

| 失败 | `error.code` |
|---|---|
| 账号或口令不正确 | `setup_ldap_credential_invalid` |
| 目录不可达 | `setup_ldap_unreachable` |
| 配置不合法（`user_segment` 的占位符不对） | `setup_ldap_config_invalid` |
| 其余 LDAP 失败 | `setup_ldap_failed` |

⚠️ **参数不合法**（`url` 为空、`test_username` 为空、测试口令为空）在进服务层之前就回
400 `invalid_request`——不是 `setup_ldap_failed`：「你少填了」与「LDAP 探测失败」是两件事。

⚠️ 这四类**不显示** `error.message`：前端按 code 翻语言包即可，
后端的中文诊断只进日志（英文界面下直接显示就是露中文）。
不属于这四类的 LDAP 错误回 `setup_ldap_failed`——**不是** `setup_probe_failed`：
后者是数据库 / 缓存探测的契约（要连同真实原因一起显示），LDAP 的后端 message 是中文诊断。

`/setup/test/mail` 的失败分类与凭据工具的邮件测试一致（状态码 400），
`details` 里带具体原因：

| 失败 | `error.code` |
|---|---|
| 参数不合法（缺 `recipient`、端口非法、主机/发件人为空） | `invalid_request` |
| 连不上 SMTP 服务器 | `mail_unreachable` |
| SMTP 认证没过 | `mail_auth_failed` |
| 连上了也认证过了，但这封信发不出去 | `mail_send_failed` |

## 7. 提交：`POST /setup`

⚠️ 凭据字段收**信封或明文**，二选一，由 `password_transport.mode` 闸门决定；
字段名与绑定标识见 §5.1.1 / §5.2 / §5.3 / §5.5（数据库 `password` / `password_envelope`、
Redis `redis.password` / `redis.password_envelope`、S3 `s3.access_key` / `s3.access_key_envelope`
与 `s3.secret_key` / `s3.secret_key_envelope`、邮件 `mail.smtp_password` / `mail.smtp_password_envelope`）。
⚠️ 提交端点**忽略** LDAP 段的 `test_username` / `password` / `envelope`——
它们只属于 `/setup/test/ldap`。邮件服务关着时不提交 `mail` 段（保留已有配置）。

执行顺序**固定**：

```
1. 校验引导令牌（首次=校验格式并落库；重跑=必须匹配）
1.5 派生配置凭据密钥 → 写 secrets.key → 装进设置管理器
2. 校验公共访问 URL（core.public_url）
3. 校验管理员凭据
4. 合成配置（被 env 钉死的项一律不改；`mail` 段为 nil 时保留原值）
5. 校验合成后的配置（LDAP 段、redis 段、mail 段）
6. 换库（如向导里选了不同的库）—— 迁移在替换之前
7. 写 application.yaml（凭据字段写成 enc:v1: 密文）
8. 切换缓存后端（热切换，不等重启）
9. 同一事务里：建管理员 + 写初始化标记 + 存引导令牌摘要 + 写存储配置（凭据加密）
10. 重建设置快照
```

### 7.1 换库必须先于建管理员

⚠️ **先切库再建管理员**：管理员、初始化标记、引导令牌摘要都要落在新库里。
反过来会留下「标记在旧库、业务在新库」的分裂状态——新库里没有 `system.initialized`，
实例会变回未初始化、`/setup` 重新开放。

切库失败 → 旧连接原封不动，初始化中止（不会留下半切换的状态）。

### 7.2 事务边界

第 9 步的四件事（管理员、初始化标记、引导令牌摘要、存储配置）必须落在**同一个事务**里：
要么都成功，要么都不存在（半截状态会让后续 reset 校验对不上）。

### 7.3 提交后

第 10 步「重建设置快照」的错误**必须报出来**，不能吞掉：数据库事务**已经提交**
（管理员已建、初始化标记已写），但运行期配置还停在旧值上——实例处在
「数据库已初始化、内存配置是旧的」的分裂状态。这时候回一句「初始化完成」是假成功。

这种情况返回 `ErrSetupConfigReloadFailed`，提示「要重启实例才能让新配置生效」。

## 8. 被 env 钉死的项

env 优先级最高（env > 表 > 文件 > 默认值），向导改了也是白改——运行期短暂按向导的值走，
重启后 env 又盖回去，出现「初始化后关、重启后开」的翻转。

所以：

- `GET /setup/status` 的 `env_pinned` 列出被钉死的项（键 + 环境变量名）
- 向导把这些字段显示成**只读**，并**预填生效值**
- 提交时被钉死的项**不改配置、也不报错**

⚠️ 只在**真的被盖掉**时才记进响应的 `ignored_env_pinned`：
向导里被 env 钉死的项是只读的（前端预填生效值并禁用输入框），用户根本没机会改它——
把它报成「值被忽略」是在说一件没发生过的事。

判断「真的被盖掉」的条件：向导填了、且填的和**生效值不同**。

## 9. `setup reset`

重新初始化的入口：

1. 清掉 `system.initialized` 标记
2. 删掉初始化的管理员账号
3. 保留引导令牌摘要（所以重跑时必须匹配同一个令牌）
4. **不清业务数据**——files / user_tokens 留着

⚠️ 重跑必须用**同一个令牌**：令牌变了，派生出的配置密钥就变了，
已写出的密文（配置文件与表里的凭据）会全部解不开。

## 10. 启动与自动分流

⚠️ **启动接口只有 `-version`**：不带参数执行 `lc-base` 启动 HTTP 服务，`lc-base -version` 输出构建时
注入的版本号和构建时间；其它参数一律报错并以非零状态退出，不提供子命令或其他开关。
**未初始化的实例照样起服务**——界面自动进入 setup 阶段
（`/setup/*` 端点在初始化前就是活的，`/api/v1/*` 回 `409 setup_required`）。
不许在启动时因为「还没初始化」就拒绝拉起——那样就没人能打开向导了。
⚠️ **浏览器打开站点根路径时自动分流**：前端路由守卫先读 `GET /setup/status`，
没初始化 → 跳 `/setup` 向导，已初始化 → 进登录页。
所以**不需要用户记住 `/setup` 这个路径**——启动后打开根地址就行。

⚠️ **初始化只有网页向导这一条路**：CLI 不提供交互式初始化，
用户 / 角色 / 存储 / 设置的管理动作也全部走界面
（[07-api.md](./07-api.md) §4–§8）。CLI 再开一套同样的操作，只有两套口径漂移的份。

⚠️ **向导各段可以整段不提交**：请求里没带数据库 / 缓存 / 存储 / LDAP 某一段时，
对应的输入字段是 `nil`——「没问」与「显式关掉」必须分得开，
否则跑一次向导就把 LDAP 悄悄关了。
