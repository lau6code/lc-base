/** 语言基础设施：语言代码、显示名与浏览器本地偏好。 */

export type Locale = 'zh-CN' | 'zh-TW' | 'en'

/** 界面切换器按此顺序排列。 */
export const locales: Locale[] = ['zh-CN', 'zh-TW', 'en']

export const localeLabels: Record<Locale, string> = {
  'zh-CN': '简体中文',
  'zh-TW': '繁體中文',
  en: 'English',
}

const STORAGE_KEY = 'lc-base.locale'

/** 读取记住的语言；localStorage 异常时退回默认语言并打 warn（有意降级）。 */
export function currentLocale(): Locale {
  let raw: string | null
  try {
    raw = localStorage.getItem(STORAGE_KEY)
  } catch (err) {
    console.warn('[i18n] 读取语言偏好失败，使用默认语言', err)
    return 'zh-CN'
  }
  // 非受支持语言按默认语言处理，不报错。
  return raw === 'zh-TW' || raw === 'en' ? raw : 'zh-CN'
}

/** 记住语言选择；写失败只告警不改行为（有意降级）。 */
export function persistLocale(l: Locale) {
  try {
    localStorage.setItem(STORAGE_KEY, l)
  } catch (err) {
    console.warn('[i18n] 语言偏好写入失败，刷新后选择会丢失', err)
  }
}
