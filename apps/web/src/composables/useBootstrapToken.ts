/** 引导令牌由客户端生成并持久化到 localStorage；每次进向导重新生成会导致 setup reset 后无法初始化。 */
import { ref } from 'vue'

const STORAGE_KEY = 'lc-base.bootstrap_token'

/** 令牌长度（字符数）；服务端只校验 16..128 长度界。 */
const TOKEN_LENGTH = 32

const token = ref('')

/** 令牌是否已存进 localStorage；写失败时本次会话仍可用，但 reset 后无法初始化，由 flag 暴露。 */
const persisted = ref(false)

/** 引导令牌生成失败；带 code 供界面查语言包。 */
export class BootstrapTokenError extends Error {
  declare readonly code: string

  constructor(code: string) {
    // message 只作诊断用，界面文案由 code 查语言包。
    super(code)
    this.name = 'BootstrapTokenError'
    this.code = code
  }
}

/** 用 crypto.getRandomValues 生成令牌；不可用抛错不兜底。 */
function generateToken(): string {
  if (typeof crypto === 'undefined' || typeof crypto.getRandomValues !== 'function') {
    throw new BootstrapTokenError('setup.token.cryptoUnavailable')
  }
  const bytes = new Uint8Array(TOKEN_LENGTH / 2)
  crypto.getRandomValues(bytes)
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}

/** 模块会被 Node import，没有 localStorage 时返回 null。 */
function getStorage(): Storage | null {
  if (typeof localStorage === 'undefined') return null
  return localStorage
}

/** 读取已存令牌；读写异常降级返回 null 并把 persisted 置 false + warn（有意降级）。 */
function readStoredToken(): string | null {
  const storage = getStorage()
  if (!storage) {
    persisted.value = false
    return null
  }
  try {
    const stored = storage.getItem(STORAGE_KEY)
    persisted.value = stored !== null
    return stored
  } catch (err) {
    persisted.value = false
    console.warn('[setup] 读取引导令牌失败，重置实例后将无法重新初始化', err)
    return null
  }
}

/** 写回令牌；写失败不抛，由 persisted + warn 暴露。 */
function writeStoredToken(value: string): void {
  const storage = getStorage()
  if (!storage) {
    persisted.value = false
    return
  }
  try {
    storage.setItem(STORAGE_KEY, value)
    persisted.value = true
  } catch (err) {
    persisted.value = false
    console.warn('[setup] 引导令牌写入 localStorage 失败，重置实例后将无法重新初始化', err)
  }
}

/** 取当前令牌：没有则生成并持久化，有则复用。 */
export function getBootstrapToken(): string {
  if (token.value) return token.value
  const stored = readStoredToken()
  if (stored) {
    token.value = stored
    persisted.value = true
    return stored
  }
  const fresh = generateToken()
  writeStoredToken(fresh)
  token.value = fresh
  return fresh
}

/** 换新令牌；仅在未提交初始化时安全。 */
export function resetBootstrapToken(): string {
  const fresh = generateToken()
  writeStoredToken(fresh)
  token.value = fresh
  return fresh
}

export const bootstrapToken = token

/** 令牌是否持久化成功（界面据此提示风险）。 */
export const bootstrapTokenPersisted = persisted
