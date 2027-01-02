import { computed, markRaw, ref, shallowRef, type Ref } from 'vue'
import { useDebounceFn, useStorage } from '@vueuse/core'
import type { DanmakuRendererMode } from '../utils/danmakuRenderer'
import {
  App as Backend,
  type AppSettings,
  type DanmakuSearchEpisode,
  type PlayerDanmakuPayload,
  type PlayerPlaybackState,
} from '../mygo'

export interface DanmakuStyleState {
  renderer: DanmakuRendererMode
  opacity: number
  fontSize: number
  areaPct: number
  speed: number
  blockTop: boolean
  blockBottom: boolean
  blockScroll: boolean
}

export const DEFAULT_DANMAKU_STYLE: DanmakuStyleState = {
  renderer: 'auto',
  opacity: 80,
  fontSize: 38,
  areaPct: 50,
  speed: 1.0,
  blockTop: false,
  blockBottom: false,
  blockScroll: false,
}

export interface DanmakuAnimeGroup {
  key: string
  animeTitle: string
  sourceName: string
  episodes: DanmakuSearchEpisode[]
}

export const danmakuAreaOptions = [
  { id: 25, label: '1/4 屏' },
  { id: 50, label: '半屏' },
  { id: 75, label: '3/4 屏' },
  { id: 100, label: '全屏' },
]

export function formatDanmakuMatchSummary(m?: { animeTitle?: string; episodeTitle?: string } | null): string {
  if (!m) return ''
  const anime = (m.animeTitle || '').trim()
  const ep = (m.episodeTitle || '').trim()
  if (anime && ep) return `${anime} · ${ep}`
  return anime || ep
}

interface UsePlayerDanmakuOptions {
  state: Ref<PlayerPlaybackState>
  mediaTitle: Ref<string>
  showToast: (msg: string, ms?: number) => void
  toggleHint: () => string
}

