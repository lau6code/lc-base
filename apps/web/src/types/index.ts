/** 与后端 HTTP API 对应的类型；字段名逐字取自后端 JSON tag，后端改契约时前端跟着改。 */

export type Id = number | string

export interface ApiErrorBody {
  code: string
  message: string
  /** 附加诊断细节；字符串是原始诊断原文，对象/数组是结构化计数，两种都要保留。 */
  details?: unknown
}

/** 存储迁移失败的诊断计数（details 对象）。 */
export interface StorageMigrateFailureDetails {
  target_driver?: string
  migrated?: number
  failed?: number
  bytes?: number
  switched?: boolean
}

/** 目标库里一张表的行数（details 数组）。 */
export interface TargetTableCount {
  table: string
  rows: number
}

export interface ApiErrorResponse {
  error: ApiErrorBody
}

export type UserSource = 'local' | 'ldap'

export interface User {
  id: Id
  username: string
  display_name: string
  email: string
  source: UserSource
  /** 禁用后立刻踢下线，令牌全部失效。 */
  disabled: boolean
  /** unix 秒 */
  created_at: number
  /** unix 秒 */
  updated_at: number
  roles: string[]
  /** null = 无操作者（向导建的首个管理员）。 */
  created_by: Id | null
  created_by_name: string
  /** null = 无操作者。 */
  updated_by: Id | null
  updated_by_name: string
  /** 头像文件 id；null = 没有头像。取头像走内联 avatar 端点，不能用带 attachment 的下载端点。 */
  avatar_file_id: number | null
  /** 管理员指定的二次认证策略，优先于全局模式。 */
  twofa_policy: TwoFAPolicy
  /** 绑定认证器的时间（unix 秒）；null = 没绑过。 */
  mfa_bound_at?: number | null
  /** 登录锁定截止时间（unix 秒）；0 = 未锁定，仅列表响应携带。 */
  login_locked_until?: number
}

/** 二次认证策略：空串跟随全局，disabled 强制关闭。 */
export type TwoFAPolicy = '' | 'mfa' | 'email' | 'disabled'

export interface AuthUserResponse {
  /** 登录成功用户；二次认证未过时没有该字段。 */
  user?: User
  /** 二次认证状态：空 = 登录成功。 */
  status?: 'mfa_required' | 'mfa_setup_required'
  challenge_token?: string
  channel?: 'mfa' | 'email'
  setup_token?: string
}

export interface MfaSetupInfo {
  secret: string
  otpauth_uri: string
  token?: string
}

export interface TwoFactorImpact {
  users_without_email: number
}

export interface Role {
  id: Id
  key: string
  name: string
  description: string
  builtin: boolean
  /** unix 秒 */
  created_at: number
  /** unix 秒 */
  updated_at: number
  user_count: number
  /** null = 无操作者（向导建的首个管理员）。 */
  created_by: Id | null
  created_by_name: string
  /** null = 无操作者。 */
  updated_by: Id | null
  updated_by_name: string
}

/** 令牌权限范围；建令牌时必填、无默认值，建完不能改。 */
export type TokenScope = 'readonly' | 'readwrite'

export interface UserToken {
  id: Id
  name: string
  token_prefix: string
  scope: TokenScope
  /** unix 秒 */
  created_at: number
  /** null = 永久有效。 */
  expires_at: number | null
  last_used_at: number | null
  /** null = 无操作者（向导建的首个管理员）。 */
  created_by: Id | null
  created_by_name: string
  /** null = 无操作者。 */
  updated_by: Id | null
  updated_by_name: string
}

export interface CreateTokenResult {
  /** 原始令牌值，只此一次可见。 */
  token: string
  item: UserToken
}

export type SettingTier = 'T0' | 'T1'

export type SettingSource = 'env' | 'db' | 'yaml' | 'default'

export interface SettingView {
  key: string
  value: unknown
  default: unknown
  source: SettingSource
  tier: SettingTier
  /** false = 只读（如 database.driver）。 */
  editable: boolean
  /** 被 env 钉死时给出变量名。 */
  env_var?: string
  type?: string
  enum?: string[]
  constraints?: Record<string, unknown>
  description?: string
  /** 不可编辑的原因。 */
  hint?: string
  /** unix 秒 */
  updated_at?: number
  updated_by?: Id | null
  updated_by_name?: string
  /** 密文项：后端不给值（value 恒为空串），只给 configured。 */
  secret?: boolean
  /** 密文项当前有值；留空提交 = 不改。 */
  configured?: boolean
}

export interface SettingsView {
  settings: SettingView[]
}

export interface SiteIconStatus {
  custom: boolean
  content_type?: string
  size_bytes?: number
  checksum_sha256?: string
  /** unix 秒；无自定义图标时不出现。 */
  updated_at?: number
}

export interface FileItem {
  id: Id
  filename: string
  content_type: string
  size_bytes: number
  checksum_sha256: string
  backend: string
  /** null = 无操作者（向导建的首个管理员）。 */
  created_by: Id | null
  created_by_name: string
  /** null = 无操作者。 */
  updated_by: Id | null
  updated_by_name: string
  /** unix 秒 */
  created_at: number
  /** unix 秒 */
  updated_at: number
}

export interface SetupEnvPinned {
  key: string
  env_var: string
  /** 当前生效值；密文项不给（公开端点）。 */
  value?: unknown
}

