import { get, post } from './client'
import type {
  SetupCache,
  SetupDatabase,
  SetupDatabaseInfo,
  SetupMail,
  SetupMailInfo,
  SetupResult,
  SetupStatus,
  SetupStorage,
  SetupStorageInfo,
  StorageTestResult,
} from '@/types'
import type { PasswordEnvelope } from './passwordCrypto'

/** LDAP 段：关闭时细节字段不提交；缺字段后端按零值处理。 */
export interface SetupLdapPayload {
  enabled: boolean
  url?: string
  dc?: string
  user_segment?: string
  start_tls?: boolean
  allow_create?: boolean
  timeout_sec?: number
}

/** 数据库段：password 与 password_envelope 二选一；都不给表示没填，后端保留现值。 */
export interface SetupDatabaseSection extends SetupDatabase {
  password?: string
  password_envelope?: PasswordEnvelope
}

/** 缓存段：Redis 口令必须嵌套在 redis.password，平级会被后端静默忽略。 */
export interface SetupCacheSection extends SetupCache {
  redis: Omit<SetupCache['redis'], 'password'> & {
    password?: string
    password_envelope?: PasswordEnvelope
  }
}

/** 存储段：S3 两把钥匙必须嵌套在 s3.access_key / s3.secret_key。 */
export interface SetupStorageSection extends SetupStorage {
  s3: Omit<SetupStorage['s3'], 'access_key' | 'secret_key'> & {
    access_key?: string
    access_key_envelope?: PasswordEnvelope
    secret_key?: string
    secret_key_envelope?: PasswordEnvelope
  }
}

/** LDAP 连通性测试参数：不写入配置；信封字段叫 envelope，绑定标识是测试账号。 */
export interface SetupLdapSection extends SetupLdapPayload {
  password?: string
  envelope?: PasswordEnvelope
  test_username?: string
}

/** 邮件段：smtp_password 与 smtp_password_envelope 二选一；都不给表示没填。 */
export interface SetupMailSection extends Omit<SetupMail, 'smtp_password'> {
  smtp_password?: string
  smtp_password_envelope?: PasswordEnvelope
}

/** 能走 setupSecrets.ts 的四段；LDAP 信封字段名与绑定标识不同。 */
export type SetupSection =
  | SetupDatabaseSection
  | SetupCacheSection
  | SetupStorageSection
  | SetupMailSection

export interface SetupRequest {
  /** 引导令牌（客户端生成）；库里只存 sha256 摘要。 */
  bootstrap_token: string
  /** 外部访问根 URL（core.public_url）。 */
  public_url: string
  admin_username: string
  admin_display_name: string
  admin_email: string
  /** 管理员口令；mode=required 只收信封，mode=plaintext 只收明文。 */
  admin_password: PasswordEnvelope | string
  database?: SetupDatabaseSection
  cache?: SetupCacheSection
  storage?: SetupStorageSection
  ldap?: SetupLdapSection
  /** 邮件服务（可选）：向导开关关闭时不提交。 */
  mail?: SetupMailSection
}

export interface SetupTestResult {
  ok: boolean
  detail?: string
  /** 非空 = 能连上但有风险。 */
  warnings?: string[]
}

export const setupStatus = () => get<SetupStatus>('/setup/status')

export const submitSetup = (payload: SetupRequest) => post<SetupResult>('/setup', payload)

/** 测试数据库；硬失败。令牌放请求体。 */
export const testDatabase = (payload: SetupDatabaseSection, token: string) =>
  post<SetupTestResult>('/setup/test/database', { ...payload, bootstrap_token: token })

/** 测试缓存；硬失败（选了 redis 连不上实例起不来）。令牌放请求体。 */
export const testCache = (payload: SetupCacheSection, token: string) =>
  post<SetupTestResult>('/setup/test/cache', { ...payload, bootstrap_token: token })

/** 测试存储（写探针对象、读回、删除）；软失败，返回 warnings 不阻断。令牌放请求体。 */
export const testStorage = (payload: SetupStorageSection, token: string) =>
  post<StorageTestResult>('/setup/test/storage', { ...payload, bootstrap_token: token })

/** 测试 LDAP（真实账号认证）；硬失败。令牌放请求体。 */
export const testLDAP = (payload: SetupLdapSection, token: string) =>
  post<SetupTestResult>('/setup/test/ldap', { ...payload, bootstrap_token: token })

/** 测试邮件（真发一封）；硬失败。recipient 不落库，令牌放请求体。 */
export const testMail = (payload: SetupMailSection, recipient: string, token: string) =>
  post<SetupTestResult>('/setup/test/mail', {
    ...payload,
    recipient,
    bootstrap_token: token,
  })

/** 生效数据库连接信息（不含口令，预填用）；GET 令牌走查询参数。 */
export const setupDatabase = (token: string) =>
  get<SetupDatabaseInfo>(`/setup/database?bootstrap_token=${encodeURIComponent(token)}`)

/** 生效存储配置（不含凭据，预填用）；GET 令牌走查询参数。 */
export const setupStorage = (token: string) =>
  get<SetupStorageInfo>(`/setup/storage?bootstrap_token=${encodeURIComponent(token)}`)

/** 生效邮件配置（不含口令，预填用）；GET 令牌走查询参数。 */
export const setupMail = (token: string) =>
  get<SetupMailInfo>(`/setup/mail?bootstrap_token=${encodeURIComponent(token)}`)
