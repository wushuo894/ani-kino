import { useResizeObserver } from '@vueuse/core'
import { computed, nextTick, onBeforeUnmount, ref, watch, type Ref } from 'vue'

const overscan = 3

type GridLayout = { columns: number; height: number; gap: number; top: number }

/** 在原页面滚动容器内保留整张网格的高度，只挂载视口附近的整行海报。 */
export function usePosterGridWindow(
  scroll: Ref<HTMLElement | null>,
  enabled: Ref<boolean>,
  visible: Ref<boolean>,
  keys: Ref<string[]>,
  density: Ref<string>,
  showOriginalTitle: Ref<boolean>,
  onRestoreScroll: (top: number) => void,
  remoteCount: Ref<number | undefined>,
) {
  const grid = ref<HTMLElement | null>(null)
  const layout = ref<GridLayout>({ columns: 4, height: 300, gap: 20, top: 0 })
  const windowRows = ref({ start: 0, end: 9 })
  const itemCount = computed(() => remoteCount.value ?? keys.value.length)
  const rowCount = computed(() => Math.ceil(itemCount.value / layout.value.columns))
  const pitch = computed(() => layout.value.height + layout.value.gap)
  let frame = 0
  let anchor: { item: string | number; offset: number } | null = null
  let measured: { width: number; density: string; showOriginalTitle: boolean; box: Omit<GridLayout, 'top'> } | null = null

  const style = computed(() => enabled.value ? {
    gridTemplateColumns: `repeat(${layout.value.columns}, minmax(0, 1fr))`,
    gridAutoRows: `${layout.value.height}px`,
    paddingTop: `${windowRows.value.start * pitch.value}px`,
    paddingBottom: `${Math.max(0, rowCount.value - windowRows.value.end) * pitch.value}px`,
  } : undefined)

  const range = computed(() => enabled.value ? {
    start: windowRows.value.start * layout.value.columns,
    end: Math.min(itemCount.value, windowRows.value.end * layout.value.columns),
  } : { start: 0, end: itemCount.value })

  // 普通滚动复用列宽和行高，仅在容器宽度或密度变化时重新读取样式。
  function gridBox(element: HTMLElement, width: number) {
    if (measured?.width === width && measured.density === density.value &&
        measured.showOriginalTitle === showOriginalTitle.value) return measured.box
    const css = getComputedStyle(element)
    const minWidth = Number.parseFloat(css.getPropertyValue('--poster-column-min'))
    const columnGap = Number.parseFloat(css.columnGap)
    const gap = Number.parseFloat(css.rowGap)
    const aspectHeight = Number.parseFloat(css.getPropertyValue('--poster-image-height-ratio'))
    const infoHeight = Number.parseFloat(css.getPropertyValue('--poster-info-height'))
    const columns = Math.max(1, Math.floor((width + columnGap) / (minWidth + columnGap)))
    const columnWidth = (width - (columns - 1) * columnGap) / columns
    const height = Math.ceil(columnWidth * aspectHeight) + infoHeight + (showOriginalTitle.value ? 16 : 0)
    const box = { columns, height, gap }
    measured = { width, density: density.value, showOriginalTitle: showOriginalTitle.value, box }
    return box
  }

  // 密度和列数随容器宽度变化。按顶部作品及其行内位置恢复滚动锚点。
  function measure(restoreAnchor: boolean) {
    const container = scroll.value
    const element = grid.value
    if (!enabled.value || !visible.value || !container || !element || !rowCount.value) return
    const rect = element.getBoundingClientRect()
    if (!rect.width || !container.clientHeight) return
    const top = rect.top - container.getBoundingClientRect().top + container.scrollTop - container.clientTop
    const { columns, height, gap } = gridBox(element, rect.width)
    const previous = layout.value
    const resized = previous.columns !== columns || previous.height !== height || previous.gap !== gap
    const savedAnchor = anchor
    if (resized || Math.abs(previous.top - top) > 0.5) {
      layout.value = { columns, height, gap, top }
    }
    const offset = container.scrollTop - top
    // 当视口顶端在行间距中时，上一行已不可见，只将它计入预渲染。
    const firstVisible = Math.floor((offset + gap) / pitch.value)
    const start = Math.min(rowCount.value - 1, Math.max(0, firstVisible - overscan))
    const end = Math.min(rowCount.value, Math.max(start + 1, Math.ceil((offset + container.clientHeight) / pitch.value) + overscan))
    if (windowRows.value.start !== start || windowRows.value.end !== end) windowRows.value = { start, end }
    if (restoreAnchor && resized && savedAnchor) {
      // 等新高度渲染后再定位，避免在旧滚动范围内被浏览器截断。
      void nextTick(() => applyAnchor(savedAnchor))
    } else {
      const index = Math.floor(offset / pitch.value) * columns
      // 服务端分页中的未加载位置也能作为锚点，缩放时仍停留在同一批作品。
      const item = remoteCount.value === undefined ? keys.value[index] : index
      anchor = item !== undefined && index >= 0 && index < itemCount.value ? { item, offset: offset % pitch.value } : null
    }
  }

  /** 本地列表按作品键恢复，服务端分页直接按绝对位置恢复。 */
  function applyAnchor(saved: NonNullable<typeof anchor>) {
    const container = scroll.value
    const index = typeof saved.item === 'number' ? saved.item : keys.value.indexOf(saved.item)
    if (!enabled.value || !visible.value || !grid.value || !container || index < 0 || index >= itemCount.value) return
    container.scrollTop = itemTop(index) + Math.min(pitch.value - 1, saved.offset)
    onRestoreScroll(container.scrollTop)
    measure(false)
  }

  function restoreScrollAnchor() {
    const saved = anchor
    if (!saved) return
    measure(false)
    void nextTick(() => applyAnchor(saved))
  }

  // 多个滚动事件合并为一次测量，避免逐卡读取布局。
  function scheduleMeasure() {
    if (!enabled.value || frame) return
    frame = requestAnimationFrame(() => {
      frame = 0
      measure(true)
    })
  }

  // 通过行号计算原本尚未挂载的海报位置，供字母索引使用。
  function itemTop(index: number) {
    return layout.value.top + Math.floor(index / layout.value.columns) * pitch.value
  }

  function rowEndIndex(scrollTop: number) {
    const row = Math.max(0, Math.floor((scrollTop - layout.value.top) / pitch.value))
    return Math.min(itemCount.value - 1, (row + 1) * layout.value.columns - 1)
  }

  useResizeObserver([scroll, grid], scheduleMeasure)
  watch([grid, enabled, visible, density, showOriginalTitle], scheduleMeasure, { flush: 'post' })
  watch([keys, itemCount], () => {
    // 筛选后先保证窗口在新结果范围内，再读取最新滚动位置。
    if (windowRows.value.start >= rowCount.value) windowRows.value = { start: 0, end: 9 }
    scheduleMeasure()
  })
  watch(grid, () => {
    anchor = null
    measured = null
  })
  onBeforeUnmount(() => cancelAnimationFrame(frame))

  return { grid, style, range, scheduleMeasure, restoreScrollAnchor, itemTop, rowEndIndex, measureNow: () => measure(false) }
}
