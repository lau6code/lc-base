# 07 · HTTP API

本文是端点契约的**唯一清单**：路径、权限、请求/响应形状、错误码。
规则与理由在各自的主题文档里（认证 [04-auth.md](./04-auth.md)、存储 [05-storage.md](./05-storage.md)、
设置 [06-settings.md](./06-settings.md)、运维 [08-ops.md](./08-ops.md)），这里只链接不展开。

| 主题 | 节 |
|---|---|
| 通用约定、状态码、鉴权失败口径 | §1 |
| 健康检查 | §2 |
| 初始化向导（`/setup`） | §3 |
| 认证：公钥 / 登录 / 登出 / 改密 / 令牌 / 头像 / 二次认证 | §4 |
| 用户管理、角色 | §5、§6 |
| 设置与站点图标 | §7 |
| 文件 | §8 |
| 存储迁移 | §9 |
| 备份配置调整与数据迁移 | §10 |
| 系统运维（指标 / 日志 / 重启） | §11 |
| 中间件链 | §12 |
| 操作审计 | §13 |

## 1. 通用约定

- 前缀：`/api/v1`。setup 相关在 `/setup`（不带版本号——它是**初始化期**的接口）。
- 编码：`Content-Type: application/json; charset=utf-8`（文件上传是 `multipart/form-data`）。
- 错误响应统一形状：

```jsonc
{
  "error": {
    "code": "invalid_credentials",
    "message": "用户名或密码错误"
  }
}
```

`code` 是**机器可读**的稳定标识（前端据此分支，不解析 message）；
`message` 是**人类可读**的文案（后端给默认文案，前端可用 code 覆盖成语言包里的说法）。

- 认证：`Authorization: Bearer lc_xxx`（用户令牌）或会话 Cookie。
- 时间统一 unix **秒**（口令信封里的 `ts` 是毫秒，见 [04-auth.md](./04-auth.md)）。

⚠️ 各端点表格里的「权限」列只说**角色**（登录 / 管理员）。
用**令牌**鉴权时还要过**范围**这一关：只读令牌只能调用
[04-auth.md](./04-auth.md) §7.6 的白名单端点，其余一律 `403 token_readonly`。
会话 Cookie 不分范围。

### 1.1 状态码

| 码 | 含义 |
|---|---|
| `200` | 成功 |
| `201` | 创建成功 |
| `400` | 参数不合法 / 信封损坏 |
| `401` | 未登录 / 凭据无效 |
| `403` | 已登录但权限不足 |
| `404` | 资源不存在 |
| `409` | 冲突（已初始化、重复的用户名、LDAP 用户改本地口令） |
| `413` | 文件过大 |
| `500` | 服务端错误 |

⚠️ **鉴权失败不区分细节**：**同一类**失败里，「用户不存在」/「密码错误」/「账号已禁用」/
「令牌过期」对外是**同一个 401 + 同一句文案 + 同一个 code**。区分它们等于开放账号枚举接口。

具体分两组，**组内逐字一致**：

| 组 | 端点 | 401 的 `error.code` |
|---|---|---|
| 登录 | `POST /api/v1/auth/login` | `invalid_credentials`（锁定时是 `login_locked`，见下） |
| 受保护端点 | 其余需要登录的端点 | `unauthenticated` |

两组之间**不要求**一致 —— 登录端点的失败文案是「用户名或密码错误」，
受保护端点的失败文案是「请先登录」，两者说的是不同的事。

**登录锁定单独给一个码**：连续输错口令触发退避锁定后，登录端点回
`401` + `login_locked`（文案「登录锁定中，请稍后再试」）。说成「口令错误」
会让人以为是自己输错了，反复重试只会越锁越久。

这不构成账号枚举接口：失败计数按**账号**维度记，
**不存在的用户名同样累计并被锁**，所以达到阈值后存在的账号与不存在的账号行为一致。
（唯一例外是**被禁用**的账号：它不计入失败计数，因此永远不会被锁。
知道哪些用户名是禁用账号，不等于知道哪些用户名可用。）

## 2. 健康检查

| 端点 | 说明 |
|---|---|
| `GET /healthz` | 进程活着就返回 `200` |
| `GET /readyz` | 数据库可连 + 缓存可连才返回 `200`，否则 `503` |

## 3. Setup

见 [02-setup.md](./02-setup.md)。端点清单：

```
GET  /setup/status
POST /setup
POST /setup/test/database
POST /setup/test/cache
POST /setup/test/storage
POST /setup/test/ldap
POST /setup/test/mail
GET  /setup/database
GET  /setup/storage
GET  /setup/mail
```

### 3.1 `POST /setup`

请求体（顶层扁平字段 + **五段各包一层对象**）：

```jsonc
{
  "bootstrap_token": "…",
  "public_url": "https://example.com",
  "admin_username": "admin",
  "admin_display_name": "系统管理员",
  "admin_email": "admin@example.com",
  "admin_password": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },

  "database": {
    "driver": "mysql", "host": "…", "port": "3306",
    "username": "app", "name": "lc",
    "table_prefix": "",
    "password": "••••••••",                              // 明文形态
    "password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }  // 信封形态
  },
  "cache": {
    "driver": "redis",
    "redis": {
      "host": "…", "port": "6379", "db": 1,
      "password": "••••••••",
      "password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
    }
  },
  "storage": {
    "driver": "s3",
    "s3": {
      "endpoint": "…", "region": "us-east-1", "bucket": "…", "path_style": true,
      "access_key": "…", "secret_key": "…",
      "access_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
      "secret_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
    }
  },
  "ldap": { "enabled": true, "url": "ldap://host:389", "dc": "dc=example,dc=com" },
  "mail": {
    "smtp_host": "smtp.example.com", "smtp_port": "587",
    "smtp_username": "noreply@example.com",
    "smtp_password": "••••••••",
    "smtp_password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
    "smtp_security": "starttls", "from_address": "noreply@example.com"
  }
}
```

⚠️ `admin_password` **接受四种形态**：明文字符串、`admin_password` 里的信封对象、
顶层 `envelope` 对象、顶层平铺的 `kid`/`epk`/`nonce`/`ct`；放行哪一种由
`password_transport.mode` 闸门决定（见 [02-setup.md](./02-setup.md) §5.6）。

⚠️ **四段是包一层的对象**（`database` / `cache` / `storage` / `ldap` 各自一个对象）；
四个**测试端点**则是把段字段**平铺在请求体顶层**（见 §3.2–§3.4）。两边形状不一样，别照抄。

⚠️ 凭据字段收**明文或信封，二选一**：放行哪一种由 `password_transport.mode` 闸门决定
（`plaintext` 只收明文、`required` 只收信封）。
信封的**绑定标识**（信封明文里的 `username`）：

| 秘密 | 绑定标识 |
|---|---|
| `database.password` | `driver=sqlite` → 常量 `setup:database`；否则 trim 后的 `database.username` |
| `cache.redis.password` | 常量 `setup:cache.redis` |
| `storage.s3.access_key` | 常量 `setup:storage.s3.access_key` |
| `mail.smtp_password` | 常量 `setup:mail.smtp_password` |
| `storage.s3.secret_key` | **解开后的 access_key**（先解 access_key，再解 secret_key） |

⚠️ **请求里没有该字段** = 没填（保留当前值 / 走环境变量）；
给了空串 = 显式给了空口令。两者不是一回事。

⚠️ `ldap` 段里的 `test_username` / `password` / `envelope` 属于**测试端点**，
`POST /setup` **忽略**它们。

### 3.2 `POST /setup/test/{database,cache}`

请求体 = `bootstrap_token` + **平铺在顶层**的对应段字段
（段字段**不包一层**：`POST /setup` 里是 `"database": {…}`，这里是 `"driver": …, "host": …`；
`"cache"` 段的 `local` / `redis` 子对象仍保留自己的嵌套）。
凭据字段的两种形态与绑定标识和 `POST /setup` 相同。

失败时回 `400`：

| 失败 | `error.code` |
|---|---|
| 参数不合法（驱动非法、没填 `cache.redis.db`、地址为空） | `invalid_request` |
| 连不上目标（拨号失败 / 认证失败 / 超时） | `setup_probe_failed` |
| 内部故障（请求被取消、依赖出错） | `internal_error`（500） |

⚠️ `setup_probe_failed` 的 `error.message` 带**真实原因**，前端必须一并显示。

### 3.3 `POST /setup/test/storage`

请求体 = `bootstrap_token` + **平铺在顶层**的存储段字段
（`driver` / `local.root` / `s3.*`；`s3` 子对象仍保留嵌套）。

