# 05 · 文件存储

## 1. 定位

基座提供**通用文件存储服务**：三种后端、一套接口、一个 HTTP API。
上层业务项目（镜像仓的 blob、AI 平台的文件、报表附件……）直接用它，不必各写一套。

```
service/file/  ──►  storage.Storage（接口）
                       ├─ local.Local   本地文件系统
                       ├─ db.DB         数据库 BLOB
                       └─ s3.S3         S3 兼容对象存储
```

## 2. 接口

```go
// Storage 是文件存储的统一抽象。
type Storage interface {
    // Driver 返回后端名（local | db | s3）。
    Driver() string

    // Put 写入内容，返回内容寻址的键。后端里已有同样内容时不重复写，
    // 返回的 Blob.Created 为假。
    Put(ctx context.Context, r io.Reader, size int64, meta PutMeta) (Blob, error)

    // Get 打开对象读取。
    Get(ctx context.Context, key string) (io.ReadCloser, error)

    // Delete 删除对象。
    Delete(ctx context.Context, key string) error

    // Stat 返回对象元信息（大小、摘要）。
    Stat(ctx context.Context, key string) (ObjectInfo, error)

    // List 列出对象前缀下的键。
    //
    // ⚠️ 回调式，不是返回切片：后端可能有几百万个对象，
    // 返回切片 = 全部攒进内存。回调返回错误就停止遍历并把错误返回。
    List(ctx context.Context, prefix string, fn func(key string) error) error

    // Close 释放资源。
    Close() error
}

// Blob 是写进后端后的一份字节。
type Blob struct {
    Key            string // 对象键，由内容摘要决定
    ChecksumSHA256 string // 内容摘要（sha256，小写十六进制）
    Size           int64  // 实际写入的字节数
    Created        bool   // 为假表示这份字节此前已在后端里，本次没有重复写
}

// PutMeta 是写入对象时附带的上下文。
type PutMeta struct {
    // ActorID 是操作者，写进字节所在行的审计列；nil = 无操作者。
    ActorID *int64
}
```

⚠️ **`Put` 不再接受键**：键由内容摘要决定，后端自己算（§3.4）。
调用方拿回 `Blob.Key` 写进 `files.storage_key`。

**元数据不进后端**——文件名、内容类型、大小、摘要、属主都在 `files` 表里
（表名可带 `database.table_prefix` 前缀，见 [03-data-model.md](./03-data-model.md) §2）。
后端只管字节。这样换后端时元数据跟着数据库走，不丢。

## 3. 三个后端

### 3.1 `local` —— 本地文件系统

```
根目录（storage.local.root，默认 /data/files）
└── <摘要前两位>/<摘要>
```

- 对象键**由内容摘要生成**，不用原始文件名——原始文件名可能含 `/`、`..`、控制字符，
  直接拼路径就是路径穿越。
- 后端**自己再校验一遍**键：不含 `..` 段、不以 `/` 开头、拼出来的路径不得逃出根目录。
  键会进数据库（`files.storage_key`），只靠"生成它的代码守规矩"是不够的。
- ⚠️ **键校验挡不住符号链接**：根目录里若有一个指向外部的符号链接目录，
  拼出来的路径**词法上**仍在根目录之下，**OS 解析符号链接后落在根目录之外**。
  ⇒ 落盘路径必须**逐段解析**：从根目录往下检查每一段是不是符号链接，
  是就拒绝（对象本身是符号链接同样拒绝）。
  这条**在后端内部**做，不靠调用方守规矩——调用方只能提供键，提供不了目录。
- 写入走**临时文件 + `fsync` + 原子 rename**（`internal/fsatomic`），
  避免进程崩在写一半时留下半个文件。
- 目录权限 `0755`，文件 `0644`。
- 判重时**比大小**：键底下的文件大小对不上（截断、被外部改过）就按内容重写一遍修好。
  不重算摘要——那要把整个文件再读一遍，正好抵消去重省下的那次写。

### 3.2 `db` —— 数据库

- 字节存 `file_contents(checksum_sha256, data)`，主键就是内容摘要。
- 同一份内容在库里只存一份，多个 `files` 行共享它。
- 这一行**不挂**在某个 `files` 行上（没有外键），删文件行不会连带删字节——
  删文件行的事务里数还有没有别的文件行引用它，引用归零才把这一行删掉（见 §3.4）。
- 适合小文件（几 MB 以内）与「文件量不大但要求事务一致」的部署。

⚠️ **大文件不要用 db 后端**：它会让数据库膨胀到难以备份与迁移。
基座不设硬上限（上限由部署方自己判断），但设置页对该后端给提示。

