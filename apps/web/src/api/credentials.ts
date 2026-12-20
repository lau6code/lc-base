/** 备份配置调整：只写 application.yaml.bak.<时间戳>，不碰生效配置；新口令走加密信封；字段与初始化向导一致。 */
import { get, post } from './client'
import { encryptPassword, type PasswordEnvelope } from './passwordCrypto'
import { fetchPubKey } from './passwordTransport'
import type { SetupCache, SetupDatabase, SetupStorage } from '@/types'
import type { SetupLdapForm, SetupMailForm } from '@/composables/useSetupWizard'

export type CredentialTargetKind = 'database' | 'cache' | 'storage' | 'ldap' | 'mail'

export interface CredentialTarget {
  kind: CredentialTargetKind
  /** YAML 段路径（database / cache / storage / ldap / mail）。 */
  field: string
  /** 信封绑定标识（信封 username）——服务端用它派生密钥。 */
  bind_label: string
}

export const listCredentialTargets = () =>
  get<{ targets: CredentialTarget[] }>('/api/v1/admin/credentials/targets')

/** 备份配置各段当前值（口令不回显，只给是否已设置）。 */
export interface BackupSections {
  database: {
    driver: string
    sqlite_path: string
    host: string
    port: string
    username: string
    name: string
    schema: string
    ssl_mode: string
    table_prefix: string
    password_set: boolean
  }
  cache: {
    driver: string
    local: { max_entries: number | null }
    redis: {
      host: string
      port: string
      prefix: string
      db: number | null
      password_set: boolean
    }
  }
  storage: {
    driver: string
    local: { root: string }
    s3: {
      endpoint: string
      region: string
      bucket: string
      path_style: boolean
      access_key_set: boolean
      secret_key_set: boolean
    }
  }
  ldap: {
    enabled: boolean
    url: string
    dc: string
    user_segment: string
    start_tls: boolean
    allow_create: boolean
    timeout_sec: number | null
  }
  mail: {
    smtp_host: string
    smtp_port: string
    smtp_username: string
    smtp_security: string
    from_address: string
    password_set: boolean
  }
}

export const credentialSections = (backupPath: string) =>
  get<{ sections: BackupSections }>(
    `/api/v1/admin/credentials/sections?backup_path=${encodeURIComponent(backupPath)}`,
  )

export interface CredentialSectionResult {
  backup: string
  section: unknown
  warnings: string[]
}

/** 把新明文口令加密成信封；bindLabel 是字段绑定标识（信封 username）。 */
export async function buildCredentialEnvelope(
  bindLabel: string,
  plaintext: string,
): Promise<PasswordEnvelope> {
  const key = await fetchPubKey()
  return encryptPassword(key, bindLabel, plaintext)
}

interface DatabaseSectionWire {
  driver: string
  sqlite_path: string
  host: string
  port: string
  username: string
  name: string
  schema: string
  ssl_mode: string
  table_prefix: string
  password_envelope?: PasswordEnvelope
}

interface CacheSectionWire {
  driver: string
  local: { max_entries: number | null }
  redis: {
    host: string
    port: string
    prefix: string
    db: number | null
    password_envelope?: PasswordEnvelope
  }
}

interface StorageSectionWire {
  driver: string
  local: { root: string }
  s3: {
    endpoint: string
    region: string
    bucket: string
    path_style: boolean
    access_key_envelope?: PasswordEnvelope
    secret_key_envelope?: PasswordEnvelope
  }
}

interface LdapSectionWire {
  enabled: boolean
  url: string
  dc: string
  user_segment: string
  start_tls: boolean
  allow_create: boolean
  timeout_sec: number | null
  test_username: string
  envelope?: PasswordEnvelope
}

interface MailSectionWire {
  smtp_host: string
  smtp_port: string
  smtp_username: string
  smtp_security: string
  from_address: string
  smtp_password_envelope?: PasswordEnvelope
}

/** 各段请求体形状（与后端一致）。 */
export type CredentialSectionWire =
  | { database: DatabaseSectionWire }
  | { cache: CacheSectionWire }
  | { storage: StorageSectionWire }
  | { ldap: LdapSectionWire }
  | { mail: MailSectionWire }

async function envelopeFor(
  bindLabel: string,
  plaintext: string | undefined,
): Promise<PasswordEnvelope | undefined> {
  if (!plaintext) return undefined
  return buildCredentialEnvelope(bindLabel, plaintext)
}

