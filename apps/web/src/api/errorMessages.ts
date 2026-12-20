// 用相对路径：本模块需被 Node 直接 import 跑校验。
import { i18n } from '../i18n/index.ts'

// 查不到时先用 te() 判定，避免把键名本身当文案返回。
function errorMessage(code: string, fallback: string): string {
  const key = `errors.${code}`
  if (i18n.global.te(key)) {
    const text = i18n.global.t(key)
    if (typeof text === 'string' && text !== '' && text !== key) return text
  }
  return fallback
}

export function errorMessageFrom(err: unknown): string {
  if (typeof err === 'object' && err !== null) {
    const candidate = err as { code?: unknown; message?: unknown }
    if (typeof candidate.code === 'string') {
      const fallback = typeof candidate.message === 'string' ? candidate.message : ''
      return errorMessage(candidate.code, fallback)
    }
  }
  if (err instanceof Error && err.message) return err.message
  return errorMessage('unknown', '')
}

const SETUP_PROBE_ERROR_KEYS: Readonly<Record<string, string>> = {
  setup_ldap_credential_invalid: 'errors.setup_ldap_credential_invalid',
  setup_ldap_unreachable: 'errors.setup_ldap_unreachable',
  setup_ldap_config_invalid: 'errors.setup_ldap_config_invalid',
  setup_ldap_failed: 'errors.setup_ldap_failed',
}

export function setupProbeErrorMessage(code: string): string | null {
  const key = SETUP_PROBE_ERROR_KEYS[code]
  if (!key) return null
  if (i18n.global.te(key)) {
    const text = i18n.global.t(key)
    if (typeof text === 'string' && text !== '' && text !== key) return text
  }
  // 缺键是代码问题：记 warn，界面不显示键名或后端中文。
  console.warn(`[i18n] 缺少 setup 探测错误码的翻译：${code}`)
  return errorMessage('unknown', '')
}

export function passwordTransportMessage(
  code: string,
  params: Record<string, string> = {},
): string {
  const key = `passwordTransport.${code}`
  if (i18n.global.te(key)) {
    const text = i18n.global.t(key, params)
    if (typeof text === 'string' && text !== '' && text !== key) return text
  }
  console.warn(`[i18n] 缺少口令加密错误码的翻译：${code}`)
  return errorMessage('unknown', '')
}