### 3.3 `s3` —— 对象存储

S3 兼容：MinIO / 阿里云 OSS / 腾讯云 COS / AWS S3 / Cloudflare R2。

```jsonc
{
  "endpoint": "https://minio.example.com",
  "region": "us-east-1",
  "bucket": "lc-base-files",
  "path_style": true,       // MinIO 必须 true；S3 通常 false
  "access_key": "",         // 与 secret_key 同时留空 = 走环境变量 / 实例角色凭证链
  "secret_key": ""
}
```

- 两把钥匙要么同时配置，要么同时留空：留空时按环境变量与实例角色（IAM）凭证链取凭据，
  只填一把视为配置错误。
- `secure` 由 endpoint 的 scheme 推导（`https` → true），**不单独配**——
  让用户再填一次就是两处可能打架的配置。
- 对象键 `<摘要前两位>/<摘要>`，不带扩展名。

### 3.4 重复内容只存一份

三个后端都用**内容寻址**：对象键由内容的 sha256 摘要决定，
所以同一份内容永远落在同一个键上。

- 上传时后端先算出摘要，再看这个键在不在：
  在 ⇒ **不重复写**，直接复用那份字节；不在 ⇒ 写入。
- `files` 表每次上传照常建**自己的行**（文件名、属主各自独立），
  多行可以指向同一个键——`files.storage_key` 因此不是唯一的。
- 删除文件时**先删文件行，再删字节**：引用数在删行的那个事务里数，
  删完就没有别的文件行指着这份字节了，这时删字节不会删掉别人还在用的那份。
  `db` 后端的字节就是 `file_contents` 那一行，跟文件行同事务删掉；
  `local` / `s3` 的字节不在库里，事务提交后删——删不掉就成了一份没人引用的字节，
  清理孤儿对象能回收。
- 上传失败（字节写进去了、文件行没建成）时**不删字节**：另一次上传同样的内容
  可能刚好建了行指着这份字节，删了别人的文件就读不出来。
  这份字节没有文件行引用，清理孤儿对象能回收。
- 去重是**后端内**的：`local` 与 `s3` 的键空间是分开的，同名键不是同一个对象。
  存储迁移会把字节搬到目标后端，搬过去之后目标后端里也只有一份。

⚠️ `s3` 后端为了在写之前拿到摘要，会先把内容落到**临时文件**再上传：
键定不下来就没法判断这份内容是不是已经在桶里，流式直传会把同样的内容写第二遍。

⚠️ `s3` 后端判重时**查不到对象不等于上传失败**：查询出错（权限不足、桶没建好、
网络抖动）时照样写——键由内容摘要决定，写同一个键就是同一份字节，
多写一次只是多花一次带宽；而因为查不到就拒绝写，
会让只给了写权限、没有查权限的凭据彻底传不了文件。
这种降级会记一条日志。

## 4. HTTP API

| 端点 | 权限 | 说明 |
|---|---|---|
| `POST /api/v1/files` | **管理员** | 上传（multipart，字段名 `file`） |
| `GET /api/v1/files` | **管理员** | 列表（分页） |
| `GET /api/v1/files/{id}` | **管理员** | 元信息 |
| `GET /api/v1/files/{id}/content` | **管理员** | 下载 |
| `DELETE /api/v1/files/{id}` | **管理员** | 删除 |

### 4.1 权限细节

- **文件是管理员的功能**：上传 / 下载 / 列表 / 删除一律要 `admin` 角色。
  普通用户看不到文件入口，接口也直接 403。
- ⚠️ **头像不走这条链路**：头像有自己的端点
  （`POST /api/v1/auth/avatar`、`GET /api/v1/users/{id}/avatar`），
  登录即可，与文件管理无关。
- 上层项目要给普通用户开文件能力时，在自己的 service 层加——
  基座这边不预留「登录即可」的开关。

### 4.2 上传

```
POST /api/v1/files
Content-Type: multipart/form-data

file=<二进制>
```

响应 `201`：

```jsonc
{
  "id": 12,
  "filename": "report.pdf",
  "content_type": "application/pdf",
  "size_bytes": 204800,
  "checksum_sha256": "9f86d0…",
  "backend": "local",
  "created_at": 1795835000,
  "updated_at": 1795835000,
  "created_by": 1,
  "created_by_name": "",
  "updated_by": 1,
  "updated_by_name": ""
}
```

⚠️ 上传响应是 `*domain.File` 的完整 JSON（含四个操作者字段与 `updated_at`）；
`storage_key` 带 `json:"-"`，**永不出 API**。

