# 03 · 数据模型

本文是表结构与迁移的**唯一清单**：建表约定、外键与删行行为、三方言差异、迁移机制。
其他文档引用表字段时指过来，不各自复述。

## 1. 约定

- 时间戳统一存 **unix 秒**（`BIGINT` / `INTEGER`）。
- 布尔存 **0/1 整数**（MySQL 没有真布尔类型）。
- 主键统一 `id INTEGER PRIMARY KEY AUTOINCREMENT`（sqlite）/ `BIGSERIAL`（postgres）/ `BIGINT AUTO_INCREMENT`（mysql）。
- 表名、列名全小写下划线。
- 外键按**父表**与**删行行为**分类：
  - 引用 `users(id)` 且 **ON DELETE CASCADE**（删用户连带删行）：
    `user_roles.user_id` / `user_tokens.user_id`。
  - 引用 `users(id)` 且 **ON DELETE SET NULL**（删用户只置 NULL、**行保留**）：
    全部操作者列 `created_by` / `updated_by`（11 张表 × 2 = 22 列）。
  - 引用 `roles(id)` 且 **ON DELETE CASCADE**：`user_roles.role_id`。
  - 引用 `files(id)` 且 **ON DELETE CASCADE**：`file_migration_staging.file_id`。
  - 引用 `files(id)` 且 **ON DELETE SET NULL**：`users.avatar_file_id`
    （mysql 上这一列没有外键，靠 `store.DeleteFile` 里的显式 `UPDATE`，见 §2.1）。
  - 引用 `storage_migration_runs(id)` 且 **ON DELETE CASCADE**：`file_migration_staging.run_id`。
  ⚠️ **sqlite 默认不开外键强制**（`PRAGMA foreign_keys` 默认 OFF），
  不显式打开的话上面这些 DB 级的 CASCADE / SET NULL **都不生效**。
  该 pragma 是**每连接**设置，所以要写进 DSN（`?_pragma=foreign_keys(1)`），
  不能只在某一条连接上执行一次 `PRAGMA foreign_keys=ON`。
  `store.Open` 是打开 sqlite 的唯一入口，由它保证这个 pragma 在位。
  ⚠️ **删用户不依赖外键强制**：`store.DeleteUserTx` 在同一个事务里用**显式 SQL** 做完
  `users(id)` 这一支的全部清理——`DELETE FROM user_roles / user_tokens WHERE user_id = ?`，
  以及 11 张表 × 2 = 22 条 `UPDATE … SET created_by / updated_by = NULL WHERE … = ?`。
  迁移脚本里的外键子句是「删一个用户到底该连带清掉什么」的权威定义，
  显式清单按它逐张核对覆盖，保证三方言行为一致、不因外键配置差异而分叉
  （`TestActorsAreNulledWithoutForeignKeys` 守这条）。
  同样地，`files(id)` 这一支由 `store.DeleteFile` 的显式清单覆盖
  （`file_migration_staging` 按 `file_id` 删、`users.avatar_file_id` 置 NULL；
  mysql 上 `users.avatar_file_id` 根本没有外键，那条 `UPDATE` 是唯一保证）。
  ⚠️ `file_contents` 不在这份清单里：它按内容摘要存，一份字节可能被多个文件行共享，
  删不删由删文件行那个事务里的引用数决定。
  `storage_migration_runs(id)` 这一支由 `store.ClearMigrationStaging` 按 `run_id` 清暂存。
  `roles(id)` 这一支没有显式清单——基座不提供角色删除接口（见 [07-api.md](./07-api.md) §5）。
- **所有业务表**都有 `created_at` / `updated_at`（`INTEGER` / `BIGINT` NOT NULL，unix 秒）。
  例外只有 `schema_migrations`——它是迁移执行器自己的账本，只有 `version` / `applied_at` / `checksum`（见 §5）。
- **所有业务表**都有 `created_by` / `updated_by`：
  `INTEGER`（sqlite）/ `BIGINT`（postgres、mysql）**NULL** → `users(id)` **ON DELETE SET NULL**；
  `NULL` = 无操作者（向导、种子数据、启动期迁移）。
  ⚠️ 操作者列**不级联删行**：用户被删除时指向它的 `created_by` / `updated_by` 置 NULL，**行保留**。

## 2. 表清单