export interface IgnoredEnvPinned {
  key: string
  env_var: string
}

export interface SetupStatus {
  initialized: boolean
  /** setup 端点当前是否可用（= 未初始化）。 */
  setup_available: boolean
  require_bootstrap_token: boolean
  database_driver: string
  /** 已满足的步骤：database / cache / storage / ldap / mail / admin。 */
  steps_completed: string[]
  env_pinned: SetupEnvPinned[]
  public_url: string
  storage_driver: string
  cache_driver: string
  /** Redis 编号；非 redis 后端时为 null。 */
  cache_redis_db: number | null
}

export interface SetupResult {
  initialized: boolean
  admin_username: string
  admin_user_id: Id
  ignored_env_pinned: IgnoredEnvPinned[]
  yaml_path: string
  database_driver: string
  cache_driver: string
  storage_driver: string
  ldap_enabled: boolean
}

export interface StorageTestResult {
  ok: boolean
  detail: string
  latency_ms: number
  /** 非空 = 能连上但有风险，不阻断向导。 */
  warnings: string[]
}

export interface SetupDatabase {
  /** sqlite | mysql | postgres */
  driver: string
  sqlite_path: string
  host: string
  port: string
  username: string
  /** 口令：表单是明文；发请求时换成信封或明文。 */
  password?: string
  name: string
  /** 仅 postgres：search_path；mysql 里库名即 schema。 */
  schema: string
  ssl_mode: string
  /** 表名前缀原样拼接（不自动补 _），空串 = 无前缀。 */
  table_prefix: string
}

export interface SetupCache {
  /** local | redis */
  driver: string
  /** local 条目上限；可空，区分没填与 0。 */
  local: { max_entries: number | null }
  redis: {
    /** Redis 主机与端口分开收，地址由后端拼。 */
    host: string
    /** Redis 端口（1..65535 整数）。 */
    port: string
    /** 口令：表单是明文；发请求时换成信封或明文。 */
    password?: string
    prefix: string
    /** null = 没填；选 redis 时必填，0 是合法编号。 */
    db: number | null
  }
}

export interface SetupStorage {
  /** local | db | s3 */
  driver: string
  local: { root: string }
  s3: {
    endpoint: string
    region: string
    bucket: string
    path_style: boolean
    /** 留空表示走环境变量。 */
    access_key?: string
    secret_key?: string
  }
}

export interface SetupLdap {
  enabled: boolean
  url: string
  dc: string
  user_segment: string
  start_tls: boolean
  allow_create: boolean
  timeout_sec: number
}

export interface SetupMail {
  smtp_host: string
  smtp_port: string
  smtp_username: string
  /** 口令：表单是明文；发请求时换成信封或明文。 */
  smtp_password?: string
  smtp_security: string
  from_address: string
}

/** 生效的邮件配置（GET /setup/mail）；不含口令。 */
export interface SetupMailInfo {
  smtp_host?: string
  smtp_port: number
  smtp_username?: string
  smtp_security?: string
  from_address?: string
}

/** 生效的数据库连接信息（GET /setup/database）；不含口令。 */
export interface SetupDatabaseInfo {
  driver: string
  /** 以下字段可能整个不存在（后端 omitempty），可选属性避免显示 undefined。 */
  sqlite_path?: string
  host?: string
  port?: string
  username?: string
  name?: string
  schema?: string
  ssl_mode?: string
  table_prefix?: string
}

/** 生效的存储配置（GET /setup/storage）；不含凭据。 */
export interface SetupStorageInfo {
  driver: string
  /** local 根目录；可能不存在（后端 omitempty）。 */
  local?: { root?: string }
  /** s3 参数；access_key / secret_key 不回显。 */
  s3?: {
    endpoint?: string
    region?: string
    bucket?: string
    path_style: boolean
  }
}

export interface OperationAudit {
  id: Id
  /** 事件发生时的用户名快照；登录失败为尝试登录的用户名。 */
  actor_username: string
  /** 事件发生时的显示名快照；无身份时为空串。 */
  actor_display_name: string
  method: string
  path: string
  status_code: number
  client_ip: string
  request_id: string
  /** unix 秒 */
  created_at: number
  created_by: Id | null
}

export interface MetricSample {
  /** 进程 CPU 百分比（单核 100）；首次采样为 null 而非 0。 */
  cpu_percent: number | null
  /** 进程申请的内存总量（字节）。 */
  mem_bytes: number
  /** 采样时刻（unix 秒）。 */
  sampled_at: number
}

export interface MetricPoint {
  /** 桶起始时刻（unix 秒）。 */
  sampled_at: number
  cpu_percent: number
  mem_bytes: number
}

export interface OpsMetrics {
  /** 最近一次采样；尚未采到第一帧时为 null。 */
  current: MetricSample | null
  uptime_seconds: number
  interval_seconds: number
  retention_days: number
  series: {
    range: string
    points: MetricPoint[]
  }
}

export interface LogFile {
  name: string
  size_bytes: number
  /** 修改时间（unix 秒）。 */
  modified_at: number
}

export interface OpsLogFiles {
  files: LogFile[]
  /** 文件日志有没有开：关掉时 files 为空是正常的。 */
  enabled: boolean
}

export interface LogLine {
  seq: number
  text: string
}
