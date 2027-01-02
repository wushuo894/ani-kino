import type { EpisodeItem, MediaTrack } from '../mygo'

export function formatBitrate(bps?: number): string {
  if (!bps || bps <= 0) return ''
  if (bps >= 1_000_000) {
    const mbps = bps / 1_000_000
    return mbps >= 100 ? `${Math.round(mbps)} Mbps` : `${mbps.toFixed(1)} Mbps`
  }
  if (bps >= 1_000) {
    return `${Math.round(bps / 1_000)} kbps`
  }
  return `${bps} bps`
}

export function formatVideoRangeLabel(vr?: string): string {
  if (!vr) return ''
  if (vr === 'DV') return '杜比视界'
  return vr
}

// 统计面板只接收渲染层的输出信息，防止缺少目标参数时误用片源或解码帧色彩。
export interface RenderOutputInfo {
  playbackReady: boolean
  hdrEdr?: boolean
  displayOutput?: string
  displayPrimaries?: string
}

// 切集时优先等待新画面，线性目标只显示其名称，不推测显示器的动态范围。
export function formatRenderOutput({ playbackReady, hdrEdr, displayOutput, displayPrimaries }: RenderOutputInfo): string {
  if (!playbackReady) return '等待首帧'
  if (displayOutput === 'hdr-edr' || hdrEdr) return 'HDR · macOS EDR'
  const gamut = displayPrimaries ? ` · ${displayPrimaries}` : ''
  switch (displayOutput) {
    case 'sdr': return `SDR${gamut}`
    case 'hdr-pq': return `HDR${gamut} · PQ`
    case 'hdr-hlg': return `HDR${gamut} · HLG`
    case 'scrgb': return `scRGB${gamut}`
    case 'linear': return `线性${gamut}`
    default: return displayOutput || gamut ? `范围未知${gamut}` : '内核未提供输出信息'
  }
}

export function videoRangeBadgeClass(vr?: string): string {
  if (!vr) return ''
  if (vr === 'DV') return 'is-dolby'
  if (vr === 'HDR10+' || vr === 'HDR Vivid') return 'is-hdr-plus'
  if (vr === 'HDR10' || vr === 'HLG' || vr === 'HDR') return 'is-hdr'
  return 'is-sdr'
}

export function buildMediaTrackRows(track: MediaTrack, episode?: EpisodeItem) {
  const width = track.width || episode?.videoWidth
  const height = track.height || episode?.videoHeight
  const rows = [
    { label: '标题', value: track.title },
    { label: '语言', value: track.language },
    { label: '编解码器', value: (track.codec || episode?.videoCodec)?.toUpperCase() },
    { label: '配置', value: track.profile },
    { label: '分辨率', value: width && height ? `${width} × ${height}` : episode?.videoResolution },
    { label: '动态范围', value: episode?.videoRange ? formatVideoRangeLabel(episode.videoRange) : '' },
    { label: '帧率', value: track.frameRate ? `${Number(track.frameRate.toFixed(3))} fps` : '' },
    { label: '码率', value: track.bitrate ? formatBitrate(track.bitrate) : '' },
    { label: '声道布局', value: track.layout },
    { label: '声道数', value: track.channels ? `${track.channels} ch` : '' },
    { label: '采样率', value: track.sampleRate ? `${track.sampleRate.toLocaleString()} Hz` : '' },
    { label: '位深度', value: track.bitDepth ? `${track.bitDepth} bit` : '' },
    { label: '默认', value: track.isDefault === undefined ? '' : track.isDefault ? '是' : '否' },
    { label: '强制', value: track.isForced === undefined ? '' : track.isForced ? '是' : '否' },
    { label: '来源', value: track.type === 'subtitle' || track.type === 'audio' ? (track.external ? '外挂' : '内封') : '' },
  ]
  return rows.filter((row) => row.value)
}