⚠️ 下列表名是**逻辑表名**；配置了 `database.table_prefix` 时物理表名 = 前缀 + 逻辑表名
（见 [02-setup.md](./02-setup.md) §4.1）。`schema_migrations` 同样带前缀；
锚点表 `lc_meta` 固定不带前缀，记录本实例实际使用的前缀。

### 2.1 `users` —— 账户

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `username` | TEXT UNIQUE NOT NULL | 登录名，全局唯一 |
| `password_hash` | TEXT NOT NULL | bcrypt 散列；LDAP 账号存**哨兵串** `!no-local-password!` |
| `source` | TEXT NOT NULL | `local` \| `ldap`。**单一真理源**：`source=local` 的账号绝不回退到 LDAP |
| `display_name` | TEXT NOT NULL DEFAULT '' | 显示名 |
| `email` | TEXT NULL | 邮箱，**可空**（不做邮件验证，见 §5） |
| `disabled` | INTEGER NOT NULL DEFAULT 0 | 1 = 禁用 |
| `avatar_file_id` | INTEGER NULL → `files(id)` ON DELETE SET NULL | 头像文件；NULL = 没有头像 |
| `mfa_secret` | TEXT NULL | TOTP 密钥的**密文**（`enc:v1:`）；NULL = 没绑过认证器。**不出现在任何 API 响应里** |
| `mfa_bound_at` | INTEGER NULL | 绑定认证器的时间（unix 秒）；NULL = 没绑过 |
| `twofa_policy` | TEXT NOT NULL DEFAULT '' | 管理员为这个用户指定的二次认证策略：`''` = 未指定（跟随全局模式与用户自助开关）、`mfa` / `email` = 强制通道、`disabled` = 强制关闭（见 [04-auth.md](./04-auth.md) §5.1） |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

索引：`idx_users_disabled (disabled)`。

⚠️ **头像**：`avatar_file_id` 指向 `files` 表里的一行，字节走当前存储后端（见 [05-storage.md](./05-storage.md)）。
文件被删（本人或管理员走 `DELETE /api/v1/files/{id}`）时引用断开，用户退回「没有头像」。
MySQL 上这一列**没有外键**（`0001_init.sql` 里有说明），
断开引用靠 `store.DeleteFile` 里的显式 `UPDATE users SET avatar_file_id = NULL`。

⚠️ **哨兵串**：LDAP 影子账号的 `password_hash` 存一个永远不等于任何真实口令的字符串，
保证 bcrypt 校验它必然失败。这样即使代码路径写错，也不会出现「LDAP 用户能用本地口令登录」。

### 2.2 `roles` —— 角色

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `key` | TEXT UNIQUE NOT NULL | 角色标识：`admin` \| `user` |
| `name` | TEXT NOT NULL | 显示名 |
| `description` | TEXT NOT NULL DEFAULT '' | 说明 |
| `builtin` | INTEGER NOT NULL DEFAULT 0 | 1 = 内置角色，**不可删除** |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

⚠️ 基座**没有角色写端点**（见 [07-api.md](./07-api.md) §5）：角色只由迁移种子写入，
所以这两列**恒为 NULL**。上层项目自己扩展角色写接口时再填。

### 2.3 `user_roles` —— 用户↔角色

| 列 | 类型 | 说明 |
|---|---|---|
| `user_id` | INTEGER NOT NULL → `users(id)` ON DELETE CASCADE | |
| `role_id` | INTEGER NOT NULL → `roles(id)` ON DELETE CASCADE | |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

主键 `(user_id, role_id)`。索引 `idx_user_roles_role (role_id)`。