⚠️ **存储探测是软失败**：连不上**不回 `setup_probe_failed`**，而是回 `200` + `ok=false` +
`warnings`（原因写进 `warnings`），不阻断向导——setup 所在的管理网可能访问不到对象存储，
而运行期网络是通的。失败没有被吞掉，只是没把向导堵死。

只有**参数不合法**才回 `400 invalid_request`：驱动非法、或 S3 凭据只给一半
（只填 `secret_key` 没填 `access_key`，或反之）。

成功或软失败都回 `200`，响应体是 `StorageTestResult`：

```jsonc
{
  "ok": false,                                    // 后端是否可用
  "detail": "s3 后端不可用",                       // 一句话结论
  "latency_ms": 42,                               // 本次探测耗时（毫秒）
  "warnings": ["endpoint 使用 http://，凭据以明文传输"]  // 非空 = 有风险，不阻断
}
```

⚠️ `ok=false` 时 `warnings` 里有真实原因；`ok=true` 时 `warnings` 可能是空数组。

### 3.4 `POST /setup/test/ldap`

请求体 = `bootstrap_token` + **平铺在顶层**的 LDAP 段字段（`POST /setup` 里是 `"ldap": {…}`，
这里是 `enabled` / `url` / `dc` … 直接铺在顶层）+ **测试专用**字段：

```jsonc
{
  "bootstrap_token": "…",
  "enabled": true, "url": "ldap://host:389", "dc": "dc=example,dc=com",
  "user_segment": "uid={0},ou=people", "start_tls": false,
  "allow_create": true, "timeout_sec": 5,

  "test_username": "alice",   // 必填；trim 后也是口令的绑定标识
  "password": "••••••••",      // 明文形态
  "envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }  // 信封形态
}
```

⚠️ `test_username` / `password` / `envelope` **只用于该端点**：不落库、不进配置，
`POST /setup` 忽略它们。测试口令走与管理员口令**同一个闸门**（`password_transport.mode`），
绑定标识是 **trim 后的 `test_username`**。

失败时回 `400`，按原因分四类：

| 失败 | `error.code` |
|---|---|
| 账号或口令不正确 | `setup_ldap_credential_invalid` |
| 目录不可达 | `setup_ldap_unreachable` |
| 配置不合法（`user_segment` 的占位符不对） | `setup_ldap_config_invalid` |
| 其余 LDAP 失败 | `setup_ldap_failed` |

⚠️ 这四类**不显示** `error.message`（前端按 code 翻语言包；后端 message 是中文诊断）。
缺 `url`、缺 `test_username`、缺口令、或口令形态不合 mode → 400 `invalid_request`
（口令形态问题用 `password_*` 码）。


### 3.5 `POST /setup/test/mail`

请求体 = `bootstrap_token` + **平铺在顶层**的邮件段字段（`POST /setup` 里是 `"mail": {…}`）
+ **测试专用**的 `recipient`（必填，不落库、不进配置）。SMTP 口令走与其它凭据相同的闸门
（`password_transport.mode`），绑定标识是常量 `setup:mail.smtp_password`。

⚠️ 该端点真的发一封测试邮件；成功回 `200 {"ok": true, "detail": "测试邮件已发送"}`。
失败分类：参数不合法 `400 invalid_request`；连不上 `400 mail_unreachable`；
认证失败 `400 mail_auth_failed`；发不出去 `400 mail_send_failed`（`details` 带具体原因）。

`GET /setup/mail?bootstrap_token=…` 返回生效的邮件配置（`smtp_host` / `smtp_port` /
`smtp_username` / `smtp_security` / `from_address`，**不含口令**），用于向导预填。

## 4. 认证

### 4.1 `GET /api/v1/auth/pubkey`

**公开端点**（不挂 `requireSetupDone`——setup 阶段就要用它加密管理员口令）。

```jsonc
{
  "kid": "pk-9xK2mQ7vR3nT5wY",
  "alg": "X25519-HKDF-SHA256-AESGCM",
  "x25519_pub": "base64url 无填充",
  "mode": "required",         // password_transport.mode，见 04-auth.md §5.5
  "password_reset_available": true   // 邮件重置口令是否可用，见 §4.9
}
```

⚠️ `mode` 必须一起给：客户端只发加密信封（**不降级成明文**），
拿不到模式就无从判断「服务端收不收信封」，只会在 `plaintext` 模式下撞一个笼统的 `400`。
`mode=plaintext` 时客户端要**明确报错**并提示去设置页改模式，不许悄悄发明文。

### 4.2 `POST /api/v1/auth/login`

```jsonc
// 加密信封（preferred）
{
  "username": "alice",       // 参与 HKDF 派生，必须与信封明文里的一致
  "envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
}

// 明文（仅 password_transport.mode=plaintext）
{ "username": "alice", "password": "…" }
```

响应 `200`：

```jsonc
{
  "user": {
    "id": 1,
    "username": "alice",
    "display_name": "Alice",
    "email": "alice@example.com",
    "source": "local",
    "disabled": false,
    "roles": ["admin"],
    "avatar_file_id": null,
    "twofa_policy": "",
    "mfa_bound_at": null,
    "created_at": 1795835000,
    "updated_at": 1795835000,
    "created_by": 1,
    "created_by_name": "admin",
    "updated_by": 1,
    "updated_by_name": "admin"
  }
}
```

⚠️ **用户 / 角色 / 令牌 / 文件**这四类资源的响应都带四个操作者字段：
`created_by` / `updated_by` 是**操作者 user_id**（可空，无操作者时为 `null`），
`created_by_name` / `updated_by_name` 是仓储层 JOIN `users` 带出的用户名（操作者被删后为空串）。
**设置项视图是例外**——它只带 `updated_at` / `updated_by` / `updated_by_name`，
不带 `created_*`（见 §7 与 [06-settings.md](./06-settings.md) §3.1）。

会话 Cookie 由响应头 `Set-Cookie` 带上；登录后任意请求的 JWT 剩余有效期低于 `core.jwt_renew_threshold_seconds` 时，响应也会用 `Set-Cookie` 写回续签后的新 token。

⚠️ `mode=required` 时只收信封；只收明文或信封格式不对都是 `400`。

### 4.3 `POST /api/v1/auth/logout`

`204`。清 Cookie + 删除缓存里该会话的 JWT 签名密钥（旧 token 立即失效）。

### 4.4 `GET /api/v1/auth/me`

返回当前用户（结构同 4.2 的 `user`）。

### 4.5 `POST /api/v1/auth/password`

**自助改密**。只需要登录，不需要管理员权限。

```jsonc
{
  "envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
}
```

信封明文里同时有 `password`（新口令）与 `old_password`（旧口令）。

| 情况 | 结果 |
|---|---|
| 旧口令不对 | `401` + `old_password_mismatch` |
| 账号是 LDAP | `409` + `password_not_local` |
| 新口令不合规 | `400`（合规口径见 [04-auth.md](./04-auth.md) §9.1） |
| 口令已改，但会话或令牌没能全部失效 | `500` + `password_changed_revoke_failed` |

改密成功后**吊销该用户的所有令牌**并清空该账号的登录失败计数（旧凭据不该在改密后继续可用，锁定也不该在改密后继续生效），
并从该用户的会话密钥包里删掉全部会话密钥（[04-auth.md](./04-auth.md) §6.5）。

⚠️ `password_changed_revoke_failed` 是新口令**已经生效**之后的失败：用户不该以为口令没改成功而去重试，
所以它必须与「改密失败」分开报。鉴权守卫放行时它同样适用于邮件重置口令（§4.9）。

### 4.6 用户令牌

| 端点 | 权限 | 说明 |
|---|---|---|
| `GET /api/v1/auth/tokens` | 登录（只读令牌可调） | 列自己的令牌 |
| `POST /api/v1/auth/tokens` | 登录 + 读写令牌 | 创建令牌 |
| `PATCH /api/v1/auth/tokens/{id}` | 登录 + 读写令牌 | 改失效时间（限本人） |
| `DELETE /api/v1/auth/tokens/{id}` | 登录 + 读写令牌 | 吊销（限本人） |

创建：

```jsonc
// 请求
{ "name": "ci-pipeline", "scope": "readwrite", "never_expires": true }
// 或
{ "name": "ci-pipeline", "scope": "readonly", "expires_at": 1795835000 }
// 或（失效策略都不给 → 走 core.user_token_ttl_seconds；scope 仍然必填）
{ "name": "ci-pipeline", "scope": "readonly" }
```

```jsonc
// 响应 201
{
  "token": "lc_9xK2mQ7vR3nT5wY…",   // ← 原始值，只此一次
  "item": {
    "id": 7,
    "name": "ci-pipeline",
    "token_prefix": "lc_9xK2m",
    "scope": "readonly",
    "created_at": 1795835000,
    "expires_at": null,       // null = 永久
    "last_used_at": null,
    "updated_at": 1795835000,
    "created_by": 1,
    "created_by_name": "admin",
    "updated_by": 1,
    "updated_by_name": "admin"
  }
}
```

