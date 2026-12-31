import { type ComputedRef, type Ref } from 'vue'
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

/**
 * 统一管理播放器全局键盘快捷键与长按右方向键倍速交互。
 */
export function usePlayerShortcuts(ctx: PlayerShortcutsContext) {
  // 只响应由播放器接收的快进按键，输入框中的方向键松开时不触发跳转。
  let forwardPressed = false

  // 按用户配置的键位匹配播放操作。
  function matchKey(e: KeyboardEvent, action: string): boolean {
    const code = ctx.keybindings.value[action] || ctx.defaultKeys[action]
    return Boolean(code && e.code === code)
  }

  // 普通快进和快退只给出轻量提示，保持控制栏的显隐状态和原有自动隐藏计时。
  function handleKeydown(e: KeyboardEvent) {
    if (e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement) return
    if (e.key === 'Escape') {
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
    if (e.key === 'Tab' && ctx.state.value.skipKind) {
      e.preventDefault()
      ctx.onSkipOpEd()
      return
    }
    if (matchKey(e, 'togglePause')) {
      e.preventDefault()
      if (!e.repeat) void ctx.onTogglePause()
    } else if (matchKey(e, 'seekBack')) {
      e.preventDefault()
      const step = ctx.state.value.seekStepSec || 5
      const targetSec = Math.max(0, ctx.state.value.positionSec - step)
      ctx.showToast(`快退 ${step} 秒`, 1000)
      ctx.onSeekRelative(targetSec, -step)
    } else if (matchKey(e, 'seekForward')) {
      e.preventDefault()
      if (e.repeat) return
      forwardPressed = true
      ctx.onStartRightHold()
    } else if (matchKey(e, 'volumeUp')) {
      e.preventDefault()
      ctx.onVolumeChange(Math.min(ctx.volumeLimit.value, ctx.state.value.volume + 5))
      ctx.showToast(`音量 ${ctx.state.value.volume}%`, 1000)
    } else if (matchKey(e, 'volumeDown')) {
      e.preventDefault()
      ctx.onVolumeChange(Math.max(0, ctx.state.value.volume - 5))
      ctx.showToast(`音量 ${Math.max(0, ctx.state.value.volume)}%`, 1000)
    } else if (matchKey(e, 'toggleFull')) {
      e.preventDefault()
      ctx.onToggleFullscreen()
    } else if (matchKey(e, 'toggleDanmaku')) {
      e.preventDefault()
      ctx.onToggleDanmaku()
    } else if (matchKey(e, 'screenshot')) {
      e.preventDefault()
      void ctx.onScreenshot()
    } else if (matchKey(e, 'toggleMute')) {
      e.preventDefault()
      ctx.onToggleMute()
    } else if (matchKey(e, 'frameBack')) {
      e.preventDefault()
      void ctx.onFrameStep(false)
    } else if (matchKey(e, 'frameForward')) {
      e.preventDefault()
      void ctx.onFrameStep(true)
    } else if (matchKey(e, 'abLoop')) {
      e.preventDefault()
      void ctx.onToggleABLoop()
    } else if (matchKey(e, 'toggleMini')) {
      e.preventDefault()
      void ctx.onToggleMiniMode()
    } else if (matchKey(e, 'prevEpisode') && ctx.prevEpisode.value) {
      e.preventDefault()
      ctx.onSwitchEpisode(ctx.prevEpisode.value.id)
    } else if (matchKey(e, 'nextEpisode') && ctx.nextEpisode.value) {
      e.preventDefault()
      ctx.onSwitchEpisode(ctx.nextEpisode.value.id)
    } else if (matchKey(e, 'subDelayMinus') || e.key === 'z' || e.key === 'Z') {
      e.preventDefault()
      void ctx.onSubDelay(-0.1)
    } else if (matchKey(e, 'subDelayPlus') || e.key === 'x' || e.key === 'X') {
      e.preventDefault()
      void ctx.onSubDelay(0.1)
    } else if (e.key === 'PageUp' && ctx.state.value.chapters.length > 0) {
      e.preventDefault()
      void ctx.onStepChapter(-1)
    } else if (e.key === 'PageDown' && ctx.state.value.chapters.length > 0) {
      e.preventDefault()
      void ctx.onStepChapter(1)
    } else if (!ctx.systemPlayback.value && matchKey(e, 'audioDelayMinus')) {
      e.preventDefault()
      void ctx.onAudioDelay(-0.05)
    } else if (!ctx.systemPlayback.value && matchKey(e, 'audioDelayPlus')) {
      e.preventDefault()
      void ctx.onAudioDelay(0.05)
    }
  }

  // 短按松开时快进，长按则仅退出临时倍速。
  function handleKeyup(e: KeyboardEvent) {
    if (!forwardPressed || !matchKey(e, 'seekForward')) return
    forwardPressed = false
    const wasHolding = ctx.onReleaseRightHold()
    if (!wasHolding) {
      const step = ctx.state.value.seekStepSec || 5
      const nextPos = ctx.state.value.positionSec + step
      const targetSec = ctx.state.value.durationSec > 0 ? Math.min(ctx.state.value.durationSec, nextPos) : nextPos
      ctx.showToast(`快进 ${step} 秒`, 1000)
      ctx.onSeekRelative(targetSec, step)
    }
  }

  useEventListener(window, 'keydown', handleKeydown)
  useEventListener(window, 'keyup', handleKeyup)
}
