import { get } from './client'

export interface SystemInfo {
  version: string
  /** 文档链接；空串表示不展示文档入口。 */
  docs_url: string
}

export const getSystemInfo = () => get<SystemInfo>('/api/v1/system-info')
