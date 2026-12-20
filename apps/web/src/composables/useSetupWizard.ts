/** 初始化向导状态机；数据库/LDAP 扁平，缓存/存储嵌套。 */
import { reactive, ref } from 'vue'

import type {
  SetupCache,
  SetupDatabase,
  SetupLdap,
  SetupMail,
  SetupStorage,
  SetupStatus,
} from '@/types'

export type SetupStep = 'database' | 'cache' | 'storage' | 'ldap' | 'mail' | 'admin'

export const SETUP_STEPS: SetupStep[] = ['database', 'cache', 'storage', 'ldap', 'mail', 'admin']

/** LDAP 测试账号/口令只用于认证测试，不随 POST /setup 提交。 */
export interface SetupLdapForm extends SetupLdap {
  /** 测试账号（也是测试口令信封的绑定标识）。 */
  test_username: string
  test_password: string
}

/** enabled 关闭时不提交 mail 段；test_recipient 只用于测试连接。 */
export interface SetupMailForm extends SetupMail {
  enabled: boolean
  test_recipient: string
  smtp_password: string
}

export interface SetupForm {
  /** public_url 与各配置段平级。 */
  public_url: string
  database: SetupDatabase
  cache: SetupCache
  storage: SetupStorage
  ldap: SetupLdapForm
  mail: SetupMailForm
  admin: {
    username: string
    display_name: string
    email: string
    password: string
  }
}

/** max_entries 与 db 是指针语义（number|null），0 与没填要分开；db 默认 1，避免占用共享 Redis 的 db 0。 */
function initialForm(): SetupForm {
  return {
    // 默认取浏览器访问地址；被 env 钉死时由 applyStatus 覆盖。
    public_url: window.location.origin,
    database: {
      driver: 'sqlite',
      sqlite_path: '/data/db/lc-base.db',
      host: '',
      port: '',
      username: '',
      password: '',
      name: '',
      schema: '',
      ssl_mode: '',
      table_prefix: '',
    },
    cache: {
      driver: 'local',
      local: { max_entries: 10000 },
      redis: { host: '', port: '6379', password: '', prefix: 'lc:', db: 1 },
    },
    storage: {
      driver: 'local',
      // 默认根目录由服务端算（GET /setup/storage 预填）。
      local: { root: '' },
      s3: {
        endpoint: '',
        region: '',
        bucket: '',
        path_style: true,
        access_key: '',
        secret_key: '',
      },
    },
    ldap: {
      enabled: false,
      url: '',
      dc: '',
      user_segment: 'uid={0},ou=people',
      start_tls: false,
      allow_create: true,
      timeout_sec: 5,
      test_username: '',
      test_password: '',
    },
    mail: {
      enabled: false,
      smtp_host: '',
      smtp_port: '587',
      smtp_username: '',
      smtp_password: '',
      smtp_security: 'starttls',
      from_address: '',
      test_recipient: '',
    },
    admin: {
      username: 'admin',
      display_name: '',
      email: '',
      password: '',
    },
  }
}

/** 只列向导用得到的设置项键，逐字取自后端 AllSettingDefs()。 */
type FieldBinding = {
  set: (form: SetupForm, value: unknown) => void
}

