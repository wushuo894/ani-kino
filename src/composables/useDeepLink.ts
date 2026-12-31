import { nextTick, type Ref } from 'vue'
import { playbackQueue } from '../utils/episodes'
import { usePluginStoreUpdates } from './usePluginStoreUpdates'
import {
  App as Backend,
  type DeepLinkAction,
  type EpisodeItem,
  type MediaItem,
  type MediaSource,
  type PluginPackagePreview,
} from '../mygo'
import { confirmAction } from './useConfirmDialog'
import { confirmLocalPluginInstall } from './usePluginInstallDialog'
import type { SourcePrefill } from '../components/sources/SourceEditorModal.vue'

interface ActiveDetailState {
  sourceId: string
  itemId: string
  preview?: MediaItem
}

interface ActivePlayerState {
  sourceId: string
  itemId: string
  episodeId: string
  title: string
  media?: MediaItem
  episodes: EpisodeItem[]
  presetId: string
}

interface DeepLinkContext {
  sources: Ref<MediaSource[]>
  activeSourceId: Ref<string>
  activeTab: Ref<any>
  activeDetail: Ref<ActiveDetailState | null>
  activePlayer: Ref<ActivePlayerState | null>
  activeShelf: Ref<any>
  settingsOpen: Ref<boolean>
  downloadModalShow: Ref<boolean>
  defaultPresetId: Ref<string>
  selectSettingsPlugins: () => void
  handleSelectTab: (tab: any) => void
  handleSearchKeywordUpdate: (val: string) => void
  handleOpenAddSource: (prefill?: SourcePrefill | null) => void
  handlePlayerSwitchEpisode: (nextEpId: string) => Promise<void>
  handlePlayerClosed: () => Promise<void>
  ensurePlayerAssetsReady: (title: string, onReady: () => void | Promise<void>) => Promise<boolean>
  startDirectPlayback: (
    url: string,
    title: string,
    subUrl: string,
    startSec: number,
    presetId: string,
  ) => Promise<void>
  refreshSources: () => Promise<void>
  refreshItems: () => void
  applyActivePluginTheme: () => Promise<void> | void
  notifyInfo: (msg: string) => void
  notifyError: (msg: string) => void
}

