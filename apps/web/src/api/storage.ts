import { get, post } from './client'
import { encryptPassword, type PasswordEnvelope } from './passwordCrypto'
import { fetchPubKey } from './passwordTransport'

// 迁移凭据绑定标识；与后端常量逐字一致，算错会解不开信封。
export const STORAGE_MIGRATE_BIND_LABELS = {
  s3AccessKey: 'storage-migrate:storage.s3.access_key',
  s3SecretKey: 'storage-migrate:storage.s3.secret_key',
} as const

export interface StorageTarget {
  target_driver: string
  local?: { root: string }
  s3?: {
    endpoint: string
    region: string
    bucket: string
    access_key: string
    secret_key: string
    path_style: boolean
  }
}

interface StorageTargetWire {
  target_driver: string
  local?: { root: string }
  s3?: {
    endpoint: string
    region: string
    bucket: string
    path_style: boolean
    access_key_envelope: PasswordEnvelope | null
    secret_key_envelope: PasswordEnvelope | null
  }
}

/** 迁移结果；switched=false 表示阶段 1 失败，旧后端仍在生效。 */
export interface StorageMigrateResult {
  target_driver: string
  migrated: number
  failed: number
  bytes: number
  switched: boolean
}

async function encryptS3Target(s3: NonNullable<StorageTarget['s3']>) {
  const key = await fetchPubKey()
  const accessEnvelope = s3.access_key
    ? await encryptPassword(key, STORAGE_MIGRATE_BIND_LABELS.s3AccessKey, s3.access_key)
    : null
  const secretEnvelope = s3.secret_key
    ? await encryptPassword(key, STORAGE_MIGRATE_BIND_LABELS.s3SecretKey, s3.secret_key)
    : null
  return {
    endpoint: s3.endpoint,
    region: s3.region,
    bucket: s3.bucket,
    path_style: s3.path_style,
    access_key_envelope: accessEnvelope,
    secret_key_envelope: secretEnvelope,
  }
}

/** 两阶段迁移到新后端；S3 密钥加密成信封；失败回 500 storage_migrate_failed 并带首个失败文件原因。 */
export async function migrateStorage(target: StorageTarget): Promise<StorageMigrateResult> {
  const body: StorageTargetWire = { target_driver: target.target_driver }
  if (target.local) body.local = target.local
  if (target.s3) body.s3 = await encryptS3Target(target.s3)
  return post<StorageMigrateResult>('/api/v1/admin/storage/migrate', body)
}

/** 测试目标后端（写测试对象、读回、删除）；仅 S3 需要；失败按错误码区分连不上与认证失败。 */
export async function testStorageTarget(target: StorageTarget): Promise<void> {
  const body: StorageTargetWire = { target_driver: target.target_driver }
  if (target.s3) body.s3 = await encryptS3Target(target.s3)
  await post<{ ok: boolean }>('/api/v1/admin/storage/test-target', body)
}

export interface StoragePurgeResult {
  drivers: string[]
  scanned: number
  deleted: number
  skipped: number
  bytes: number
  keys: string[]
}

/** 清理后端中不被 files 表引用的对象（危险操作）。 */
export const purgeOrphans = () =>
  post<StoragePurgeResult>('/api/v1/admin/storage/purge-orphans')

/** 当前后端、local 根目录与文件数；local_root 由服务端算。 */
export const storageStatus = () =>
  get<{ driver: string; local_root: string; file_count: number }>('/api/v1/admin/storage/status')
