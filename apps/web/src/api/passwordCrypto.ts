/** 口令信封应用层加密（X25519+HKDF-SHA256+AES-256-GCM，明文键顺序 username/password/old_password/ts）；用 @noble 而非 WebCrypto（非安全上下文没有 crypto.subtle，且不支持 X25519）；不引 @/ 别名以便 Node 校验。 */
import { gcm } from '@noble/ciphers/aes.js'
import { hmac } from '@noble/hashes/hmac.js'
import { sha256 } from '@noble/hashes/sha2.js'
import { randomBytes } from '@noble/hashes/utils.js'


export const PASSWORD_ALG = 'X25519-HKDF-SHA256-AESGCM'


const PASSWORD_NONCE_SIZE = 16

export interface PubKeyInfo {
  kid: string
  alg: string
  x25519_pub: string
  /** 服务端 SMTP 配置完整时才允许走邮件重置口令。 */
  password_reset_available?: boolean
}

export interface PasswordEnvelope {
  kid: string
  epk: string
  nonce: string
  ct: string
}

type PasswordCryptoErrorCode =
  | 'scalarLength'
  | 'pubkeyLength'
  | 'sharedSecretInvalid'
  | 'serverPubkeyInvalid'
  | 'unsupportedAlg'

export class PasswordCryptoError extends Error {
  // declare：纯类型声明，Node 类型剥离不处理类字段语义。
  declare readonly code: PasswordCryptoErrorCode
  declare readonly params: Record<string, string>

  constructor(code: PasswordCryptoErrorCode, params: Record<string, string> = {}) {
    super(code)
    this.name = 'PasswordCryptoError'
    this.code = code
    this.params = params
  }
}

// esk / nonce / ts 仅测试向量传入。
interface PasswordEncryptOptions {
  oldPassword?: string
  esk?: Uint8Array
  nonce?: Uint8Array
  /** unix 毫秒 */
  ts?: number
}

// 老浏览器缺依赖时显式拒绝。
export function appLayerCryptoAvailable(): boolean {
  return typeof BigInt === 'function' && typeof TextEncoder === 'function'
}


function toBase64Url(bytes: Uint8Array): string {
  let binary = ''
  for (let i = 0; i < bytes.length; i += 1) binary += String.fromCharCode(bytes[i])
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

function fromBase64Url(value: string): Uint8Array {
  const normalized = value.replace(/-/g, '+').replace(/_/g, '/')
  const padded = normalized + '='.repeat((4 - (normalized.length % 4)) % 4)
  const binary = atob(padded)
  const out = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i += 1) out[i] = binary.charCodeAt(i)
  return out
}


const P = (1n << 255n) - 19n

const A24 = 121665n

function mod(a: bigint): bigint {
  const r = a % P
  return r < 0n ? r + P : r
}

function powMod(base: bigint, exponent: bigint): bigint {
  let result = 1n
  let b = mod(base)
  let e = exponent
  while (e > 0n) {
    if (e & 1n) result = (result * b) % P
    b = (b * b) % P
    e >>= 1n
  }
  return result
}

function cswap(swap: bigint, a: bigint, b: bigint): [bigint, bigint] {
  const diff = mod(a - b)
  const mask = -swap & 1n
  const t = (diff * mask) % P
  return [mod(a - t), mod(b + t)]
}

function bytesToBigIntLE(bytes: Uint8Array): bigint {
  let out = 0n
  for (let i = bytes.length - 1; i >= 0; i -= 1) out = (out << 8n) | BigInt(bytes[i])
  return out
}

function bigIntToBytesLE(value: bigint, length: number): Uint8Array {
  const out = new Uint8Array(length)
  let v = value
  for (let i = 0; i < length; i += 1) {
    out[i] = Number(v & 0xffn)
    v >>= 8n
  }
  return out
}

function clampScalar(scalar: Uint8Array): Uint8Array {
  const s = scalar.slice()
  s[0] &= 248
  s[31] &= 127
  s[31] |= 64
  return s
}

