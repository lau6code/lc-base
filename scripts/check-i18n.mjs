/**
 * 三种语言包一致性校验：键结构一致、源码引用的字面量键存在、占位符一致。
 * vue-i18n 缺键时会静默渲染键名本身，必须提前拦住。
 */
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const root = resolve(here, '..')
const localesDir = join(root, 'apps/web/src/locales')
const srcDir = join(root, 'apps/web/src')

const LANGUAGES = ['zh-CN', 'zh-TW', 'en']

const problems = []

function fail(message) {
  problems.push(message)
}

function flatten(tree, prefix, out) {
  for (const [key, value] of Object.entries(tree)) {
    const path = prefix ? `${prefix}.${key}` : key
    if (typeof value === 'string') {
      out.set(path, value)
      continue
    }
    if (value && typeof value === 'object') {
      flatten(value, path, out)
      continue
    }
    fail(`语言包 ${path} 的值不是字符串（实际 ${typeof value}）——界面上会渲染出 [object Object]`)
  }
}

function placeholders(text) {
  const found = new Set()
  for (const match of text.matchAll(/\{(\w+)\}/g)) {
    found.add(match[1])
  }
  return found
}

function listFiles(dir) {
  const out = []
  for (const name of readdirSync(dir)) {
    const full = join(dir, name)
    if (statSync(full).isDirectory()) {
      out.push(...listFiles(full))
    } else {
      out.push(full)
    }
  }
  return out
}

// 只认静态字面量；反引号里带 ${} 的动态键查不到。
function collectUsedKeys() {
  const used = new Map()
  const files = listFiles(srcDir).filter((f) => f.endsWith('.ts') || f.endsWith('.vue'))
  // 语言包自身不算"引用"——它是键的定义处。
  const codeFiles = files.filter((f) => !f.startsWith(localesDir))

  const patterns = [
    /\bt\(\s*'([^'${}]+)'/g,
    /\bt\(\s*"([^"${}]+)"/g,
    /\bt\(\s*`([^`${}]+)`/g,
    /\bi18n\.global\.t\(\s*'([^'${}]+)'/g,
    /\bi18n\.global\.t\(\s*"([^"${}]+)"/g,
  ]

  for (const file of codeFiles) {
    const text = readFileSync(file, 'utf8')
    const rel = file.slice(root.length + 1)
    for (const pattern of patterns) {
      for (const match of text.matchAll(pattern)) {
        const key = match[1]
        if (!key.includes('.')) continue
        if (!used.has(key)) used.set(key, [])
        const list = used.get(key)
        if (!list.includes(rel)) list.push(rel)
      }
    }
  }
  return used
}


const trees = new Map()
const flat = new Map()

for (const lang of LANGUAGES) {
  const mod = await import(join(localesDir, `${lang}.ts`))
  trees.set(lang, mod.default)
  const map = new Map()
  flatten(mod.default, '', map)
  flat.set(lang, map)
}

const base = flat.get('zh-CN')
for (const lang of LANGUAGES.slice(1)) {
  const other = flat.get(lang)
  for (const key of base.keys()) {
    if (!other.has(key)) {
      fail(`${lang}.ts 缺少键 ${key}（zh-CN.ts 里有）`)
    }
  }
  for (const key of other.keys()) {
    if (!base.has(key)) {
      fail(`${lang}.ts 多出键 ${key}（zh-CN.ts 里没有）`)
    }
  }
}


const used = collectUsedKeys()
for (const [key, files] of used) {
  for (const lang of LANGUAGES) {
    if (!flat.get(lang).has(key)) {
      fail(`${lang}.ts 缺少被代码引用的键 ${key}（${files.join('、')}）`)
    }
  }
}


for (const [key, text] of base) {
  const expected = placeholders(text)
  for (const lang of LANGUAGES.slice(1)) {
    const otherText = flat.get(lang).get(key)
    if (otherText === undefined) continue
    const actual = placeholders(otherText)
    for (const name of expected) {
      if (!actual.has(name)) {
        fail(`${lang}.ts 的 ${key} 少了占位符 {${name}}（zh-CN.ts 有）`)
      }
    }
    for (const name of actual) {
      if (!expected.has(name)) {
        fail(`${lang}.ts 的 ${key} 多了占位符 {${name}}（zh-CN.ts 没有）`)
      }
    }
  }
}


if (problems.length > 0) {
  for (const p of problems) console.error(`✗ ${p}`)
  console.error(`\ni18n 校验未通过：${problems.length} 个问题`)
  process.exit(1)
}

console.log(`✓ i18n 校验通过：${LANGUAGES.length} 种语言，${base.size} 个键，引用 ${used.size} 个键`)
