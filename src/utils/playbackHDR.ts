export const hdrModeOptions = [
  { id: 'auto', label: '自动 HDR', description: '显示器支持 HDR 时启用，其他情况自动映射到 SDR' },
  { id: 'tone-map', label: '色调映射', description: '将 HDR 转成 SDR，使用增强的亮度映射' },
  { id: 'off', label: '关闭', description: '使用播放器默认的 SDR 转换' },
] as const

export type HDRMode = (typeof hdrModeOptions)[number]['id']

// 播放状态尚未初始化时，使用默认 HDR 模式。
export function resolveHDRMode(mode: string | undefined): HDRMode {
  const known = hdrModeOptions.find(option => option.id === mode)
  return known?.id ?? 'auto'
}
