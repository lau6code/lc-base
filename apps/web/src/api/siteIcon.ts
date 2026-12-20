/** 站点图标端点；图标是二进制资源，不是设置项。 */
import { get, request } from './client'
import type { SiteIconStatus } from '@/types'

export const getSiteIcon = () => get<SiteIconStatus>('/api/v1/site/icon')

/** 上传替换站点图标；类型由后端按内容嗅探，不采信文件名与 MIME。 */
export const uploadSiteIcon = (file: File) => {
  const formData = new FormData()
  formData.append('file', file)
  return request<SiteIconStatus>('/api/v1/site/icon', { method: 'POST', formData })
}

export const deleteSiteIcon = () => request<void>('/api/v1/site/icon', { method: 'DELETE' })

/** 立即刷新当前标签页图标；图标链接带摘要版本号，不刷新页面浏览器仍用旧链接。 */
export function refreshIconLink(contentType: string, checksum: string) {
  const link = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
  if (!link) return
  link.href = `/site-icon?v=${encodeURIComponent(checksum)}`
  link.type = contentType
}

export function resetIconLink() {
  const link = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
  if (!link) return
  link.href = '/favicon.svg'
  link.removeAttribute('type')
}