/** 创建 anikino:// 自定义协议动作分发器，解耦 App.vue 中的协议路由逻辑。 */
export function useDeepLinkHandler(ctx: DeepLinkContext) {
  const { reconcileInstalled } = usePluginStoreUpdates()
  async function handleDeepLinkAction(act: DeepLinkAction | null) {
    if (!act) return

    // 1. 直链播放 / 本地文件打开：anikino://play?url=...、双击或拖入窗口
    if (act.action === 'play' && act.url) {
      const targetURL = act.url
      const presetId = act.preset || ctx.defaultPresetId.value || 'anime4k'
      const displayTitle = act.title || '外部直链播放'
      const runDirect = () =>
        ctx.startDirectPlayback(targetURL, act.title || '', act.subUrl || '', act.startSec || 0, presetId)
      const ready = await ctx.ensurePlayerAssetsReady(displayTitle, runDirect)
      if (!ready) return
      await runDirect()
      return
    }

    // 2. 全库搜索：anikino://search?q=...
    if (act.action === 'search' && act.query) {
      ctx.activePlayer.value = null
      ctx.settingsOpen.value = false
      ctx.activeDetail.value = null
      ctx.activeShelf.value = null
      ctx.handleSearchKeywordUpdate(act.query)
      return
    }

    // 3. 页面直达：anikino://go/<tab>
    if (act.action === 'go' && act.target) {
      const target = act.target
      if (target === 'downloads') {
        ctx.downloadModalShow.value = true
        return
      }
      if (target === 'settings' || target === 'plugins') {
        ctx.activePlayer.value = null
        ctx.settingsOpen.value = true
        if (target === 'plugins') {
          await nextTick()
          ctx.selectSettingsPlugins()
        }
        return
      }
      if (
        target === 'home' ||
        target === 'library' ||
        target === 'favorites' ||
        target === 'history' ||
        target === 'sources'
      ) {
        ctx.activePlayer.value = null
        ctx.handleSelectTab(target)
      }
      return
    }

    // 4. 一键安装插件（必须弹出二次确认框）：支持官方商店 ID、外部链接或本机双击/拖入的 .akpkg
    if (act.action === 'plugin_install') {
      const isStore = Boolean(act.pluginId)
      const isLocal = Boolean(act.pluginPath)
      const localName = isLocal ? act.pluginPath!.split(/[/\\]/).pop() || act.pluginPath! : ''

      let localPreview: PluginPackagePreview | null = null
      if (isLocal) {
        try {
          localPreview = await Backend.inspectLocalPluginPackage(act.pluginPath!)
        } catch (err: any) {
          ctx.notifyError(err?.message || `无法读取插件包「${localName}」`)
          return
        }
        if (!localPreview.compatible) {
          ctx.notifyError(
            localPreview.incompatibleReason ||
              `插件「${localPreview.manifest?.name || localName}」不兼容当前 AniKino 版本`,
          )
          return
        }
      }

      let ok = false
      if (isLocal && localPreview) {
        ok = await confirmLocalPluginInstall(localPreview)
      } else {
        const targetLabel = isStore
          ? `官方插件商店：${act.pluginId}`
          : `外部链接：${act.pluginUrl}`
        ok = await confirmAction({
          title: isStore ? '确认安装插件' : '确认从外部链接安装插件',
          content: isStore
            ? `外部链接请求安装以下插件，确认后将从官方插件商店下载并安装：\n${targetLabel}`
            : `外部链接请求从第三方地址下载并安装插件包，请仅安装来源可信的插件：\n${targetLabel}`,
          tone: isStore ? 'info' : 'warning',
          confirmText: '确认安装',
          cancelText: '取消',
        })
      }
      if (!ok) return
      try {
        ctx.notifyInfo(isLocal ? '正在安装本地插件包...' : '正在下载并安装插件...')
        const installed = isStore
          ? await Backend.installPluginFromStore(act.pluginId!)
          : isLocal
            ? await Backend.installLocalPluginPackage(act.pluginPath!)
            : await Backend.installPluginFromURL(act.pluginUrl!)
        void reconcileInstalled()
        await ctx.refreshSources()
        void ctx.applyActivePluginTheme()
        ctx.notifyInfo(`插件「${installed.manifest?.name || installed.manifest?.id || act.pluginId || localName || '已安装'}」安装成功`)
      } catch (err: any) {
        ctx.notifyError(err?.message || '安装插件失败')
      }
      return
    }

    // 5. 预填添加播放源（仅打开弹窗预填，绝不静默写入；若传入已存在的媒体源 ID 则打开编辑态）
    if (act.action === 'source_add') {
      ctx.activePlayer.value = null
      const prefillId = act.sourceId?.trim() || undefined
      if (prefillId && ctx.sources.value.length === 0) {
        await ctx.refreshSources()
      }
      const existing = prefillId ? ctx.sources.value.find((s) => s.id === prefillId) : undefined
      ctx.handleOpenAddSource({
        id: prefillId,
        type: act.sourceType || undefined,
        name: act.sourceName || undefined,
        url: act.sourceUrl || undefined,
        username: act.username || undefined,
        password: act.sourcePassword,
        apiKey: act.sourceApiKey,
        token: act.sourceToken,
      })
      ctx.notifyInfo(
        existing
          ? `播放源「${existing.name}」已添加过，已打开编辑并预填信息`
          : '已预填播放源信息，请核对后保存',
      )
      return
    }

    // 6. 播放遥控：anikino://control/<cmd>
    if (act.action === 'control' && act.command) {
      const cmd = act.command
      try {
        switch (cmd) {
          case 'toggle':
            await Backend.playerTogglePause()
            break
          case 'play':
            await Backend.playerSetPaused(false)
            break
          case 'pause':
            await Backend.playerSetPaused(true)
            break
          case 'mute':
            await Backend.playerToggleMute()
            break
          case 'stop':
            await ctx.handlePlayerClosed()
            break
          case 'seek':
            if (act.hasDelta) {
              await Backend.playerSeekRelative(act.delta || 0)
            } else if (act.hasValue) {
              await Backend.playerSeek(act.value || 0)
            }
            break
          case 'volume': {
            if (act.hasDelta) {
              const st = await Backend.getPlaybackState()
              const nextVol = Math.max(0, Math.min(150, Math.round((st.volume || 100) + (act.delta || 0))))
              await Backend.playerSetVolume(nextVol)
            } else if (act.hasValue) {
              const nextVol = Math.max(0, Math.min(150, Math.round(act.value || 0)))
              await Backend.playerSetVolume(nextVol)
            }
            break
          }
          case 'next':
          case 'prev': {
            const cur = ctx.activePlayer.value
            if (!cur || !cur.episodes || cur.episodes.length <= 1) break
            // 外部控制与播放器按钮使用相同的队列，避免播完最后一卷后进入另一版本。
            const current = cur.episodes.find(e => e.id === cur.episodeId)
            const queue = playbackQueue(cur.episodes, current)
            const idx = queue.findIndex(e => e.id === cur.episodeId)
            if (idx < 0) break
            const targetIdx = cmd === 'next' ? idx + 1 : idx - 1
            if (targetIdx >= 0 && targetIdx < queue.length) {
              await ctx.handlePlayerSwitchEpisode(queue[targetIdx].id)
            }
            break
          }
        }
      } catch (err: any) {
        ctx.notifyError(err?.message || '播放控制执行失败')
      }
      return
    }

    // 7. 打开作品 / 定位剧集与时间点：anikino://open?...
    if (act.action === 'open') {
      if (ctx.sources.value.length === 0) {
        try {
          ctx.sources.value = await Backend.listSources()
        } catch {
          // 忽略
        }
      }

      let resolvedSourceId = ''
      let resolvedItemId = act.itemId || ''
      let resolvedPreview: MediaItem | undefined

      if (!resolvedItemId && ((act.tmdbId || 0) > 0 || (act.bangumiId || 0) > 0)) {
        try {
          const matched = await Backend.resolveMediaByExternalID(
            act.tmdbId || 0,
            act.bangumiId || 0,
            act.mediaType || '',
          )
          if (matched) {
            resolvedSourceId = matched.sourceId
            resolvedItemId = matched.id
            resolvedPreview = matched
          }
        } catch (err: any) {
          ctx.notifyError(err?.message || '媒体库中未找到匹配的作品')
          return
        }
      } else {
        const targetSrc =
          ctx.sources.value.find((s) => s.id === act.source) ??
          ctx.sources.value.find((s) => s.type.toLowerCase() === (act.source || '').toLowerCase()) ??
          ctx.sources.value[0]
        if (!targetSrc) return
        resolvedSourceId = targetSrc.id
      }

      if (!resolvedSourceId) return
      ctx.settingsOpen.value = false
      ctx.activeSourceId.value = resolvedSourceId
      if (!resolvedItemId) {
        ctx.activeDetail.value = null
        ctx.activeTab.value = 'home'
        ctx.refreshItems()
        return
      }

      const wantPlay = Boolean(act.autoplay || (act.episode || 0) > 0 || (act.startSec || 0) > 0)
      if (wantPlay) {
        try {
          const detail = await Backend.getPlayDetail(resolvedSourceId, resolvedItemId)
          if (detail.episodes && detail.episodes.length > 0) {
            let targetEp = detail.episodes[0]
            const wantEp = act.episode || 0
            const hasSeason = Boolean(act.hasSeason)
            if (wantEp > 0) {
              if (hasSeason) {
                targetEp =
                  detail.episodes.find(
                    (e) => e.season === (act.season || 0) && Math.abs(e.episode - wantEp) < 0.01,
                  ) ??
                  detail.episodes.find((e) => Math.abs(e.episode - wantEp) < 0.01) ??
                  targetEp
              } else {
                targetEp = detail.episodes.find((e) => Math.abs(e.episode - wantEp) < 0.01) ?? targetEp
              }
            } else if (hasSeason) {
              targetEp = detail.episodes.find((e) => e.season === (act.season || 0)) ?? targetEp
            } else if (detail.lastEpisodeId) {
              targetEp = detail.episodes.find((e) => e.id === detail.lastEpisodeId) ?? targetEp
            }

            const presetId = act.preset || ctx.defaultPresetId.value || 'anime4k'
            const startPos = act.startSec || 0
            const fullTitle =
              targetEp.episodeTitle && targetEp.episodeTitle !== detail.item.title
                ? `${detail.item.title} · ${targetEp.episodeTitle}`
                : detail.item.title
            const runOpenPlay = async () => {
              if (startPos > 0) {
                await Backend.playEpisodeAt(resolvedSourceId, resolvedItemId, targetEp.id, presetId, startPos)
              } else {
                await Backend.playEpisode(resolvedSourceId, resolvedItemId, targetEp.id, presetId)
              }
              ctx.activeDetail.value = { sourceId: resolvedSourceId, itemId: resolvedItemId, preview: detail.item }
              ctx.activePlayer.value = {
                sourceId: resolvedSourceId,
                itemId: resolvedItemId,
                episodeId: targetEp.id,
                title: fullTitle,
                media: detail.item,
                episodes: detail.episodes,
                presetId,
              }
            }
            const ready = await ctx.ensurePlayerAssetsReady(fullTitle, runOpenPlay)
            if (!ready) return
            await runOpenPlay()
            return
          }
        } catch {
          // 拉取失败则回退到详情页展示
        }
      }

      ctx.activePlayer.value = null
      ctx.activeDetail.value = {
        sourceId: resolvedSourceId,
        itemId: resolvedItemId,
        preview: resolvedPreview,
      }
    }
  }

  return { handleDeepLinkAction }
}
