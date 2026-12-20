/** 初始化向导连通性测试：database/cache/ldap/mail 硬失败，storage 软失败。 */
import { ref } from 'vue'

import { errorMessageFrom, setupProbeErrorMessage } from '@/api/errorMessages'
import * as api from '@/api/setup'
import type {
  SetupCacheSection,
  SetupDatabaseSection,
  SetupLdapSection,
  SetupMailSection,
  SetupStorageSection,
} from '@/api/setup'
import { i18n } from '@/i18n'

/** 五个可测步骤；admin 步没有测试端点。 */
export type ProbeStep = 'database' | 'cache' | 'storage' | 'ldap' | 'mail'

/** blocking=true 硬失败会挡住「下一步」。 */
export interface ProbeOutcome {
  ok: boolean
  blocking: boolean
  message: string
}

const blockingSteps: Record<ProbeStep, boolean> = {
  database: true,
  cache: true,
  storage: false,
  ldap: true,
  mail: true,
}

export function useSetupProbes() {
  /** 用 i18n.global.t 而非 useI18n()，否则本模块无法在 Node import 跑实测。 */
  const t = (key: string) => i18n.global.t(key)

  /** 探测失败文案：setup_probe_failed 必须带后端原因；其他错误码查语言包。 */
  function probeErrorMessage(err: unknown): string {
    const code = (err as { code?: unknown } | null)?.code
    if (typeof code === 'string') {
      if (code === 'setup_probe_failed') {
        const title = t('errors.setup_probe_failed')
        const reason = err instanceof Error ? err.message : ''
        return reason ? `${title}：${reason}` : title
      }
      const localized = setupProbeErrorMessage(code)
      if (localized !== null) return localized
    }
    return errorMessageFrom(err)
  }

  /** 正在测试哪一步（空串 = 没在测）。 */
  const testing = ref<ProbeStep | ''>('')

  /** 后端中文诊断只记控制台，界面用本地化文案。 */
  function logProbeDetail(step: ProbeStep, detail: string | undefined, warnings: string[] | undefined) {
    if (detail || (warnings && warnings.length > 0)) {
      console.warn(`[setup] ${step} 连通性测试未通过`, { detail, warnings })
    }
  }

  async function run(
    step: ProbeStep,
    action: () => Promise<{ ok?: boolean; detail?: string; warnings?: string[] } | void>,
  ): Promise<ProbeOutcome> {
    testing.value = step
    try {
      const res = await action()
      const ok = res?.ok !== false
      logProbeDetail(step, res?.detail, res?.warnings)
      if (!ok) {
        return {
          ok: false,
          blocking: blockingSteps[step],
          message: blockingSteps[step] ? t('setup.test.failed') : t('setup.test.warned'),
        }
      }
      return { ok: true, blocking: false, message: t('setup.test.ok') }
    } catch (err) {
      console.warn(`[setup] ${step} 连通性测试请求失败`, err)
      return {
        ok: false,
        blocking: blockingSteps[step],
        message: probeErrorMessage(err),
      }
    } finally {
      testing.value = ''
    }
  }

  function testDatabase(payload: SetupDatabaseSection, token: string) {
    return run('database', async () => {
      const res = await api.testDatabase(payload, token)
      return { ok: res.ok, detail: res.detail, warnings: res.warnings }
    })
  }

  function testCache(payload: SetupCacheSection, token: string) {
    return run('cache', async () => {
      const res = await api.testCache(payload, token)
      return { ok: res.ok, detail: res.detail, warnings: res.warnings }
    })
  }

  function testStorage(payload: SetupStorageSection, token: string) {
    return run('storage', async () => {
      const res = await api.testStorage(payload, token)
      return { ok: res.ok, detail: res.detail, warnings: res.warnings }
    })
  }

  /** 带测试账号/口令，测的是真实账号认证。 */
  function testLDAP(payload: SetupLdapSection, token: string) {
    return run('ldap', async () => {
      const res = await api.testLDAP(payload, token)
      return { ok: res.ok, detail: res.detail, warnings: res.warnings }
    })
  }

  /** 真发一封测试邮件到 recipient。 */
  function testMail(payload: SetupMailSection, recipient: string, token: string) {
    return run('mail', async () => {
      const res = await api.testMail(payload, recipient, token)
      return { ok: res.ok, detail: res.detail, warnings: res.warnings }
    })
  }

  return { testing, testDatabase, testCache, testStorage, testLDAP, testMail }
}
