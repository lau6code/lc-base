<div align="center">

# lc-base

**lc 系列的通用基座** · 初始化向导 / 用户与角色 / 系统设置 / 口令加密传输 / 访问令牌 / 文件存储

[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Vue](https://img.shields.io/badge/Vue-3.5-42b883?style=flat-square&logo=vuedotjs&logoColor=white)](https://vuejs.org/)
[![Element Plus](https://img.shields.io/badge/Element%20Plus-2.9-409EFF?style=flat-square)](https://element-plus.org/)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue?style=flat-square)](./LICENSE)

[文档](https://base.docs.lau6code.com) · [在线体验](https://base.lau6code.com) · [GitHub](https://github.com/lau6code/lc-base)

</div>

lc-base（也写作 lcbase）是 lc 系列的通用基座。每个业务项目立项时，总要把这些东西再做一遍：初始化向导、数据库和缓存的连接配置、用户与角色、
登录认证、系统设置、文件上传下载。**lc-base 把这些通用能力从业务里抽出来，打成一个可以直接运行的底座**。

它本身不含镜像仓、制品库、AI 平台之类的业务模型。你可以单独把它跑起来当后台基座用，
也可以把整个目录拿去做二次开发，或者直接复用它的账号、认证、令牌和文件服务。

```bash
docker compose up -d --build
# 浏览器打开 http://localhost:8083
# 没初始化会自动进入向导；初始化过就进入登录页
```

---

## 目录

- [它包含什么](#它包含什么)
- [几分钟跑起来](#几分钟跑起来)
- [第一次使用：初始化向导](#第一次使用初始化向导)
- [登录之后](#登录之后)
- [常用功能怎么用](#常用功能怎么用)
- [配置与运行数据](#配置与运行数据)
- [架构与构建](#架构与构建)
- [口令和凭据是怎么保护的](#口令和凭据是怎么保护的)
- [HTTP API 速查](#http-api-速查)
- [本地开发](#本地开发)
- [常见问题](#常见问题)
- [发布说明](#发布说明)

---

## 它包含什么

| 模块 | 能做什么 |
|---|---|
| 初始化向导 | 六步配好实例：数据库、缓存、文件存储、LDAP、邮件服务（可选）、管理员账号；每一步都能先「测试连接」 |
| 用户管理 | 新建、编辑、禁用、删除用户，重置口令，分配角色，管理头像，按用户覆盖二次认证策略 |
| 角色 | 内置 `admin`（系统管理员）和 `user`（普通用户），角色数据在数据库里，权限按角色判定 |
| 系统设置 | 网页上修改并立即生效；包含基础信息、访问控制、口令传输、日志、审计、缓存、存储、LDAP、数据库、二次认证、邮件 |
| 口令加密传输 | 浏览器用 X25519 + HKDF-SHA256 + AES-256-GCM 加密口令，口令不明文过网 |
| 邮件重置口令 | 本地账号忘记口令时，凭绑定邮箱收到的 6 位验证码自助重置；成功后吊销该账号全部会话与令牌。LDAP 账号与没有邮箱的账号不可用，SMTP 没配好时登录页不显示入口 |
| 登录二次认证 | 全局支持 `none` / TOTP 认证器 / 邮件验证码三种模式，管理员可为单个用户指定策略 |
| 个人访问令牌 | 用于脚本或 CI 调用 API；支持永久或指定有效期，可选只读 / 读写范围，原始值只显示一次 |
| 文件存储 | 本地目录 / 数据库 BLOB / S3 兼容对象存储，三种后端可在线迁移并清理旧对象 |
| 操作审计 | 记录写操作、登录成功/失败和登出，可按用户、路径、时间筛选，超期自动清理 |
| 配置备份 | 备份当前配置（写进配置文件，改动前的文件留成备份）、一键回滚；也可以在「备份配置调整」页先测通再改各段配置 |
| 企业目录 | LDAP simple bind，首次登录可自动创建影子账号并同步邮箱、显示名 |
| 界面体验 | 简体中文 / 繁体中文 / 英文，浅色 / 深色主题，可自定义系统标题和站点图标 |

底层依赖如下，都可以在初始化时选：

- **数据库**：SQLite（默认，免依赖）、PostgreSQL、MySQL
- **缓存**：进程内（默认）、Redis
- **文件存储**：本地目录、数据库、S3 兼容对象存储（MinIO / OSS / COS / S3 / R2 等）

---

## 几分钟跑起来

### 方式一：Docker Compose

```bash
docker compose up -d --build
```

启动完成后打开 **<http://localhost:8083>**。

docker-compose 把容器的 `8082` 映射到了宿主机的 `8083`，数据挂载在仓库下的 `./data` 目录里
（容器内路径是 `/data`）。生产环境记得把 `LC_PUBLIC_URL` 改成实际对外的访问地址，例如：

```yaml
environment:
  LC_PUBLIC_URL: "https://base.example.com"
```

如果是内网环境访问不到 Go 官方模块代理，可以在构建时换一个：

```bash
docker compose build --build-arg GOPROXY=https://goproxy.cn,direct
```

### 方式二：本地编译运行

需要 Go 1.26、Node.js 22 和 pnpm。

```bash
make build VERSION=v1.0.0 # 构建前端 → 拷进嵌入目录 → 编译 Go 二进制
./bin/lc-base           # 默认监听 0.0.0.0:8082，数据目录 /data
```

正式构建会注入版本和构建机器的本地时间，可通过 `lc-base -version` 查看。

如果只是本地开发，不想碰 `/data`，可以直接用：

```bash
make run
# 数据写到 .dev-scratch/data，监听 http://localhost:8082
```

也可以自己指定数据目录和监听地址：

```bash
LC_DATA_DIR="$PWD/.dev-scratch/data" LC_LISTEN_ADDR="127.0.0.1:8082" ./bin/lc-base
```

不带参数执行 `lc-base` 就是启动 HTTP 服务；`lc-base -version` 输出构建时注入的版本号和构建时间；
其它参数一律报错并以非零状态退出，没有子命令，也没有别的开关。哪怕是全新未初始化的实例也会正常监听，
否则没人能打开初始化向导。

---

## 第一次使用：初始化向导

浏览器打开根地址后，前端会先读 `GET /setup/status`：

- 实例**还没初始化** → 自动跳到 `/setup` 向导
- 实例**已经初始化** → 自动进入登录页

所以你不需要记住 `/setup` 这个路径，直接打开首页就行。

![初始化向导](docs/images/setup.png)

### 引导令牌

向导顶部的「引导令牌」由浏览器本地生成并保存在 `localStorage`，它是“谁能初始化这个实例”的凭据。

- 首次初始化按这个令牌记录摘要；数据库里只存 SHA-256，不存明文
- 令牌同时用来派生配置凭据的加密密钥（保存在数据目录的 `config/secrets.key`）
- **如果你以后要重置实例再重新初始化，必须用同一把令牌**。不要随手点「换一把」，也不要在初始化完成后清空浏览器本地存储；如果担心丢失，可以提前复制保存

### 六步配置

1. **数据库**：选 SQLite / MySQL / PostgreSQL。SQLite 填库文件路径即可；MySQL / PostgreSQL 填主机、端口、用户名、口令、库名（PostgreSQL 还可填 schema 和 sslmode）。填完先点「测试连接」
2. **缓存**：选进程内或 Redis。选 Redis 时数据库编号**必填**，界面会预填 `1`，避免和别的应用共用 db 0；填完点「测试连接」
3. **文件存储**：本地目录 / 数据库 / 对象存储。对象存储填 Endpoint、Region、Bucket、Access Key、Secret Key 和寻址方式（MinIO 通常把「路径风格」打开）
4. **LDAP**（可选）：打开开关后填目录地址、DC、用户名模板（默认 `uid={0},ou=people`，必须且只能有一个 `{0}`）和测试账号口令。点「测试连接」会用这个账号真的做一次 bind
5. **邮件服务**（可选）：填 SMTP 主机、端口、账号、口令、安全模式（不加密 / STARTTLS / TLS）和发件人。点「测试连接」会真的发一封测试邮件到你填的收件地址
6. **管理员账号**：填用户名、显示名、邮箱和管理员口令。口令至少 8 字节，最多 72 字节（bcrypt 的上限，中文一个字算 3 字节）

每一步都要**先测试通过再往下走**。数据库、缓存、LDAP、邮件的连通性测试不通过会拦住你；
文件存储如果测试不通会给出警告但允许继续（因为初始化时所在的网络不一定能访问对象存储，运行时网络可能是通的）。

如果某个配置项被环境变量钉住了，向导里会预填生效值并显示为只读，不会让你改了之后才发现没生效。
向导里还会展示「外部访问根 URL」，这就是 `LC_PUBLIC_URL`，部署时请填成用户实际访问的地址。

初始化提交成功后，向导会创建管理员账号并自动跳到登录页。

---

## 登录之后

![用户管理](docs/images/users.png)

管理员登录后的默认落地页是「用户管理」。左侧导航按权限显示：

- **欢迎**：显示当前账号的用户名、显示名、邮箱、账号来源和角色
- **系统管理 → 用户管理**：管理本地和 LDAP 账号
- **系统管理 → 角色**：查看内置角色
- **系统管理 → 系统设置**：所有系统级配置
- **系统管理 → 操作审计**：查看操作记录
- **系统管理 → 备份配置调整**：修改备份配置里的数据库 / 缓存 / 存储 / 邮件 / LDAP 配置（字段与初始化向导同一套）
- **系统管理 → 文件**：上传、下载、删除文件和存储后端迁移

普通用户（`user` 角色）登录后只有「欢迎」页，管理类页面和接口都不可用。

右上角头像菜单里可以：

- 换头像（PNG / JPEG / GIF / WebP，不超过 2 MB）
- 修改自己的口令（LDAP 账号不能在这里改口令，口令由目录管理）
- 管理个人访问令牌
- 退出登录
- 切换语言（简体中文 / 繁體中文 / English）和浅色 / 深色主题

---

## 常用功能怎么用

### 创建访问令牌，用脚本调 API

点右上角头像 →「个人令牌」→ 新建令牌。创建时需要选择：

- **有效期**：永久有效，或者指定一个到期时间；不指定时使用系统默认值（默认 30 天）
- **权限范围**：`readonly`（只读）或 `readwrite`（读写）。这个范围建好之后不能改，需要换范围就删掉重建

令牌原文只在创建成功时返回一次，库里只保存 SHA-256 散列，丢了就取不回来。

```bash
# 把 lc_xxxxx 换成创建时复制下来的原始令牌
curl -H "Authorization: Bearer lc_xxxxx" \
     http://localhost:8083/api/v1/auth/me
```

只读令牌只能调用白名单里的查询接口；其他所有接口都要求读写令牌。
浏览器登录用的是 HttpOnly Cookie（`lc_session`），和 Bearer 令牌是两套凭据。

### 修改系统设置

进入「系统管理 → 系统设置」，每个分组默认是只读状态，点分组右上角的编辑按钮进入编辑，
改完点保存即可。保存成功立即生效，不需要重启。

![系统设置](docs/images/settings.png)

设置页里你会看到每个配置项的来源：`默认值`、`配置文件`、`数据库` 或 `环境变量`。
如果某项来自环境变量，它会显示为只读并标出对应的 `LC_*` 变量名——这是因为环境变量优先级最高，
在页面上改也盖不过它。

常用的设置分组：

- **基础**：系统标题、外部访问 URL、会话有效期、上传大小上限等
- **访问控制**：登录失败多少次开始退避、锁定时长上限、是否允许多端同时登录
- **口令传输**：`plaintext` / `required`，默认 `required`
- **日志**：日志级别、输出到控制台还是文件、轮转方式、单文件大小、保留天数
- **操作审计**：审计记录保留天数
- **缓存**：切换进程内 / Redis（切换时会把口令加密私钥一起搬过去）
- **文件存储**：本地目录或 S3 配置；后端本身要通过「文件」页的迁移功能切换
- **LDAP / 数据库 / 二次认证 / 邮件**：对应后端的连接参数和策略

设置页末尾还有两块：

- **站点图标**：上传自定义图标，未登录页面也会生效；支持 PNG / ICO / JPEG / GIF / WebP / SVG，不超过 256 KB
- **配置文件**：备份当前配置、查看备份列表、回滚到某个备份

### 二次认证

在系统设置的「二次认证」分组里选择全局模式：

- `none`：不启用（默认）
- `mfa`：TOTP 认证器。用户下次登录时会先看到二维码，扫码绑定后输入验证码完成登录
- `email`：邮件验证码。验证码发到用户的邮箱，所以没有邮箱的用户无法走这条通道

用户自己不能关闭或修改二次认证。需要给某个人单独放行或强制某个通道时，管理员到「用户管理」
的「二次认证」列里给这个用户指定策略：跟随全局、强制认证器、强制邮件或关闭。

### 文件管理与存储迁移

有 `admin` 角色的用户可以在「文件」页上传、下载、删除文件。单个文件大小上限由设置项
`core.max_upload_bytes` 控制（默认 100 MiB）。

页面下方是「存储管理」：

- 选择目标后端（本地 / 数据库 / 对象存储）并填好目标参数，可以把已有文件迁移过去
- 迁移会先复制并校验摘要，成功后再在一个事务里切换文件归属和后端设置
- 迁移完成后旧后端里的对象不会自动删除，需要的话再点「清理孤儿对象」

### 操作审计

「操作审计」页记录写操作、登录成功/失败和登出，显示操作者、请求方法、路径、状态码、来源 IP 和时间。
支持按用户名、显示名、请求路径和时间范围筛选。保留天数在系统设置里调整，超期记录会自动清理。

### 配置备份与连接参数调整

- 在「系统设置 → 配置文件」里可以备份当前生效配置——它把设置页里的值写进配置文件，写之前把原文件留成备份；要撤销改动时回滚到某个备份即可
- 在「备份配置调整」页可以修改某个备份里的数据库、Redis、对象存储、邮件、LDAP 连接参数。
  每个目标都是整组提交，**写之前会先实测连通性**，测不通不会写入；写入只改备份文件，不会改动当前生效配置。
  改完后回到「系统设置 → 配置文件」把对应备份回滚，才会真正生效
- 数据库段与存储段还提供「迁移数据」：把当前实例的真实数据搬一份到备份配置指向的新目标
  （数据库整库复制、存储对象按同一个键复制），**当前生效实例的数据不动**。
  目标库已有数据时需要先确认，确认后服务端会删掉目标库的所有表重建再同步

---

## 配置与运行数据

### 配置优先级

配置按下面的顺序生效，越靠前优先级越高：

```
环境变量  >  system_settings 表（网页设置页）  >  /data/config/application.yaml  >  代码内置默认值
```

- `system_settings` 表是运行时的真源，设置页改完保存立即生效
- `application.yaml` 由初始化向导写入，也由设置页回写，升级时跨版本保留
- 环境变量以 `LC_` 开头，**写错变量名或值不合法会直接启动失败**，并且一次性列出全部错误，不会静默忽略
- 被环境变量固定的设置项，在设置页和初始化向导里都显示为只读

常见环境变量示例：

```bash
LC_DATA_DIR=/data
LC_LISTEN_ADDR=0.0.0.0:8082
LC_PUBLIC_URL=https://base.example.com
LC_DB_DRIVER=postgres
LC_DB_HOST=postgres
LC_DB_PORT=5432
LC_DB_USERNAME=user
LC_DB_PASSWORD=pass
LC_DB_NAME=lcbase
LC_CACHE_DRIVER=redis
LC_REDIS_HOST=redis
LC_REDIS_PORT=6379
LC_REDIS_DB=1
LC_LOGGING_LEVEL=info
```

`LC_` 是这个项目保留的环境变量前缀。所有已知变量名都定义在
`apps/api/internal/config/env.go` 的映射表里，其他 `LC_*` 变量会被当成拼写错误报出来。

### 运行数据目录

数据目录默认是 `/data`，可以用 `LC_DATA_DIR` 整体重定位：

```
/data/
├── config/
│   ├── application.yaml       # 配置文件（不含明文口令；敏感字段是 enc:v1: 密文）
│   ├── application.yaml.bak.* # 配置备份/回滚留下的备份
│   ├── password-key.pem       # 口令加密私钥（0600）
│   └── secrets.key            # 配置凭据的加密密钥（0600）
├── db/
│   └── lc-base.db           # SQLite 默认库
├── files/                     # 本地文件存储后端根目录
└── logs/
    └── lc-base.2026-12-15.log
```

**请把整个数据目录当成需要备份的实例数据**。`password-key.pem` 和 `secrets.key` 对应已经写出的密文，
丢失后已有加密配置和口令信封会解不开。数据库、缓存、文件存储如果选择了外部服务或其它路径，则各自按对应配置备份。

---

## 架构与构建

![架构示意图](docs/images/architecture.svg)

整个项目是**一个 Go 二进制 + 一套内嵌前端产物**：

```
前端构建 (pnpm build)  →  拷进 apps/api/internal/web/dist  →  go build
```

前端文件通过 `go:embed` 在编译期嵌进二进制，所以交付时不需要单独带静态文件目录。
构建顺序不能反，`make build` 已经按这个顺序串好了。

请求大致分成四类：

- `/` 及其它前端路由 → 返回内嵌的 SPA
- `/setup/*` → 初始化向导相关接口（未初始化时可用，初始化后一律返回 409）
- `/api/v1/*` → 业务 API（需要登录会话或访问令牌）
- `/healthz`、`/readyz` → 健康检查

后台的核心能力都在 `apps/api/internal/` 里：`config` 读配置和校验环境变量，`store` 负责三种数据库方言和迁移，
`cache` 封装进程内缓存与 Redis，`crypto` 管理口令加密密钥、信封和令牌散列，`ldap` 处理目录认证，
`storage` 抽象三种文件存储后端，`service` 放业务逻辑，`server` 挂路由和中间件。

---

## 口令和凭据是怎么保护的

![口令加密传输](docs/images/password-transport.svg)

- 浏览器登录、修改口令、初始化管理员账号时，口令都会先加密成信封再提交
- 加密流程是：服务端公开 X25519 公钥 → 浏览器生成临时密钥对 → X25519 协商共享密钥 →
  HKDF-SHA256 派生对称密钥 → AES-256-GCM 加密包含 `username` / `password` / `ts` 的 JSON
- 服务端解密时会校验时间戳在 ±60 秒内，并检查 `nonce` 是否重复，挡住重放
- 前端加密用 `@noble/ciphers` 和 `@noble/hashes` 的纯 JS 实现，不依赖只在 HTTPS 或 localhost 才有的 WebCrypto，
  所以在内网 HTTP 部署下也能工作
- 口令落库用 bcrypt（慢散列）；访问令牌用更快的 SHA-256（令牌本身是 32 字节随机值，熵足够高）
- 配置里的数据库口令、Redis 口令、S3 密钥、SMTP 口令会以 `enc:v1:` 密文保存在配置文件里，
  密钥来自初始化时的引导令牌
- Web 会话使用 HttpOnly Cookie，签名密钥存放在缓存中并会轮换；改密、禁用账号或管理员重置二次认证会立即使旧会话失效
- LDAP 账号只走目录 bind，不在本地保存口令，也不能在页面上改本地口令

`password_transport.mode` 决定服务端收什么形态的口令：

| 模式 | 行为 |
|---|---|
| `required` | 只收加密信封，收到明文直接拒绝 |
| `plaintext` | 只收明文；网页客户端始终只发加密信封，所以这个模式会让网页登录被明确拦截 |

---

## HTTP API 速查

浏览器和脚本共用同一个服务地址。Web 会话使用 Cookie，脚本和 CI 推荐使用 `Authorization: Bearer lc_...`。

| 路径 | 说明 |
|---|---|
| `GET /healthz` | 进程存活检查 |
| `GET /readyz` | 就绪检查（依赖可用性） |
| `GET /setup/status` | 初始化状态（是否已初始化、哪些项被环境变量固定） |
| `POST /setup` | 提交初始化（需要引导令牌） |
| `GET /api/v1/auth/pubkey` | 获取口令加密公钥和传输模式 |
| `POST /api/v1/auth/login` | 登录（可返回二次认证挑战） |
| `GET /api/v1/auth/me` | 当前登录用户信息 |
| `POST /api/v1/auth/logout` | 退出登录 |
| `/api/v1/auth/tokens` | 个人访问令牌的查询、创建、修改有效期、删除 |
| `/api/v1/auth/password` | 修改自己的口令（LDAP 账号除外） |
| `/api/v1/users`、`/api/v1/roles` | 用户管理和角色查询（管理员） |
| `/api/v1/settings` | 读取设置、批量更新设置（更新需要管理员） |
| `/api/v1/files`、`/api/v1/files/{id}/content` | 文件上传 / 列表 / 下载 / 删除（管理员） |
| `/api/v1/admin/audit` | 操作审计查询（管理员） |
| `/api/v1/admin/storage/migrate`、`/api/v1/admin/storage/test-target`、`/api/v1/admin/storage/purge-orphans` | 存储迁移、目标后端连通性测试与孤儿对象清理（管理员） |
| `/api/v1/config/export`、`/api/v1/config/backups`、`/api/v1/config/rollback` | 配置备份、备份列表与回滚（管理员） |

所有接口的错误都返回对应的 HTTP 状态码和 JSON 错误体，不会出现失败还返回 200 的情况。
完整路由和字段可以在 `apps/api/internal/server/routes.go` 以及各业务域目录（`auth/`、`user/`、`settings/` 等）里直接看到。

---

## 本地开发

常用命令：

```bash
make build VERSION=v1.0.0 # 前端 → 嵌入 → 编译单一二进制到 bin/lc-base
make test-live           # 实库验证（需配 LC_LIVE_POSTGRES_* / LC_LIVE_MYSQL_*）
make vet                 # Go 静态检查
make fmt                 # 格式化 Go 代码
make run                 # 本地运行，数据目录 .dev-scratch/data
make smoke               # 对着已运行实例跑端到端冒烟测试
```

前端没有单元测试框架，改动靠三个校验脚本守门：

```bash
make check-i18n          # 三种语言包键结构一致、引用完整、占位符一致
make check-crypto        # 前后端口令加密协议使用同一份共享向量互验
make check-settings-keys # 后端设置项定义与前端设置页分组一致性校验
```

跑冒烟测试前需要先启动实例，并提供管理员口令：

```bash
ADMIN_PASS='你的管理员口令' BASE_URL=http://127.0.0.1:8082 ./scripts/smoke.sh
```

目录结构：

```
apps/api/               Go 后端（chi + database/sql，无 ORM、无代码生成）
  cmd/main.go           唯一入口，无参数启动服务，-version 输出构建信息
  internal/
    bootstrap/          启动装配、后台任务
    config/             配置加载、环境变量映射与校验
    log/                日志器（控制台 + 文件、轮转、保留清理）
    cache/              进程内缓存 / Redis
    store/              三方言数据库、内嵌迁移、仓储
    crypto/             口令加密密钥库、信封、令牌散列
    ldap/               LDAP bind、属性读取、DN 转义
    mail/               SMTP 发信与测试
    totp/               TOTP 二次认证
    secret/             配置凭据加解密
    storage/            文件存储（local / db / s3）
    service/            业务逻辑（认证、用户、角色、令牌、设置、审计、文件等）
    server/             路由、中间件与 HTTP handler
    domain/             领域模型
    web/dist/           前端产物嵌入目录，仅占位文件入库
apps/web/               Vue 3 + TypeScript + Element Plus + Vite
  src/locales/          简体中文 / 繁体中文 / 英文语言包
  src/views/            登录、初始化向导、欢迎、文件与管理页面
scripts/                三个校验脚本、共享测试向量、冒烟脚本
docker/                 Dockerfile（多阶段：前端 → Go → 运行时）
docs/images/            README 用到的截图与示意图
```

后端改动至少要跑 `make vet`（后端没有单测框架，实库差异跑 `make test-live`）；前端改动跑 `make build-web`（内部包含 TypeScript 类型检查）；
改了界面文案跑 `make check-i18n`，改了口令加密跑 `make check-crypto`，改了设置项跑 `make check-settings-keys`。
提交前记得清理 `.dev-scratch/` 里的临时验证文件。

---

## 常见问题

**为什么我执行 `docker compose up` 后打开 8082 打不开？**
docker-compose 把宿主机的 `8083` 映射到容器的 `8082`，请打开 <http://localhost:8083>。
本地直接运行二进制或 `make run` 时才是 8082。

**设置页里为什么有些项是灰的、改不了？**
两种原因：一是这一项被环境变量 `LC_*` 固定了，页面会标出变量名；二是这一项本身不可直接修改，
例如数据库后端初始化后锁定，文件存储后端要通过「文件」页的迁移功能切换。

**为什么 Redis 的数据库编号必须填，不能默认 0？**
共享 Redis 上 db 0 经常被其他应用占用，悄悄使用 0 可能会把本实例的缓存写到别人的库里，
所以向导里预填 1，但清空后提交会被明确拒绝。

**为什么口令最长只能 72 字节？**
本地口令使用 bcrypt 散列，bcrypt 的硬上限是 72 字节，超出部分会被截断，所以写入时就限制在 72 字节以内。
注意是字节不是字符，UTF-8 中文一个字占 3 字节。

**普通用户登录后怎么什么菜单都没有？**
这是设计行为。普通用户只有「欢迎」页，用户管理、角色、系统设置、操作审计、备份配置调整和文件管理都属于管理员。
普通用户仍然可以修改口令、管理个人令牌和头像。

**LDAP 账号为什么不能改口令？**
LDAP 账号的口令由目录服务器管理，本系统只做 bind 认证，不保存也不修改目录口令。
目录里有的邮箱和显示名会在下次登录时同步到本地。

**怎么让脚本直接调用 API？**
用管理员或普通用户登录网页后，在右上角「个人令牌」里创建一枚令牌，然后请求时带上
`Authorization: Bearer lc_xxx`。普通用户也可以创建自己的令牌，但只能调用自己角色允许的接口。

---

## 发布说明

会影响到使用者的变化（破坏性改动、升级须知、旧名字清理与核对）记在 [CHANGELOG.md](./CHANGELOG.md)。

---

## License

[Apache License 2.0](./LICENSE)
