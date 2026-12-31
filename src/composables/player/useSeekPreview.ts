import { onBeforeUnmount, ref, watch } from 'vue'
import { useDebounceFn, useEventListener } from '@vueuse/core'
import { App as Backend } from '../../mygo'

/** 隔离进度条交互和异步缩略图，实际跳转继续由播放页执行乐观更新。 */
export function useSeekPreview(
  props: { sourceId: string; itemId: string; episodeId: string; launching?: boolean },
  getDuration: () => number,
  seek: (target: number) => Promise<void>,
) {
  const seekBarRef = ref<HTMLElement | null>(null)
  const draggingSeek = ref(false)
  const dragPct = ref(0)
  const hoverSeek = ref(false)
  const hoverPct = ref(0)
  const hoverThumbUrl = ref('')
  let lastThumbBucket = -1
  const showSeekPreview = ref(true)

  /** 将鼠标位置限制到有效的进度条区间。 */
  function calcSeekPct(clientX: number): number {
    const el = seekBarRef.value
    if (!el) return 0
    const rect = el.getBoundingClientRect()
    if (rect.width <= 0) return 0
    return Math.min(1, Math.max(0, (clientX - rect.left) / rect.width))
  }

  /** 按下时开启拖动预览。 */
  function onSeekMouseDown(e: MouseEvent) {
    draggingSeek.value = true
    dragPct.value = calcSeekPct(e.clientX)
    requestSeekThumb(dragPct.value)
  }

  /** 拖动期间同步悬停时间。 */
  function onSeekDragMove(e: MouseEvent) {
    if (!draggingSeek.value) return
    dragPct.value = calcSeekPct(e.clientX)
    hoverPct.value = dragPct.value
    requestSeekThumb(dragPct.value)
  }

  /** 松开时按当前时长提交一次跳转。 */
  async function onSeekDragUp(e: MouseEvent) {
    if (!draggingSeek.value) return
    const pct = calcSeekPct(e.clientX)
    draggingSeek.value = false
    if (!hoverSeek.value) resetSeekThumb()
    if (getDuration() > 0) {
      const targetSec = pct * getDuration()
      await seek(targetSec)
    }
  }

  let thumbReqSeq = 0
  let seekThumbPreload: HTMLImageElement | undefined

  // 阻止过期图片继续下载，也避免迟到的解码结果覆盖新的预览位置。
  function cancelSeekThumbPreload() {
    if (seekThumbPreload) {
      seekThumbPreload.removeAttribute('src')
      seekThumbPreload = undefined
    }
  }

  const fetchSeekThumbDebounced = useDebounceFn(async (bucket: number, seq: number) => {
    if (seq !== thumbReqSeq) return
    const url = await Backend.playerGetSeekThumbURL(bucket).catch(() => '')
    if (seq !== thumbReqSeq || !url) return
    const preview = new Image()
    seekThumbPreload = preview
    preview.src = url
    try {
      await preview.decode()
      if (seq === thumbReqSeq && seekThumbPreload === preview) hoverThumbUrl.value = url
    } catch {
      // 预览取帧失败时保留时间提示。
    } finally {
      if (seekThumbPreload === preview) seekThumbPreload = undefined
    }
  }, 80)

  // 悬停和拖拽共用同一组时间点，最后一秒避免请求到影片结束之后。
  function requestSeekThumb(pct: number) {
    const duration = getDuration()
    if (!showSeekPreview.value || props.launching || duration <= 0) return
    const sec = Math.max(0, Math.min(Math.floor(pct * duration), Math.ceil(duration) - 1))
    const bucket = Math.floor(sec / 5) * 5
    if (bucket === lastThumbBucket) return
    lastThumbBucket = bucket
    cancelSeekThumbPreload()
    hoverThumbUrl.value = ''
    void fetchSeekThumbDebounced(bucket, ++thumbReqSeq)
  }

  // 切集、离开进度条或关闭预览时，使尚未返回的旧请求失效。
  function resetSeekThumb() {
    thumbReqSeq++
    lastThumbBucket = -1
    hoverThumbUrl.value = ''
    cancelSeekThumbPreload()
  }

  watch([
    () => props.sourceId,
    () => props.itemId,
    () => props.episodeId,
    () => props.launching,
    showSeekPreview,
  ], resetSeekThumb, { flush: 'sync' })

  /** 悬停时只预览，等待拖动结束后再提交。 */
  function onSeekHoverMove(e: MouseEvent) {
    hoverSeek.value = true
    hoverPct.value = calcSeekPct(e.clientX)
    if (!draggingSeek.value) requestSeekThumb(hoverPct.value)
  }

  /** 离开进度条后释放非拖动状态的预览。 */
  function onSeekHoverLeave() {
    hoverSeek.value = false
    if (!draggingSeek.value) resetSeekThumb()
  }

  // 拖动可以移出进度条，窗口级监听随组件一起释放。
  useEventListener(window, 'mousemove', onSeekDragMove)
  useEventListener(window, 'mouseup', onSeekDragUp)
  onBeforeUnmount(resetSeekThumb)

  return {
    seekBarRef, draggingSeek, dragPct, hoverSeek, hoverPct, hoverThumbUrl,
    showSeekPreview, onSeekMouseDown, onSeekHoverMove, onSeekHoverLeave,
  }
}
