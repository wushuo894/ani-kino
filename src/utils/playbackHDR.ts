export const hdrModeOptions = [
  { id: 'auto', label: '自动 HDR', description: '显示器支持 HDR 时启用，其他情况自动映射到 SDR' },
  { id: 'tone-map', label: '色调映射', description: '将 HDR 转成 SDR，使用增强的亮度映射' },
  { id: 'off', label: '关闭', description: '使用播放器默认的 SDR 转换' },
] as const

export type HDRMode = (typeof hdrModeOptions)[number]['id']

// 旧版播放状态只提供色调映射开关，首次同步时也能显示对应选项。
export function resolveHDRMode(mode: string | undefined, legacyToneMapping: boolean): HDRMode {
  const known = hdrModeOptions.find(option => option.id === mode)
  return known?.id ?? (legacyToneMapping ? 'tone-map' : 'auto')
}