⚠️ `never_expires` 与 `expires_at` 同时给 → `400`（矛盾请求）。
「永久」必须显式声明，不是默认值。

#### 令牌类型（`scope`）

`scope` 取 `readonly` | `readwrite`，**必填、没有默认值**，**建完不能改**。

| 情况 | 结果 |
|---|---|
| 不传 `scope`，或传的不是这两个值之一 | `400` + `invalid_token_scope` |
| 只读令牌调用白名单之外的端点 | `403` + `token_readonly` |

只读令牌能调用哪些端点、守卫怎么挂，见 [04-auth.md](./04-auth.md) §7.6。

⚠️ `PATCH /api/v1/auth/tokens/{id}` **只改失效时间**，不接受 `scope` ——
要换类型只能吊销重建。

### 4.7 头像

| 端点 | 权限 | 说明 |
|---|---|---|
| `POST /api/v1/auth/avatar` | 登录 | 上传并设置**自己**的头像（multipart，字段名 `file`） |
| `DELETE /api/v1/auth/avatar` | 登录 | 清空自己的头像（幂等，本来就没有时照样 `204`） |
| `GET /api/v1/users/{id}/avatar` | 登录 | 取某用户的头像内容（**内联**，给 `<img src>` 用） |

上传：

```
POST /api/v1/auth/avatar
Content-Type: multipart/form-data; boundary=…
--…
Content-Disposition: form-data; name="file"; filename="me.png"
Content-Type: image/png
…
```

响应 `200`：`{"user": {…}}`（结构同 4.4，`avatar_file_id` 已是新值）。

| 情况 | 结果 |
|---|---|
| 内容不是 PNG / JPEG / GIF / WebP | `400` + `avatar_invalid_type` |
| 超过 2 MiB（`service/file.MaxAvatarBytes`） | `413` + `avatar_too_large` |
| 该用户没有头像 | `GET` 回 `404` + `avatar_not_found` |

⚠️ **类型按内容嗅探判定**（`http.DetectContentType`），不采信 part 头里的 `Content-Type` 与文件名：
声明 `image/png` 而内容是 HTML 的文件会在别人的浏览器里当页面执行。

⚠️ **`GET …/avatar` 必须内联**（不带 `Content-Disposition: attachment`），
否则 `<img>` 拿到的是下载而不是图片；它回 `Cache-Control: no-store`，换头像后界面不会停在旧图。
头像字节走文件存储服务（[05-storage.md](./05-storage.md)），换头像时旧文件会被删掉。

### 4.8 登录二次认证

| 端点 | 权限 | 说明 |
|---|---|---|
| `POST /api/v1/auth/mfa/verify` | 公开 | 用验证码完成二次认证；通过后签发会话 |
| `GET /api/v1/auth/mfa/setup` | 公开 | 取绑定认证器要用的密钥与 `otpauth_uri`（`?token=` 是绑定令牌） |
| `POST /api/v1/auth/mfa/setup/confirm` | 公开 | 确认绑定（验通一次验证码） |
| `POST /api/v1/admin/mail/test` | 管理员 | 发一封测试邮件 |
| `GET /api/v1/admin/twofactor/impact` | 管理员 | 没有邮箱的用户数（切到邮件模式前看影响面） |

`POST /api/v1/auth/login` 的响应有两种形态（见 [04-auth.md](./04-auth.md) §5.2）：

```jsonc
// 登录成功
{ "user": { … } }

// 要过第二道门
{ "status": "mfa_required", "channel": "mfa", "challenge_token": "…" }
{ "status": "mfa_required", "channel": "email", "challenge_token": "…" }

// 还没绑定认证器
{ "status": "mfa_setup_required", "setup_token": "…" }
```

⚠️ 二次认证没过时**不签发会话 Cookie**。

`POST /api/v1/auth/mfa/verify`：

```jsonc
{ "challenge_token": "…", "code": "123456" }
```

通过 → `200 {user: {…}}` 并签发会话；不通过 → `400` + `twofa_invalid_code`。

`GET /api/v1/auth/mfa/setup?token=…` → `200 {"secret": "…", "otpauth_uri": "otpauth://totp/…"}`。

`POST /api/v1/auth/mfa/setup/confirm`：

```jsonc
{ "token": "…", "code": "123456" }
```

绑定通过后签发会话（`200 {user}`）。

`POST /api/v1/admin/mail/test`：

```jsonc
{ "to": "someone@example.com" }
```

`204`。`to` 留空时发给发件人自己；SMTP 不通 → `502` + `twofa_mail_failed`（details 里是具体原因）。

`GET /api/v1/admin/twofactor/impact` → `200 {"users_without_email": 3}`。

错误码：

| 码 | 状态码 | 含义 |
|---|---|---|
| `twofa_invalid_code` | 400 | 验证码不对 / 令牌无效或已过期 |
| `twofa_expired` | 400 | 验证码已作废（试错次数耗尽） |
| `twofa_email_missing` | 403 | 用户没有邮箱，无法用邮件二次认证 |
| `twofa_not_bound` | 409 | 用户没有绑定认证器，没什么可重置的 |
| `twofa_policy_invalid` | 400 | 二次认证策略的取值非法 |
| `twofa_policy_email_missing` | 400 | 强制邮件通道，但该用户没有邮箱 |
| `mail_test_recipient_required` | 400 | 测试邮件没给收件地址，系统也没配发件人地址 |
| `twofa_mail_failed` | 502 | 邮件发不出去（details 里是具体原因） |

### 4.9 邮件重置口令

规则与理由见 [09-password-reset.md](./09-password-reset.md)。两个端点公开（凭邮件验证码，没有登录身份），
但要求实例已初始化（`SetupDone`）。

| 端点 | 权限 | 说明 |
|---|---|---|
| `POST /api/v1/auth/password-reset/request` | 公开 | 给本地账号的邮箱发 6 位重置码 |
| `POST /api/v1/auth/password-reset/confirm` | 公开 | 校验重置码并设置新口令；成功后吊销该用户全部会话与令牌 |

`POST /api/v1/auth/password-reset/request`：

```jsonc
{ "username": "alice" }
```

响应 `200 {"sent": true}`：账号不存在、已禁用、是 LDAP、没有邮箱、处于 60 秒冷却期时**同样返回这个响应**，
不泄露账号是否存在或是否有邮箱。发不出邮件时 → `502` + `password_reset_mail_failed`，
且这个错误与账号无关：SMTP 配置不完整或服务器故障时，所有用户名都拿到同一个 502。

`POST /api/v1/auth/password-reset/confirm`：

```jsonc
{
  "username": "alice",
  "code": "123456",
  "envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
}
```

- `envelope` 规则同 §4.5：明文里是 `username` / `password` / `ts`（无 `old_password`）；
  `password_transport.mode=plaintext` 时可改为明文 `{ "username", "code", "password" }`。
  信封里的 `username` 必须与请求体的 `username` 一致。
- 响应 `200 {"revoked_tokens": N}`：**不签发会话**，用户回登录页用新口令登录。
- 成功后该账号的登录失败计数被清空（锁定期内也能完成重置，不会被原锁定挡住）。

错误码：

| 码 | 状态码 | 含义 |
|---|---|---|
| `password_reset_invalid` | 400 | 验证码不对，或该账号不可重置（不存在 / 已禁用 / LDAP / 无邮箱） |
| `password_reset_expired` | 400 | 验证码已过期、被新码覆盖，或试错次数耗尽 |
| `password_not_compliant` | 400 | 新口令不合规（同 §4.5，且不消耗验证码） |
| `password_reset_mail_failed` | 502 | 发不出重置邮件：SMTP 配置不完整、服务器故障或收件人被拒（仅请求端点；与账号无关） |

`GET /api/v1/auth/pubkey`（§4.1）的响应增加布尔字段 `password_reset_available`：
SMTP 主机、发件人地址、传输安全模式都有效（且认证账号配了口令）时为 `true`，前端据此决定是否显示「忘记口令？」入口。

## 5. 用户管理（管理员）

