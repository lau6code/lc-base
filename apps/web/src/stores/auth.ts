import { defineStore } from 'pinia'

import * as api from '@/api/auth'
import { ApiError } from '@/api/client'
import { errorMessageFrom } from '@/api/errorMessages'
import type { User } from '@/types'

/** 登录态；会话是 HttpOnly Cookie，前端只能问后端「我是谁」。 */
export const useAuthStore = defineStore('auth', {
  state: () => ({
    user: null as User | null,
    initialized: false,
    /** 「我是谁」探测失败原因；空串 = 没失败。故障与未登录必须区分。 */
    probeError: '',
  }),
  getters: {
    isAdmin: (state) => !!state.user?.roles.includes('admin'),
  },
  actions: {
    /** 问一次「我是谁」；只有 401 才清空 user，5xx 与网络失败记入 probeError。 */
    async fetchMe() {
      try {
        const res = await api.me()
        this.user = res.user ?? null
        this.probeError = ''
      } catch (err) {
        this.user = null
        if (err instanceof ApiError && (err.status === 401 || err.code === 'unauthenticated')) {
          this.probeError = ''
          return
        }
        console.warn('[auth] 读取当前用户失败', err)
        this.probeError = errorMessageFrom(err)
      } finally {
        this.initialized = true
      }
    },

    /** 用后端最新用户覆盖本地，换头像后顶栏无需刷新即可更新。 */
    setUser(user: User) {
      this.user = user
    },

    /** 登录；失败原样抛给调用方；返回整个响应（二次认证未过时没有 user、登录态不变）。 */
    async login(payload: api.LoginPayload) {
      const res = await api.login(payload)
      if (res.user) {
        this.user = res.user
        this.initialized = true
        this.probeError = ''
      }
      return res
    },

    /** 二次认证通过后登记登录态（此时后端才签发会话 Cookie）。 */
    acceptAuthenticatedUser(user: User) {
      this.user = user
      this.initialized = true
      this.probeError = ''
    },

    /** 会话失效（401 + unauthenticated）：清空本地登录态。 */
    sessionExpired() {
      this.user = null
      this.probeError = ''
    },

    /** 退出；失败原样抛出，不清 user，避免 Cookie 仍在却显示已退出。 */
    async logout() {
      await api.logout()
      this.user = null
    },
  },
})
