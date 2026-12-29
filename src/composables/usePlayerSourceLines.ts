import { computed, ref, watch, type Ref } from 'vue'
import {
  App as Backend,
  events,
  type MediaSource,
  type PlaybackFailureNotice,
  type PlayerPlaybackState,
  type SourceLine,
  type SourceLineProbeResult,
} from '../mygo'

interface UsePlayerSourceLinesOptions {
  state: Ref<PlayerPlaybackState>
  getSourceIdProp: () => string
  isOfflineOnly: () => boolean
  getFailure: () => PlaybackFailureNotice | null | undefined
  showToast: (msg: string, ms?: number) => void
  onError: (msg: string) => void
  onWarn: (msg: string) => void
}

export function usePlayerSourceLines(opts: UsePlayerSourceLinesOptions) {
  const showLinePanel = ref(false)
  const currentSourceObj = ref<MediaSource | null>(null)
  const lineProbeMap = ref<Record<string, SourceLineProbeResult>>({})
  const lineProbing = ref(false)
  const lineSwitching = ref(false)

  const availableSourceLines = computed<SourceLine[]>(() => currentSourceObj.value?.lines || [])
  const activeSourceLineId = computed(() => currentSourceObj.value?.activeLineId || '')
  const recoveryBackupLines = computed(() =>
    opts.isOfflineOnly() || opts.state.value.offlineLocal || availableSourceLines.value.length <= 1
      ? []
      : availableSourceLines.value.filter((line) => line.id !== activeSourceLineId.value),
  )
  const activeSourceLineName = computed(() => {
    const cur = availableSourceLines.value.find((l) => l.id === activeSourceLineId.value)
    return cur?.name || '线路'
  })

  function currentSourceId(): string {
    return (opts.state.value.sourceId || opts.getSourceIdProp() || '').trim()
  }

  async function refreshCurrentSourceLines() {
    const sid = currentSourceId()
    if (!sid) {
      currentSourceObj.value = null
      return
    }
    try {
      const list = (await Backend.listSources()) || []
      if (currentSourceId() === sid) {
        currentSourceObj.value = list.find((s) => s.id === sid) || null
      }
    } catch {
      if (currentSourceId() === sid) {
        currentSourceObj.value = null
      }
    }
  }

  async function handleProbePlayerLines() {
    if (lineProbing.value || !currentSourceObj.value || availableSourceLines.value.length <= 1) return
    lineProbing.value = true
    try {
      const res = (await Backend.testSourceLines(currentSourceObj.value)) || []
      const nextMap: Record<string, SourceLineProbeResult> = {}
      for (const r of res) {
        nextMap[r.lineId] = r
      }
      lineProbeMap.value = nextMap
    } catch {
      // 忽略测速异常
    } finally {
      lineProbing.value = false
    }
  }

  async function handleSwitchPlayerLine(line: SourceLine) {
    if (lineSwitching.value || line.id === activeSourceLineId.value) return
    lineSwitching.value = true
    showLinePanel.value = false
    opts.showToast(`正在切换线路「${line.name}」并续播...`, 2400)
    try {
      const switched = await Backend.playerSwitchSourceLine(line.id)
      if (currentSourceObj.value) {
        currentSourceObj.value = { ...currentSourceObj.value, activeLineId: switched.id, url: switched.url }
      }
      opts.showToast(`已切换至线路「${switched.name || line.name}」`, 1800)
    } catch (err: any) {
      opts.onError(err?.message || '切换线路失败')
      void refreshCurrentSourceLines()
    } finally {
      lineSwitching.value = false
    }
  }

  function shortLineHost(raw?: string): string {
    const s = (raw || '').trim()
    if (!s) return ''
    return s.replace(/^https?:\/\//i, '').replace(/\/+$/, '')
  }

  async function handleAutoPickPlayerFastestLine() {
    if (lineSwitching.value || lineProbing.value || availableSourceLines.value.length <= 1) return
    if (Object.keys(lineProbeMap.value).length === 0) {
      await handleProbePlayerLines()
    }
    const best = availableSourceLines.value
      .filter((line) => lineProbeMap.value[line.id]?.ok)
      .sort((a, b) => (lineProbeMap.value[a.id]?.latencyMs ?? 999999) - (lineProbeMap.value[b.id]?.latencyMs ?? 999999))[0]
    if (!best) {
      opts.onWarn('暂无可用线路')
      return
    }
    if (best.id === activeSourceLineId.value) {
      showLinePanel.value = false
      opts.showToast(`当前线路「${best.name}」已是最快（${lineProbeMap.value[best.id].latencyMs}ms）`, 1800)
      return
    }
    await handleSwitchPlayerLine(best)
  }

  function subscribeSourceLineEvents(): () => void {
    return events.sourceLineSwitched.on((event) => {
      if (event.sourceId === currentSourceId()) {
        void refreshCurrentSourceLines()
      }
    })
  }

  watch(
    opts.getSourceIdProp,
    () => {
      lineProbeMap.value = {}
      void refreshCurrentSourceLines()
    },
    { immediate: true },
  )

  watch(opts.getFailure, async (next) => {
    if (!next) return
    await refreshCurrentSourceLines()
    if (opts.getFailure() && recoveryBackupLines.value.length > 0) {
      void handleProbePlayerLines()
    }
  })

  watch(showLinePanel, async (open) => {
    if (open) {
      await refreshCurrentSourceLines()
      if (showLinePanel.value) void handleProbePlayerLines()
    }
  })

  return {
    showLinePanel,
    currentSourceObj,
    lineProbeMap,
    lineProbing,
    lineSwitching,
    availableSourceLines,
    activeSourceLineId,
    recoveryBackupLines,
    activeSourceLineName,
    refreshCurrentSourceLines,
    handleProbePlayerLines,
    handleSwitchPlayerLine,
    shortLineHost,
    handleAutoPickPlayerFastestLine,
    subscribeSourceLineEvents,
  }
}