| 端点 | 权限 | 说明 |
|---|---|---|
| `GET /api/v1/users` | 管理员 | 用户列表（分页） |
| `POST /api/v1/users` | 管理员 | 创建用户 |
| `GET /api/v1/users/{id}` | 管理员 | 用户详情 |
| `PATCH /api/v1/users/{id}` | 管理员 | 改显示名 / 邮箱 / 禁用 / 角色 / 二次认证策略 |
| `DELETE /api/v1/users/{id}` | 管理员 | 删除用户 |
| `PUT /api/v1/users/{id}/password` | 管理员 | 重置口令（不验旧口令） |
| `POST /api/v1/users/{id}/mfa/reset` | 管理员 | 重置认证器绑定（同时吊销该用户的会话与令牌） |
| `POST /api/v1/users/{id}/login-failures/reset` | 管理员 | 重置登录失败计数 |
| `POST /api/v1/users/{id}/revoke-tokens` | 登录 | 吊销令牌（管理员可吊销任何人，用户可吊销自己） |

### 5.1 创建用户

```jsonc
{
  "username": "bob",
  "display_name": "Bob",
  "email": "bob@example.com",
  "password": "••••••••",     // 明文或信封，由 password_transport.mode 决定
  "roles": ["user"]
}
```

响应 `201`，返回用户对象（不含口令散列）。

⚠️ 用户名重复 → `409`。

### 5.2 重置口令

```
PUT /api/v1/users/{id}/password
{ "password": "••••••••" }
```

- 只支持**本地**账号。LDAP 账号 → `409` + `password_not_local`。
- 只支持**非管理员**账号。管理员账号的口令只能由它自己改——
  否则任何一个管理员都能改掉另一个管理员的口令，管理员之间就没有相互约束了。
- 重置后吊销该用户全部会话与令牌，并清空该账号的登录失败计数（锁定也不该在重置口令后继续生效）。

### 5.3 重置认证器绑定

```
POST /api/v1/users/{id}/mfa/reset
```

`204`。做三件事，在**同一个事务**里：判定有没有绑定 → 清掉 `mfa_secret` 与 `mfa_bound_at`
→ 吊销该用户的全部会话与令牌。

- ⚠️ **连会话一起吊销**：换了认证器却留着旧会话，等于门锁换了、钥匙还在别人手上。
- 之后该用户走 `mfa` 通道登录时会重新走绑定流程（`mfa_setup_required`）。
- 用户没绑定认证器 → `409` + `twofa_not_bound`（没什么可重置，不能静默成功）。

### 5.4 禁用与删除

- 禁用（`PATCH {"disabled": true}`）：立刻踢下线（删除会话纪元），令牌全部失效，但账号与历史保留。
- 删除：级联清理 `user_roles` / `user_tokens`；所有表上指向该用户的 `created_by` / `updated_by` 置 NULL，**行保留**（含 `files`）。
- **不能删除自己**，也不能删除**最后一个**启用的管理员——否则实例会失去管理员。
- **不能禁用或启用自己** → `400` + `cannot_change_own_status`：避免把自己锁在门外。

### 5.5 改用户

`PATCH /api/v1/users/{id}` 改显示名 / 邮箱 / 禁用 / 角色（`roles` 传了才覆盖，不传不动）
/ 二次认证策略（`twofa_policy` 传了才覆盖，不传不动）。

- **不能调整自己的角色** → `400` + `cannot_change_own_roles`：给自己加 `admin` 等于自己给自己提权，
  给自己摘角色可能把自己锁在门外。显示名 / 邮箱仍可照常改；**不能禁用或启用自己** →
  `400` + `cannot_change_own_status`。
- 摘掉**最后一个**启用管理员的 `admin` 角色 → `409` + `last_admin`。
- `twofa_policy` 取值 `""` / `"mfa"` / `"email"` / `"disabled"`，语义见
  [04-auth.md](./04-auth.md) §5.1：用户不能自己改二次认证，这一层是管理员对单个用户的强制要求。
  - 非法取值 → `400` + `twofa_policy_invalid`。
  - 强制 `email` 但该用户没有邮箱 → `400` + `twofa_policy_email_missing`；
    已强制 `email` 的用户也不许清空邮箱（否则账号被锁在门外）。

### 5.6 重置登录失败与锁定状态

```
POST /api/v1/users/{id}/login-failures/reset
```

`204`。清除该用户的连续登录失败计数——被锁用户由管理员重置后可以立刻重新登录。

- 失败计数按**账号**维度记在缓存里；`GET /api/v1/users` 的每一项带
  `login_locked_until`（unix 秒；0 = 未锁定），管理员据此看到谁正处于锁定期。
- 用户不存在 → `404` + `user_not_found`。
- **不能重置自己的登录失败计数** → `400` + `cannot_reset_own_login_failures`。

## 6. 角色

| 端点 | 权限 | 说明 |
|---|---|---|
| `GET /api/v1/roles` | **管理员** | 角色列表（只读） |
| `GET /api/v1/roles/{key}` | **管理员** | 角色详情 + 关联用户数 |

⚠️ 角色**只读**——内置角色由迁移种子写入，基座不提供角色增删改接口。
上层项目需要自定义角色时在自己的项目里扩展（基座的 `roles` 表结构支持）。

角色对象除 `id` / `key` / `name` / `description` / `builtin` / `created_at` / `updated_at` 外，
还带 `user_count`（关联用户数，列表与详情都填）以及四个操作者字段
`created_by` / `created_by_name` / `updated_by` / `updated_by_name`。
基座没有角色写端点，所以角色的 `created_by` / `updated_by` **恒为 `null`**、名字为空串。

## 7. 设置

见 [06-settings.md](./06-settings.md)。

每个设置项视图带 `updated_at` / `updated_by` / `updated_by_name`（不带 `created_*`）：
`updated_by` 是操作者 **user_id**，用户名在 `updated_by_name`。
⚠️ 这三个字段在 `SettingView` 上都是 `omitempty`——**无操作者 / 表里没有该键的落库行时，
字段整个不出现**（不是 `null`、也不是空串）。

```
GET   /api/v1/settings
GET   /api/v1/settings/{key}
PATCH /api/v1/settings
POST  /api/v1/settings/{key}/reset
POST  /api/v1/config/export
GET   /api/v1/config/backups
POST  /api/v1/config/rollback
```

`POST /api/v1/config/rollback` 的请求体是 `{"path": "<备份文件绝对路径>"}`，
成功回 `200 {"rolled_back": true, "restarting": true}`：回滚会清掉设置表里
`database.*` / `cache.*` / `storage.*` / `mail.*` / `ldap.*` 的行（让配置文件值生效）并重启实例，
`restarting` 恒为 `true`——客户端要等实例重新可用（`GET /readyz`：数据库与缓存都可连）再拉数据。

备份路径由客户端提供：路径越界、文件名不合规、内容读不回来或配置不自洽一律
`400 invalid_request`（`message` 里给具体原因）。写盘失败、缓存后端切换失败是服务端故障 `500`；
服务端没有接线重启能力时同样回 `500` 且**不改写配置**——改完却没人重启等于假回滚。

### 7.1 站点图标

站点图标（浏览器标签页 / 书签的图标）**不是设置项**：它是二进制资源，没有
「默认值 / 环境变量 / 生效级别」那套语义，因此不进 `system_settings` 表，
也不在设置项清单里（见 [06-settings.md](./06-settings.md) §2.4）。

| 端点 | 权限 | 说明 |
|---|---|---|
| `GET /site-icon` | **公开** | 当前生效的图标字节（未登录也能取） |
| `GET /favicon.svg` | **公开** | 同上，浏览器自己猜的路径 |
| `GET /favicon.ico` | **公开** | 同上 |
| `GET /api/v1/site/icon` | 登录 | 自定义图标的状态（设置页用） |
| `POST /api/v1/site/icon` | 管理员 | 上传并替换图标（multipart，字段名 `file`） |
| `DELETE /api/v1/site/icon` | 管理员 | 删掉自定义图标，回到内置默认图标 |

`GET /api/v1/site/icon` 的响应：

```jsonc
// 还没上传过（用的是内置默认图标）
{ "custom": false }

// 有自定义图标
{
  "custom": true,
  "content_type": "image/png",
  "size_bytes": 12345,
  "checksum_sha256": "…",
  "updated_at": 1767225600
}
```

`POST` 的响应与上面「有自定义图标」的形状相同（多一个 `custom: true`）。

| 情况 | 结果 |
|---|---|
| 内容不是 PNG / ICO / JPEG / GIF / WebP / SVG | `400` + `site_icon_invalid_type` |
| 超过 256 KiB（`service/file.MaxSiteIconBytes`） | `413` + `site_icon_too_large` |
| 删除时本来就没有自定义图标 | `204`（幂等） |

⚠️ **三个公开路径指向同一个来源**：`/site-icon` / `/favicon.svg` / `/favicon.ico`
少挂一个，就出现「在设置页换了图标，某个浏览器标签还是旧的」。
`/site-icon` 是 `index.html` 里 `<link rel="icon">` 指向的那个。