export async function databaseSectionWire(
  bindLabel: string,
  section: SetupDatabase,
): Promise<{ database: DatabaseSectionWire }> {
  const password_envelope = await envelopeFor(bindLabel, section.password)
  return {
    database: {
      driver: section.driver,
      sqlite_path: section.sqlite_path,
      host: section.host,
      port: section.port,
      username: section.username,
      name: section.name,
      schema: section.schema,
      ssl_mode: section.ssl_mode,
      table_prefix: section.table_prefix,
      ...(password_envelope ? { password_envelope } : {}),
    },
  }
}

export async function cacheSectionWire(
  bindLabel: string,
  section: SetupCache,
): Promise<{ cache: CacheSectionWire }> {
  const password_envelope = await envelopeFor(bindLabel, section.redis.password)
  return {
    cache: {
      driver: section.driver,
      local: { max_entries: section.local.max_entries },
      redis: {
        host: section.redis.host,
        port: section.redis.port,
        prefix: section.redis.prefix,
        db: section.redis.db,
        ...(password_envelope ? { password_envelope } : {}),
      },
    },
  }
}

export async function storageSectionWire(
  bindLabel: string,
  section: SetupStorage,
): Promise<{ storage: StorageSectionWire }> {
  const access_key_envelope = await envelopeFor(bindLabel, section.s3.access_key)
  const secret_key_envelope = await envelopeFor(bindLabel, section.s3.secret_key)
  return {
    storage: {
      driver: section.driver,
      local: { root: section.local.root },
      s3: {
        endpoint: section.s3.endpoint,
        region: section.s3.region,
        bucket: section.s3.bucket,
        path_style: section.s3.path_style,
        ...(access_key_envelope ? { access_key_envelope } : {}),
        ...(secret_key_envelope ? { secret_key_envelope } : {}),
      },
    },
  }
}

export async function ldapSectionWire(
  bindLabel: string,
  section: SetupLdapForm,
): Promise<{ ldap: LdapSectionWire }> {
  const envelope = await envelopeFor(bindLabel, section.test_password)
  return {
    ldap: {
      enabled: section.enabled,
      url: section.url,
      dc: section.dc,
      user_segment: section.user_segment,
      start_tls: section.start_tls,
      allow_create: section.allow_create,
      timeout_sec: section.timeout_sec,
      test_username: section.test_username,
      ...(envelope ? { envelope } : {}),
    },
  }
}

export async function mailSectionWire(
  bindLabel: string,
  section: SetupMailForm,
): Promise<{ mail: MailSectionWire }> {
  const smtp_password_envelope = await envelopeFor(bindLabel, section.smtp_password)
  return {
    mail: {
      smtp_host: section.smtp_host,
      smtp_port: section.smtp_port,
      smtp_username: section.smtp_username,
      smtp_security: section.smtp_security,
      from_address: section.from_address,
      ...(smtp_password_envelope ? { smtp_password_envelope } : {}),
    },
  }
}

/** 写入一段备份配置；服务端写前实测连通性，探测不过不写。 */
export const writeCredentialSection = (
  backupPath: string,
  kind: CredentialTargetKind,
  wire: CredentialSectionWire,
  recipient = '',
) =>
  post<CredentialSectionResult>(`/api/v1/admin/credentials/${kind}-into-backup`, {
    backup_path: backupPath,
    recipient,
    ...wire,
  })

export const testCredentialSection = (
  backupPath: string,
  kind: CredentialTargetKind,
  wire: CredentialSectionWire,
  recipient = '',
) =>
  post<{ ok: boolean }>(`/api/v1/admin/credentials/test/${kind}`, {
    backup_path: backupPath,
    recipient,
    ...wire,
  })

export interface DatabaseMigrationResult {
  target: string
  dropped_tables: number
  tables: { table: string; rows: number }[]
  total_rows: number
}

export interface StorageMigrationResult {
  driver: string
  copied: number
  bytes: number
}

/** 把数据搬到备份配置指向的新目标；目标库非空回 409 target_not_empty，确认后带 force 重建。 */
export const migrateCredentialData = (
  backupPath: string,
  kind: 'database' | 'storage',
  wire: CredentialSectionWire,
  force = false,
) =>
  post<DatabaseMigrationResult | StorageMigrationResult>(
    `/api/v1/admin/credentials/migrate-data/${kind}`,
    { backup_path: backupPath, force, ...wire },
  )
