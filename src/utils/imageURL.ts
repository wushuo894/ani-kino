import { ref } from 'vue'

// 与启动流程共享当前回环服务地址，端口变化时图片会重新生成地址。
export const streamBaseURL = ref('')

const loopbackStreamOrigin = /^http:\/\/127\.0\.0\.1:\d+(?=\/stream\/(?:file|remote-image|seek-thumb)(?:[?#]|$))/
const utf8Encoder = new TextEncoder()
const remoteOrigin = /^(?:https?:)?\/\//i

// 只在图片展示时改写地址，缓存中保存的原始地址仍可随时重新生成。
export function imageURL(raw?: string | null): string | undefined {
  const value = raw?.trim()
  if (!value) return undefined
  if (!remoteOrigin.test(value)) return value

  const base = streamBaseURL.value
  if (!base) return undefined
  if (loopbackStreamOrigin.test(value)) return remapStreamImageURL(value, base)

  // 与 Go 的 RawURLEncoding 对应，UTF-8 编码保留中文文件名与其余 URL 字符。
  const target = value.startsWith('//') ? `https:${value}` : value
  const bytes = utf8Encoder.encode(target)
  const encoded = btoa(Array.from(bytes, (byte) => String.fromCharCode(byte)).join(''))
    .replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  return `${base}/stream/remote-image?u=${encoded}`
}


// 启动快照只重定位应用已有的流地址，保留其他本机 Web 服务的原始地址。
export function remapStreamImageURL(raw: string, base: string): string {
  return raw && base ? raw.replace(loopbackStreamOrigin, base) : raw
}
