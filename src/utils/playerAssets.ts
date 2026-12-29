import type { PlayerRuntimeStatus } from '../mygo'

interface RequiredPlayerAssetItem {
  key: 'libmpv' | 'ffmpeg' | 'libass' | 'shaders' | 'font'
  name: string
  desc: string
  ready: boolean
}

/** 判断当前生效的首选内核是否为 macOS 原生 AVPlayer。 */
export function isAVPlayerPreferred(status: PlayerRuntimeStatus | null | undefined): boolean {
  return Boolean(status?.avPlayerAvailable && status?.preferredEngine === 'avplayer')
}

/** 返回当前首选内核进入播放器前必须就绪的组件列表。 */
export function getRequiredPlayerAssets(status: PlayerRuntimeStatus | null | undefined): RequiredPlayerAssetItem[] {
  if (isAVPlayerPreferred(status)) {
    return [
      {
        key: 'ffmpeg',
        name: 'FFmpeg',
        desc: 'MKV / 蓝光 ISO / 杜比转封装、图形字幕与缩略图预览',
        ready: Boolean(status?.ffmpegReady),
      },
      {
        key: 'libass',
        name: 'libass 字幕引擎',
        desc: 'ASS / SSA 番剧特效字幕原生渲染',
        ready: Boolean(status?.libassReady),
      },
      {
        key: 'font',
        name: '兜底字体',
        desc: '中文字幕显示与防缺字必需',
        ready: Boolean(status?.fontReady),
      },
    ]
  }

  return [
    {
      key: 'libmpv',
      name: 'libmpv 内核',
      desc: '核心视频解码与播放引擎',
      ready: Boolean(status?.libmpvReady),
    },
    {
      key: 'ffmpeg',
      name: 'FFmpeg',
      desc: '进度条缩略图预览与媒体辅助处理',
      ready: Boolean(status?.ffmpegReady),
    },
    {
      key: 'shaders',
      name: 'Anime4K 着色器',
      desc: '番剧实时超分与画质增强预设',
      ready: Boolean(status?.shadersReady),
    },
    {
      key: 'font',
      name: '兜底字体',
      desc: '中文字幕显示与防缺字必需',
      ready: Boolean(status?.fontReady),
    },
  ]
}

/** 判断当前首选内核的全部必需组件是否已就绪。 */
export function arePlayerAssetsComplete(status: PlayerRuntimeStatus | null | undefined): boolean {
  if (!status) return false
  return getRequiredPlayerAssets(status).every(item => item.ready)
}
