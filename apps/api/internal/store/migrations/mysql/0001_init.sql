-- lc-base 初始表结构（MySQL 方言）
-- 约定：时间戳统一存 unix 秒（BIGINT），布尔存 0/1（TINYINT）。
--
-- 注意：TEXT 列的两条硬约束（MySQL 5.7 实测）：
--   1. TEXT 列不能出现在 UNIQUE / PRIMARY KEY 里（Error 1170）；
--   2. TEXT 列不能带 DEFAULT：
--      - 任何**非空**字面量默认值（DEFAULT 'local'）一律 Error 1101，
--        与 sql_mode 无关——非严格模式同样直接报错；
--      - 只有**空串**默认值（DEFAULT ''）在非严格模式下建表成功，
--        但 DEFAULT 会被**静默丢弃**（SHOW CREATE TABLE 里看不到它）；
--        严格模式（STRICT_TRANS_TABLES）下空串默认值同样 Error 1101。
--      分界是「空串 vs 非空字面量」，不是「严格 vs 非严格」。
--   所以凡是被唯一键 / 主键约束、或带 DEFAULT 的列一律用 VARCHAR(191)
--   （utf8mb4 下 191 字符 = 764 字节，在 InnoDB 索引前缀上限里装得下）。
--
-- 注意：MySQL 5.7 只解析 CHECK 约束、**不执行**：
--   users.source 与 storage_migration_runs.status 的取值范围在 MySQL 上
--   没有数据库层保证，写这两列的代码路径要自己校验。
--
-- 注意：MySQL 不支持 CREATE INDEX IF NOT EXISTS，索引一律写在建表语句里
--   （CREATE TABLE IF NOT EXISTS 保证了整体幂等）。
--
-- 表与字段的中文说明用 COMMENT 写进库，SHOW CREATE TABLE 能直接看到。