### 2.4 `user_tokens` —— 用户访问令牌

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `user_id` | INTEGER NOT NULL → `users(id)` ON DELETE CASCADE | |
| `name` | TEXT NOT NULL | 用户给令牌起的名字 |
| `token_hash` | TEXT UNIQUE NOT NULL | **sha256(原始令牌)** 的 hex。**永不出 API** |
| `token_prefix` | TEXT NOT NULL | 展示用前缀，如 `lc_a1b2c3` |
| `scope` | TEXT NOT NULL | 权限范围：`readonly` \| `readwrite`。**建令牌时必给，建完不能改**（见 [04-auth.md](./04-auth.md) §7.6） |
| `created_at` | INTEGER NOT NULL | |
| `expires_at` | INTEGER NULL | **NULL = 永久有效** |
| `last_used_at` | INTEGER NULL | 最近一次使用；没用过为 NULL |
| `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

索引：`idx_user_tokens_user (user_id)`。

### 2.5 `system_settings` —— 设置项

| 列 | 类型 | 说明 |
|---|---|---|
| `key` | TEXT PK | 设置项键，如 `logging.level` |
| `value` | TEXT NOT NULL | JSON 编码的值（`bool` / `number` / `string` / `[]string`） |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 **user_id**；NULL = 无操作者 |

### 2.6 `files` —— 文件元数据

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `storage_key` | TEXT NOT NULL | 对象在后端里的键，**内容寻址**：`<摘要前两位>/<摘要>`。可被多行共享 |
| `backend` | TEXT NOT NULL | 实际持有字节的后端：`local` \| `db` \| `s3` |
| `filename` | TEXT NOT NULL | 原始文件名 |
| `content_type` | TEXT NOT NULL DEFAULT 'application/octet-stream' | |
| `size_bytes` | INTEGER NOT NULL | |
| `checksum_sha256` | TEXT NOT NULL | 内容摘要，迁移后逐字节校验用 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；上传者记在 `created_by`；用户被删后置 NULL，文件保留 |

索引 `idx_files_created_by (created_by)`、`idx_files_storage_key (storage_key)`。

⚠️ **`storage_key` 不是唯一的**：键由内容摘要决定，同一份内容永远落在同一个键上，
所以多行 `files` 可以共享同一份字节（见 [05-storage.md](./05-storage.md) 的「重复内容只存一份」）。
每次上传照常建自己的 `files` 行——文件名、属主各自独立，删一行不影响别人。

⚠️ `backend` 列与 `storage.driver` 设置项**不是一回事**：

- `storage.driver` = **当前默认后端**，新文件往哪写
- `files.backend` = **这个文件实际在哪**，读的时候按它走

迁移期间两者会短暂不一致——这正是「读永远按行里的 `backend` 走」的意义：迁移中途也能正常读到旧文件。

### 2.7 `file_contents` —— 数据库后端的字节

| 列 | 类型 | 说明 |
|---|---|---|
| `checksum_sha256` | PK | 内容摘要：同一份字节在库里只存一份 |
| `data` | BLOB NOT NULL | 文件内容 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

**只有 `backend='db'` 的文件才有这一行**。`local` / `s3` 后端的字节不在库里。

⚠️ **主键是内容摘要，不是 `files.id`**：这一行不再挂在某个文件行上，多个 `files` 行共享它。
因此它**没有**指向 `files(id)` 的外键，删文件行不会连带删字节——
删文件行的事务里数还有没有别的文件行引用这个摘要，引用归零才把这一行删掉。

### 2.8 `storage_migration_runs` —— 存储迁移运行记录

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `from_driver` | TEXT NOT NULL | 源后端 |
| `to_driver` | TEXT NOT NULL | 目标后端 |
| `status` | TEXT NOT NULL | `running` \| `done` \| `failed` |
| `total_files` | INTEGER NOT NULL | 本次要迁的文件总数 |
| `migrated_files` | INTEGER NOT NULL DEFAULT 0 | 已复制成功数 |
| `failed_files` | INTEGER NOT NULL DEFAULT 0 | 失败数 |
| `error` | TEXT NOT NULL DEFAULT '' | 第一个失败的原因 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `finished_at` | INTEGER NULL | 结束时刻 |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

### 2.9 `file_migration_staging` —— 迁移暂存

| 列 | 类型 | 说明 |
|---|---|---|
| `file_id` | PK → `files(id)` ON DELETE CASCADE | |
| `run_id` | INTEGER NOT NULL → `storage_migration_runs(id)` ON DELETE CASCADE | |
| `new_storage_key` | TEXT NOT NULL | 目标后端里的新键 |
| `checksum_sha256` | TEXT NOT NULL | 复制时的内容摘要，供阶段 2 复核 |
| `migrated_at` | INTEGER NOT NULL | |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

索引 `idx_file_migration_staging_run (run_id)`。

这张表让迁移**可断点续跑**：进程重启后按 `run_id` 找到已复制完的文件，继续搬剩下的。
⚠️ 阶段 2 切换完成后，这张表与 `storage_migration_runs` 一起清理——它们是运行期状态，不是长期数据。

### 2.10 `site_icon` —— 站点图标

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK，**固定为 1** | 至多一行；换图标 = 覆盖这一行 |
| `file_id` | INTEGER NOT NULL → `files(id)` ON DELETE CASCADE | 图标文件；**字节在存储后端里** |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

⚠️ **这里只存引用，字节走文件存储服务**：图标与头像（`users.avatar_file_id`）、
普通文件走同一条路——存在哪个后端由 `storage.driver` 决定。
图标因此能被存储迁移（local→s3）带着一起搬，表里不会有第二份字节。

⚠️ **元数据不重复存**：内容类型、字节数、内容摘要都在 `files` 行里
（`content_type` / `size_bytes` / `checksum_sha256`），读图标时从那一行取。

⚠️ **主键不是自增**：`id` 固定为 1（sqlite / postgres 用 `CHECK (id = 1)`，
mysql 用 `TINYINT PRIMARY KEY`），从数据模型上保证「只有一行」。

⚠️ **图标文件被删 = 退回默认图标**：`file_id` 是 `ON DELETE CASCADE`
（管理员在文件页删掉那个文件时，引用自动断开）；
mysql 上没有外键，靠 `store.DeleteFile` 里的显式
`DELETE FROM site_icon WHERE file_id = ?` 保证一致。

⚠️ **mysql 上没有外键**：MySQL 5.7 解析但忽略列定义里的 inline `REFERENCES`，
所以 `created_by` / `updated_by` 的引用断开由 `store.DeleteUserTx` 里的显式
`UPDATE` 保证（与 sqlite / postgres 的 `ON DELETE SET NULL` 行为一致）。

### 2.11 `operation_audits` —— 操作审计事件

记录用户的操作行为（写操作、登录成功/失败、登出），按 `audit.retain_days` 定期清理。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `actor_username` | TEXT NOT NULL DEFAULT '' | 事件发生时的用户名**快照**（登录失败为尝试登录的用户名）；用户被删后仍保留 |
| `actor_display_name` | TEXT NOT NULL DEFAULT '' | 事件发生时的显示名**快照**；登录失败等没有身份时为空串 |
| `method` | TEXT NOT NULL | HTTP 方法：`POST` / `PUT` / `PATCH` / `DELETE` |
| `path` | TEXT NOT NULL | 请求路径（不含查询串） |
| `status_code` | INTEGER NOT NULL | 响应状态码 |
| `client_ip` | TEXT NOT NULL DEFAULT '' | 来源 IP |
| `request_id` | TEXT NOT NULL DEFAULT '' | 请求 ID，可与后端日志对照 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；匿名登录失败为 NULL；用户被删后置 NULL，行保留 |

索引：`idx_operation_audits_created_at (created_at)`、`idx_operation_audits_username (actor_username)`。

⚠️ **只追加不改写**：`updated_at` / `updated_by` 与写入时一致，仅为遵守全表约定。
审计记录写入失败时接口返回 500，不静默丢失审计；保留期清理由后台协程每 24 小时执行一次，
启动时也会先执行一次。

### 2.12 `ops_metric_samples` —— 运行指标采样

记录本进程的资源占用（系统运维页的曲线），按 `ops.metrics_retention_days` 定期清理。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `sampled_at` | INTEGER NOT NULL | 采样时刻（unix 秒） |
| `cpu_percent` | REAL NOT NULL | 进程占用的 CPU 百分比，单核为 100 |
| `mem_bytes` | INTEGER NOT NULL | 进程向操作系统申请的内存总量（字节） |
| `created_at` | INTEGER NOT NULL | 落库时刻 |

索引：`idx_ops_metric_samples_sampled_at (sampled_at)`。

⚠️ 这张表由采集协程写入，**没有操作者**，因此不带 `created_by` / `updated_by`，
也不带 `updated_at`（行只追加，不改写）。

## 3. 种子数据
迁移 `0001_init.sql` 之后插入两个内置角色：

| key | name | builtin |
|---|---|---|
| `admin` | 系统管理员 | 1 |
| `user` | 普通用户 | 1 |

`admin` 的权限范围：用户管理、角色管理、系统设置写入、存储迁移、删除任何人的文件。
`user` 的权限范围：登录、自己的令牌、自己的文件、改自己的口令。

**角色是数据不是代码**——`user_roles` 关联表让「一个用户多个角色」成立，
上层业务项目可以在此之上再加角色，不需要改基座。

## 4. 三方言差异

| | sqlite | postgres | mysql |
|---|---|---|---|
| 占位符 | `?` | `$1 $2` | `?` |
| 自增主键 | `INTEGER PRIMARY KEY AUTOINCREMENT` | `BIGSERIAL PRIMARY KEY` | `BIGINT AUTO_INCREMENT PRIMARY KEY` |
| 插入取 id | `RETURNING id` | `RETURNING id` | `LastInsertId()` |
| upsert | `ON CONFLICT (…) DO UPDATE` | `ON CONFLICT (…) DO UPDATE` | `ON DUPLICATE KEY UPDATE` |
| TEXT 主键 | OK | OK | **必须 VARCHAR(191)** |
| BLOB | `BLOB` | `BYTEA` | `LONGBLOB` |
| 布尔 | `INTEGER` 0/1 | `BOOLEAN` | `TINYINT` 0/1 |

### 4.1 占位符重绑

`sql.Tx` **不会**自动 Rebind——PostgreSQL 需要 `$1` 形式的占位符，裸 `?` 会直接语法报错。
所以基座里**一律用 `store.Tx` 而不是裸 `*sql.Tx`**。

`Dialect.Rebind` 在改写时**跳过字符串字面量里的问号**，否则 `LIKE '%?%'` 会被改坏。

跳过范围必须包含**注释**与**转义**，否则占位符编号会错位——错位不是报错，
是**实参绑到错误的位置**（静默的数据错误）：

- `--` 行注释与 `/* */` 块注释里的 `?` 不是占位符，不能占用编号；
- 字符串字面量里的 `\'`（反斜杠转义）不结束字面量——否则后面的 `?`
  会被误判成占位符；
