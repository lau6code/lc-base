// 口令传输应用层封装；不碰 i18n、只引相对路径，以便 Node 直接 import 跑校验。
import { get } from './client'
import {
  encryptPassword,
  PasswordCryptoError,
  type PasswordEnvelope,
  type PubKeyInfo,
} from './passwordCrypto'

/** 公开端点：setup 阶段也要用它加密管理员口令。 */
export async function fetchPubKey(): Promise<PubKeyInfo> {
  return get<PubKeyInfo>('/api/v1/auth/pubkey')
}

/** @param username 参与 HKDF 派生，必须与请求体一致；@param oldPassword 改密时的旧口令。 */
export async function buildEnvelope(
  key: PubKeyInfo,
  username: string,
  password: string,
  oldPassword?: string,
): Promise<PasswordEnvelope> {
  return encryptPassword(key, username, password, oldPassword ? { oldPassword } : {})
}

export type PasswordMode = 'plaintext' | 'required'

/** 公钥 + 模式：发口令前必须先协商。 */
export interface PasswordTransport {
  key: PubKeyInfo
  mode: PasswordMode
}

/** 模式协商失败码；plaintextRejected 时不改发明文，提示用户去设置页调整。 */
type PasswordTransportErrorCode = 'plaintextRejected' | 'unknownMode'

export class PasswordTransportError extends Error {
  declare readonly code: PasswordTransportErrorCode
  declare readonly params: Record<string, string>

  constructor(code: PasswordTransportErrorCode, params: Record<string, string> = {}) {
    super(code)
    this.name = 'PasswordTransportError'
    this.code = code
    this.params = params
  }
}

export async function fetchPasswordTransport(): Promise<PasswordTransport> {
  const res = await get<PubKeyInfo & { mode?: unknown }>('/api/v1/auth/pubkey')
  const mode = typeof res.mode === 'string' ? res.mode : ''
  if (mode !== 'plaintext' && mode !== 'required') {
    throw new PasswordTransportError('unknownMode', { mode: mode || String(res.mode) })
  }
  return {
    key: {
      kid: res.kid,
      alg: res.alg,
      x25519_pub: res.x25519_pub,
      password_reset_available: res.password_reset_available === true,
    },
    mode,
  }
}

export { PasswordCryptoError }
export type { PasswordEnvelope, PubKeyInfo }
