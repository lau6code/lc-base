import { createI18n } from 'vue-i18n'

import en from '../locales/en.ts'
import zhCN from '../locales/zh-CN.ts'
import zhTW from '../locales/zh-TW.ts'

import { currentLocale, persistLocale, type Locale } from './locale.ts'

export const i18n = createI18n({
  legacy: false,
  locale: currentLocale(),
  fallbackLocale: 'zh-CN',
  messages: {
    'zh-CN': zhCN,
    'zh-TW': zhTW,
    en,
  },
  missingWarn: true,
  fallbackWarn: true,
})

// 存储与 i18n 当前 locale 必须一起切，否则点了没反应、刷新才生效。
export function setLocale(l: Locale) {
  persistLocale(l)
  i18n.global.locale.value = l
}

export { currentLocale, localeLabels, locales, persistLocale, type Locale } from './locale.ts'
