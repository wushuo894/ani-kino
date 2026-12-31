import { nextTick, ref, watch, type Ref } from 'vue'
import { mergeEpisodeParts, needsEpisodeParts } from '../../utils/episodes'
import { App as Backend, type ContinueWatchingItem, type DownloadTask, type EpisodeItem,
  type MediaItem, type PlaybackFailureNotice, type PlayerRuntimeStatus } from '../../mygo'
import { applyWindowFrame } from '../useWindowFrame'
import { usePlaybackAssetsGate } from './usePlaybackAssetsGate'
import { formatLoadError } from './mediaList'

export interface PlaybackState {
  sourceId: string
  itemId: string
  episodeId: string
  title: string
  media?: MediaItem
  episodes: EpisodeItem[]
  presetId: string
  offlineOnly?: boolean
  directURL?: string
  directSubURL?: string
}

/** 处理起播、切集、失败恢复、离线播放与退出时序。 */
export function usePlaybackNavigation({
  activePlayer, playerFailure, playerStatus, defaultPresetId,
  downloadTasks, continueWatching, watchHistory, findPreviewItem,
  leaveDetail, onPlaybackExit,
}: {
  activePlayer: Ref<PlaybackState | null>
  playerFailure: Ref<PlaybackFailureNotice | null>
  playerStatus: Ref<PlayerRuntimeStatus | null>
  defaultPresetId: Ref<string>
  downloadTasks: Ref<DownloadTask[]>
  continueWatching: Ref<ContinueWatchingItem[]>
  watchHistory: Ref<ContinueWatchingItem[]>
  findPreviewItem: (sourceId: string, itemId: string) => MediaItem | undefined
  leaveDetail: () => void
  onPlaybackExit: (closed: PlaybackState | null) => void
}) {
  // 切集和自动连播时仅展开新版本的列表，保证播放页与后端使用相同的队列。
  watch(() => {
    const current = activePlayer.value
    return current?.episodes.find(ep => ep.id === current.episodeId)
  }, async (episode, _, onCleanup) => {
    const current = activePlayer.value
    if (!current || current.offlineOnly || !episode || !needsEpisodeParts(episode)) return
    let stale = false
    onCleanup(() => { stale = true })
    const parts = await Backend.getEpisodeParts(current.sourceId, current.itemId, episode.id).catch(() => [])
    if (!stale && current === activePlayer.value) {
      current.episodes = mergeEpisodeParts(current.episodes, episode.id, parts)
    }
  })

  let playRequestSeq = 0

  /** 两个起播阶段共用同一套预览和续播回退顺序。 */
  function quickPlayPreview(sourceId: string, itemId: string, download?: DownloadTask) {
    const preview = findPreviewItem(sourceId, itemId)
    const matches = (entry: ContinueWatchingItem) => entry.item.sourceId === sourceId && entry.item.id === itemId
    const cwHit = continueWatching.value.find(matches) ?? watchHistory.value.find(matches)
    const baseTitle = preview?.title || cwHit?.item.title || download?.title || 'AniKino'
    const episode = download?.episodeTitle || cwHit?.episodeTitle
    const initFullTitle = episode && episode !== baseTitle ? baseTitle + ' · ' + episode : baseTitle
    return { preview, cwHit, baseTitle, initFullTitle }
  }

  let playbackTiming: { seq: number; clickedAt: number; dispatchedAt: number } | undefined

  // 以播放页确认可出画为终点，分别记录组件校验与内核等待。
  function handlePlaybackReady(engine: string) {
    const timing = playbackTiming
    if (!timing || timing.seq !== playRequestSeq) return
    playbackTiming = undefined
    const dispatchMs = Math.round(timing.dispatchedAt - timing.clickedAt)
    const readyMs = Math.round(performance.now() - timing.clickedAt)
    void Backend.recordLoadTiming('playback', dispatchMs, readyMs, engine).catch(() => {})
  }
  const playerLaunching = ref(false)

  // 进入播放器前校验当前首选内核所需组件是否全部就绪，未补全则弹出引导弹窗
  const {
    showModal: showPlayerAssetsModal,
    targetTitle: assetsModalTargetTitle,
    ensureReady: ensurePlayerAssetsReady,
    invalidateAssets,
    handleShowChange: handlePlayerAssetsModalShowChange,
    handleReady: handlePlayerAssetsReady,
  } = usePlaybackAssetsGate(playerStatus)

  /** 识别已取消的内核请求。 */
  function isCanceledPlayError(err: unknown): boolean {
    const msg = err instanceof Error ? err.message : typeof err === 'string' ? err : ''
    return /context canceled|canceled/i.test(msg)
  }

  // 起播失败留在播放器内，重试时仍使用原本的续播位置与画质设置。
  function showPlaybackStartFailure(error: unknown, fallback: string) {
    const current = activePlayer.value
    if (!current || playerFailure.value) return
    const message = error instanceof Error ? error.message : typeof error === 'string' ? error : ''
    playerFailure.value = {
      sourceId: current.sourceId,
      itemId: current.itemId,
      episodeId: current.episodeId,
      presetId: current.presetId,
      positionSec: -1,
      hasLocalCopy: !current.offlineOnly && downloadTasks.value.some(task =>
        task.status === 'completed' && !task.fileMissing && task.sourceId === current.sourceId &&
        task.itemId === current.itemId && task.episodeId === current.episodeId,
      ),
      message: message.trim() ? formatLoadError(message) : fallback,
    }
  }

  /** 校验播放组件，再按历史或下载记录快速起播。 */
  async function handleQuickPlay(sourceId: string, itemId: string, episodeId: string, download?: DownloadTask) {
    const clickedAt = performance.now()
    const { initFullTitle } = quickPlayPreview(sourceId, itemId, download)

    const ready = await ensurePlayerAssetsReady(initFullTitle, () =>
      startQuickPlay(sourceId, itemId, episodeId, download, performance.now()),
    )
    if (!ready) return
    await startQuickPlay(sourceId, itemId, episodeId, download, clickedAt)
  }

  /** 先显示播放页，异步加载播放详情。 */
  async function startQuickPlay(sourceId: string, itemId: string, episodeId: string, download: DownloadTask | undefined, clickedAt: number) {
    const seq = ++playRequestSeq
    const presetId = defaultPresetId.value
    const { preview, cwHit, baseTitle, initFullTitle } = quickPlayPreview(sourceId, itemId, download)

    const offline = Boolean(download || (episodeId && downloadTasks.value.some(task =>
      task.status === 'completed' && !task.fileMissing && task.sourceId === sourceId &&
      task.itemId === itemId && task.episodeId === episodeId,
    )))
    // 本地副本起播和详情均走离线入口，避免向不可用的服务端等待请求。
    playerFailure.value = null
    playerLaunching.value = true
    activePlayer.value = {
      sourceId,
      itemId,
      episodeId,
      title: initFullTitle,
      media: cwHit?.item ?? preview,
      episodes: [],
      presetId,
      offlineOnly: Boolean(download),
    }

    const detailPromise = (offline ? Backend.getDownloadedPlayDetail(sourceId, itemId) : Backend.getQuickPlayDetail(sourceId, itemId, episodeId))
      .then((detail) => {
        if (seq !== playRequestSeq || !activePlayer.value) return
        const eps = detail?.episodes ?? []
        const ep = episodeId && detail.episodeNextStart
          ? eps.find(e => e.id === episodeId)
          : eps.find(e => e.id === episodeId) ?? eps.find(e => e.id === detail.lastEpisodeId) ?? eps[0]
        const titleBase = detail?.item.title || baseTitle
        const fullTitle =
          ep?.episodeTitle && ep.episodeTitle !== titleBase ? `${titleBase} · ${ep.episodeTitle}` : titleBase
        activePlayer.value = {
          ...activePlayer.value,
          episodeId: ep?.id || activePlayer.value.episodeId,
          title: fullTitle,
          media: detail.item,
          episodes: eps,
        }
      })
      .catch(() => {})

    try {
      playbackTiming = { seq, clickedAt, dispatchedAt: performance.now() }
      if (download) await Backend.playDownloadedEpisodeAt(sourceId, itemId, episodeId, presetId, -1)
      else await Backend.playEpisode(sourceId, itemId, episodeId, presetId)
      if (seq !== playRequestSeq) return
      playerLaunching.value = false
      void detailPromise
      // 从媒体库播放本地副本时，首帧之后可再补齐远端选集，不阻塞续播。
      if (offline && !download) {
        void Backend.getPlayDetail(sourceId, itemId).then(detail => {
          if (seq === playRequestSeq && activePlayer.value && detail.episodes.length > 0) {
            activePlayer.value.episodes = detail.episodes
          }
        }).catch(() => {})
      }
    } catch (err: any) {
      if (seq !== playRequestSeq) return
      playerLaunching.value = false
      if (isCanceledPlayError(err)) activePlayer.value = null
      else showPlaybackStartFailure(err, '无法开始播放')
    }
  }

  /** 处理详情页发起的播放请求。 */
  async function handlePlayStarted(payload: PlaybackState) {
    const clickedAt = performance.now()
    const ready = await ensurePlayerAssetsReady(payload.title, () => startPlayEpisode(payload, performance.now()))
    if (!ready) return
    await startPlayEpisode(payload, clickedAt)
  }

  /** 使用最新请求序号接收内核结果。 */
  async function startPlayEpisode(payload: PlaybackState, clickedAt: number) {
    const seq = ++playRequestSeq
    // 点击瞬间切入播放页，后台异步启动内核，消除 1-2 秒等待停顿
    playerFailure.value = null
    playerLaunching.value = true
    activePlayer.value = payload
    try {
      playbackTiming = { seq, clickedAt, dispatchedAt: performance.now() }
      await Backend.playEpisode(payload.sourceId, payload.itemId, payload.episodeId, payload.presetId)
      if (seq !== playRequestSeq) return
      playerLaunching.value = false
    } catch (err: any) {
      if (seq !== playRequestSeq) return
      playerLaunching.value = false
      if (isCanceledPlayError(err)) activePlayer.value = null
      else showPlaybackStartFailure(err, '无法开始播放')
    }
  }

  /** 切换播放集并保留离线播放模式。 */
  async function handlePlayerSwitchEpisode(nextEpId: string) {
    const cur = activePlayer.value
    if (!cur) return
    const seq = ++playRequestSeq
    const ep = cur.episodes.find((e) => e.id === nextEpId)
    const baseTitle = cur.media?.title || cur.title
    const fullTitle = ep?.episodeTitle && ep.episodeTitle !== baseTitle ? `${baseTitle} · ${ep.episodeTitle}` : baseTitle
    playerLaunching.value = true
    activePlayer.value = {
      ...cur,
      episodeId: nextEpId,
      title: fullTitle,
    }
    try {
      playerFailure.value = null
      if (cur.offlineOnly) await Backend.playDownloadedEpisodeAt(cur.sourceId, cur.itemId, nextEpId, cur.presetId, -1)
      else await Backend.playEpisode(cur.sourceId, cur.itemId, nextEpId, cur.presetId)
      if (seq !== playRequestSeq) return
      playerLaunching.value = false
    } catch (err: any) {
      if (seq !== playRequestSeq) return
      playerLaunching.value = false
      if (!isCanceledPlayError(err)) {
        showPlaybackStartFailure(err, '切换剧集失败')
      }
    }
  }

  // 统一处理双击本地文件、拖入窗口与 anikino://play 直链播放，保留起播加载态与失败恢复面板。
  async function startDirectPlayback(
    url: string,
    title: string,
    subUrl: string,
    startSec: number,
    presetId: string,
  ) {
    const seq = ++playRequestSeq
    const displayTitle = title || '外部直链播放'
    playerFailure.value = null
    playerLaunching.value = true
    leaveDetail()
    activePlayer.value = {
      sourceId: 'direct',
      itemId: 'direct',
      episodeId: 'direct',
      title: displayTitle,
      episodes: [
        {
          id: 'direct',
          itemId: 'direct',
          season: 1,
          seasonTitle: '外部唤起',
          episode: 1,
          episodeTitle: displayTitle,
          overview: '',
          aired: '',
          runtime: '',
          filePath: '',
          fileName: displayTitle,
          extName: '',
          fileSize: 0,
          thumbPath: '',
          thumbUrl: '',
          streamUrl: url,
          versionLabel: '',
          danmakuPath: '',
          subtitles: [],
          played: false,
          positionSec: startSec || 0,
          durationSec: 0,
          lastModify: 0,
        },
      ],
      presetId,
      directURL: url,
      directSubURL: subUrl || '',
    }
    try {
      await Backend.playDirectURL(url, title || '', subUrl || '', startSec || 0, presetId)
      if (seq !== playRequestSeq) return
      playerLaunching.value = false
    } catch (err: any) {
      if (seq !== playRequestSeq) return
      playerLaunching.value = false
      if (!isCanceledPlayError(err)) {
        showPlaybackStartFailure(err, '直链播放启动失败')
      }
    }
  }

  // 保留中断分集及时间点，在当前播放器内重试、切换线路或改播本地副本。
  async function handlePlaybackRetry(local = false, lineId?: string) {
    const failure = playerFailure.value
    const current = activePlayer.value
    if (!failure || !current || playerLaunching.value) return
    const seq = ++playRequestSeq
    playerLaunching.value = true
    try {
      if (current.sourceId === 'direct' && current.directURL) {
        await Backend.playDirectURL(
          current.directURL,
          current.title,
          current.directSubURL || '',
          Math.max(0, failure.positionSec),
          current.presetId,
        )
      } else {
        if (lineId) await Backend.switchSourceLine(failure.sourceId, lineId)
        if (seq !== playRequestSeq) return
        if (local || current.offlineOnly) {
          await Backend.playDownloadedEpisodeAt(failure.sourceId, failure.itemId, failure.episodeId, failure.presetId, failure.positionSec)
          if (seq === playRequestSeq && activePlayer.value) activePlayer.value.offlineOnly = true
          void Backend.getDownloadedPlayDetail(failure.sourceId, failure.itemId).then(detail => {
            if (seq === playRequestSeq && activePlayer.value) activePlayer.value.episodes = detail.episodes
          }).catch(() => {})
        } else {
          await Backend.playEpisodeAt(failure.sourceId, failure.itemId, failure.episodeId, failure.presetId, failure.positionSec)
        }
      }
      if (seq === playRequestSeq && playerFailure.value === failure) playerFailure.value = null
    } catch (error) {
      if (seq === playRequestSeq && playerFailure.value === failure) {
        playerFailure.value = { ...failure, message: formatLoadError(error) }
      }
    } finally {
      if (seq === playRequestSeq) playerLaunching.value = false
    }
  }

  const closingPlaybackSeq = ref<number>()

  // 给 WebView 留出一帧绘制退出底色，后台窗口则用超时继续释放视频层。
  async function waitForPlaybackExitBackground() {
    await nextTick()
    if (document.hidden) return
    await new Promise<void>((resolve) => {
      let frame = window.requestAnimationFrame(() => {
        frame = window.requestAnimationFrame(finish)
      })
      const timeout = window.setTimeout(finish, 100)

      function finish() {
        window.cancelAnimationFrame(frame)
        window.clearTimeout(timeout)
        resolve()
      }
    })
  }

  // 返回按钮、播放结束与协议控制都等后端释放视频层并恢复窗口后再切换页面。
  async function handlePlayerClosed() {
    if (closingPlaybackSeq.value === playRequestSeq) return
    const seq = ++playRequestSeq
    const closed = activePlayer.value
    closingPlaybackSeq.value = seq
    try {
      if (closed) await waitForPlaybackExitBackground()
      if (seq !== playRequestSeq || activePlayer.value !== closed) return
      const frame = await Backend.stopPlayback()
      // Win10 返回系统已经恢复的窗口状态，在切换页面前恢复外角。
      if (frame) applyWindowFrame(frame)
    } catch {
      // 窗口仍允许返回，避免后端异常把用户留在播放页。
    } finally {
      if (closingPlaybackSeq.value === seq) closingPlaybackSeq.value = undefined
    }
    if (seq !== playRequestSeq || activePlayer.value !== closed) return
    playerFailure.value = null
    playerLaunching.value = false
    activePlayer.value = null

    onPlaybackExit(closed)
  }

  return {
    playerLaunching, closingPlaybackSeq, handlePlaybackReady, showPlayerAssetsModal,
    assetsModalTargetTitle, ensurePlayerAssetsReady, invalidateAssets, handlePlayerAssetsModalShowChange, handlePlayerAssetsReady,
    handleQuickPlay, handlePlayStarted, handlePlayerSwitchEpisode, startDirectPlayback,
    handlePlaybackRetry, handlePlayerClosed,
  }
}
