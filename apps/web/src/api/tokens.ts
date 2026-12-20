import { del, get, patch, post } from './client'
import type { CreateTokenResult, Id, TokenScope, UserToken } from '@/types'

/** 后端返回 {items:[...]}，不是裸数组。 */
export interface TokenListResult {
  items: UserToken[]
}

export const listTokens = () => get<TokenListResult>('/api/v1/auth/tokens')

/** 创建令牌；scope 必填无默认值，never_expires 与 expires_at 互斥，永久须显式声明。 */
export const createToken = (payload: {
  name: string
  scope: TokenScope
  never_expires?: boolean
  expires_at?: number
}) => post<CreateTokenResult>('/api/v1/auth/tokens', payload)

/** 后端返回 {updated:true}，不是令牌对象。 */
export interface TokenPatchResult {
  updated: boolean
}

export const patchToken = (id: Id, payload: { never_expires?: boolean; expires_at?: number | null }) =>
  patch<TokenPatchResult>(`/api/v1/auth/tokens/${id}`, payload)

export const deleteToken = (id: Id) => del<void>(`/api/v1/auth/tokens/${id}`)
