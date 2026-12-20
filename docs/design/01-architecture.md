# 01 · 总体架构

## 1. 交付形态

lc-base 是**单一二进制 + 单静态前端产物**的形态，与镜像仓一致：

```
前端产物 (apps/web/dist)
   │  拷贝
   ▼
apps/api/internal/web/dist/  ──go:embed──►  Go 二进制 (bin/lc-base)
```

`go:embed` 在**编译期**固化内容，所以构建顺序固定为 **前端 → 拷贝进 embed 目录 → 编译 Go**，
顺序反了会把旧产物嵌进二进制。`make build` 就是这三步。

## 2. 技术栈

| 层 | 选型 | 说明 |
|---|---|---|
| 后端 | Go 1.26 | 单静态二进制，无 CGO |
| 路由 | `github.com/go-chi/chi/v5` | |
| 数据库 | `database/sql` + 三驱动 | `modernc.org/sqlite`（纯 Go，免 CGO）/ `pgx/v5` / `go-sql-driver/mysql` |
| 缓存 | `redis/go-redis/v9` + 进程内 | |
| 对象存储 | `minio/minio-go/v7` | S3 兼容（MinIO / OSS / COS / S3 / R2） |
| LDAP | `go-ldap/ldap/v3` | simple bind + 条目属性读取 |
| 口令散列 | `golang.org/x/crypto/bcrypt` | |
| 口令传输 | 标准库 `crypto/ecdh` + `crypto/hkdf` | X25519 + HKDF-SHA256 + AES-256-GCM |
| YAML | `gopkg.in/yaml.v3` | 配置文件 |
| 前端 | Vue 3.5 + TypeScript + Element Plus + Pinia + vue-router + vue-i18n | pnpm |
| 前端加密 | `@noble/ciphers` / `@noble/hashes` | **不依赖 WebCrypto** |

**零代码生成**：表结构、API 契约、前端类型全部手写并各自校验，不引入 ORM 或 codegen 工具链。

前端不用 WebCrypto 的原因（安全上下文限制 + 共享协议向量校验）见
[04-auth.md](./04-auth.md) §9.3。

## 3. 目录结构

```
lc-base/
├─ Makefile                    # build / test / vet / fmt / check-* / run / setup / smoke
├─ AGENTS.md                   # 项目级 Agent 规则（硬规则 + 验证要求）
├─ README.md
├─ docker-compose.yaml
├─ docker/Dockerfile
├─ docs/design/                # 本目录：权威规格
├─ scripts/
│  ├─ check-i18n.mjs           # 三语语言包一致性
│  ├─ check-password-crypto.mjs# 前后端口令协议互操作
│  ├─ check-settings-keys.mjs  # 设置项清单三处一致
│  └─ smoke.sh                 # 端到端冒烟
├─ apps/api/                   # Go 后端
│  ├─ go.mod                   # module github.com/lau6code/lc-base/apps/api
│  ├─ cmd/                     # 入口：无参数启动服务，-version 输出构建信息
│  ├─ tools/                   # 开发期校验命令，不参与服务构建
│  │  └─ verify-password-crypto/ # 共享协议向量的 Go 侧校验
│  └─ internal/
│     ├─ config/               # 配置加载与校验（env + YAML）
│     ├─ log/                  # 日志器（stdout + 文件双写、轮转、保留期清理）
│     ├─ cache/                # 进程内 / Redis
│     ├─ store/                # 三方言数据库、迁移、仓储
│     │  └─ migrations/{sqlite,postgres,mysql}/
│     ├─ crypto/               # 口令传输密钥库、口令信封、令牌散列
│     ├─ ldap/                 # LDAP simple bind + 条目属性读取 + RFC 4514 转义
│     ├─ storage/              # 文件存储：local / db / s3
│     ├─ domain/               # 领域模型
│     ├─ service/              # 业务逻辑，按业务域分包
     │  ├─ auth/              # 登录、口令校验、登录失败闸门
     │  ├─ user/              # 用户、角色、口令散列
     │  ├─ token/             # 用户令牌
     │  ├─ session/           # 会话
     │  ├─ twofactor/         # 二次认证（TOTP）
     │  ├─ settings/          # 设置项注册表、设置表读写、配置导出
     │  ├─ setup/             # 初始化向导与连通性探测
     │  ├─ credentials/       # 备份凭据分段配置与数据迁移
     │  ├─ file/              # 文件、头像、站点图标
     │  ├─ audit/             # 操作审计
     │  ├─ configfile/        # 配置文件与备份的读写
     │  ├─ metrics/           # 进程运行指标的采集与查询
     │  ├─ segment/           # 服务配置段的数据结构
     │  └─ faults/            # 错误哨兵与探测失败分类
│     ├─ server/               # HTTP 层：装配 + 各业务域端点
│     │  ├─ webapp/            # HTTP 运行时：服务依赖、对外错误契约、请求上下文、中间件
│     │  ├─ auth/              # 登录、会话、二次认证
│     │  ├─ token/             # 用户令牌
│     │  ├─ user/              # 用户、角色、头像
│     │  ├─ settings/          # 设置项、配置备份、站点图标
│     │  ├─ setup/             # 初始化向导与连通性探测
│     │  ├─ credentials/       # 备份凭据分段配置与数据迁移
│     │  ├─ file/              # 文件上传下载
│     │  ├─ admin/             # 存储运维、邮件测试、操作审计
│     │  └─ ops/               # 系统运维：运行指标、日志流、重启实例
│     ├─ fsatomic/             # 原子文件写
│     └─ web/dist/             # 前端产物嵌入目录（真实产物 + placeholder 并存）
└─ apps/web/                   # Vue 3 + TS + Element Plus
   └─ src/
      ├─ api/                  # fetch 封装与各资源客户端
      ├─ components/           # 组件按业务域分目录
      │  ├─ layout/            # 框架与页面骨架
      │  ├─ dialogs/           # 弹窗
      │  ├─ token/  user/      # 令牌、用户
      │  ├─ settings/          # 设置页表单与分组
      │  ├─ ops/               # 运维页：指标、配置备份、日志、重启
      │  ├─ setup/             # 初始化向导
      │  └─ keytools/          # 密钥工具
      ├─ composables/
      ├─ i18n/  locales/       # zh-CN / zh-TW / en
      ├─ router/  stores/  styles/  types/  utils/
      └─ views/                # 页面（admin/ 下是管理页）
```

