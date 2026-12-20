import { defineStore } from 'pinia'

// 必须加载 Element Plus 暗色变量表，否则深色开关是假开关（类名切了界面不变）。
import 'element-plus/theme-chalk/dark/css-vars.css'

const STORAGE_KEY = 'lc-base.theme'

export const themeNames = ['light', 'dark', 'neon'] as const
export type ThemeName = (typeof themeNames)[number]

function isThemeName(value: string | null): value is ThemeName {
  return value !== null && (themeNames as readonly string[]).includes(value)
}

/** 读取记住的主题；不可用或未知值告警并退回浅色（有意降级）。 */
function readStoredTheme(): ThemeName {
  try {
    const stored = localStorage.getItem(STORAGE_KEY)
    if (isThemeName(stored)) return stored
    if (stored !== null) {
      console.warn(`[theme] 未知主题偏好 ${stored}，使用浅色主题`)
    }
    return 'light'
  } catch (err) {
    console.warn('[theme] 读取主题偏好失败，使用浅色主题', err)
    return 'light'
  }
}

/** 记住主题；写失败只告警不改行为，本次会话照常切换（有意降级）。 */
function persistTheme(theme: ThemeName): void {
  try {
    localStorage.setItem(STORAGE_KEY, theme)
  } catch (err) {
    console.warn('[theme] 主题偏好写入失败，刷新后选择会丢失', err)
  }
}

/** 主题写到 html class；深色与霓虹都贴 dark 让 Element Plus 变量生效。 */
function applyThemeClass(theme: ThemeName): void {
  if (typeof document === 'undefined') return
  const root = document.documentElement.classList
  root.toggle('dark', theme !== 'light')
  root.toggle('neon', theme === 'neon')
}

export const useThemeStore = defineStore('theme', {
  state: () => {
    const current = readStoredTheme()
    // 建 store 时立即贴 class，避免刷新后停留在默认主题。
    applyThemeClass(current)
    return { current }
  },
  actions: {
    cycle() {
      const nextIndex = (themeNames.indexOf(this.current) + 1) % themeNames.length
      this.set(themeNames[nextIndex]!)
    },
    set(theme: ThemeName) {
      this.current = theme
      persistTheme(theme)
      applyThemeClass(theme)
    },
  },
})