- `''`（SQL 标准的引号加倍）表示一个字面量里的单引号，不结束字面量。

⚠️ **`Rebind` 只支持「整条查询都用 `?`」的写法**。混用显式 `$N` 会静默换列：
postgres 按**编号**绑定实参（`$1` = 第 1 个实参），而 `Rebind` 给 `?` 编号时只看自己数出来的 `?`，
**不会**重编已经存在的 `$N`——`SELECT ? AS a, $1 AS b` 会被改成 `SELECT $2 AS a, $1 AS b`，
两列的值对调。基座的 SQL 一律用 `?`。

⚠️ 反斜杠是不是转义符**按方言而异**（实测）：

| | 普通 `'...'` 里 `\` | `E'...'` 前缀 | `--` 行注释 | `/* */` 块注释 | `$$` 美元引号 |
|---|---|---|---|---|---|
| postgres | **普通字符**（`standard_conforming_strings=on`） | 启用转义 | 总是注释 | 支持，可嵌套 | 支持 |
| mysql | **转义符** | 无此语法 | 需后接空白或行尾 | 不支持 | 无 |
| sqlite | 普通字符 | 无此语法 | 到行尾 | 不支持 | 无 |

把 mysql 的规则用到 postgres 上会**静默改写字面量内容**（`'a\'` 在 postgres 里是 `a\`，
反斜杠不是转义），并让占位符编号错位——实参绑到错误的位置，不报错。

