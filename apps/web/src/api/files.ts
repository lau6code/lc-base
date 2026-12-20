import { ApiError, del, get, post, requestBlob } from './client'
import type { FileItem, Id } from '@/types'

export interface FileListResult {
  items: FileItem[]
  total: number
  page: number
  page_size: number
}

// 分页参数超上限报错，不静默截断。
export const listFiles = (page = 1, pageSize = 20) =>
  get<FileListResult>(`/api/v1/files?page=${page}&page_size=${pageSize}`)

export const getFile = (id: Id) => get<FileItem>(`/api/v1/files/${id}`)

export const uploadFile = (file: File) => {
  const fd = new FormData()
  fd.append('file', file)
  return post<FileItem>('/api/v1/files', undefined, { formData: fd })
}

// 优先 RFC 5987 的 filename*，退化到 ASCII filename。
function filenameFromContentDisposition(header: string | null): string | null {
  if (!header) return null

  const star = /filename\*\s*=\s*UTF-8''([^;]+)/i.exec(header)
  if (star) {
    try {
      return decodeURIComponent(star[1].trim())
    } catch {
      // 百分号编码坏了，退到 ASCII filename。
    }
  }

  const plain = /filename\s*=\s*"([^"]*)"/i.exec(header) ?? /filename\s*=\s*([^;]+)/i.exec(header)
  return plain ? plain[1].trim() || null : null
}

export async function downloadFile(id: Id): Promise<void> {
  const { blob, headers } = await requestBlob(`/api/v1/files/${id}/content`)
  const filename = filenameFromContentDisposition(headers.get('Content-Disposition'))
  if (!filename) {
    throw new ApiError(200, 'bad_response', '响应缺少 Content-Disposition 文件名')
  }
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  // 同步 revoke 会让部分浏览器还没开始下载就丢掉 blob。
  setTimeout(() => URL.revokeObjectURL(url), 0)
}

export const deleteFile = (id: Id) => del<void>(`/api/v1/files/${id}`)
