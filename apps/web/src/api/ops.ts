import { get, post, requestBlob } from './client'
import type { OpsLogFiles, OpsMetrics } from '@/types'

export type OpsRange = '1h' | '3h' | '6h' | '12h' | '1d' | '3d' | '7d'

export const fetchOpsMetrics = (range: OpsRange) =>
  get<OpsMetrics>(`/api/v1/admin/ops/metrics?range=${range}`)

export const listOpsLogFiles = () => get<OpsLogFiles>('/api/v1/admin/ops/logs')

/** 失败按错误信封抛错，不能返回空文件。 */
export const downloadOpsLog = (name: string) =>
  requestBlob(`/api/v1/admin/ops/logs/download?name=${encodeURIComponent(name)}`)

export const restartInstance = () => post<{ restarting: boolean }>('/api/v1/admin/ops/restart')

/** 实时日志流地址；从服务端缓冲开头开始收。 */
export const logStreamUrl = () => '/api/v1/admin/ops/logs/stream'