const FIELD_BINDINGS: Record<string, FieldBinding> = {
  'core.public_url': {
    set: (f, v) => {
      f.public_url = String(v ?? '')
    },
  },
  'database.driver': {
    set: (f, v) => {
      f.database.driver = String(v ?? '')
    },
  },
  'cache.driver': {
    set: (f, v) => {
      f.cache.driver = String(v ?? '')
    },
  },
  'cache.local.max_entries': {
    set: (f, v) => {
      f.cache.local.max_entries = typeof v === 'number' ? v : null
    },
  },
  'cache.redis.host': {
    set: (f, v) => {
      f.cache.redis.host = String(v ?? '')
    },
  },
  'cache.redis.port': {
    set: (f, v) => {
      f.cache.redis.port = String(v ?? '')
    },
  },
  'cache.redis.password': {
    set: (f, v) => {
      f.cache.redis.password = String(v ?? '')
    },
  },
  'cache.redis.db': {
    set: (f, v) => {
      f.cache.redis.db = typeof v === 'number' ? v : null
    },
  },
  'cache.redis.prefix': {
    set: (f, v) => {
      f.cache.redis.prefix = String(v ?? '')
    },
  },
  'storage.driver': {
    set: (f, v) => {
      f.storage.driver = String(v ?? '')
    },
  },
  'storage.local.root': {
    set: (f, v) => {
      f.storage.local.root = String(v ?? '')
    },
  },
  'storage.s3.endpoint': {
    set: (f, v) => {
      f.storage.s3.endpoint = String(v ?? '')
    },
  },
  'storage.s3.region': {
    set: (f, v) => {
      f.storage.s3.region = String(v ?? '')
    },
  },
  'storage.s3.bucket': {
    set: (f, v) => {
      f.storage.s3.bucket = String(v ?? '')
    },
  },
  'storage.s3.access_key': {
    set: (f, v) => {
      f.storage.s3.access_key = String(v ?? '')
    },
  },
  'storage.s3.secret_key': {
    set: (f, v) => {
      f.storage.s3.secret_key = String(v ?? '')
    },
  },
  'storage.s3.path_style': {
    set: (f, v) => {
      f.storage.s3.path_style = Boolean(v)
    },
  },
  'ldap.enabled': {
    set: (f, v) => {
      f.ldap.enabled = Boolean(v)
    },
  },
  'ldap.url': {
    set: (f, v) => {
      f.ldap.url = String(v ?? '')
    },
  },
  'ldap.dc': {
    set: (f, v) => {
      f.ldap.dc = String(v ?? '')
    },
  },
  'ldap.user_segment': {
    set: (f, v) => {
      f.ldap.user_segment = String(v ?? '')
    },
  },
  'ldap.start_tls': {
    set: (f, v) => {
      f.ldap.start_tls = Boolean(v)
    },
  },
  'ldap.allow_create': {
    set: (f, v) => {
      f.ldap.allow_create = Boolean(v)
    },
  },
  'ldap.timeout_sec': {
    set: (f, v) => {
      f.ldap.timeout_sec = typeof v === 'number' ? v : 5
    },
  },
  'mail.smtp_host': {
    set: (f, v) => {
      f.mail.smtp_host = String(v ?? '')
    },
  },
  'mail.smtp_port': {
    set: (f, v) => {
      f.mail.smtp_port = String(v ?? '')
    },
  },
  'mail.smtp_username': {
    set: (f, v) => {
      f.mail.smtp_username = String(v ?? '')
    },
  },
  'mail.smtp_password': {
    set: (f, v) => {
      f.mail.smtp_password = String(v ?? '')
    },
  },
  'mail.smtp_security': {
    set: (f, v) => {
      f.mail.smtp_security = String(v ?? '')
    },
  },
  'mail.from_address': {
    set: (f, v) => {
      f.mail.from_address = String(v ?? '')
    },
  },
}

export function useSetupWizard() {
  const step = ref<SetupStep>('database')
  const form = reactive<SetupForm>(initialForm())

  const envPinnedKeys = ref<Record<string, string>>({})

  const stepIndex = ref(0)

  function goTo(target: SetupStep) {
    step.value = target
    stepIndex.value = SETUP_STEPS.indexOf(target)
  }

  function next() {
    const idx = SETUP_STEPS.indexOf(step.value)
    if (idx < 0 || idx >= SETUP_STEPS.length - 1) return
    goTo(SETUP_STEPS[idx + 1])
  }

  function prev() {
    const idx = SETUP_STEPS.indexOf(step.value)
    if (idx <= 0) return
    goTo(SETUP_STEPS[idx - 1])
  }

  function isEnvPinned(key: string): boolean {
    return key in envPinnedKeys.value
  }

  /** 用 /setup/status 初始化向导；env 钉死项预填生效值并只读。 */
  function applyStatus(next: SetupStatus) {
    const pinned: Record<string, string> = {}
    for (const item of next.env_pinned) {
      pinned[item.key] = item.env_var
    }
    envPinnedKeys.value = pinned

    // 被 env 钉死项预填生效值；密文项后端不给值，保持空。
    for (const item of next.env_pinned) {
      const binding = FIELD_BINDINGS[item.key]
      if (!binding || item.value === undefined || item.value === null) continue
      binding.set(form, item.value)
    }
  }

  return {
    step,
    stepIndex,
    form,
    envPinnedKeys,
    goTo,
    next,
    prev,
    isEnvPinned,
    applyStatus,
  }
}
