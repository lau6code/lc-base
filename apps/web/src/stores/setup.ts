import { defineStore } from 'pinia'

import { errorMessageFrom } from '@/api/errorMessages'
import * as api from '@/api/setup'
import type { SetupStatus } from '@/types'

/** 初始化状态；唯一真源是后端 GET /setup/status，路由守卫与向导页共用。 */
export const useSetupStore = defineStore('setup', {
  state: () => ({
    /** 实例是否已初始化；null = 还不知道，不能当成 false。 */
    initialized: null as boolean | null,
    status: null as SetupStatus | null,
    error: '',
    asked: false,
  }),
  actions: {
    /** 问一次状态；失败不抛给调用方，记入 error 由界面显示。 */
    async ensureLoaded() {
      if (this.asked) return
      this.asked = true
      try {
        const st = await api.setupStatus()
        this.status = st
        this.initialized = st.initialized
        this.error = ''
      } catch (err) {
        console.warn('[setup] 读取初始化状态失败', err)
        this.error = errorMessageFrom(err)
      }
    },

    /** 重新问一次（重试）；失败仍记入 error。 */
    async reload() {
      this.asked = false
      await this.ensureLoaded()
    },

    /** 提交初始化成功后本地标记已初始化，不再重复请求后端。 */
    markInitialized() {
      this.initialized = true
      if (this.status) {
        this.status.initialized = true
        this.status.setup_available = false
        this.status.require_bootstrap_token = false
      }
    },
  },
})