### 4.2 三个方言坑

**TEXT/BLOB 列不能做主键**：

```
Error 1170 (42000): BLOB/TEXT column 'version' used in key specification without a key length
```

所以 `schema_migrations.version` 在 MySQL 下用 `VARCHAR(191)`——utf8mb4 下 191 字符 = 764 字节，
在 InnoDB 索引前缀上限里装得下。sqlite / postgres 保持 `TEXT`。

**TEXT/BLOB 列不能带 DEFAULT**：

```
Error 1101 (42000): BLOB, TEXT, GEOMETRY or JSON column 'x' can't have a default value
```

MySQL 5.7 只对**空串**默认值放行，且放行的方式是**静默丢弃**——
`SHOW CREATE TABLE` 里看不到那个 DEFAULT，表和脚本对不上；
严格模式（`STRICT_TRANS_TABLES`，生产环境默认值）下空串默认值同样报 Error 1101。
非空字面量默认值（如 `DEFAULT 'local'`）在**任何**模式下都直接报错。

所以 MySQL 下凡是**带 DEFAULT** 或**被唯一键 / 主键约束**的列，一律 `VARCHAR(191)`。

**pgx 驱动不实现 `LastInsertId`**：

```
LastInsertId is not supported by this driver
```

调用它会返回错误——行插进去了、调用方却拿到错误。表现是「创建用户接口报 500，但用户其实已经建好了」。
所以 postgres 与 sqlite 走 `RETURNING id`，MySQL 走驱动的 `LastInsertId`。

