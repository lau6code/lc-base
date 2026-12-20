import { get, post } from './client'

export const exportConfig = () => post<{ exported: boolean }>('/api/v1/config/export')

export const listConfigBackups = () => get<{ backups: string[] }>('/api/v1/config/backups')

/** 回滚到指定备份；路径非法回 400 invalid_request，成功后实例重启，需等恢复再拉设置。 */
export const rollbackConfig = (path: string) =>
  post<{ rolled_back: boolean; restarting: boolean }>('/api/v1/config/rollback', { path })
