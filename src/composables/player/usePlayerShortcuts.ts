import { toValue, type ComputedRef, type MaybeRefOrGetter, type Ref } from 'vue'
import { useEventListener } from '@vueuse/core'
import type { EpisodeItem, PlayerPlaybackState } from '../../mygo'

interface PlayerShortcutsContext {
  state: Ref<PlayerPlaybackState>
  keybindings: Ref<Record<string, string>>
  defaultKeys: Record<string, string>
  volumeLimit: ComputedRef<number>
  systemPlayback: ComputedRef<boolean>
  prevEpisode: ComputedRef<EpisodeItem | null>
  nextEpisode: ComputedRef<EpisodeItem | null>
  panels: {
    quality: Ref<boolean>
    chapter: Ref<boolean>
    speed: Ref<boolean>
    audio: Ref<boolean>
    version: Ref<boolean>
    sub: Ref<boolean>
    danmaku: Ref<boolean>
    episodeDrawer: Ref<boolean>
  }
  showToast: (text: string, durationMs?: number) => void
  onClose: () => void
  onToggleMiniMode: () => void | Promise<void>
  onSkipOpEd: () => void
  onTogglePause: () => void | Promise<void>
  onSeekRelative: (targetSec: number, deltaSec: number) => void
  onStartRightHold: () => void
  onReleaseRightHold: () => boolean
  onVolumeChange: (nextVol: number) => void
  onToggleFullscreen: () => void
  onToggleDanmaku: () => void
  onScreenshot: () => void | Promise<void>
  onToggleMute: () => void
  onFrameStep: (forward: boolean) => void | Promise<void>
  onToggleABLoop: () => void | Promise<void>
  onSwitchEpisode: (episodeId: string) => void
  onSubDelay: (delta: number) => void | Promise<void>
  onStepChapter: (delta: 1 | -1) => void | Promise<void>
  onAudioDelay: (delta: number) => void | Promise<void>
}

// 设置页和播放页共用固定修饰键顺序，无修饰键时兼容原有的单键配置。
export function playerShortcutCode(event: KeyboardEvent): string {
  if (!event.code || event.code === 'Unidentified' || /^(Control|Shift|Alt|Meta)(Left|Right)$/.test(event.code)) return ''
  return [
    event.ctrlKey && 'Ctrl', event.altKey && 'Alt', event.shiftKey && 'Shift',
    event.metaKey && 'Meta', event.code,
  ].filter(Boolean).join('+')
}

// 设置页键帽与播放器提示使用相同的显示名称，组合键按录入时的顺序逐段格式化。
export function formatKeyCode(code: string): string {
  if (!code) return '未设置'
  if (code.includes('+')) return code.split('+').map(formatKeyCode).join(' + ')
  return code
    .replace(/^Key/, '')
    .replace(/^Digit/, '')
    .replace('ArrowLeft', '←')
    .replace('ArrowRight', '→')
    .replace('ArrowUp', '↑')
    .replace('ArrowDown', '↓')
    .replace('BracketLeft', '[')
    .replace('BracketRight', ']')
    .replace('Comma', ',')
    .replace('Period', '.')
    .replace('Minus', '-')
    .replace('Equal', '=')
}

// 录入、冲突检测、键盘事件和悬停提示共用同一套回退规则。
export function usePlayerBindings(
  keys: MaybeRefOrGetter<Record<string, string> | undefined>,
  defaults: MaybeRefOrGetter<Record<string, string>>,
) {
  // 读取时再取最新配置，支持异步加载设置、交换键位和恢复默认。
  function binding(action: string): string {
    return toValue(keys)?.[action] || toValue(defaults)[action] || ''
  }

  // 操作没有可用键位时省略整个括号，包括弹幕快速开关等附加说明。
  function shortcutHint(action: string, note = ''): string {
    const code = binding(action)
    if (!code) return ''
    return ` (${formatKeyCode(code)}${note ? ' ' + note : ''})`
  }

  return { binding, shortcutHint }
}

// 保留播放器导航、章节和全局隐私锁按键，避免录入无法触发的组合。
export function reservedShortcut(code: string): string | undefined {
  switch (code) {
    case 'Escape': return '退出'
    case 'Tab': return '跳过片头片尾'
    case 'PageUp':
    case 'PageDown': return '切换章节'
    case 'Ctrl+Shift+KeyP':
    case 'Shift+Meta+KeyP':
    case 'Ctrl+Shift+Meta+KeyP': return '隐私锁'
    case 'BrowserBack':
    case 'BrowserForward': return '页面导航'
  }
}

/**
 * 统一管理播放器全局键盘快捷键与长按快进键倍速交互。
 */
