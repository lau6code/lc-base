/**
 * 前后端口令传输协议互操作校验：共用 scripts/password-crypto-vectors.json，
 * 用前端真实实现复现信封，再让 Go 侧用同一向量解开；协议错位只会表现为解密失败。
 */
import { spawnSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import { encryptPassword, PASSWORD_ALG } from '../apps/web/src/api/passwordCrypto.ts'

const here = dirname(fileURLToPath(import.meta.url))
const root = resolve(here, '..')

const VECTOR_FILE = join(root, 'scripts', 'password-crypto-vectors.json')

const problems = []

function fail(message) {
  problems.push(message)
}

function fromBase64Url(value) {
  return new Uint8Array(Buffer.from(value, 'base64url'))
}

function fromHex(value) {
  return new Uint8Array(Buffer.from(value, 'hex'))
}

const vector = JSON.parse(readFileSync(VECTOR_FILE, 'utf8'))

const serverPub = {
  kid: vector.kid,
  alg: PASSWORD_ALG,
  x25519_pub: vector.serverPublicB64,
}

const esk = fromHex(vector.eskHex)
const nonce = fromBase64Url(vector.nonceB64)

const loginEnvelope = await encryptPassword(serverPub, vector.username, vector.password, {
  esk,
  nonce,
  ts: vector.ts,
})

// 改密场景的 old_password 字段名只能靠这条向量守住。
const changeEnvelope = await encryptPassword(serverPub, vector.username, vector.password, {
  esk,
  nonce,
  ts: vector.ts,
  oldPassword: vector.oldPassword,
})

if (loginEnvelope.kid !== vector.kid) {
  fail(`信封的 kid = ${loginEnvelope.kid}，期望 ${vector.kid}`)
}
if (loginEnvelope.epk !== vector.epkB64) {
  fail(`临时公钥 epk = ${loginEnvelope.epk}\n     期望 ${vector.epkB64}`)
}
if (loginEnvelope.nonce !== vector.nonceB64) {
  fail(`nonce = ${loginEnvelope.nonce}，期望 ${vector.nonceB64}`)
}
if (loginEnvelope.ct !== vector.ctLogin) {
  fail(
    `登录密文 ct = ${loginEnvelope.ct}\n     期望 ${vector.ctLogin}\n` +
      '     （前端与后端的 X25519 / HKDF / AES-GCM 参数对不上）',
  )
}
if (changeEnvelope.ct !== vector.ctChange) {
  fail(
    `改密密文 ct = ${changeEnvelope.ct}\n     期望 ${vector.ctChange}\n` +
      '     （改密明文的 old_password 字段名或顺序与后端不一致）',
  )
}

// 用独立 Go 命令验，不依赖 Go 测试文件：测试被删时 go test 仍会退出 0，校验会静默失效。

const goResult = spawnSync(
  'go',
  ['run', './tools/verify-password-crypto'],
  { cwd: join(root, 'apps', 'api'), encoding: 'utf8' },
)
if (goResult.error) {
  fail(`跑 Go 侧共享向量校验失败: ${goResult.error.message}`)
} else if (goResult.status !== 0) {
  fail(`Go 侧共享向量对不上:\n${goResult.stdout ?? ''}${goResult.stderr ?? ''}`)
}


if (problems.length > 0) {
  for (const p of problems) console.error(`✗ ${p}`)
  console.error(`\n口令传输协议校验未通过：${problems.length} 个问题`)
  process.exit(1)
}

console.log('✓ 口令传输协议校验通过：前端实现与 Go 侧对共享向量完全一致')