⚠️ **`created_by_name` / `updated_by_name` 在上传响应里恒为空串**：上传路径直接返回
内存里的行，只有读路径（`GET /api/v1/files` 列表与详情）才 JOIN `users` 带出用户名。
字段集合与 [07-api.md](./07-api.md) §8.1 的列表项一致，**只有这两个取值不同**。

### 4.3 下载

`GET /api/v1/files/{id}/content` 直接返回字节流，
`Content-Disposition: attachment; filename*=UTF-8''<pct-encoded>`（RFC 5987，支持中文名）。

### 4.4 存储键的生成

对象键**永远由服务端按内容摘要生成**（`<摘要前两位>/<摘要>`），
用户提供的文件名只作为**元数据**存在 `files.filename`。
下载时用它作 `Content-Disposition`，不影响存储路径。

## 5. 换后端与迁移工具

⚠️ 与镜像仓不同：镜像仓的 blob 存储是**锁定不可改**的（改配置会让已存在的 blob 失联）。
基座允许换后端，代价是**必须把旧文件搬过去**——所以配套一个迁移工具。

### 5.1 两个概念必须分清

| | 含义 |
|---|---|
| `storage.driver` 设置项 | **当前默认后端**，新文件往哪写 |
| `files.backend` 列 | **这个文件实际在哪**，读的时候按它走 |

迁移期间两者会短暂不一致。这正是「读永远按行里的 `backend` 走」的意义：
迁移中途也能正常读到旧文件，不存在「一半文件读不到」的窗口。

### 5.2 迁移端点

```
POST /api/v1/admin/storage/migrate
{
  "target_driver": "s3",
  "s3": {
    "endpoint": "https://…", "region": "…", "bucket": "…", "path_style": true,
    "access_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
    "secret_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
  }
}
```

S3 两把钥匙**只收加密信封**（协议与登录口令同一套，见 [04-auth.md](./04-auth.md) §5.1），
明文 `access_key` / `secret_key` 出现在请求里直接 `400 invalid_request`。
绑定标识固定为 `storage-migrate:storage.s3.access_key` 与
`storage-migrate:storage.s3.secret_key`（前后端逐字一致）。
两个信封要么都给、要么都不给（都不给 = 走环境变量 / 实例角色）；只给一个 `400 invalid_request`。

迁到 `local` 时界面上的根目录预填 `GET /api/v1/admin/storage/status` 的 `local_root`：
默认根目录是 `<dataDir>/files`，跟着 `LC_DATA_DIR` 走，前端自己算不出来。
当前后端已是 `local` 时迁移没有意义（目标与当前相同会被拒），预填只在从 `s3` / `db` 迁回 `local` 时用得上。

迁到 `s3` 前先测连通性：

```
POST /api/v1/admin/storage/test-target
{ "target_driver": "s3", "s3": { …同 migrate 的 s3 段… } }
```

后端往目标桶里写一个测试对象→读回→删掉。迁移界面要求先测通才放行发起迁移；
参数一改，上一次测试结果就作数（测的是另一组地址与凭据）。
探测失败按错误码分开：`storage_s3_unreachable`（连不上）与 `storage_s3_auth_failed`（钥匙不对），
两者处置方式不同，不能笼统报「迁移失败」。
参数没填全（缺 endpoint 或 bucket、只给一把钥匙）回 `400 invalid_request`。
只有 `s3` 需要这一步：`local` 与 `db` 迁不上去会在第一个文件上直接失败，原因已经清楚。

**两阶段**，顺序不能反：

```
阶段 1（复制，逐个文件）
  在 storage_migration_runs 建一行（status=running，总数=files 表行数）
  按 file_migration_staging 已有的记录跳过（断点续跑）
  遍历 files 表每一行
    ├─ 按行里的 backend 打开源后端，读出字节
    ├─ 算 sha256，与行里的 checksum_sha256 比对
    │   └─ 不一致 → 立即中止（源数据已损坏，不能拿它当迁移源）
    ├─ 写入目标后端（键按内容摘要生成；同一份内容在目标后端只写一次）
    ├─ 读回目标后端，重新算 sha256
    │   └─ 不一致 → 立即中止（目标写入有问题）
    └─ 写入 file_migration_staging（file_id, run_id, new_storage_key, checksum）

阶段 2（切换，一个数据库事务）
  BEGIN
    UPDATE files SET backend = <target>, storage_key = staging.new_storage_key
      WHERE id IN (SELECT file_id FROM file_migration_staging WHERE run_id = ?)
    UPDATE system_settings SET value = <target_driver> WHERE key = 'storage.driver'
  COMMIT
  UPDATE storage_migration_runs SET status='done', finished_at=? WHERE id = ?
  DELETE FROM file_migration_staging WHERE run_id = ?
```

