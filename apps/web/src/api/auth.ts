import { get, post, request } from './client'
import {
  buildEnvelope,
  fetchPasswordTransport,
  PasswordTransportError,
} from './passwordTransport'
import type { AuthUserResponse } from '@/types'
import type { PasswordEnvelope, PubKeyInfo } from './passwordCrypto'

export type { PasswordEnvelope, PubKeyInfo }
export { PasswordTransportError }

/** 公开端点：setup 阶段也要用它加密管理员口令。 */
export const getPasswordPubKey = () => get<PubKeyInfo>('/api/v1/auth/pubkey')

export interface LoginPayload {
  username: string
  /** 明文口令只在客户端本地使用，不原样过网。 */
  password: string
}

/** 口令只走加密信封；服务端只收明文时抛 PasswordTransportError，不降级成明文。 */
export const login = async (payload: LoginPayload) => {
  const transport = await fetchPasswordTransport()
  if (transport.mode === 'plaintext') {
    throw new PasswordTransportError('plaintextRejected')
  }
  const envelope = await buildEnvelope(transport.key, payload.username, payload.password)
  return post<AuthUserResponse>('/api/v1/auth/login', {
    username: payload.username,
    envelope,
  })
}

export const logout = () => post<void>('/api/v1/auth/logout')

export const me = () => get<AuthUserResponse>('/api/v1/auth/me')

/** 后端返回 {revoked_tokens}，界面需显示实际吊销数量。 */
export interface ChangePasswordResult {
  revoked_tokens: number
}

/** 信封明文同时包含新口令 password 与旧口令 old_password。 */
export const changePassword = (envelope: PasswordEnvelope) =>
  post<ChangePasswordResult>('/api/v1/auth/password', { envelope })

/** 服务端恒回 200，不区分账号状态；界面只能提示已发送。 */
export const requestPasswordReset = (username: string) =>
  post<{ sent: boolean }>('/api/v1/auth/password-reset/request', { username })

export const confirmPasswordReset = async (
  username: string,
  code: string,
  password: string,
) => {
  const transport = await fetchPasswordTransport()
  if (transport.mode === 'plaintext') {
    throw new PasswordTransportError('plaintextRejected')
  }
  const envelope = await buildEnvelope(transport.key, username, password)
  return post<{ revoked_tokens: number }>('/api/v1/auth/password-reset/confirm', {
    username,
    code,
    envelope,
  })
}

/** 类型由后端按内容嗅探判定，不采信文件名与 MIME。 */
export const uploadAvatar = (file: File) => {
  const formData = new FormData()
  formData.append('file', file)
  return request<AuthUserResponse>('/api/v1/auth/avatar', { method: 'POST', formData })
}

export const deleteAvatar = () => request<void>('/api/v1/auth/avatar', { method: 'DELETE' })

/** 仅可用于 img src（靠会话 Cookie 鉴权）；后端带 no-store，换头像无需时间戳。 */
export const avatarUrl = (userId: number | string) => `/api/v1/users/${userId}/avatar`