⚠️ **没有自定义图标时公开端点回内置默认图标**（前端产物里的 `favicon.svg`），**不是 404**：
图标 404 会让浏览器去猜别的路径，行为不可控。前端产物没构建（只有 placeholder）时回 404。

⚠️ **类型按内容嗅探判定**，不采信 part 头里的 `Content-Type` 与文件名：
声明 `image/png` 而内容是 HTML 的文件会在别人的浏览器里当页面执行。
SVG 单独判定（`http.DetectContentType` 认不出 SVG），且响应带
`Content-Security-Policy: sandbox; default-src 'none'`——直接打开图标 URL 时
脚本跑不起来，标签页里当图标渲染不受影响。

⚠️ **缓存策略是 `Cache-Control: no-cache` + ETag**：图标会被换，
长缓存 = 用户看到的还是旧图标；`no-cache` 仍会做条件请求，没变回 304。
`index.html` 里 `<link rel="icon" href="/site-icon?v=<checksum>">` 的
`?v=` 摘要用于绕开浏览器对图标的顽固缓存。

⚠️ **上传端点要管理员 + 读写令牌**：只读令牌改不了站点外观。

⚠️ **字节走文件存储服务**：图标与头像、普通文件同路——存在 `files` 表里，
字节在 `storage.driver` 指的那个后端（local / db / s3）。
`site_icon` 表只存 `file_id` 引用，所以图标能被存储迁移带着一起搬。
换图标时旧的文件会被删掉（不留一堆没人用的图标在文件列表里）。

⚠️ **图标文件被删 = 退回默认图标**：管理员在文件页删掉那个文件时，
`site_icon` 的引用自动断开（`ON DELETE CASCADE`），站点回到内置默认图标。

## 8. 文件

见 [05-storage.md](./05-storage.md)。

⚠️ **文件是管理员的功能**：下列端点一律要 `admin` 角色，普通用户 403。

```
POST   /api/v1/files                 上传
GET    /api/v1/files                 列表
GET    /api/v1/files/{id}            元信息
GET    /api/v1/files/{id}/content    下载
DELETE /api/v1/files/{id}            删除
```

### 8.1 列表响应

```jsonc
{
  "items": [
    { "id": 12, "filename": "report.pdf", "content_type": "application/pdf",
      "size_bytes": 204800, "checksum_sha256": "9f86d0…",
      "backend": "local",
      "created_at": 1795835000, "updated_at": 1795835000,
      "created_by": 1, "created_by_name": "admin",
      "updated_by": 1, "updated_by_name": "admin" }
  ],
  "total": 42,
  "page": 1,
  "page_size": 20
}
```

⚠️ **分页参数有上限**：`page >= 1`、`1 <= page_size <= 200`。
超出上限**报错**，不静默截断——请求 1000 条却只给 200 条，
调用方按 `total` 翻页会算错页码，没人知道发生过。

### 8.2 上传

⚠️ **同一份内容只落一份字节**：后端按内容摘要（sha256）判重，
同样的内容再传一次不会重复占存储，但**每次上传都建自己的文件行**——
文件名、属主、列表条目各自独立，删一行不影响别的行。

⚠️ **删一行不等于删字节**：只有没有别的文件行再引用这份字节时才会真删掉它，
字节还在就留着。

## 9. 存储管理（管理员）

```
POST /api/v1/admin/storage/migrate          迁移到新后端（两阶段）
POST /api/v1/admin/storage/test-target      测试目标后端连通性（目前只有 s3）
POST /api/v1/admin/storage/purge-orphans    清理旧后端里的孤儿对象
GET  /api/v1/admin/storage/status           当前后端、local 根目录与文件数统计
```

`migrate` 的请求与响应：

```jsonc
// 请求
{
  "target_driver": "s3",
  "s3": {
    "endpoint": "…", "bucket": "…", "path_style": true,
    "access_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
    "secret_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
  }
}

// 响应 200
{
  "target_driver": "s3",
  "migrated": 42,
  "failed": 0,
  "bytes": 10485760,
  "switched": true
}
```

S3 两把钥匙必须放加密信封（绑定标识 `storage-migrate:storage.s3.access_key` /
`storage-migrate:storage.s3.secret_key`，见 [05-storage.md](./05-storage.md) §5.2）；
明文 `access_key` / `secret_key` 或只给一个信封都回 `400 invalid_request`。

`test-target` 的请求与 `migrate` 的 `s3` 段同形，通过回 `200 {"ok": true}`；
失败回 `400`，错误码 `storage_s3_unreachable` / `storage_s3_auth_failed` / `invalid_request`。
界面据此提示「先测连接，通过后才能迁移」——这是界面上的放行条件，
后端 `migrate` 不校验测试结果：目标连不上时迁移同样会失败并给出原因。

迁移切换完成后会把当前生效配置同步写回 `application.yaml`（凭据密文落盘，写前备份）。
失败时 `500` + `error.code = "storage_migrate_failed"` + `error.message` 里带**第一个失败的文件 id 与原因**。
迁移失败后 `files` 表与 `storage.driver` **完全不动**。

## 10. 备份配置调整（管理员）

外部系统的凭据换了（数据库 / Redis / S3 / 邮件）时，运维要改这些服务的
**连接参数**，可能连口令、密钥一起换。每个服务一整组参数、一次提交。

⚠️ **只改备份配置，不改生效配置**：
直接改正在使用的配置，口令写错的后果是服务下次启动就起不来
（密文解不开）或连不上后端——那是要停机才能挽回的。
所以本节端点写的是**备份配置**（`application.yaml.bak.<时间戳>`）：
改完那份备份，生效配置一个字节都没动；要切换，由管理员在系统运维页
执行「回滚」把它换成生效配置。

⚠️ **新口令走加密信封，不走明文**：
新口令用服务端公钥加密（X25519 + HKDF-SHA256 + AES-256-GCM，
与登录口令同一套协议，见 [04-auth.md](./04-auth.md) §5.1），
请求里只有信封。**明文不经过网络**，也不进服务端日志。

```
GET  /api/v1/admin/credentials/targets              列出可改写的目标
GET  /api/v1/admin/credentials/sections             读出备份配置里五段的当前值（口令不回显）
POST /api/v1/admin/credentials/database-into-backup 把数据库这一段写进指定的备份配置
POST /api/v1/admin/credentials/cache-into-backup    把缓存这一段写进指定的备份配置
POST /api/v1/admin/credentials/storage-into-backup  把存储这一段写进指定的备份配置
POST /api/v1/admin/credentials/mail-into-backup     把邮件这一段写进指定的备份配置
POST /api/v1/admin/credentials/ldap-into-backup     把 LDAP 这一段写进指定的备份配置
POST /api/v1/admin/credentials/test/database        按候选参数实测数据库连通性（不写回备份）
POST /api/v1/admin/credentials/test/cache           按候选参数实测缓存连通性（不写回备份）
POST /api/v1/admin/credentials/test/storage         按候选参数实测存储连通性（不写回备份）
POST /api/v1/admin/credentials/test/mail            按候选参数实测邮件投递（真的发一封测试邮件，不写回备份）
POST /api/v1/admin/credentials/test/ldap            用测试账号按候选参数跑一次 LDAP 认证（不写回备份）
POST /api/v1/admin/credentials/migrate-data/database 把当前实例的数据整库复制到备份配置指向的数据库
POST /api/v1/admin/credentials/migrate-data/storage  把文件对象复制一份到备份配置指向的存储
```

⚠️ **五段就是初始化向导的五段**（数据库 / 缓存 / 存储 / LDAP / 邮件）：
请求体的字段与类型和向导的同一段**逐字一致**（`database` / `cache` / `storage` /
`ldap` / `mail` 五个嵌套段），前端两个页面共用同一套段表单。
两处各写一套字段，迟早漂移成"向导能填、备份配置页填不了"。

测试连接端点的请求体与对应 `*-into-backup` 端点完全相同：`backup_path` 提供
「留空字段沿用现值」的那组现值，新填的参数与该现值合成后**只探测、不写回备份**。
成功回 `200 {"ok": true}`；失败的状态码与 `error.code` 与对应写入端点的失败表一致。

`targets` 的响应（五段服务配置）：

```jsonc
{
  "targets": [
    { "kind": "database", "field": "database", "bind_label": "credential:database" },
    { "kind": "cache", "field": "cache", "bind_label": "credential:cache" },
    { "kind": "storage", "field": "storage", "bind_label": "credential:storage" },
    { "kind": "mail", "field": "mail", "bind_label": "credential:mail" },
    { "kind": "ldap", "field": "ldap", "bind_label": "credential:ldap" }
  ]
}
```

