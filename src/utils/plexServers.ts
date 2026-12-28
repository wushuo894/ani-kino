interface PlexServerAddress {
  id: string
  urls: string[]
}

// 比较地址时统一主机名大小写、默认端口和末尾斜杠。
function normalizeServerURL(raw: string): string {
  try {
    return new URL(raw.trim()).href.replace(/\/+$/, '')
  } catch {
    return ''
  }
}

// 默认只选唯一的地址匹配项，或账号仅能访问的一台服务器。
export function defaultPlexServer(servers: readonly PlexServerAddress[], address: string): string | undefined {
  const preferred = normalizeServerURL(address)
  const exact = preferred ? servers.filter(server => server.urls.some(url => normalizeServerURL(url) === preferred)) : []
  if (exact.length === 1) return exact[0].id
  return servers.length === 1 ? servers[0].id : undefined
}
