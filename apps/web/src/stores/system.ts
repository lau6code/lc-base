import { defineStore } from 'pinia'

import { getSystemInfo } from '@/api/system'

/** 系统标题（core.system_title）；标题来自 index.html 的 meta 标签，未登录时也要显示。 */
export const useSystemStore = defineStore('system', {
  state: () => ({
    /** 当前生效的系统标题；空串 = 没读到。 */
    title: readTitleFromDocument(),
    /** 构建版本；空串 = 未加载或接口失败。 */
    version: '',
    /** 文档链接；空串 = 不展示文档入口。 */
    docsUrl: '',
  }),
  getters: {
    hasTitle: (state) => state.title !== '',
  },
  actions: {
    /** 用新值更新标题；设置页响应已带标题，无需重新请求。 */
    setTitle(title: string) {
      this.title = title
    },
    async loadVersion() {
      try {
        const info = await getSystemInfo()
        this.version = info.version
        this.docsUrl = info.docs_url
      } catch (err) {
        // 版号是辅助信息，失败不阻断页面但留下告警。
        console.warn('[system] 读取构建版本失败', err)
      }
    },
  },
})

/** 从 index.html 的 meta 标签读出标题；读不到返回空串，不返回默认值。 */
function readTitleFromDocument(): string {
  if (typeof document === 'undefined') return ''
  const meta = document.querySelector('meta[name="system-title"]')
  return meta?.getAttribute('content')?.trim() ?? ''
}
