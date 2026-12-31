import { computed, ref, type Ref } from 'vue'
import { useMessage } from 'naive-ui'
import { App, type DownloadTask, type MediaItem, type EpisodeItem } from '../../mygo'

/** 管理当前作品的下载权限、已下载状态和确认弹窗。 */
export function useDetailDownloads(
  props: { sourceId: string; itemId: string; downloadTasks?: DownloadTask[] },
  item: Readonly<Ref<MediaItem | null>>,
  selectedEpisode: Readonly<Ref<EpisodeItem | null>>,
  episodeGroups: Readonly<Ref<{ primary: EpisodeItem }[]>>,
  canDownloadFromSource: Readonly<Ref<boolean>>,
) {
  const message = useMessage()
  const downloadedEpSet = computed(() => {
    const set = new Set<string>()
    for (const t of props.downloadTasks || []) {
      if (
        t.sourceId === props.sourceId &&
        t.itemId === props.itemId &&
        t.status === 'completed' &&
        !t.fileMissing
      ) {
        set.add(t.episodeId)
      }
    }
    return set
  })

  /** 只认当前来源下文件仍可用的下载记录。 */
  function isEpisodeDownloaded(ep?: EpisodeItem | null): boolean {
    if (!ep) return false
    return downloadedEpSet.value.has(ep.id)
  }

  /** 同时校验来源权限与分集下载限制。 */
  function canDownloadEpisode(ep?: EpisodeItem | null): boolean {
    if (!canDownloadFromSource.value || !ep) return false
    if (ep.canDownload === false) return false
    return true
  }

  const canDownloadCurrentMovie = computed(() => {
    if (item.value?.mediaType !== 'movie') return false
    return canDownloadEpisode(selectedEpisode.value)
  })

  const canBatchDownloadSeries = computed(() => {
    if (item.value?.mediaType === 'movie' || !canDownloadFromSource.value) return false
    return episodeGroups.value.some((g) => canDownloadEpisode(g.primary))
  })

  const downloadingAction = ref(false)
  const batchDownloadShow = ref(false)
  const movieDownloadShow = ref(false)
  const movieDownloadTarget = ref<EpisodeItem | null>(null)

  /** 提交选择的分集，防止连续点击重复入队。 */
  async function handleDownloadEpisodes(eps: EpisodeItem[]) {
    if (!item.value || eps.length === 0 || downloadingAction.value) return
    const title = item.value.title
    downloadingAction.value = true
    try {
      const reqs = eps.map((ep) => ({
        sourceId: props.sourceId,
        itemId: props.itemId,
        episodeId: ep.id,
      }))
      const added = await App.enqueueDownloads(reqs)
      message.success(
        added.length === 1
          ? `已加入下载队列：${eps[0].episodeTitle || title}`
          : `已添加 ${added.length} 集到下载队列`,
      )
      batchDownloadShow.value = false
    } catch (err: any) {
      message.error(err?.message || '添加下载任务失败')
    } finally {
      downloadingAction.value = false
    }
  }

  /** 打开剧集批量下载。 */
  function openBatchDownloadModal() {
    batchDownloadShow.value = true
  }

  /** 固定本次确认的目标分集。 */
  function confirmDownloadMovie(ep: EpisodeItem | null) {
    if (!ep || !item.value) return
    movieDownloadTarget.value = ep
    movieDownloadShow.value = true
  }

  /** 提交单条任务并关闭确认框。 */
  async function handleConfirmMovieDownload(ep: EpisodeItem | null) {
    if (!ep) return
    await handleDownloadEpisodes([ep])
    movieDownloadShow.value = false
  }

  return {
    isEpisodeDownloaded, canDownloadEpisode, canDownloadCurrentMovie, canBatchDownloadSeries,
    downloadingAction, batchDownloadShow, movieDownloadShow, movieDownloadTarget,
    openBatchDownloadModal, confirmDownloadMovie, handleConfirmMovieDownload,
  }
}
