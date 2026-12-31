// 不用 @/ 别名：passwordTransport 需被 Node 直接 import 跑校验。
import type { ApiErrorResponse } from '../types'

export class ApiError extends Error {
  // declare：纯类型声明，不产生运行时代码。
  declare readonly status: number
  declare readonly code: string
  /** 后端错误信封的 details 原值：字符串是诊断原文，对象/数组是结构化计数。 */
  declare readonly details: unknown
  declare readonly detail: string

  constructor(status: number, code: string, message: string, details?: unknown) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.details = details
    this.detail = typeof details === 'string' ? details : ''
  }
}

export type HttpMethod = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'

export interface RequestOptions {
  method?: HttpMethod
  body?: unknown
  formData?: FormData
}

type UnauthorizedHandler = () => void

let unauthorizedHandler: UnauthorizedHandler | null = null

/** 注册会话失效回调（client 不依赖 router，避免循环引用）。 */
export function setUnauthorizedHandler(handler: UnauthorizedHandler | null): void {
  unauthorizedHandler = handler
}

// 只有明确的会话失效错误码才算登出信号：401 还承载口令错、旧口令错等业务失败，
// 按状态码一律登出会让仍在登录态的请求被误踢回登录页。
function notifyUnauthorized(err: ApiError): void {
  if (err.status === 401 && err.code === 'unauthenticated') unauthorizedHandler?.()
}

async function send(path: string, options: RequestOptions): Promise<Response> {
  const headers: Record<string, string> = { Accept: 'application/json' }

  let body: BodyInit | undefined
  if (options.formData) {
    body = options.formData
  } else if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    body = JSON.stringify(options.body)
  }

  try {
    return await fetch(path, {
      method: options.method ?? 'GET',
      headers,
      body,
      credentials: 'include',
    })
  } catch (err) {
    throw new ApiError(
      0,
      'network_error',
      err instanceof Error ? err.message : 'network request failed',
    )
  }
}

function toApiError(status: number, text: string, statusText: string): ApiError {
  let parsed: unknown
  try {
    parsed = text ? JSON.parse(text) : undefined
  } catch {
    return new ApiError(status, 'bad_response', text.slice(0, 200))
  }
  const err = parsed as ApiErrorResponse | undefined
  return new ApiError(
    status,
    err?.error?.code ?? 'unknown',
    err?.error?.message || statusText || `HTTP ${status}`,
    err?.error?.details,
  )
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const res = await send(path, options)

  if (res.status === 204) {
    return undefined as T
  }

  const text = await res.text()
  if (!res.ok) {
    const err = toApiError(res.status, text, res.statusText)
    notifyUnauthorized(err)
    throw err
  }

  if (!text) {
    return undefined as T
  }
  try {
    return JSON.parse(text) as T
  } catch {
    throw new ApiError(res.status, 'bad_response', text.slice(0, 200))
  }
}

/** 下载二进制并返回响应头：文件名从 Content-Disposition 取；失败按错误信封抛 ApiError。 */
export async function requestBlob(
  path: string,
  options: Omit<RequestOptions, 'body' | 'formData'> = {},
): Promise<{ blob: Blob; headers: Headers }> {
  const res = await send(path, { ...options, method: options.method ?? 'GET' })
  if (!res.ok) {
    const err = toApiError(res.status, await res.text(), res.statusText)
    notifyUnauthorized(err)
    throw err
  }
  return { blob: await res.blob(), headers: res.headers }
}

export const get = <T>(path: string, options?: Omit<RequestOptions, 'method' | 'body'>) =>
  request<T>(path, { ...options, method: 'GET' })

export const post = <T>(
  path: string,
  body?: unknown,
  options?: Omit<RequestOptions, 'method' | 'body'>,
) => request<T>(path, { ...options, method: 'POST', body })

export const patch = <T>(
  path: string,
  body?: unknown,
  options?: Omit<RequestOptions, 'method' | 'body'>,
) => request<T>(path, { ...options, method: 'PATCH', body })

export const put = <T>(
  path: string,
  body?: unknown,
  options?: Omit<RequestOptions, 'method' | 'body'>,
) => request<T>(path, { ...options, method: 'PUT', body })

export const del = <T>(path: string, options?: Omit<RequestOptions, 'method' | 'body'>) =>
  request<T>(path, { ...options, method: 'DELETE' })
