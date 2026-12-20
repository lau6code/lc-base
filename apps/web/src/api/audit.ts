import { get } from './client'
import type { OperationAudit } from '@/types'

export interface AuditListResult {
  items: OperationAudit[]
  total: number
  page: number
  page_size: number
}

export interface AuditListParams {
  page?: number
  pageSize?: number
  username?: string
  displayName?: string
  path?: string
  /** unix 秒 */
  from?: number
  /** unix 秒 */
  to?: number
}

export const listAudits = (params: AuditListParams = {}) => {
  const query = new URLSearchParams()
  query.set('page', String(params.page ?? 1))
  query.set('page_size', String(params.pageSize ?? 20))
  if (params.username) query.set('username', params.username)
  if (params.displayName) query.set('display_name', params.displayName)
  if (params.path) query.set('path', params.path)
  if (params.from !== undefined) query.set('from', String(params.from))
  if (params.to !== undefined) query.set('to', String(params.to))
  return get<AuditListResult>(`/api/v1/admin/audit?${query.toString()}`)
}
