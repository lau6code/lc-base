import { get, patch, post } from './client'
import type { SettingsView } from '@/types'

export const getSettings = () => get<SettingsView>('/api/v1/settings')

/** 批量更新；body 是键值扁平映射，未注册键 400、env 钉死键 409，不静默忽略。 */
export const patchSettings = (body: Record<string, unknown>) =>
  patch<SettingsView>('/api/v1/settings', body)

export const resetSetting = (key: string) =>
  post<SettingsView>(`/api/v1/settings/${encodeURIComponent(key)}/reset`)
