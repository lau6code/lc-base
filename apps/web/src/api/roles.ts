/** 角色端点；角色只读，不提供增删改接口。 */
import { get } from './client'
import type { Role } from '@/types'

/** 后端返回 {items:[...]}，不是裸数组。 */
export interface RoleListResult {
  items: Role[]
}

export const listRoles = () => get<RoleListResult>('/api/v1/roles')
