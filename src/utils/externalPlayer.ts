export interface ExternalPlayerOption {
  id: string
  name: string
  buildUrl: (streamUrl: string, title?: string) => string
}

export const EXTERNAL_PLAYERS: ExternalPlayerOption[] = [
  {
    id: 'iina',
    name: 'IINA',
    buildUrl: (u) => `iina://weblink?url=${encodeURIComponent(u)}`,
  },
  {
    id: 'mpv',
    name: 'MPV',
    buildUrl: (u) => `mpv://${u}`,
  },
  {
    id: 'infuse',
    name: 'Infuse',
    buildUrl: (u) => `infuse://x-callback-url/play?url=${encodeURIComponent(u)}`,
  },
  {
    id: 'potplayer',
    name: 'PotPlayer',
    buildUrl: (u) => `potplayer://${u}`,
  },
  {
    id: 'vlc',
    name: 'VLC',
    buildUrl: (u) => `vlc://${u}`,
  },
  {
    id: 'ddplay',
    name: '弹弹Play',
    buildUrl: (u) => `ddplay:${encodeURIComponent(u)}`,
  },
  {
    id: 'senplayer',
    name: 'SenPlayer',
    buildUrl: (u) => `SenPlayer://x-callback-url/play?url=${encodeURIComponent(u)}`,
  },
]

export function formatFileSize(bytes: number): string {
  if (!bytes || bytes <= 0) return ''
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let size = bytes
  let idx = 0
  while (size >= 1024 && idx < units.length - 1) {
    size /= 1024
    idx++
  }
  return `${size.toFixed(idx === 0 ? 0 : 2)} ${units[idx]}`
}

export function formatDateCN(raw: string): string {
  if (!raw) return ''
  const match = raw.match(/^(\d{4})-(\d{1,2})-(\d{1,2})/)
  if (!match) return raw
  return `${match[1]}年${Number(match[2])}月${Number(match[3])}日`
}