### 4.3 SQLite 单写者

SQLite 只能单写者：多连接会随机 `SQLITE_BUSY`，且 `busy_timeout` 对写锁竞争不生效。
所以 sqlite 方言下连接池强制 `maxOpen=1, maxIdle=1`（该强制优先于 `database.max_*_conns` 设置项）。

## 5. 迁移机制

- 迁移文件是**按方言分目录**的 `.sql`，`go:embed` 进二进制。
- 文件名 `NNNN_描述.sql`，按名字**字典序**排序执行。
- 已执行的版本、当时的脚本内容校验和记在 `schema_migrations(version, applied_at, checksum)` 表里。
- **每个文件只应用一次**。已应用的文件不许再改内容：校验和与账本里记的不一致 → 直接报错，
  要求新增一个迁移文件。校验和按**替换前缀前的原始脚本**计算，所以改 `database.table_prefix`
  不会让既有迁移记录的校验和发生变化。

  为什么不靠重跑补齐：重跑只对 `CREATE TABLE IF NOT EXISTS` 生效——
  给既有表加列、改类型这类变更永远补不上，而校验和已经被更新成新值，
  结构漂移就此被静默吞掉：实例照常启动，写接口却在报「no such column」。
  校验和在这里的作用是**把「已应用的文件被改过」变成显式错误**，而不是自动修复。

- 迁移语句必须**幂等**（MySQL 无事务性 DDL，失败重跑要安全），并且「补列」语句遇到
  「列已存在」→ 当作已完成。为什么允许：MySQL / sqlite 都不支持
  `ALTER TABLE ... ADD COLUMN IF NOT EXISTS`，而「列已存在、内容正确」正是这条语句要的终态；
  这条豁免救的是**半成品库**（迁移跑到一半失败，重跑时不能因为「列已存在」永远卡住）。
  **只**放宽这一种——其它语句报「已存在」是真问题（表重复、索引重复），必须暴露出来。

- 执行 SQL 时统一替换表名（与占位符 `?` 改写同一套词法边界，见 `store.renderSQL`）；
  文件内容与逻辑表名保持不变。

- 执行迁移失败时**不会**记版本号，所以下次启动会重跑这一条。

## 6. 迁移文件清单

| 版本 | 内容 |
|---|---|
| `0001_init.sql` | `users` / `roles` / `user_roles` / `user_tokens` / `system_settings` / `files` / `file_contents` / `storage_migration_runs` / `file_migration_staging` / `site_icon` / `operation_audits` / `ops_metric_samples`；**所有业务表都带 `created_at` / `updated_at` 与 `created_by` / `updated_by`**（例外：`ops_metric_samples` 由采集协程写入，无操作者列）；插入两个内置角色 |

`schema_migrations` 表由**迁移执行器自己**建（见 §5），不写在 `.sql` 文件里——
它是执行器的账本，不是业务表。锚点表 `lc_meta` 同样由执行器建（固定不带前缀），
记录实际使用的表前缀；配置前缀与记录不符时拒绝启动。

后续基座内的变更追加 `0002_xxx.sql`、`0003_xxx.sql`……，**三方言各写一份**。
**不要改已应用的文件**——校验和一变，实例启动就会报错要求新增迁移文件（见 §5）。

## 7. 表与字段的中文注释

三方言的注释落地方式**不一样**，但语义一致——同一张表、同一列在三个库里的说明是同一句话：

| 方言 | 落地方式 | 怎么看到 |
|---|---|---|
| postgres | `COMMENT ON TABLE / COLUMN` 语句 | `psql \d+ 表名` 的 Description 列 |
| mysql | 列定义内 `COMMENT '…'` + 建表末尾 `COMMENT='…'` | `SHOW FULL COLUMNS FROM 表名`、`SHOW TABLE STATUS` |
| sqlite | **不支持**，只以 `--` 行尾注释写在 `.sql` 文件里 | 看 `0001_init.sql` 源文件 |

⚠️ **mysql 的列定义里 `COMMENT` 必须在 `CHECK` 之前**：
`COLUMN ... CHECK(...) COMMENT '…'` 是语法错误（Error 1064），写成 `COLUMN ... COMMENT '…' CHECK(...)` 才通。

