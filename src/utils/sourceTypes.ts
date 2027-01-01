export type SourceTypeGroup = 'server' | 'storage' | 'plugin'

export interface SourceTypeMeta {
  value: string
  label: string
  badge: string
  color: string
  desc: string
  group: SourceTypeGroup
  disabled?: boolean
  iconDataUrl?: string
}

/** 内置播放源类型卡片元数据（供播放源管理页与编辑弹窗共享）。 */
export const BUILTIN_SOURCE_TYPE_CARDS: SourceTypeMeta[] = [
  { value: 'anikino', label: 'AniKino Server', badge: 'AK', color: '#7068ef', desc: '原生媒体库 · 实时同步', group: 'server' },
  { value: 'emby', label: 'Emby', badge: 'EM', color: '#52b54b', desc: '媒体服务器', group: 'server' },
  { value: 'jellyfin', label: 'Jellyfin', badge: 'JF', color: '#aa5cc3', desc: '开源媒体库', group: 'server' },
  { value: 'plex', label: 'Plex', badge: 'PX', color: '#e5a00d', desc: 'Token 接入', group: 'server' },
  { value: 'anirss', label: 'ANI-RSS', badge: 'AR', color: '#6366f1', desc: 'API Key 接入', group: 'server' },
  { value: 'openlist', label: 'OpenList', badge: 'OL', color: '#06b6d4', desc: '网盘聚合 / AList', group: 'storage' },
  { value: 'webdav', label: 'WebDAV', badge: 'WD', color: '#0ea5e9', desc: '网盘 / NAS', group: 'storage' },
  { value: 'smb', label: 'SMB', badge: 'SM', color: '#14b8a6', desc: '局域网共享', group: 'storage' },
  { value: 'nfs', label: 'NFS', badge: 'NF', color: '#f97316', desc: 'Linux / NAS', group: 'storage' },
  { value: 'local', label: '本地目录', badge: '本', color: '#38bdf8', desc: '读取刮削文件', group: 'storage' },
]

/** 是否为远程文件系统类播放源（WebDAV / OpenList / SMB / NFS）。 */
export function isRemoteFSType(t: string): boolean {
  return t === 'webdav' || t === 'openlist' || t === 'smb' || t === 'nfs'
}

/** 是否为走本机 SQLite 扫描索引与刮削的播放源（本地目录及远程文件系统）。 */
export function isIndexedSourceType(t: string): boolean {
  return t === 'local' || isRemoteFSType(t)
}

/** 是否支持服务端首字母绝对位置跳转（Emby）。 */
export function supportsNativeTitleIndex(t = ''): boolean {
  return t === 'emby'
}

/** 查询内置播放源元信息（未知类型兜底返回最后一项「本地目录」）。 */
export function getBuiltinSourceTypeMeta(type: string): SourceTypeMeta {
  return (
    BUILTIN_SOURCE_TYPE_CARDS.find((t) => t.value === type) ??
    BUILTIN_SOURCE_TYPE_CARDS[BUILTIN_SOURCE_TYPE_CARDS.length - 1]
  )
}

/** 界面展示识别出的服务器品牌，内部仍沿用 Emby 的播放、下载和多线路能力。 */
export function displaySourceType(source: { type: string, extra?: Record<string, string> }): string {
  return source.type === 'emby' && (source.extra?.aniKinoServerId || source.extra?.aniKinoNative === 'true')
    ? 'anikino' : source.type
}

/** 服务端声明新增能力时，旧客户端仅显示已接入的功能。 */
export function nativeFeatureLabels(features = ''): string[] {
  const labels: Record<string, string> = {
    HomeShelves: '聚合首页', SeasonOutline: '按季加载', WatchHistory: '完整观看历史',
    ImageVersions: '图片版本缓存', LibraryEvents: '实时同步',
  }
  return features.split(',').map(key => labels[key]).filter(Boolean)
}