`sections` 的响应是备份配置里五段的当前值，供表单预填；
**口令不回显**，只给 `password_set` / `access_key_set` / `secret_key_set` 这类存在性标记
（留空提交 = 沿用备份里的现口令）。

- `kind` 区分目标类型；`field` 是配置文件里的 YAML 路径。
- `bind_label` 是这个目标的**信封绑定标识**（信封的 username）：
  客户端用它派生信封密钥，服务端用同一个标识派生——标识算错就解不开。
  前缀 `credential:` 与 setup 的绑定标识（`setup:…`）分开：
  同一把密钥下标识不同 → 信封不能跨用途复用。

⚠️ **没有「单独换一个凭据字段」的端点**：
换 Redis 口令、S3 两把钥匙、SMTP 口令、数据库口令，都走各自的那一段——
只填凭据、其余字段留空（留空 = 沿用备份里的现值）即可，
照样是整组提交、一起探测、一起写入。
单独换字段这条路会死在「用旧口令探测新地址」上。

⚠️ **设置表（`system_settings`）里的密文项不在这里**：
表里的值优先级高于配置文件（env > 表 > 文件），改设置页立刻生效，
没有「先改备份、再回滚切换」这一层保险；反过来，回滚会清掉这些表行（§10.6），
届时生效的是备份里的密文。
要改表里的值，用设置页（`PATCH /api/v1/settings`）。

这些端点共有的规则：

- `backup_path` 必须是**本配置文件的备份**：同目录、文件名形如
  `<配置名>.bak.<时间戳>`、文件确实存在。不满足 → `400 invalid_request`。
  生效配置文件本身不是备份，**改不了**。
- 服务端用**自己算的**绑定标识解密（由目标决定），不用信封里带的：
  标识错 → 派生出的密钥不同 → 解不开。
- 备份文件会被**整个重写**：读回来 → 改掉这一组字段 → 重新序列化写回。
  其余字段的值不变；凭据字段换成新密文（nonce 不同，明文相同）。
- 密文与字段位置绑定（AAD `yaml:<yaml 路径>`）：贴到别的字段上必然解密失败。
- 信封解不开时对外一律笼统的 `400 password_envelope_invalid`：
  不区分「信封坏了」与「密钥不对」——那等于给攻击者一个 oracle。原因只进日志。

### 10.1 数据库连接参数（`database-into-backup`）

数据库用户迁移时，**用户名常常也换**。`database.username` / `database.host` /
`database.port` / `database.name` / `database.schema` / `database.ssl_mode`
是配置里的**明文**连接参数；`database.password` 是密文凭据。
两者都由本端点一起改（口令信封可选）。

⚠️ **整组提交，不能逐字段写**：
改用户名时用**旧口令**探测必然失败（用户名变了、口令还是旧的），
逐字段写会死锁在这一步。所以数据库凭据是**一组**参数：
一次提交、一起探测、一起写入。

⚠️ **写之前先实测连通性**：探测不过就**不写**。
备份配置是等着被回滚生效的，写进去一份连不上的连接参数 = 留一份起不来的配置。

⚠️ **驱动与 `sqlite_path` 不在范围内**：换驱动是另一件事。
当前是 sqlite 时本端点回 `400 invalid_request`（sqlite 的库就是一个本地文件，
没有连接参数可改）。

```jsonc
// 请求
{
  "backup_path": "/data/config/application.yaml.bak.20261211120000",
  "host": "db.internal",
  "port": "3306",
  "username": "new_user",
  "name": "lc",
  "schema": "",
  "ssl_mode": "",
  "table_prefix": "",
  "password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
}

// 响应 200
{
  "backup": "/data/config/application.yaml.bak.20261211120000",
  "database": {
    "host": "db.internal", "port": "3306", "username": "new_user",
    "name": "lc", "schema": "", "ssl_mode": "", "table_prefix": ""
  }
}
```

- **留空的字段沿用备份里的现值**：只想换用户名时不必把主机、库名重抄一遍。
- `password_envelope` **可选**：不给 = 沿用现口令（换用户名的常见场景）。
  给了就用它解出新口令——明文同样不经过网络。
- 口令与其它连接参数一起写进备份：口令仍是 `enc:v1:` 密文落盘，
  用户名等连接参数是明文（它们不是秘密，见 [06-settings.md](./06-settings.md) §3.3）。
- 探测用**这组候选参数**建连 + ping，不跑迁移：这里只回答
  「连得上吗、认证过不过」。

失败：

| 情况 | 状态码 | `error.code` |
|---|---|---|
| 备份路径非法（不是备份 / 不存在 / 不在配置目录） | 400 | `invalid_request` |
| 连接参数不合法（主机或库名没填、口令没配用户名） | 400 | `invalid_request` |
| 当前驱动是 sqlite（没有连接参数可改） | 400 | `invalid_request` |
| 连不上数据库（地址不通 / 服务没起 / 超时） | 400 | `database_unreachable` |
| 连上了但认证没过（用户名或口令不对） | 400 | `database_auth_failed` |
| 信封解不开 | 400 | `password_envelope_invalid` / `password_replay` |
| 配置凭据密钥不可用 | 500 | `credential_key_unavailable` |
| 备份配置读不回来 | 500 | `credential_backup_unreadable` |

⚠️ **「连不上」与「认证过不了」必须分开**：
前者要查网络与服务，后者要找 DBA 要账号——合成一个码，
这两种事都会被说成「数据库不可用」。
驱动的原文放在 `error.details` 里，界面要把它显示出来：
运维要靠它判断到底是主机不通还是账号被拒。

### 10.2 Redis 连接参数（`redis-into-backup`）

Redis 用户迁移时，口令与地址常常一起换。它们是**一组**参数：
一次提交、一起探测、一起写入（逐字段写会死在「先换口令还是先换地址」上）。

⚠️ **写之前先实测连通性**（PING）：探测不过就**不写**。

```jsonc
// 请求
{
  "backup_path": "/data/config/application.yaml.bak.20261211120000",
  "host": "redis.internal",
  "port": "6379",
  "db": 3,
  "prefix": "lc:",
  "tls": false,
  "password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
}

// 响应 200
{
  "backup": "/data/config/application.yaml.bak.20261211120000",
  "redis": { "host": "redis.internal", "port": 6379, "db": 3, "prefix": "lc:", "tls": false },
  "warnings": []
}
```

- `db` / `prefix` / `tls` 用**指针语义**：没给 = 沿用现值。
  `db` 0 与 `tls` false 都是合法值，不能与「没给」混同。
- `password_envelope` 可选：不给 = 沿用现口令。
- ⚠️ 当前 `cache.driver` 不是 redis 时回 `400 invalid_request`
  （local 缓存没有连接参数可改）。

失败：

| 情况 | 状态码 | `error.code` |
|---|---|---|
| 备份路径非法 / 参数不合法 / 当前后端不是 redis | 400 | `invalid_request` |
| 连不上 Redis | 400 | `redis_unreachable` |
| Redis 认证没过 | 400 | `redis_auth_failed` |
| 信封解不开 | 400 | `password_envelope_invalid` / `password_replay` |
| 配置凭据密钥不可用 | 500 | `credential_key_unavailable` |
| 备份配置读不回来 | 500 | `credential_backup_unreadable` |

### 10.3 对象存储连接参数（`s3-into-backup`）

对象存储的端点、区域、桶名、寻址方式与两把钥匙都是**一组**参数。

⚠️ **两把钥匙必须成对**：`access_key` 与 `secret_key` 是同一个身份的两半，
只换一半必然认证失败。所以两个信封要么都给，要么都不给。

⚠️ **写之前先实测连通性**：写一个测试对象 → 读回 → 删掉。
只发个请求只能证明端点活着，证明不了这个身份能写这个桶。

```jsonc
// 请求
{
  "backup_path": "/data/config/application.yaml.bak.20261211120000",
  "endpoint": "https://minio.example.com",
  "region": "us-east-1",
  "bucket": "lc",
  "path_style": true,
  "access_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
  "secret_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
}

// 响应 200
{
  "backup": "/data/config/application.yaml.bak.20261211120000",
  "s3": { "endpoint": "https://minio.example.com", "region": "us-east-1", "bucket": "lc", "path_style": true },
  "warnings": []
}
```

- 两个信封的绑定标识都是 `credential:storage.s3`。
- ⚠️ 当前 `storage.driver` 不是 s3 时回 `400 invalid_request`
  （local 存储是一个本地目录，没有连接参数可改）。

失败：

