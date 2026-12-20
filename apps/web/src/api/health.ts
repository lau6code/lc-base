/** 等回滚后实例重启恢复；用 /readyz 判断数据库与缓存均可用，端口监听不算。 */
import { ApiError, get } from './client'

const readyPollIntervalMs = 1000

/** 探活上限：优雅关闭最长 15 秒加容器重启时间。 */
const readyTimeoutMs = 90_000

export async function waitUntilReady(
  timeoutMs = readyTimeoutMs,
  intervalMs = readyPollIntervalMs,
): Promise<void> {
  const deadline = Date.now() + timeoutMs
  for (;;) {
    try {
      await get<{ status: string }>('/readyz')
      return
    } catch (err) {
      if (Date.now() + intervalMs > deadline) {
        throw new ApiError(
          0,
          'restart_timeout',
          err instanceof Error ? err.message : 'instance did not come back',
        )
      }
    }
    await new Promise((resolve) => setTimeout(resolve, intervalMs))
  }
}