-- 账户：登录名、口令散列、头像与二次认证信息。
CREATE TABLE IF NOT EXISTS users (
  id            BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '用户 ID',
  username      VARCHAR(191) NOT NULL UNIQUE COMMENT '登录名，全局唯一',
  password_hash TEXT         NOT NULL COMMENT 'bcrypt 散列；LDAP 账号存哨兵串 !no-local-password!',
  source        VARCHAR(191) NOT NULL DEFAULT 'local' COMMENT '账号来源：local | ldap' CHECK(source IN ('local','ldap')),
  display_name  VARCHAR(191) NOT NULL DEFAULT '' COMMENT '显示名',
  email         TEXT         COMMENT '邮箱，可空（不做邮件验证）',
  disabled      TINYINT      NOT NULL DEFAULT 0 COMMENT '是否禁用账号' CHECK(disabled IN (0,1)),
  -- 头像文件引用；MySQL 上不建外键，文件被删时由 store.DeleteFile 显式置 NULL。
  avatar_file_id BIGINT      NULL COMMENT '头像文件 ID；NULL = 没有头像',
  -- TOTP 密钥的密文（enc:v1:）；NULL = 没绑过认证器。
  mfa_secret    TEXT         COMMENT 'TOTP 密钥密文；不出现在任何 API 响应里',
  mfa_bound_at  BIGINT       NULL COMMENT '绑定认证器的时间（unix 秒）；NULL = 没绑过',
  -- 管理员指定的二次认证策略：'' = 未指定，mfa / email = 强制通道，disabled = 强制关闭。
  twofa_policy  VARCHAR(16)  NOT NULL DEFAULT '' COMMENT '二次认证策略：空 = 未指定，mfa / email = 强制通道，disabled = 强制关闭',
  created_at    BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at    BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  created_by    BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by    BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  KEY idx_users_disabled (disabled),
  CONSTRAINT fk_users_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_users_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='账户：登录名、口令散列、头像与二次认证信息';

-- 角色：权限的载体。基座只写入 admin 与 user 两个内置角色。
CREATE TABLE IF NOT EXISTS roles (
  id          BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '角色 ID',
  `key`       VARCHAR(191) NOT NULL UNIQUE COMMENT '角色标识：admin | user',
  name        TEXT         NOT NULL COMMENT '显示名',
  description VARCHAR(191) NOT NULL DEFAULT '' COMMENT '说明',
  builtin     TINYINT      NOT NULL DEFAULT 0 COMMENT '是否内置角色（内置角色不可删除）' CHECK(builtin IN (0,1)),
  created_at  BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at  BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  created_by  BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by  BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  CONSTRAINT fk_roles_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_roles_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='角色：权限的载体。基座只写入 admin 与 user 两个内置角色';

-- 用户与角色的关联：一个用户可以有多个角色。
CREATE TABLE IF NOT EXISTS user_roles (
  user_id    BIGINT NOT NULL COMMENT '用户 ID',
  role_id    BIGINT NOT NULL COMMENT '角色 ID',
  created_at BIGINT NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at BIGINT NOT NULL COMMENT '更新时间（unix 秒）',
  created_by BIGINT NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by BIGINT NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  PRIMARY KEY (user_id, role_id),
  KEY idx_user_roles_role (role_id),
  CONSTRAINT fk_user_roles_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_user_roles_role FOREIGN KEY (role_id) REFERENCES roles(id)  ON DELETE CASCADE,
  CONSTRAINT fk_user_roles_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_user_roles_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户与角色的关联：一个用户可以有多个角色';

-- 用户访问令牌：原始令牌只在创建时返回一次，库里只存散列。
CREATE TABLE IF NOT EXISTS user_tokens (
  id           BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '令牌 ID',
  user_id      BIGINT       NOT NULL COMMENT '所属用户 ID',
  name         TEXT         NOT NULL COMMENT '令牌名称（用户自取）',
  token_hash   VARCHAR(191) NOT NULL UNIQUE COMMENT 'sha256(原始令牌) 的 hex；永不出 API',
  token_prefix TEXT         NOT NULL COMMENT '展示用前缀，如 lc_a1b2c3',
  scope        VARCHAR(191) NOT NULL DEFAULT 'readwrite' COMMENT '权限范围：readonly | readwrite，建完不能改',
  created_at   BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  expires_at   BIGINT       COMMENT '过期时间（unix 秒）；NULL = 永久有效',
  last_used_at BIGINT       COMMENT '最近一次使用时间（unix 秒）；NULL = 没用过',
  updated_at   BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  created_by   BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by   BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  KEY idx_user_tokens_user (user_id),
  CONSTRAINT fk_user_tokens_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_user_tokens_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_user_tokens_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户访问令牌：原始令牌只在创建时返回一次，库里只存散列';

-- 设置项：键值对存储，值是 JSON 编码的字符串。
CREATE TABLE IF NOT EXISTS system_settings (
  `key`      VARCHAR(191) NOT NULL PRIMARY KEY COMMENT '设置项键，如 logging.level',
  `value`    TEXT         NOT NULL COMMENT 'JSON 编码的值',
  created_at BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  created_by BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_at BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  updated_by BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  CONSTRAINT fk_system_settings_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_system_settings_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='设置项：键值对存储，值是 JSON 编码的字符串';

-- 文件元数据：只存元数据，字节由 backend 指向的后端持有。
-- 文件元数据：每次上传一行，只存元数据；字节由 backend 指向的后端持有。
-- storage_key 是内容寻址的键（<摘要前两位>/<摘要>）：同一份内容永远落在同一个键上，
-- 因此多行 files 可以共享同一份字节，重复上传不会落第二份。
CREATE TABLE IF NOT EXISTS files (
  id              BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '文件 ID',
  storage_key     VARCHAR(191) NOT NULL COMMENT '对象在后端里的键（内容寻址），可被多行共享',
  backend         TEXT         NOT NULL COMMENT '实际持有字节的后端：local | db | s3' CHECK(backend IN ('local','db','s3')),
  filename        TEXT         NOT NULL COMMENT '原始文件名',
  content_type    VARCHAR(191) NOT NULL DEFAULT 'application/octet-stream' COMMENT 'MIME 类型',
  size_bytes      BIGINT       NOT NULL COMMENT '字节数',
  checksum_sha256 VARCHAR(191) NOT NULL COMMENT '内容摘要，迁移后逐字节校验用',
  created_by      BIGINT       NULL COMMENT '上传者用户 ID；用户被删后置 NULL，文件保留',
  updated_by      BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  created_at      BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at      BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  KEY idx_files_created_by (created_by),
  KEY idx_files_storage_key (storage_key),
  KEY idx_files_checksum_sha256 (checksum_sha256),
  CONSTRAINT fk_files_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_files_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='文件元数据：每次上传一行，只存元数据；字节由 backend 指向的后端持有';

-- 文件字节：只有 backend = db 的文件才有这一行，按内容摘要共享：
-- 同一份内容在库里只存一份，多个 files 行指向它。
-- 主键是内容摘要，只能是 VARCHAR：TEXT 不能进主键（Error 1170）。
CREATE TABLE IF NOT EXISTS file_contents (
  checksum_sha256 VARCHAR(191) NOT NULL PRIMARY KEY COMMENT '内容摘要：同一份字节只存一份',
  data            LONGBLOB    NOT NULL COMMENT '文件内容',
  created_at      BIGINT      NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at      BIGINT      NOT NULL COMMENT '更新时间（unix 秒）',
  created_by      BIGINT      NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by      BIGINT      NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  CONSTRAINT fk_file_contents_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_file_contents_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='文件字节：只有 backend = db 的文件才有这一行，按内容摘要共享';

-- 存储迁移运行记录：一次「把文件搬到另一个后端」的进度。
CREATE TABLE IF NOT EXISTS storage_migration_runs (
  id             BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '运行 ID',
  from_driver    TEXT         NOT NULL COMMENT '源后端',
  to_driver      TEXT         NOT NULL COMMENT '目标后端',
  status         TEXT         NOT NULL COMMENT '状态：running | done | failed' CHECK(status IN ('running','done','failed')),
  total_files    BIGINT       NOT NULL DEFAULT 0 COMMENT '本次要迁的文件总数',
  migrated_files BIGINT       NOT NULL DEFAULT 0 COMMENT '已复制成功数',
  failed_files   BIGINT       NOT NULL DEFAULT 0 COMMENT '失败数',
  error          VARCHAR(191) NOT NULL DEFAULT '' COMMENT '第一个失败的原因',
  created_at     BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at     BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  finished_at    BIGINT       NULL COMMENT '结束时间（unix 秒）；NULL = 还在跑',
  created_by     BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by     BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  CONSTRAINT fk_storage_migration_runs_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_storage_migration_runs_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='存储迁移运行记录：一次「把文件搬到另一个后端」的进度';

-- 迁移暂存：记录哪些文件已搬到新键，让迁移可断点续跑。
CREATE TABLE IF NOT EXISTS file_migration_staging (
  file_id         BIGINT NOT NULL PRIMARY KEY COMMENT '文件 ID',
  run_id          BIGINT NOT NULL COMMENT '所属运行 ID',
  new_storage_key TEXT   NOT NULL COMMENT '目标后端里的新键',
  checksum_sha256 TEXT   NOT NULL COMMENT '复制时的内容摘要，供阶段 2 复核',
  migrated_at     BIGINT NOT NULL COMMENT '复制完成时间（unix 秒）',
  created_at      BIGINT NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at      BIGINT NOT NULL COMMENT '更新时间（unix 秒）',
  created_by      BIGINT NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by      BIGINT NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  KEY idx_file_migration_staging_run (run_id),
  CONSTRAINT fk_staging_file FOREIGN KEY (file_id) REFERENCES files(id) ON DELETE CASCADE,
  CONSTRAINT fk_staging_run  FOREIGN KEY (run_id)  REFERENCES storage_migration_runs(id) ON DELETE CASCADE,
  CONSTRAINT fk_file_migration_staging_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_file_migration_staging_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='迁移暂存：记录哪些文件已搬到新键，让迁移可断点续跑';

-- 站点图标（浏览器标签页 / 书签的图标）：至多一行（id = 1）。
-- 只存文件引用，字节走当前存储后端；MySQL 上不建外键，
-- 图标文件被删时由 store.DeleteFile 显式 DELETE FROM site_icon。
CREATE TABLE IF NOT EXISTS site_icon (
  id         TINYINT NOT NULL PRIMARY KEY COMMENT '固定为 1，至多一行',
  file_id    BIGINT  NOT NULL COMMENT '图标文件 ID，字节在存储后端里',
  created_at BIGINT  NOT NULL COMMENT '创建时间（unix 秒）',
  created_by BIGINT  NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_at BIGINT  NOT NULL COMMENT '更新时间（unix 秒）',
  updated_by BIGINT  NULL COMMENT '最后修改者用户 ID；NULL = 无操作者'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='站点图标：至多一行，只存文件引用，字节走存储后端';

-- 操作审计事件：记录用户的操作行为，按 audit.retain_days 定期清理。
-- 用户名与显示名是事件发生时的快照：用户被删后 created_by 置 NULL，但历史仍能看出是谁做的。
CREATE TABLE IF NOT EXISTS operation_audits (
  id             BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '事件 ID',
  actor_username VARCHAR(191) NOT NULL DEFAULT '' COMMENT '事件发生时的用户名快照',
  actor_display_name VARCHAR(191) NOT NULL DEFAULT '' COMMENT '事件发生时的显示名快照',
  method         VARCHAR(16)  NOT NULL COMMENT 'HTTP 方法：POST / PUT / PATCH / DELETE',
  path           TEXT         NOT NULL COMMENT '请求路径（不含查询串）',
  status_code    INT          NOT NULL COMMENT '响应状态码',
  client_ip      VARCHAR(64)  NOT NULL DEFAULT '' COMMENT '来源 IP',
  request_id     VARCHAR(64)  NOT NULL DEFAULT '' COMMENT '请求 ID，可与后端日志对照',
  created_at     BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at     BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  created_by     BIGINT       NULL COMMENT '操作者用户 ID；NULL = 无操作者',
  updated_by     BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  KEY idx_operation_audits_created_at (created_at),
  KEY idx_operation_audits_username (actor_username),
  CONSTRAINT fk_operation_audits_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_operation_audits_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='操作审计事件：记录用户的操作行为，按 audit.retain_days 定期清理';

-- 运行指标采样：系统运维页的 CPU / 内存曲线。
-- 只记录本进程自身的资源占用，不涉及宿主机。
-- 这张表由采集协程写入，没有操作者，因此没有 created_by / updated_by。

CREATE TABLE IF NOT EXISTS ops_metric_samples (
  id          BIGINT      NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '采样 ID',
  sampled_at  BIGINT      NOT NULL COMMENT '采样时刻（unix 秒）',
  cpu_percent DOUBLE      NOT NULL COMMENT '进程占用的 CPU 百分比，单核为 100',
  mem_bytes   BIGINT      NOT NULL COMMENT '进程向操作系统申请的内存总量（字节）',
  created_at  BIGINT      NOT NULL COMMENT '落库时间（unix 秒）',
  KEY idx_ops_metric_samples_sampled_at (sampled_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='运行指标采样：系统运维页的 CPU / 内存曲线';

-- 内置角色
INSERT IGNORE INTO roles (`key`, name, description, builtin, created_at, updated_at)
VALUES ('admin', '系统管理员', '可管理用户、角色与系统设置', 1, UNIX_TIMESTAMP(), UNIX_TIMESTAMP());
INSERT IGNORE INTO roles (`key`, name, description, builtin, created_at, updated_at)
VALUES ('user',  '普通用户',   '可使用自己的令牌与文件', 1, UNIX_TIMESTAMP(), UNIX_TIMESTAMP());