function x25519(scalar: Uint8Array, u: Uint8Array): Uint8Array {
  if (scalar.length !== 32) throw new PasswordCryptoError('scalarLength')
  if (u.length !== 32) throw new PasswordCryptoError('pubkeyLength')

  const k = bytesToBigIntLE(clampScalar(scalar))
  const uBytes = u.slice()
  uBytes[31] &= 127 // 忽略最高位
  const x1 = bytesToBigIntLE(uBytes)

  let x2 = 1n
  let z2 = 0n
  let x3 = x1
  let z3 = 1n
  let swap = 0n

  for (let t = 254; t >= 0; t -= 1) {
    const kt = (k >> BigInt(t)) & 1n
    swap ^= kt
    ;[x2, x3] = cswap(swap, x2, x3)
    ;[z2, z3] = cswap(swap, z2, z3)
    swap = kt

    const a = mod(x2 + z2)
    const aa = mod(a * a)
    const b = mod(x2 - z2)
    const bb = mod(b * b)
    const e = mod(aa - bb)
    const c = mod(x3 + z3)
    const d = mod(x3 - z3)
    const da = mod(d * a)
    const cb = mod(c * b)

    const sum = mod(da + cb)
    const diff = mod(da - cb)
    x3 = mod(sum * sum)
    z3 = mod(x1 * mod(diff * diff))
    x2 = mod(aa * bb)
    z2 = mod(e * mod(aa + A24 * e))
  }

  ;[x2, x3] = cswap(swap, x2, x3)
  ;[z2, z3] = cswap(swap, z2, z3)

  const shared = mod(x2 * powMod(z2, P - 2n))
  const out = bigIntToBytesLE(shared, 32)
  // 全零说明对端给的是低阶点。
  if (out.every((byte) => byte === 0)) throw new PasswordCryptoError('sharedSecretInvalid')
  return out
}

const BASE_POINT = (() => {
  const point = new Uint8Array(32)
  point[0] = 9
  return point
})()

function x25519PublicKey(scalar: Uint8Array): Uint8Array {
  return x25519(scalar, BASE_POINT)
}


function hmacSha256(key: Uint8Array, data: Uint8Array): Uint8Array {
  return hmac(sha256, key, data)
}

function hkdfSha256(ikm: Uint8Array, salt: Uint8Array, info: string): Uint8Array {
  // RFC 5869：空 salt 用 32 字节全零。
  const effectiveSalt = salt.length > 0 ? salt : new Uint8Array(32)
  const prk = hmacSha256(effectiveSalt, ikm)
  const infoBytes = new TextEncoder().encode(info)
  const input = new Uint8Array(infoBytes.length + 1)
  input.set(infoBytes, 0)
  input[input.length - 1] = 1
  const block = hmacSha256(prk, input)
  return block.slice(0, 32)
}

function aesGcmEncrypt(key: Uint8Array, iv: Uint8Array, plaintext: Uint8Array): Uint8Array {
  return gcm(key, iv).encrypt(plaintext)
}


function passwordKdfInfo(username: string, kid: string): string {
  return `lc-base password v1 | ${username}${kid}`
}

export async function encryptPassword(
  key: PubKeyInfo,
  username: string,
  password: string,
  options: PasswordEncryptOptions = {},
): Promise<PasswordEnvelope> {
  if (key.alg !== PASSWORD_ALG) {
    throw new PasswordCryptoError('unsupportedAlg', { alg: key.alg })
  }
  const serverPub = fromBase64Url(key.x25519_pub)
  if (serverPub.length !== 32) throw new PasswordCryptoError('serverPubkeyInvalid')

  const esk = options.esk ?? randomBytes(32)
  const epk = x25519PublicKey(esk)
  const shared = x25519(esk, serverPub)

  const nonce = options.nonce ?? randomBytes(PASSWORD_NONCE_SIZE)
  const derived = hkdfSha256(shared, nonce, passwordKdfInfo(username, key.kid))

  // JSON 键顺序必须与后端一致（username/password/old_password/ts）。
  const payload: Record<string, unknown> = {
    username,
    password,
  }
  if (options.oldPassword) payload.old_password = options.oldPassword
  payload.ts = options.ts ?? Date.now()

  const plaintext = new TextEncoder().encode(JSON.stringify(payload))
  const ciphertext = aesGcmEncrypt(derived, nonce, plaintext)

  return {
    kid: key.kid,
    epk: toBase64Url(epk),
    nonce: toBase64Url(nonce),
    ct: toBase64Url(ciphertext),
  }
}