阶段 2 的两条 UPDATE 必须在**同一个事务**里：切了一半的状态（设置说 s3、行还指着 local）会让
读路径去错误的后端找文件。

提交后还要把当前生效配置同步写回 `application.yaml`（凭据仍按密文落盘，写前自动备份）：
否则表里已经切了后端，配置文件却还指着旧后端，运维看配置或重启前核对都会被误导。
写配置文件失败要返回错误，不能报迁移成功却留下旧配置。

运行记录与暂存的清理在**提交之后**做：它们只是"这次迁移结束了"的记账，不参与那个危险。
放进事务里的话，记账失败就要把已经切好的后端一起回滚——数据没坏，却白搬一遍。

### 5.3 失败处理

- 阶段 1 失败 → **中止**，`files` 表与 `storage.driver` **完全不动**，
  已复制的对象留在目标后端（孤儿，下次迁移会覆盖同键）。
  `storage_migration_runs.status='failed'`，`error` 记第一个失败的文件 id 与原因。
- 阶段 2 失败 → 事务回滚，两处都不动。
- **绝不**在复制过程中就把 `storage.driver` 切过去。

### 5.4 清理旧对象

迁移成功后，旧后端里的对象**不自动删**——删操作不可逆，且旧后端可能还有别的用途。
提供独立的清理端点：

```
POST /api/v1/admin/storage/purge-orphans
```

它扫描旧后端里**不再被 `files` 表引用**的对象并删除，返回删除清单。

⚠️ **「孤儿」的判定分两种后端，两种不是同一个东西**：

| 后端 | 孤儿判定 | 为什么 |
|---|---|---|
| local / s3（**键式**） | 对象的**键**在这个后端的 `files` 行里没有对应 | 迁移阶段 2 已经把 `files` 行的 `backend` 换成新后端 → 旧后端里的旧键不再被引用 → 是孤儿 |
| db（**摘要式**） | `file_contents` 行没有 `backend='db'` 的 `files` 行引用它 | db 后端按内容摘要持有字节，迁移后 `files.backend` 指向新后端 → 这一行字节不再被 db 后端持有 → 是孤儿 |

⚠️ **键式与 db 的差别不是措辞问题**：
- 键式后端的对象**没有**元数据行，它的身份**就是键** → 键不在表里 = 没人引用它。
- db 后端的字节**有**元数据行（`files`），只是**持有的后端**换了 →
  那一行 `files` 还在，但 db 不再持有它了。
  ⇒ 删的是 `file_contents` 里的**字节**，**不是** `files` 行。

⚠️ 无论哪种后端，**都不删任何仍被 `files` 表引用的对象**。
迁移到别的后端后，`files.backend` 已经指向新后端，`file_contents` 的旧行成了孤儿——
清理端点删掉它们。

### 5.5 备份配置调整页的「迁移数据」

§5.2 的迁移工具是**换后端**：复制对象，然后把 `files` 行的键换掉、把默认后端切过去。
备份配置调整页的「迁移数据」是**另一回事**：它不换后端、不动 `files` 表，
只是把文件对象按**同一个键**复制一份到备份配置指向的那个存储里。

| | 换后端（§5.2） | 迁移数据（§5.5） |
|---|---|---|
| 目标 | 任意后端 | 备份配置里写好的那个 |
| `files` 表 | 换成目标后端的键 | **完全不动** |
| `storage.driver` | 切过去 | **不动** |
| 用途 | 把文件搬到新后端 | 回滚到新备份配置后，实例读得到这些文件 |

复制前核对源摘要，写完读回重算摘要：两处对不上就报错。
存储后端是 `db` 时没有独立对象可复制（字节在数据库里，随数据库迁移一起搬）。

端点与字段见 [07-api.md](./07-api.md) §10.7。

## 6. 存储连通性探测

setup 阶段的「测试连接」：

| 后端 | 测什么 |
|---|---|
| `local` | 根目录存在且**可写**（写一个临时文件再删） |
| `db` | 建一张临时表（`file_contents` 的探测表）再删 |
| `s3` | 写一个临时对象 → 读回 → 删掉（桶不存在时写入必然失败，测的仍是「这个后端能不能用」） |

## 7. 完整性

- 每个文件都存 `checksum_sha256`（内容摘要）。
- **下载时不做摘要校验**——每次下载都算 SHA-256 会把带宽吃光。
  摘要在**迁移时**逐个校验（§5.2），那是一次性的、必须准确的时刻。
- 摘要用途：迁移校验、去重判断、给上层项目做「内容是否变化」的判断。
