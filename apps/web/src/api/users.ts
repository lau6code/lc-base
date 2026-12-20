import { del, get, patch, post, put } from './client'
import type { Id, TwoFAPolicy, User } from '@/types'
import type { PasswordEnvelope } from './passwordCrypto'

export interface UserListResult {
  items: User[]
  total: number
  page: number
  page_size: number
}

export interface CreateUserPayload {
  username: string
  display_name: string
  email: string
  /** 明文口令（password_transport.mode=plaintext 时用）。 */
  password?: string
  /** 加密信封（优先）。 */
  envelope?: PasswordEnvelope
  roles: string[]
}

export interface UpdateUserPayload {
  display_name?: string
  email?: string
  disabled?: boolean
  roles?: string[]
  /** 管理员指定的二次认证策略；空串 = 跟随全局。 */
  twofa_policy?: TwoFAPolicy
}

export const listUsers = (page = 1, pageSize = 20, keyword = '') =>
  get<UserListResult>(
    `/api/v1/users?page=${page}&page_size=${pageSize}&keyword=${encodeURIComponent(keyword)}`,
  )

export const createUser = (payload: CreateUserPayload) => post<User>('/api/v1/users', payload)

export const updateUser = (id: Id, payload: UpdateUserPayload) =>
  patch<User>(`/api/v1/users/${id}`, payload)

/** 删除用户；级联清理角色 / 会话 / 令牌，文件保留。 */
export const deleteUser = (id: Id) => del<void>(`/api/v1/users/${id}`)

/** 重置口令（不验旧口令）；仅支持非管理员本地账号，否则 409。 */
export const resetPassword = (
  id: Id,
  payload: { password?: string; envelope?: PasswordEnvelope },
) => put<{ reset: boolean }>(`/api/v1/users/${id}/password`, payload)

/** 重置认证器绑定；后端同时吊销该用户会话与令牌。 */
export const resetUserMFA = (id: Id) => post<void>(`/api/v1/users/${id}/mfa/reset`)

export const resetUserLoginFailures = (id: Id) =>
  post<void>(`/api/v1/users/${id}/login-failures/reset`)

/** 吊销令牌；后端返回 {revoked:N}，界面需显示实际数量。 */
export const revokeTokens = (id: Id) =>
  post<{ revoked: number }>(`/api/v1/users/${id}/revoke-tokens`)
