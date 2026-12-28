import type { PluginStoreEntry } from '../mygo'

export const PLUGIN_CHECK_STARTUP_DELAY = 10_000
export const PLUGIN_UPDATE_TTL = 60 * 60_000
export const PLUGIN_CHECK_RETRY_DELAY = 5 * 60_000

// 首页和商店只提示当前客户端可安装的更新。
export function isPluginUpdatable(entry: PluginStoreEntry): boolean {
  return Boolean(entry.installed && entry.hasUpdate && entry.compatible)
}

// 仅在成功缓存到期、启动延迟结束且失败退避已过后才开始自动查询。
export function nextPluginCheckAt(startupAt: number, checkedAt: number, retryAt: number): number {
  return Math.max(startupAt, checkedAt ? checkedAt + PLUGIN_UPDATE_TTL : 0, retryAt)
}