| 情况 | 状态码 | `error.code` |
|---|---|---|
| 备份路径非法 / 参数不合法 / 当前后端不是 s3 / 两把钥匙只给一半 | 400 | `invalid_request` |
| 连不上对象存储 | 400 | `storage_s3_unreachable` |
| 对象存储认证没过 | 400 | `storage_s3_auth_failed` |
| 信封解不开 | 400 | `password_envelope_invalid` / `password_replay` |
| 配置凭据密钥不可用 | 500 | `credential_key_unavailable` |
| 备份配置读不回来 | 500 | `credential_backup_unreadable` |

### 10.4 邮件服务参数（`mail-into-backup`）

SMTP 主机、端口、账号、安全模式、发件人地址与口令是一组参数。

SMTP 光连上不代表能投递——认证、发件人、收件人、TLS 升级，
四步里任何一步不过，二次认证的验证码邮件都发不出去。所以请求里要带一个
**收件地址**，它只用于这一次探测，**不写进配置**。

- `mail-into-backup`（保存配置）：探测连接、TLS、认证、发件人与收件人，**不投递邮件**；
- `test/mail`（测试连接）：**真的发一封测试邮件**（收件人会收到信）。

```jsonc
// 请求
{
  "backup_path": "/data/config/application.yaml.bak.20261211120000",
  "smtp_host": "smtp.example.com",
  "smtp_port": "587",
  "smtp_username": "noreply@example.com",
  "smtp_security": "starttls",
  "from_address": "noreply@example.com",
  "recipient": "ops@example.com",
  "password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
}

// 响应 200
{
  "backup": "/data/config/application.yaml.bak.20261211120000",
  "mail": {
    "smtp_host": "smtp.example.com", "smtp_port": 587,
    "smtp_username": "noreply@example.com", "smtp_security": "starttls",
    "from_address": "noreply@example.com"
  },
  "warnings": []
}
```

失败：

| 情况 | 状态码 | `error.code` |
|---|---|---|
| 备份路径非法 / 参数不合法 / 没给收件地址 | 400 | `invalid_request` |
| 连不上邮件服务器 | 400 | `mail_unreachable` |
| SMTP 认证没过 | 400 | `mail_auth_failed` |
| 连上了也认证过了，但这封信发不出去 | 400 | `mail_send_failed` |
| 信封解不开 | 400 | `password_envelope_invalid` / `password_replay` |
| 配置凭据密钥不可用 | 500 | `credential_key_unavailable` |
| 备份配置读不回来 | 500 | `credential_backup_unreadable` |

### 10.5 LDAP 认证配置（`ldap-into-backup` / `test/ldap`）

LDAP 认证配置包含启用开关、目录地址、DC、用户名模板、StartTLS、自动建号与超时。


⚠️ **LDAP 配置里没有服务账号口令**：认证是用用户自己的凭据 bind，
所以 `ldap-into-backup` 只写参数，不写任何密文凭据；
`test/ldap` 需要请求里带**测试账号 + 测试口令**（只用于这一次认证探测，不写进配置）。

```jsonc
// ldap-into-backup 请求
{
  "backup_path": "/data/config/application.yaml.bak.20261211120000",
  "enabled": true,
  "url": "ldap://ldap.example.com:389",
  "dc": "dc=example,dc=com",
  "user_segment": "uid={0},ou=people",
  "start_tls": true,
  "allow_create": false,
  "timeout_sec": 5
}

// 响应 200
{
  "backup": "/data/config/application.yaml.bak.20261211120000",
  "ldap": {
    "enabled": true, "url": "ldap://ldap.example.com:389",
    "dc": "dc=example,dc=com", "user_segment": "uid={0},ou=people",
    "start_tls": true, "allow_create": false, "timeout_sec": 5
  },
  "warnings": []
}
```

`test/ldap` 请求体与上面相同，另加 `test_username` 与 `password_envelope`
（信封绑定标识 `credential:ldap`）；成功回 `200 {"ok": true}`。

- 留空的文本字段与 `null` 指针字段沿用备份里的现值；显式给 `false` 与
  `timeout_sec` 按给定值覆盖。
- 写入前只校验参数本身：启用时 `url` 必填、`user_segment` 必须且只能含一个 `{0}`、
  `timeout_sec` 在 1..60 之间；不连接目录。
- `test/ldap` 走与登录同一条路径（bind + 读目录属性），失败分类复用 setup 的
  LDAP 探测错误码（见 §3.4）：`setup_ldap_credential_invalid` /
  `setup_ldap_unreachable` / `setup_ldap_config_invalid` / `setup_ldap_failed`。
- 配置参数同时也是设置项（`ldap.*`），设置表里已有行的键会列在 `warnings` 里。

失败（`ldap-into-backup`）：

| 情况 | 状态码 | `error.code` |
|---|---|---|
| 备份路径非法 / 参数不合法 | 400 | `invalid_request` |
| 配置凭据密钥不可用 | 500 | `credential_key_unavailable` |
| 备份配置读不回来 | 500 | `credential_backup_unreadable` |

### 10.6 设置表里已有值的键（`warnings`）

Redis / 对象存储 / 邮件 / LDAP / 数据库的连接参数**同时也是设置项**
（见 [06-settings.md](./06-settings.md) §2），用户在设置页改过就会在设置表里留下行。

⚠️ 回滚会**清掉这五段的表行**（见 [06-settings.md](./06-settings.md) §5），
所以写进备份配置的值回滚后**会生效**——代价是设置页里这几段的改动同时被丢掉。

⚠️ 服务端把"设置表里已有值"的键名列在响应的 `warnings` 里，界面要显示出来：
不说出来就是「回滚时悄悄丢了用户在设置页改过的值」。

数据库连接参数不是设置项（只有只读的 `database.driver` 是），
所以 `database-into-backup` 没有 `warnings`。

### 10.7 迁移数据（`migrate-data/database`、`migrate-data/storage`）

备份配置改好了新目标（新的数据库、新的存储目录或桶），但光改配置不够：
回滚过去之后实例会对着一个空库或空目录。迁移数据端点把**当前实例的真实数据**
搬一份到那个新目标，**生效实例的数据一个字都不动**。

请求体与对应段的 `*-into-backup` 端点完全相同（`backup_path` + `database` /
`storage` 段），另加一个 `force` 布尔（只有数据库段用得上）。

```
POST /api/v1/admin/credentials/migrate-data/database
POST /api/v1/admin/credentials/migrate-data/storage
```

数据库段（`migrate-data/database`）：

- 目标库按备份配置里的数据库段连接；**源与目标一致时直接拒绝**
  （回 `400 migration_target_is_source`，`error.details` 写出源与目标的位置）。
  判定不能只比配置里的字符串：sqlite 要比解析后的绝对路径与文件身份
  （软链、bind mount 指向同一个文件也算），mysql / postgres 要比主机（`localhost`
  与回环地址等价）、端口（留空即驱动默认端口）、库名与 schema。
  源目标同一个库时，删表重建会把生效实例的表一起删光。
- 目标库里已有数据时，先回 `409 target_not_empty`（`error.details` 是各表的行数），
  **不动目标库**；管理员确认后带 `force: true` 重来一次，
  服务端删掉目标库的**所有表**、按迁移机制重建、再同步数据。
  重来是**另一次请求**：信封的 nonce 只能用一次，必须重新签封信封——
  把上一个信封原样再发一次会得到 `400 password_replay`。
- 同步是**批量「插入或更新」**：单条语句最多 10 万行
  （实际还要满足各驱动的占位符上限），冲突目标按各表的主键
  （`roles` 按业务键 `key`，内置角色就是这么对上的）。
- 跨方言时按目标列的类型转值（postgres 的 `BOOLEAN` 与 sqlite / mysql 的 `0/1` 互转）。
- **SQL 方言按两条轴划分，代码结构照此分文件**：
  `datacopy/source.go` 是读源库那一侧（`SELECT … ORDER BY`），只按源库方言拼；
  `datacopy/target.go` 是写目标库那一侧（「插入或更新」、回填外键的 `UPDATE`、
  `DROP TABLE`、统计行数的过滤条件、postgres 序列重置），只按目标库方言拼。
  跨方言组合由两侧拼出来，任何一条语句的方言只取决于它跑在哪个库上。
  两处已踩过的坑都属这一类：按目标库方言拼源库语句，源是 postgres、目标是 mysql 时
  拼出反引号 → `syntax error at or near "ASC"`；布尔字面量写死 `builtin = 0`，
  目标是 postgres 时 `roles.builtin` 是真 `BOOLEAN` → `operator does not exist: boolean = integer`。
- 「源与目标是不是同一个地方」比的是**句柄真实打开的目标**（`store.DB.Target()`），
  不是设置快照：快照按 env > 设置表 > 配置文件重叠，`database.driver` 本身就是可被表覆盖的
  设置项，快照说的库不一定是进程连着的库。按快照判定会把「源就是目标」看成两个地方，
  force 一跑就把生效实例的库删光——2026-12-15 的现场就是这么丢的。