export function usePlayerShortcuts(ctx: PlayerShortcutsContext) {
  const { binding } = usePlayerBindings(ctx.keybindings, ctx.defaultKeys)
  // 只响应由播放器接收的快进按键，输入框中的方向键松开时不触发跳转。
  let forwardKey = ''

  // 普通快进和快退只给出轻量提示，保持控制栏的显隐状态和原有自动隐藏计时。
  function handleKeydown(e: KeyboardEvent) {
    if (e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement) return
    if (e.isComposing || e.defaultPrevented) return
    // 长按期间松开修饰键后，主键的自动重复仍属于本次快进，不能触发同键的其他动作。
    if (forwardKey && e.code === forwardKey) {
      e.preventDefault()
      return
    }
    const code = playerShortcutCode(e)
    if (!code) return
    // 精确匹配全部修饰键，按组合键不会触发同名的单键操作。
    const matchKey = (action: string) => code === binding(action)
    if (code === 'Escape') {
      e.preventDefault()
      const { panels } = ctx
      if (panels.quality.value) {
        panels.quality.value = false
      } else if (panels.chapter.value) {
        panels.chapter.value = false
      } else if (panels.speed.value) {
        panels.speed.value = false
      } else if (panels.audio.value) {
        panels.audio.value = false
      } else if (panels.version.value) {
        panels.version.value = false
      } else if (panels.sub.value) {
        panels.sub.value = false
      } else if (panels.danmaku.value) {
        panels.danmaku.value = false
      } else if (panels.episodeDrawer.value) {
        panels.episodeDrawer.value = false
      } else if (ctx.state.value.miniMode) {
        void ctx.onToggleMiniMode()
      } else {
        ctx.onClose()
      }
      return
    }
    if (code === 'Tab' && ctx.state.value.skipKind) {
      e.preventDefault()
      ctx.onSkipOpEd()
      return
    }
    if (matchKey('togglePause')) {
      e.preventDefault()
      if (!e.repeat) void ctx.onTogglePause()
    } else if (matchKey('seekBack')) {
      e.preventDefault()
      const step = ctx.state.value.seekStepSec || 5
      const targetSec = Math.max(0, ctx.state.value.positionSec - step)
      ctx.showToast(`快退 ${step} 秒`, 1000)
      ctx.onSeekRelative(targetSec, -step)
    } else if (matchKey('seekForward')) {
      e.preventDefault()
      if (e.repeat) return
      forwardKey = e.code
      ctx.onStartRightHold()
    } else if (matchKey('volumeUp')) {
      e.preventDefault()
      ctx.onVolumeChange(Math.min(ctx.volumeLimit.value, ctx.state.value.volume + 5))
      ctx.showToast(`音量 ${ctx.state.value.volume}%`, 1000)
    } else if (matchKey('volumeDown')) {
      e.preventDefault()
      ctx.onVolumeChange(Math.max(0, ctx.state.value.volume - 5))
      ctx.showToast(`音量 ${Math.max(0, ctx.state.value.volume)}%`, 1000)
    } else if (matchKey('toggleFull')) {
      e.preventDefault()
      ctx.onToggleFullscreen()
    } else if (matchKey('toggleDanmaku')) {
      e.preventDefault()
      ctx.onToggleDanmaku()
    } else if (matchKey('screenshot')) {
      e.preventDefault()
      void ctx.onScreenshot()
    } else if (matchKey('toggleMute')) {
      e.preventDefault()
      ctx.onToggleMute()
    } else if (matchKey('frameBack')) {
      e.preventDefault()
      void ctx.onFrameStep(false)
    } else if (matchKey('frameForward')) {
      e.preventDefault()
      void ctx.onFrameStep(true)
    } else if (matchKey('abLoop')) {
      e.preventDefault()
      void ctx.onToggleABLoop()
    } else if (matchKey('toggleMini')) {
      e.preventDefault()
      void ctx.onToggleMiniMode()
    } else if (matchKey('prevEpisode') && ctx.prevEpisode.value) {
      e.preventDefault()
      ctx.onSwitchEpisode(ctx.prevEpisode.value.id)
    } else if (matchKey('nextEpisode') && ctx.nextEpisode.value) {
      e.preventDefault()
      ctx.onSwitchEpisode(ctx.nextEpisode.value.id)
    } else if (matchKey('subDelayMinus')) {
      e.preventDefault()
      void ctx.onSubDelay(-0.1)
    } else if (matchKey('subDelayPlus')) {
      e.preventDefault()
      void ctx.onSubDelay(0.1)
    } else if (code === 'PageUp' && ctx.state.value.chapters.length > 0) {
      e.preventDefault()
      void ctx.onStepChapter(-1)
    } else if (code === 'PageDown' && ctx.state.value.chapters.length > 0) {
      e.preventDefault()
      void ctx.onStepChapter(1)
    } else if (matchKey('audioDelayMinus') && !ctx.systemPlayback.value) {
      e.preventDefault()
      void ctx.onAudioDelay(-0.05)
    } else if (matchKey('audioDelayPlus') && !ctx.systemPlayback.value) {
      e.preventDefault()
      void ctx.onAudioDelay(0.05)
    } else if (code === 'KeyZ' || code === 'KeyX') {
      // 保留旧版字幕延迟别名，显式绑定其他操作时让用户配置优先。
      const bindings = { ...ctx.defaultKeys, ...ctx.keybindings.value }
      if (Object.values(bindings).includes(code)) return
      e.preventDefault()
      void ctx.onSubDelay(code === 'KeyZ' ? -0.1 : 0.1)
    }
  }

  // 短按松开时快进，长按则仅退出临时倍速。
  function handleKeyup(e: KeyboardEvent) {
    // 组合键已在按下时匹配，松开时只认当时的物理主键，允许修饰键先松开。
    if (!forwardKey || e.code !== forwardKey) return
    forwardKey = ''
    const wasHolding = ctx.onReleaseRightHold()
    if (!wasHolding) {
      const step = ctx.state.value.seekStepSec || 5
      const nextPos = ctx.state.value.positionSec + step
      const targetSec = ctx.state.value.durationSec > 0 ? Math.min(ctx.state.value.durationSec, nextPos) : nextPos
      ctx.showToast(`快进 ${step} 秒`, 1000)
      ctx.onSeekRelative(targetSec, step)
    }
  }

  // 窗口失焦可能收不到 keyup，取消临时倍速且不触发短按快进。
  useEventListener(window, 'blur', () => {
    if (!forwardKey) return
    forwardKey = ''
    ctx.onReleaseRightHold()
  })
  useEventListener(window, 'keydown', handleKeydown)
  useEventListener(window, 'keyup', handleKeyup)
}