## 4. 分层与依赖方向

```
cmd
      │  组装
      ▼
   server/  ──► service/  ──► store/  ──► database/sql
                   │  │           │
                   │  │           └─► migrations/*.sql (embed.FS)
                   │  └─► domain/
                   ├─► cache/
                   ├─► crypto/
                   ├─► ldap/
                   ├─► storage/
                   └─► config/
```

**依赖方向单向向下**，`domain` 不依赖任何上层，`store` 不依赖 `service`。

`service` 之间的横向调用通过**接口**注入（例：`AuthService` 依赖 `ldap.Authenticator` 而不是具体实现），
这样调用方能塞进替身，实现也能随时换。

### 4.1 缓存接口的原子读改写

`cache.Cache` 除 `Get` / `Set` / `SetNX` / `Delete` 外还提供 `Update`：

```go
// Update 原子地读改写一个键：fn 收到旧值与「是否存在」，返回新值、TTL 与错误。
// 键被并发修改时由后端负责重试；fn 返回错误时不写入。
Update(ctx context.Context, key string, fn func(old []byte, ok bool) (next []byte, ttl time.Duration, err error)) error
```

- Redis 后端用 `WATCH` + `MULTI/EXEC`，冲突时**退避后**重试；进程内后端用已有的互斥锁。
- ⚠️ **冲突后必须退避，不能立刻重试**：所有并发方在同一瞬间重试会继续正面碰撞，
  争抢越激烈撞得越狠。实测不退避时 16 个并发写同一个键只能成功 13 个（丢 3 个）；
  加上指数退避与随机抖动后，100 个并发写同一个键全部成功。
- 需要「一个人可能有多个条目」的数据（目前是每用户的会话密钥包，见
  [04-auth.md](./04-auth.md) §6.5）必须走 `Update`：先 `Get` 再 `Set` 会在并发下互相覆盖。
- 单条目、无并发读改写的场景继续用 `Set` / `SetNX`，不要把所有写入都套成 `Update`。

## 5. 配置优先级

四层，**高 → 低**：

```
环境变量  >  system_settings 表  >  /data/config/application.yaml  >  代码内置默认值
```

