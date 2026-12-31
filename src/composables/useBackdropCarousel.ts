import { computed, onBeforeUnmount, ref, watch, type ComputedRef, type Ref } from 'vue'
import { useDocumentVisibility, useIntervalFn, usePreferredReducedMotion } from '@vueuse/core'
import type { MediaItem } from '../mygo'

interface UseBackdropCarouselOptions {
  item: ComputedRef<MediaItem | null> | Ref<MediaItem | null>
  isVisible: () => boolean
  imageURL: (raw?: string | null) => string | undefined
  applyMonetFromUrl: (url?: string) => void
  backdropLowRes: Ref<boolean>
}

// 双层交叉淡入淡出背景轮播：每 15 秒后台预加载下一张高清横图后平滑切换，隐藏或开启减少动态效果时自动休眠。
export function useBackdropCarousel(opts: UseBackdropCarouselOptions) {
  const backdropList = computed<string[]>(() => {
    const val = opts.item.value
    if (!val) return []
    const seen = new Set<string>()
    const out: string[] = []
    const push = (u?: string) => {
      const s = (u || '').trim()
      if (!s || seen.has(s)) return
      seen.add(s)
      out.push(s)
    }
    if (Array.isArray(val.backdropUrls)) {
      for (const u of val.backdropUrls) push(u)
    }
    if (out.length === 0) {
      push(val.backdropUrl || val.posterUrl)
    }
    return out
  })

  const backdropSlots = ref<[string, string]>(['', ''])
  const activeBackdropSlot = ref<0 | 1>(0)
  const documentVisibility = useDocumentVisibility()
  const reducedMotion = usePreferredReducedMotion()
  const backdropVisible = computed(() => opts.isVisible() && documentVisibility.value === 'visible')
  const backdropEffectsActive = computed(() => backdropVisible.value && reducedMotion.value !== 'reduce')

  let backdropIndex = 0
  let backdropSwitchSeq = 0

  const { pause: pauseBackdropTimer, resume: resumeBackdropTimer } = useIntervalFn(
    advanceBackdrop,
    15000,
    { immediate: false },
  )

  function stopBackdropCarousel() {
    pauseBackdropTimer()
    backdropSwitchSeq++
  }

  function advanceBackdrop() {
    const list = backdropList.value
    if (list.length <= 1) return
    const nextIdx = (backdropIndex + 1) % list.length
    const nextSrc = list[nextIdx]
    if (!nextSrc || nextSrc === backdropSlots.value[activeBackdropSlot.value]) return

    const requestURL = opts.imageURL(nextSrc)
    if (!requestURL) return

    const seq = ++backdropSwitchSeq
    // 轮播下一张背景的加载让位于当前作品的首屏图片。
    const preloader = new Image()
    preloader.fetchPriority = 'low'
    preloader.decoding = 'async'
    preloader.onload = () => {
      if (seq !== backdropSwitchSeq) return
      const nextSlot: 0 | 1 = activeBackdropSlot.value === 0 ? 1 : 0
      const nextSlots: [string, string] = [...backdropSlots.value] as [string, string]
      nextSlots[nextSlot] = nextSrc
      backdropSlots.value = nextSlots
      backdropIndex = nextIdx
      requestAnimationFrame(() => {
        if (seq !== backdropSwitchSeq) return
        activeBackdropSlot.value = nextSlot
        opts.applyMonetFromUrl(nextSrc)
      })
    }
    preloader.onerror = () => {
      if (seq !== backdropSwitchSeq) return
      backdropIndex = nextIdx
    }
    preloader.src = requestURL
  }

  function startBackdropCarousel() {
    stopBackdropCarousel()
    if (!backdropEffectsActive.value || backdropList.value.length <= 1) return
    resumeBackdropTimer()
  }

  watch(backdropEffectsActive, startBackdropCarousel)

  watch(
    backdropList,
    (list) => {
      stopBackdropCarousel()
      if (list.length === 0) {
        backdropSlots.value = ['', '']
        activeBackdropSlot.value = 0
        backdropIndex = 0
        return
      }
      const curActiveSrc = backdropSlots.value[activeBackdropSlot.value]
      const existingIdx = curActiveSrc ? list.indexOf(curActiveSrc) : -1
      if (existingIdx >= 0) {
        backdropIndex = existingIdx
      } else {
        backdropIndex = 0
        const nextSlots: [string, string] = [...backdropSlots.value] as [string, string]
        nextSlots[activeBackdropSlot.value] = list[0]
        backdropSlots.value = nextSlots
      }
      startBackdropCarousel()
    },
    { immediate: true },
  )

  onBeforeUnmount(() => {
    stopBackdropCarousel()
  })

  watch(
    [opts.item, backdropVisible],
    ([val, visible]) => {
      opts.backdropLowRes.value = Boolean(val && !val.backdropUrl)
      if (val && visible) {
        opts.applyMonetFromUrl(backdropSlots.value[activeBackdropSlot.value] || val.backdropUrl || val.posterUrl)
      }
    },
    { immediate: true },
  )

  function handleDetailBackdropLoad(e: Event, slotIdx: number) {
    if (slotIdx !== activeBackdropSlot.value) return
    const img = e.target as HTMLImageElement | null
    if (!img || !img.naturalWidth || !img.naturalHeight) return
    opts.backdropLowRes.value = img.naturalWidth < img.naturalHeight || img.naturalWidth < 480
  }

  return {
    backdropList,
    backdropSlots,
    activeBackdropSlot,
    backdropVisible,
    handleDetailBackdropLoad,
  }
}
