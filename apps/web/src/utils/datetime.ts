/** 时间格式化：unix 秒转本地时区固定格式，不依赖 toLocaleString。 */

const pad2 = (value: number): string => String(value).padStart(2, '0')

export function formatDateTime(seconds: number): string {
  const date = new Date(seconds * 1000)
  const day = `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`
  const time = `${pad2(date.getHours())}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`
  return `${day} ${time}`
}

export function formatClockTime(seconds: number): string {
  const date = new Date(seconds * 1000)
  return `${pad2(date.getHours())}:${pad2(date.getMinutes())}`
}
