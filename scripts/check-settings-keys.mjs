/**
 * 设置项清单三处一致性校验：后端设置定义、前端 GROUPS 分组与清单文档的键集合对不上时，
 * 设置页会缺入口而运行期不会报错。
 */
import { readFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const root = resolve(here, '..')

const BACKEND_FILE = join(root, 'apps/api/internal/service/settings/settings_defs.go')

/** 前端设置页（GROUPS 在普通 script 块里）。 */
const FRONTEND_FILE = join(root, 'apps/web/src/views/admin/SettingsView.vue')

const DOC_FILE = join(root, 'docs/design/06-settings.md')

const problems = []

function fail(message) {
  problems.push(message)
}

/**
 * 从后端定义文件里抓设置项键。
 *
 * 注意：只认 `Key: "xxx"` —— `AllSettingDefs()` 里每个 SettingDef 都有一行，
 *    别的 `Key:` 字段（比如 map 的键）不带这个形状。
 */
function backendKeys() {
  const text = readFileSync(BACKEND_FILE, 'utf8')
  const keys = []
  for (const match of text.matchAll(/\bKey:\s*"([^"]+)"/g)) {
    keys.push(match[1])
  }
  return keys
}

/**
 * 从前端设置页里抓分组 key。
 *
 * 注意：抓 `{ key: 'xxx', titleKey: ... }` 里的 `key`：
 *    那是分组与设置项关联的字段。
 */
function frontendGroups() {
  const text = readFileSync(FRONTEND_FILE, 'utf8')
  const groups = []
  for (const match of text.matchAll(/\{\s*key:\s*'([^']+)'\s*,\s*titleKey:/g)) {
    groups.push(match[1])
  }
  return groups
}

/**
 * 从清单文件的表格里抓设置项键。
 *
 * 注意：**只扫清单那一节**：先定位 `## 2. 设置项清单`，
 *    再定位下一个 `## ` 标题，只在这段里找 `| `xxx` |` 形式的行。
 */
function docKeys() {
  const text = readFileSync(DOC_FILE, 'utf8')
  const start = text.indexOf('## 2. 设置项清单')
  if (start < 0) {
    fail(`清单文件里找不到「## 2. 设置项清单」这一节（${DOC_FILE}）`)
    return []
  }
  const rest = text.slice(start)
  const next = rest.indexOf('\n## ', 1)
  const section = next < 0 ? rest : rest.slice(0, next)

  const keys = []
  for (const match of section.matchAll(/^\|\s*`([^`]+)`\s*\|/gm)) {
    keys.push(match[1])
  }
  return keys
}

function diff(a, b) {
  const setB = new Set(b)
  const setA = new Set(a)
  return {
    onlyA: [...new Set(a)].filter((x) => !setB.has(x)).sort(),
    onlyB: [...new Set(b)].filter((x) => !setA.has(x)).sort(),
  }
}

function expectSame(labelA, a, labelB, b) {
  const { onlyA, onlyB } = diff(a, b)
  for (const key of onlyA) {
    fail(`${labelA} 有「${key}」而 ${labelB} 没有`)
  }
  for (const key of onlyB) {
    fail(`${labelB} 有「${key}」而 ${labelA} 没有`)
  }
}

const backend = backendKeys()
const groups = frontendGroups()
const doc = docKeys()

if (backend.length === 0) {
  fail(`后端定义里一个设置项键都没抓到（${BACKEND_FILE}）`)
}
if (groups.length === 0) {
  fail(`前端设置页里一个分组都没抓到（${FRONTEND_FILE}）`)
}
if (doc.length === 0) {
  fail(`清单表格里一个设置项键都没抓到（${DOC_FILE}）`)
}

// 1. 后端定义 ≡ 清单表格
expectSame('后端定义', backend, '清单表格', doc)

// 2. 分组集合 ≡ 设置项键的第一段集合
const prefixes = backend.map((key) => key.split('.')[0])
expectSame('后端设置项的第一段', prefixes, '前端分组', groups)

// 3. 每个设置项键都落在某个分组里
const groupSet = new Set(groups)
for (const key of backend) {
  const prefix = key.split('.')[0]
  if (!groupSet.has(prefix)) {
    fail(`设置项「${key}」的第一段「${prefix}」不在前端分组里——设置页上没地方放它`)
  }
}

// 4. 每个分组都有人用
for (const group of groups) {
  if (!prefixes.includes(group)) {
    fail(`前端分组「${group}」下面没有任何设置项——空分组，删掉`)
  }
}


if (problems.length > 0) {
  for (const p of problems) console.error(`✗ ${p}`)
  console.error(`\n设置项清单校验未通过：${problems.length} 个问题`)
  process.exit(1)
}

console.log(
  `✓ 设置项清单校验通过：后端 ${backend.length} 项、清单 ${doc.length} 项、` +
    `前端 ${groups.length} 个分组，三处一致`,
)