- `users.avatar_file_id` 指向后复制的 `files` 表：插入时先留空，
  全部表复制完再回填（否则撞外键约束）。
- postgres 的自增序列要推到当前最大主键之后，否则目标库后续插入会撞主键。

失败分三类，`error.code` 不同：

| 情形 | 状态码 | `error.code` |
|---|---|---|
| 参数或驱动不合法、探测失败（连不上 / 认证被拒） | 400 | 各自对应的码（见上面的失败表） |
| 目标库不空、源与目标同一个地方 | 409 / 400 | `target_not_empty` / `migration_target_is_source` |
| 搬数据这一步失败：连目标库、建表、删表、复制 | 500 | `migration_failed`，`error.details` 是原始原因 |

⚠️ 第三类**不能**报成 `invalid_request`：那是把服务端故障说成管理员填错了参数，
界面上只剩一句看不懂的兜底文案，真正原因既看不到也不该被藏起来。

响应：

```jsonc
{
  "target": "sqlite:/data/app.db",
  "dropped_tables": 3,
  "tables": [{ "table": "users", "rows": 12 }],
  "total_rows": 40
}
```

存储段（`migrate-data/storage`）：

- 文件对象按**同一个键**复制到备份配置指向的存储里，`files` 表**不重写**：
  生效实例照旧读自己的后端，回滚后靠 `files` 表里的键读到新存储。
- 复制前核对源摘要，写完读回重算摘要，两处对不上就报错。
- 存储后端是 `db` 时没有独立对象可复制（字节存在数据库里，随数据库迁移一起搬），
  响应 `{"driver": "db", "copied": 0, "bytes": 0}`。
- 源与目标一致时同样拒绝（`400 migration_target_is_source`）：
  local 比解析后的目录路径，s3 比主机端口、桶、区域与寻址方式。

## 11. 系统运维（管理员）

```
GET  /api/v1/admin/ops/metrics?range=1h|3h|6h|12h|1d|3d|7d  运行指标：当前值 + 分桶后的时间序列
GET  /api/v1/admin/ops/logs                      日志文件列表
GET  /api/v1/admin/ops/logs/stream?cursor=N      实时日志（SSE）
GET  /api/v1/admin/ops/logs/download?name=…      下载一个日志文件
POST /api/v1/admin/ops/restart                   重启实例
```

### 11.1 `GET /api/v1/admin/ops/metrics`

查询参数 `range` 取 `1h` / `3h` / `6h` / `12h` / `1d` / `3d` / `7d`，缺省 `1h`；非法值回 `400 invalid_request`。

响应 `200`：

```jsonc
{
  "current": { "cpu_percent": 3.2, "mem_bytes": 52428800, "sampled_at": 1797316800 },
  "uptime_seconds": 3600,
  "interval_seconds": 30,
  "retention_days": 7,
  "series": {
    "range": "1h",
    "points": [{ "sampled_at": 1797316800, "cpu_percent": 3.2, "mem_bytes": 52428800 }]
  }
}
```

`current` 是最近一次采样：采集器还没采到第一帧时是 `null`；
`current.cpu_percent` 在第一次采样之后为 `null`（那一帧没有前值可比较）。

⚠️ 指标只覆盖**本进程**（Go 运行时视角），不是宿主机也不是容器 cgroup 的用量；
`cpu_percent` 以单核为 100，多核并行时超过 100。

⚠️ 分桶在服务端做（1h → 30 秒、3h → 1 分钟、6h → 2 分钟、12h → 5 分钟、1d → 10 分钟、3d → 30 分钟、7d → 1 小时一桶），桶内取平均值。
没有采样时 `points` 是空数组，不返回占位值。

### 11.2 `GET /api/v1/admin/ops/logs`

响应 `200`：

```jsonc
{
  "files": [
    { "name": "lc-base.2026-01-02.log", "size_bytes": 20480, "modified_at": 1797316800 }
  ],
  "enabled": true
}
```

`enabled` 为 false 表示文件日志没开（`logging.output` 不含 `file`），此时 `files` 为空是正常的。

### 11.3 `GET /api/v1/admin/ops/logs/stream`

SSE 长连接。查询参数 `cursor` 是客户端已经收到的最后序号（缺省 0，从头收）。

事件：

| 事件 | 数据 | 含义 |
|---|---|---|
| `line` | `{"seq":123,"text":"…"}` | 一行日志 |
| `missed` | `{"missed":true}` | `cursor` 那段已被环形缓冲挤掉，补不齐了 |

空闲时每 5 秒发一行 `: ping` 注释保活。客户端断开时连接结束，浏览器可带新的 `cursor` 重连补齐。

⚠️ 这条长连接**不受** `server.request_timeout_seconds` 约束（见 §12 中间件链）；
客户端断开或写失败时结束。

### 11.4 `GET /api/v1/admin/ops/logs/download`

查询参数 `name` 是日志文件名。文件名不在当前日志文件集合里（含路径分隔符、目录穿越）
回 `400 invalid_request`；文件读不出来回 `500`。响应带 `Content-Disposition: attachment`。

### 11.5 `POST /api/v1/admin/ops/restart`

进程给自己发 SIGTERM 优雅退出，容器编排（`restart: unless-stopped`）再拉起来。
成功回 `200 {"restarting": true}`；客户端要等 `GET /readyz` 恢复可用再继续操作，
超时按 `restart_timeout` 报。服务端没有接线重启能力时回 `500 internal_error`。

⚠️ 重启会中断在途请求与长连接（日志流会断，浏览器自动重连）。

## 12. 中间件链

```
requestTimeout     请求总时长上限（长连接例外，见下）
  → requestID
  → accessLog
  → securityHeaders
  → withSession       解析 Cookie / Bearer → context 里放当前用户 + 令牌范围
  → [路由级] withAudit 记录 /api/v1 下的写请求（POST / PUT / PATCH / DELETE）
  → [路由级] requireLogin / requireRole → 令牌范围守卫 → requireSetupDone
```

⚠️ `requestTimeout` 给 context 加了 deadline，长连接不能被它掐断：
SSE 日志流监听的是去掉这层 deadline 的父 context——超时到点（`DeadlineExceeded`）
不结束连接，客户端断开（`Canceled`）才结束。

`withSession` 在**任何**时候都不返回错误——它只是把「当前用户是谁」放进 context。
未登录由 `requireLogin` 决定要不要拦。

令牌范围守卫（`allowReadOnlyToken` / `requireReadWriteToken`）排在鉴权**之后**：
未登录的调用方先拿到 `401`，而不是 `403`。范围语义见 [04-auth.md](./04-auth.md) §7.6。

这样公开端点（`/healthz`、`/setup/status`、口令公钥）不会因为认证解析失败而 500。

## 13. 操作审计（管理员）

记录 `/api/v1` 下的写请求（`POST` / `PUT` / `PATCH` / `DELETE`）：
已登录用户的写操作、登录成功/失败与登出；`GET` 查询不记录。
事件字段：`actor_username`（事件发生时用户名快照；登录失败为尝试登录的用户名）、
`actor_display_name`（事件发生时显示名快照；登录失败等没有身份时为空串）、
`method`、`path`（不含查询串）、`status_code`、`client_ip`、`request_id`、`created_at`、`created_by`。

⚠️ 审计写入与响应同步：先暂存响应，审计落库成功后才发回客户端；
写审计失败返回 `500 internal_error`，不静默丢审计。

⚠️ 保留期由设置项 `audit.retain_days`（默认 7 天，范围 1..365）控制，
后台协程启动时清理一次、之后每 24 小时清理一次。

### 13.1 `GET /api/v1/admin/audit`

权限：管理员（只读令牌可访问）。

查询参数：

| 参数 | 说明 |
|---|---|
| `page` / `page_size` | 分页；默认 1 / 20，`page_size` 范围 1..200 |
| `username` | 操作者用户名子串匹配（大小写不敏感） |
| `display_name` | 操作者显示名子串匹配（大小写不敏感） |
| `path` | 请求路径子串匹配（大小写不敏感） |
| `from` / `to` | unix 秒时间范围（闭区间）；`from > to` 回 `400` |

响应 `200`：

```jsonc
{
  "items": [
    {
      "id": 1,
      "actor_username": "admin",
      "actor_display_name": "管理员",
      "method": "PATCH",
      "path": "/api/v1/settings",
      "status_code": 200,
      "client_ip": "127.0.0.1",
      "request_id": "…",
      "created_at": 1797316800,
      "created_by": 1
    }
  ],
  "total": 1,
  "page": 1,
  "page_size": 20
}
```

按 `id` 倒序（新的在前）。参数不合法回 `400 invalid_request`。