- `config.Default()` —— 代码内置默认值
- `/data/config/application.yaml` —— setup 写入 / 设置页回写，**跨升级保留**
- `system_settings` 表 —— **运行时真源**，Web 界面改这里，保存即热生效
- 环境变量 —— 最高优先级，**值写错 = 启动失败**，不是「静默用默认值」

服务启动时会**一次性列全**所有写错的变量（哪个变量、什么值、期望什么类型），改一轮就能修好。
被环境变量固定的设置项，在设置页和初始化向导里都是**只读**的。

### 为什么是四层而不是三层

`system_settings` 表在运行期是唯一真源，但表本身在数据库里——数据库还没建好的时候（初始化阶段）
没有表可读。所以必须有「表之外」的来源（文件 + 默认值）兜住启动路径。
而 env 放在最上面，是为了让容器编排（docker-compose / k8s）能钉死关键值，
并且**钉死的行为在 UI 上必须可见**（只读 + 标注来源），否则用户改了却发现没生效。

初始化状态机（`system.initialized` 的判定依据与 reset 语义）见 [02-setup.md](./02-setup.md) §1。

## 6. 错误处理原则

**HTTP handler 出错必须返回对应状态码**（4xx/5xx），不能返回 200 + 空 body 或 200 + 伪造数据。

对外的错误文案**不泄露内部细节**。比如口令解密失败一律是笼统的 400，
不区分「信封坏了」和「密钥不对」——那等于给攻击者一个 oracle。

内部错误必须 `fmt.Errorf("...: %w", err)` 包装后抛出，**绝不 `_ = err`**。

被容忍的降级必须在代码里点名、写清为什么可以降级、并且运行时可观测（计数 / 指标 / 日志）。
**记了日志却仍然返回成功 = 静默失败，同样违规。**

## 7. 运行期数据布局

```
/data/
├─ config/
│  ├─ application.yaml         # 配置文件（setup 写、设置页回写）
│  └─ password-key.pem         # 口令加密 X25519 私钥（0600）
├─ db/
│  └─ lc-base.db             # SQLite 默认库
├─ files/                      # local 存储后端根目录
└─ logs/
   └─ lc-base.2026-11-28.log # 日志（带日期后缀）
```

**落在磁盘上的只有一把密钥**：口令加密的 X25519 私钥（`config/password-key.pem`，0600）。
两套登录凭据的密钥形态见 [04-auth.md](./04-auth.md) §1——基座**没有全局签名密钥**；
上游项目若要引入（例如给 CLI 发长期自包含令牌），**必须与这把口令私钥分开存放**，
理由见 04-auth 同节。

## 8. 构建与运行

```bash
make build VERSION=v1.0.0 # 前端 → 拷贝进 embed 目录 → 注入构建信息并编译后端
make test-live             # 实库验证（需配 LAU6_LIVE_* 环境变量）
make vet                   # 静态检查
make fmt                   # 格式化 Go 代码
make run                   # 本地跑后端
make smoke                 # 端到端冒烟测试
```

正式构建必须显式传入 `VERSION`。Makefile 与 Dockerfile 都在构建二进制时生成构建环境的本地时间，
通过 Go 链接器注入版本和构建时间；运行时不从环境变量或文件覆盖。

```text
lc-base -version
VERSION: v1.0.0
BUILD TIME: 2026-12-17 07:09:00
```

构建元数据缺失或传入未知参数时命令直接失败，不用默认值代替。

前后端改动靠三个校验脚本守门（**没有单测框架**）：

```bash
make check-i18n          # 三种语言包键结构一致、引用完整、占位符一致
make check-crypto        # 前后端口令传输协议互操作（同一份共享向量）
make check-settings-keys # 设置项清单三处一致
```

方言差异（Postgres / MySQL）只有连真库才验得出来：`make test-live` 在配了
`LAU6_LIVE_POSTGRES_*` / `LAU6_LIVE_MYSQL_*` 时跑真库验证，没配就跳过。

## 9. 容器化

单容器 all-in-one，与镜像仓同形态：

- 数据目录**绑定挂载**到工作区的 `./data`（容器内是 `/data`），数据库、配置、上传文件都在这里
- `./data` 已被 `.gitignore` 排除，清理工作区时要显式避开它
- 直接删掉 `./data` 会连库、配置和文件一起没了，容器随后重建空库；
  绑定挂载的宿主目录一消失，容器里的 `/data` 还会变成死挂载（`mkdir` 报 ENOENT）