export function usePlayerDanmaku(opts: UsePlayerDanmakuOptions) {
  const danmakuOffset = ref(0)
  const danmakuKeyword = ref('')
  const danmakuSearching = ref(false)
  const danmakuApplying = ref(false)
  const danmakuApplyingKey = ref('')
  const danmakuResults = ref<DanmakuSearchEpisode[]>([])
  const danmakuPayload = shallowRef<PlayerDanmakuPayload | null>(null)
  const danmakuHeatmapEnabled = ref(false)
  const danmakuStyle = ref<DanmakuStyleState>({ ...DEFAULT_DANMAKU_STYLE })

  function clampDanmakuStyle(next: Partial<DanmakuStyleState>, base: DanmakuStyleState): DanmakuStyleState {
    const rawOpacity = next.opacity ?? base.opacity
    const rawFontSize = next.fontSize ?? base.fontSize
    const rawArea = next.areaPct ?? base.areaPct
    const rawSpeed = next.speed ?? base.speed
    return {
      renderer: next.renderer ?? base.renderer,
      opacity: Math.max(20, Math.min(100, Math.round(rawOpacity))),
      fontSize: Math.max(18, Math.min(60, Math.round(rawFontSize))),
      areaPct: [25, 50, 75, 100].includes(rawArea) ? rawArea : DEFAULT_DANMAKU_STYLE.areaPct,
      speed: Math.max(0.5, Math.min(2.0, Math.round(rawSpeed * 10) / 10)),
      blockTop: next.blockTop ?? base.blockTop,
      blockBottom: next.blockBottom ?? base.blockBottom,
      blockScroll: next.blockScroll ?? base.blockScroll,
    }
  }

  function initDanmakuStyleFromSettings(cfg: Partial<AppSettings>) {
    danmakuStyle.value = clampDanmakuStyle(
      {
        renderer: cfg.danmakuRenderer === 'webgl2' || cfg.danmakuRenderer === 'canvas2d' ? cfg.danmakuRenderer : 'auto',
        opacity: cfg.danmakuOpacity || DEFAULT_DANMAKU_STYLE.opacity,
        fontSize: cfg.danmakuFontSize || DEFAULT_DANMAKU_STYLE.fontSize,
        areaPct: cfg.danmakuAreaPct || DEFAULT_DANMAKU_STYLE.areaPct,
        speed: cfg.danmakuSpeed || DEFAULT_DANMAKU_STYLE.speed,
        blockTop: Boolean(cfg.danmakuBlockTop),
        blockBottom: Boolean(cfg.danmakuBlockBottom),
        blockScroll: Boolean(cfg.danmakuBlockScroll),
      },
      DEFAULT_DANMAKU_STYLE,
    )
  }

  async function saveDanmakuStyleNow(styleSnapshot: DanmakuStyleState, reloadPayload: boolean) {
    try {
      const cfg = await Backend.getSettings()
      if (!cfg) return
      await Backend.saveSettings({
        ...cfg,
        danmakuRenderer: styleSnapshot.renderer,
        danmakuOpacity: styleSnapshot.opacity,
        danmakuFontSize: styleSnapshot.fontSize,
        danmakuAreaPct: styleSnapshot.areaPct,
        danmakuSpeed: styleSnapshot.speed,
        danmakuBlockTop: styleSnapshot.blockTop,
        danmakuBlockBottom: styleSnapshot.blockBottom,
        danmakuBlockScroll: styleSnapshot.blockScroll,
      })
      if (reloadPayload && opts.state.value.danmakuLoaded) {
        await refreshDanmakuPayload()
      }
    } catch {
      // 忽略持久化失败，不影响当前播放会话即时预览
    }
  }

  // 滑块拖拽期间 300ms 防抖落库，避免高频写配置与触发云同步。
  const debouncedSaveDanmakuStyle = useDebounceFn((snapshot: DanmakuStyleState) => {
    void saveDanmakuStyleNow(snapshot, false)
  }, 300)

  function handleUpdateDanmakuStyle(patch: Partial<DanmakuStyleState>, toast?: string) {
    const next = clampDanmakuStyle(patch, danmakuStyle.value)
    danmakuStyle.value = next
    if (danmakuPayload.value) {
      danmakuPayload.value = markRaw({
        ...danmakuPayload.value,
        opacity: next.opacity,
        fontSize: next.fontSize,
        areaPct: next.areaPct,
        speed: next.speed,
      })
    }
    const blockChanged =
      patch.blockTop !== undefined ||
      patch.blockBottom !== undefined ||
      patch.blockScroll !== undefined
    if (blockChanged) {
      void saveDanmakuStyleNow(next, true)
    } else {
      debouncedSaveDanmakuStyle(next)
    }
    if (toast) {
      opts.showToast(toast, 1200)
    }
  }

  function handleResetDanmakuStyle() {
    const hadBlock =
      danmakuStyle.value.blockTop ||
      danmakuStyle.value.blockBottom ||
      danmakuStyle.value.blockScroll
    // 恢复字体、速度等样式时保留用户为本机指定的渲染器。
    const next = { ...DEFAULT_DANMAKU_STYLE, renderer: danmakuStyle.value.renderer }
    danmakuStyle.value = next
    if (danmakuPayload.value) {
      danmakuPayload.value = markRaw({
        ...danmakuPayload.value,
        opacity: next.opacity,
        fontSize: next.fontSize,
        areaPct: next.areaPct,
        speed: next.speed,
      })
    }
    void saveDanmakuStyleNow(next, hadBlock)
    opts.showToast('弹幕样式已恢复默认', 1200)
  }

  const expandedDanmakuGroups = ref<Record<string, boolean>>({})
  const selectedDanmakuKey = ref('')
  const danmakuReverseOrder = useStorage('anikino:player-danmaku-reverse-order', false)

  let loadedDanmakuVersion = 0
  let fetchingDanmakuVersion = 0
  let danmakuPayloadFetchSeq = 0
  let lastDanmakuEpID = ''
  let lastDanmakuStatus = ''

  function resetDanmakuPayload() {
    danmakuPayloadFetchSeq++
    danmakuPayload.value = null
    loadedDanmakuVersion = 0
    fetchingDanmakuVersion = 0
  }

  function resetDanmakuTracking() {
    lastDanmakuEpID = ''
    lastDanmakuStatus = ''
  }

  async function refreshDanmakuPayload(expectedVersion?: number) {
    const seq = ++danmakuPayloadFetchSeq
    const targetVer = expectedVersion || 0
    fetchingDanmakuVersion = targetVer
    try {
      const payload = await Backend.playerGetDanmakuPayload()
      if (seq !== danmakuPayloadFetchSeq) return
      danmakuPayload.value = payload ? markRaw(payload) : null
      if (payload) {
        danmakuStyle.value = clampDanmakuStyle(
          {
            opacity: payload.opacity || danmakuStyle.value.opacity,
            fontSize: payload.fontSize || danmakuStyle.value.fontSize,
            areaPct: payload.areaPct || danmakuStyle.value.areaPct,
            speed: payload.speed || danmakuStyle.value.speed,
          },
          danmakuStyle.value,
        )
      }
      loadedDanmakuVersion = payload.version || targetVer || loadedDanmakuVersion
    } catch {
      // 拉取失败保留旧版本，下轮轮询自动重试
    } finally {
      if (seq === danmakuPayloadFetchSeq) {
        fetchingDanmakuVersion = 0
      }
    }
  }

  function syncDanmakuFromPoll(next: PlayerPlaybackState, fallbackEpisodeId: string) {
    const curEpID = next.episodeId || fallbackEpisodeId
    const nextDmStatus = next.danmakuStatus || (next.danmakuLoaded ? 'loaded' : 'idle')
    if (curEpID && lastDanmakuEpID && curEpID !== lastDanmakuEpID) {
      resetDanmakuPayload()
      danmakuOffset.value = 0
    }
    if (curEpID && curEpID === lastDanmakuEpID && lastDanmakuStatus === 'loading' && !danmakuApplying.value) {
      if (nextDmStatus === 'loaded' && next.danmakuCount > 0) {
        const summary = formatDanmakuMatchSummary(next.danmakuMatch)
        opts.showToast(
          summary
            ? `已加载弹幕：${summary}（${next.danmakuCount} 条）`
            : `已自动加载弹幕（${next.danmakuCount} 条）`,
          2200,
        )
      } else if (nextDmStatus === 'empty') {
        opts.showToast('未自动匹配到弹幕，可点击弹幕按钮手动搜索', 2200)
      }
    }
    lastDanmakuEpID = curEpID
    lastDanmakuStatus = nextDmStatus

    if (!next.danmakuLoaded || next.danmakuCount <= 0) {
      if (danmakuPayload.value !== null || loadedDanmakuVersion !== 0 || fetchingDanmakuVersion !== 0) {
        resetDanmakuPayload()
      }
    } else if (
      next.danmakuVersion > 0 &&
      next.danmakuVersion !== loadedDanmakuVersion &&
      next.danmakuVersion !== fetchingDanmakuVersion
    ) {
      void refreshDanmakuPayload(next.danmakuVersion)
    }
  }

  const danmakuBusy = computed(
    () => danmakuApplying.value || (!opts.state.value.danmakuLoaded && opts.state.value.danmakuStatus === 'loading'),
  )
  const danmakuUiState = computed<'loading' | 'on' | 'off' | 'disabled' | 'empty'>(() => {
    if (danmakuBusy.value) return 'loading'
    if (opts.state.value.danmakuLoaded) return opts.state.value.danmakuVisible ? 'on' : 'off'
    if (opts.state.value.danmakuStatus === 'disabled') return 'disabled'
    return 'empty'
  })
  const danmakuBtnLabel = computed(() => {
    switch (danmakuUiState.value) {
      case 'loading':
        return '加载中'
      case 'on':
        return '弹幕开'
      case 'off':
      case 'disabled':
        return '弹幕关'
      default:
        return '无弹幕'
    }
  })
  const danmakuMatchInfo = computed(() => opts.state.value.danmakuMatch || danmakuPayload.value?.match || null)
  const danmakuMatchSummary = computed(() => formatDanmakuMatchSummary(danmakuMatchInfo.value))

  const danmakuMatchModeLabel = computed(() => {
    switch (danmakuMatchInfo.value?.matchMode) {
      case 'title':
        return '标题匹配'
      case 'file':
        return '文件特征'
      case 'derived':
        return '切集推导'
      case 'manual':
        return '手动选择'
      case 'local':
        return '本地文件'
      default:
        return ''
    }
  })

  // 只有弹幕已加载、可直接切换时才附加当前快捷键，其他状态保留操作指引。
  const danmakuBtnTitle = computed(() => {
    if (danmakuUiState.value === 'loading') return '正在匹配并加载弹幕...'
    const matchSuffix = danmakuMatchSummary.value ? ` · ${danmakuMatchSummary.value}` : ''
    if (danmakuUiState.value === 'on') {
      return `弹幕已开启（${opts.state.value.danmakuCount} 条${matchSuffix}） · 点击管理${opts.toggleHint()}`
    }
    if (danmakuUiState.value === 'off') {
      return `弹幕已关闭（已加载 ${opts.state.value.danmakuCount} 条${matchSuffix}） · 点击管理${opts.toggleHint()}`
    }
    if (danmakuUiState.value === 'disabled') {
      return '已关闭自动弹幕 · 点击可手动搜索或导入本地弹幕'
    }
    if (opts.state.value.danmakuStatus === 'empty') {
      return '未自动匹配到弹幕 · 点击手动搜索或导入本地弹幕'
    }
    return '未加载弹幕 · 点击搜索或导入本地弹幕'
  })

  const danmakuBadgeText = computed(() => {
    if (danmakuUiState.value === 'loading') return '正在匹配弹幕...'
    if (danmakuUiState.value === 'on') return `已加载 ${opts.state.value.danmakuCount} 条`
    if (danmakuUiState.value === 'off') return `已关闭 · ${opts.state.value.danmakuCount} 条`
    if (danmakuUiState.value === 'disabled') return '已关闭自动弹幕'
    if (opts.state.value.danmakuStatus === 'empty') return '未自动匹配到弹幕'
    return '未加载弹幕'
  })

  const danmakuGroups = computed<DanmakuAnimeGroup[]>(() => {
    const map = new Map<string, DanmakuAnimeGroup>()
    for (const ep of danmakuResults.value) {
      const title = (ep.animeTitle || '未命名番剧').trim()
      const key = `${ep.sourceUrl}|${title}`
      let grp = map.get(key)
      if (!grp) {
        grp = { key, animeTitle: title, sourceName: ep.sourceName || '', episodes: [] }
        map.set(key, grp)
      }
      grp.episodes.push(ep)
    }
    const groups = Array.from(map.values())
    if (danmakuReverseOrder.value) {
      for (const grp of groups) {
        grp.episodes.reverse()
      }
    }
    return groups
  })

  function toggleDanmakuOrder() {
    danmakuReverseOrder.value = !danmakuReverseOrder.value
  }

  function toggleDanmakuGroup(key: string) {
    expandedDanmakuGroups.value = {
      ...expandedDanmakuGroups.value,
      [key]: !expandedDanmakuGroups.value[key],
    }
  }

  async function handleLoadLocalDanmaku() {
    if (danmakuApplying.value) return
    danmakuApplying.value = true
    try {
      const cnt = await Backend.playerLoadLocalDanmaku()
      if (cnt > 0) {
        opts.state.value.danmakuLoaded = true
        opts.state.value.danmakuVisible = true
        opts.state.value.danmakuCount = cnt
        opts.state.value.danmakuStatus = 'loaded'
        danmakuOffset.value = 0
        void refreshDanmakuPayload()
        opts.showToast(`已加载本地弹幕（${cnt} 条）`, 1800)
      }
    } catch (err: any) {
      opts.showToast(err?.message || '加载本地弹幕失败', 1600)
    } finally {
      danmakuApplying.value = false
    }
  }

  async function handleSearchDanmaku() {
    const kw = (danmakuKeyword.value || opts.mediaTitle.value).trim()
    if (!kw) return
    danmakuKeyword.value = kw
    danmakuSearching.value = true
    try {
      danmakuResults.value = await Backend.playerSearchDanmaku(kw)
      const nextExpanded: Record<string, boolean> = {}
      const groups = danmakuGroups.value
      const expandAll = danmakuResults.value.length <= 24 || groups.length === 1
      groups.forEach((g, idx) => {
        nextExpanded[g.key] = expandAll || idx === 0
      })
      expandedDanmakuGroups.value = nextExpanded
      if (danmakuResults.value.length === 0) {
        opts.showToast('未搜到匹配的弹幕番剧', 1400)
      }
    } catch (err: any) {
      opts.showToast(err?.message || '搜索弹幕失败', 1800)
    } finally {
      danmakuSearching.value = false
    }
  }

  async function handlePickRemoteDanmaku(ep: DanmakuSearchEpisode) {
    if (danmakuApplying.value) return
    const key = `${ep.sourceUrl}:${ep.episodeId}`
    danmakuApplying.value = true
    danmakuApplyingKey.value = key
    try {
      const cnt = await Backend.playerApplyRemoteDanmaku(
        ep.sourceUrl,
        ep.apiKey || '',
        ep.episodeId,
        ep.sourceName || '',
        ep.animeTitle || '',
        ep.episodeTitle || '',
      )
      selectedDanmakuKey.value = key
      opts.state.value.danmakuLoaded = cnt > 0
      opts.state.value.danmakuVisible = cnt > 0
      opts.state.value.danmakuCount = cnt
      opts.state.value.danmakuStatus = cnt > 0 ? 'loaded' : 'empty'
      opts.state.value.danmakuMatch =
        cnt > 0
          ? {
              sourceName: ep.sourceName || '',
              animeTitle: ep.animeTitle || '',
              episodeTitle: ep.episodeTitle || '',
              episodeId: ep.episodeId,
              matchMode: 'manual',
            }
          : undefined
      danmakuOffset.value = 0
      if (cnt > 0) void refreshDanmakuPayload()
      const pickedSummary = formatDanmakuMatchSummary(ep)
      opts.showToast(
        cnt > 0
          ? pickedSummary
            ? `已切换弹幕：${pickedSummary}（${cnt} 条）`
            : `已切换弹幕（${cnt} 条）`
          : '该分集暂无弹幕',
        2000,
      )
    } catch (err: any) {
      opts.showToast(err?.message || '加载弹幕失败', 1600)
    } finally {
      danmakuApplying.value = false
      danmakuApplyingKey.value = ''
    }
  }

  async function handleDanmakuOffsetChange(delta: number) {
    const next = delta === 0 ? 0 : Math.round((danmakuOffset.value + delta) * 10) / 10
    danmakuOffset.value = next
    try {
      await Backend.playerSetDanmakuOffset(next)
      void refreshDanmakuPayload()
      opts.showToast(`弹幕偏移 ${next >= 0 ? '+' : ''}${next.toFixed(1)}s`, 1200)
    } catch (err: any) {
      opts.showToast(err?.message || '调整弹幕偏移失败', 1500)
    }
  }

  return {
    danmakuOffset,
    danmakuKeyword,
    danmakuSearching,
    danmakuApplying,
    danmakuApplyingKey,
    danmakuPayload,
    danmakuHeatmapEnabled,
    danmakuStyle,
    expandedDanmakuGroups,
    selectedDanmakuKey,
    danmakuReverseOrder,
    danmakuBusy,
    danmakuUiState,
    danmakuBtnLabel,
    danmakuMatchInfo,
    danmakuMatchSummary,
    danmakuMatchModeLabel,
    danmakuBtnTitle,
    danmakuBadgeText,
    danmakuGroups,
    initDanmakuStyleFromSettings,
    resetDanmakuPayload,
    resetDanmakuTracking,
    syncDanmakuFromPoll,
    toggleDanmakuOrder,
    toggleDanmakuGroup,
    handleLoadLocalDanmaku,
    handleSearchDanmaku,
    handlePickRemoteDanmaku,
    handleDanmakuOffsetChange,
    handleUpdateDanmakuStyle,
    handleResetDanmakuStyle,
  }
}
