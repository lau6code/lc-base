// setup 阶段的凭据信封化；绑定标识前后端必须一致。
import { buildEnvelope, fetchPasswordTransport } from './passwordTransport'
import type { SetupCache, SetupDatabase, SetupMail, SetupStorage } from '@/types'
import type {
  SetupCacheSection,
  SetupDatabaseSection,
  SetupMailSection,
  SetupStorageSection,
} from './setup'

export const SETUP_BIND_LABELS = {
  databaseSqlite: 'setup:database',
  cacheRedis: 'setup:cache.redis',
  s3AccessKey: 'setup:storage.s3.access_key',
  mailPassword: 'setup:mail.smtp_password',
} as const

export type SetupDatabaseSecretPath = 'password'
export type SetupCacheSecretPath = 'redis.password'
export type SetupStorageSecretPath = 's3.access_key' | 's3.secret_key'
export type SetupMailSecretPath = 'smtp_password'

// 秘密值留在段里，不在这里另存一份；路径必须与后端读取位置逐字一致。
export interface SetupSecretBinding<P extends string = string> {
  path: P
  label: string
}

type SecretPathOf<T> = T extends SetupCache
  ? SetupCacheSecretPath
  : T extends SetupStorage
    ? SetupStorageSecretPath
    : T extends SetupMail
      ? SetupMailSecretPath
      : T extends SetupDatabase
        ? SetupDatabaseSecretPath
        : never

type SectionOf<T> = T extends SetupCacheSection
  ? SetupCacheSection
  : T extends SetupStorageSection
    ? SetupStorageSection
    : T extends SetupMailSection
      ? SetupMailSection
      : T extends SetupDatabaseSection
        ? SetupDatabaseSection
        : never

// mysql / postgres 用数据库用户名；sqlite 用固定常量。
export function databaseBindLabel(driver: string, username: string): string {
  return driver.trim() === 'sqlite' ? SETUP_BIND_LABELS.databaseSqlite : username.trim()
}

// 每个请求都要重新调用（信封一次有效）；按段调用，避免同名字段互相覆盖。
// LDAP 不走本模块：信封字段叫 envelope，绑定标识是测试账号。
export async function withSetupSecrets<T extends SetupDatabase | SetupCache | SetupStorage | SetupMail>(
  section: T,
  fields: readonly SetupSecretBinding<SecretPathOf<T>>[],
): Promise<SectionOf<T>> {
  const transport = await fetchPasswordTransport()
  const source = section as unknown as Record<string, unknown>
  const out: Record<string, unknown> = { ...source }
  for (const f of fields) {
    const found = resolveSecret(source, f.path)
    const leaf = found.path[found.path.length - 1]
    const envelopePath = [...found.path.slice(0, -1), `${leaf}_envelope`]
    if (found.kind !== 'filled') {
      // 空串 = 没填：必须删键，否则后端会当成显式清空。
      deletePath(out, found.path)
      deletePath(out, envelopePath)
      continue
    }
    if (transport.mode === 'plaintext') {
      setPath(out, found.path, found.value)
      // 明文模式下保留信封字段会被后端拒绝。
      deletePath(out, envelopePath)
      continue
    }
    // 明文与信封二选一，同时发出会被拒或泄漏明文。
    deletePath(out, found.path)
    setPath(out, envelopePath, await buildEnvelope(transport.key, f.label, found.value))
  }
  return out as unknown as SectionOf<T>
}

type ResolvedSecret =
  | { kind: 'absent'; path: string[] }
  | { kind: 'empty'; path: string[] }
  | { kind: 'filled'; path: string[]; value: string }

// 中间层缺失或有歧义都报错，不静默跳过。
function resolveSecret(section: Record<string, unknown>, path: string): ResolvedSecret {
  const segments = path.split('.')
  if (segments.some((seg) => seg.length === 0)) {
    throw new Error(`setup 秘密字段路径非法：${path}`)
  }
  if (segments.length > 1) {
    let cur: Record<string, unknown> = section
    for (const seg of segments.slice(0, -1)) {
      const next = cur[seg]
      if (!isPlainObject(next)) {
        throw new Error(`setup 秘密字段路径 ${path} 在段里不存在：缺少 ${seg}`)
      }
      cur = next
    }
    const leaf = segments[segments.length - 1]
    if (!hasOwn(cur, leaf)) return { kind: 'absent', path: segments }
    return judgeValue(cur[leaf], segments)
  }
  const matches: { path: string[]; value: unknown }[] = []
  collectMatches(section, path, [], matches)
  if (matches.length === 0) return { kind: 'absent', path: segments }
  if (matches.length > 1) {
    throw new Error(`setup 秘密字段 ${path} 在段里有多处匹配，无法确定位置`)
  }
  return judgeValue(matches[0].value, matches[0].path)
}

// 空串 / undefined / null 都算没填；不是字符串是真错。
function judgeValue(value: unknown, path: string[]): ResolvedSecret {
  if (value === undefined || value === null) return { kind: 'absent', path }
  if (typeof value !== 'string') {
    throw new Error(`setup 秘密字段 ${path.join('.')} 的值不是字符串`)
  }
  if (value.length === 0) return { kind: 'empty', path }
  return { kind: 'filled', path, value }
}

function collectMatches(
  node: Record<string, unknown>,
  name: string,
  prefix: string[],
  out: { path: string[]; value: unknown }[],
): void {
  for (const [key, value] of Object.entries(node)) {
    if (key === name) {
      out.push({ path: [...prefix, key], value })
    }
    if (isPlainObject(value)) {
      collectMatches(value, name, [...prefix, key], out)
    }
  }
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function hasOwn(target: Record<string, unknown>, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(target, key)
}

// 沿途浅拷贝中间对象，避免把一次性信封写回表单状态。
function setPath(target: Record<string, unknown>, path: string[], value: unknown): void {
  const leaf = leafOf(target, path)
  leaf[path[path.length - 1]] = value
}

// 沿途浅拷贝中间对象，避免删掉表单里的字段；不新建缺失的中间层。
function deletePath(target: Record<string, unknown>, path: string[]): void {
  let cur: Record<string, unknown> = target
  for (const key of path.slice(0, -1)) {
    const next = cur[key]
    if (!isPlainObject(next)) return
    const child = { ...next }
    cur[key] = child
    cur = child
  }
  delete cur[path[path.length - 1]]
}

function leafOf(target: Record<string, unknown>, path: string[]): Record<string, unknown> {
  let cur = target
  for (const key of path.slice(0, -1)) {
    const next = cur[key]
    const child =
      typeof next === 'object' && next !== null ? { ...(next as Record<string, unknown>) } : {}
    cur[key] = child
    cur = child
  }
  return cur
}
