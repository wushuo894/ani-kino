import { computed, ref, type Ref } from 'vue'
import { watchDebounced } from '@vueuse/core'
import type { NavTab } from '../../components/layout/TopNavBar.vue'
import { App as Backend, events, type MediaItem } from '../../mygo'
import { trackFirstBatch } from '../../utils/loadTiming'
import { formatLoadError, mediaKey, useMediaList } from './mediaList'

/** 按来源和关键词隔离收藏分页，复用逐源加载结果。 */
export function useFavorites({
  activeSourceId, activeTab, browsePageVisible, searchKeyword,
  notifyAppError,
}: {
  activeSourceId: Ref<string>
  activeTab: Ref<NavTab>
  browsePageVisible: () => boolean
  searchKeyword: Ref<string>
  notifyAppError: (message: string) => void
}) {
  const browseFavorites = useMediaList()
  const browseFavoriteNext = ref(0)
  const browseFavoritesLoading = ref(false)
  const favoriteBrowseScope = computed(() => JSON.stringify([activeSourceId.value, searchKeyword.value.trim()]))
  const favoriteResultScope = ref('')
  const favoriteListLoading = computed(() =>
    browseFavoritesLoading.value || favoriteResultScope.value !== favoriteBrowseScope.value,
  )
  let browseFavoritesRevision = 0

  // 收藏页逐源显示本页数据，所有来源返回后再提交下一页偏移。
  async function loadBrowseFavorites(start = 0) {
    if (start && browseFavoritesLoading.value) return
    const revision = ++browseFavoritesRevision
    const scope = favoriteBrowseScope.value
    const isCurrent = () => revision === browseFavoritesRevision && scope === favoriteBrowseScope.value
    const reportFirst = trackFirstBatch('favorites', () => isCurrent() && activeTab.value === 'favorites' && browsePageVisible())
    const previous = favoriteResultScope.value === scope ? browseFavorites.value : []
    if (favoriteResultScope.value !== scope) browseFavoriteNext.value = 0
    const applyPage = (items: MediaItem[], keepPrevious: boolean) => {
      if (!isCurrent()) return
      const list = keepPrevious ? [...previous, ...items] : items
      browseFavorites.value = [...new Map(list.map(item => [mediaKey(item), item])).values()]
      favoriteResultScope.value = scope
      if (items.length) reportFirst()
    }
    browseFavoritesLoading.value = true
    const stop = events.browseUpdated.on((update) => {
      if (update.revision === revision && update.favorites) applyPage(update.favorites.items, true)
    })
    try {
      const page = await Backend.refreshBrowseFavoritesPage(activeSourceId.value, start, searchKeyword.value.trim(), revision)
      if (!isCurrent()) return
      applyPage(page.items, start > 0)
      browseFavoriteNext.value = page.nextStart
    } catch (error) {
      if (!isCurrent()) return
      if (favoriteResultScope.value !== scope) {
        browseFavorites.value = []
        browseFavoriteNext.value = 0
        favoriteResultScope.value = scope
      }
      notifyAppError(formatLoadError(error))
    } finally {
      stop()
      if (revision === browseFavoritesRevision) browseFavoritesLoading.value = false
    }
  }

  watchDebounced(() => searchKeyword.value.trim(), () => {
    if (activeTab.value === 'favorites') void loadBrowseFavorites()
  }, { debounce: 250 })

  /** 锁定时先撤销旧版本，迟到的来源快照不能恢复隐藏收藏。 */
  function invalidateFavorites(hiddenIds: Set<string>) {
    browseFavoritesRevision++
    browseFavoritesLoading.value = false
    browseFavorites.value = browseFavorites.value.filter(item => !hiddenIds.has(item.sourceId))
  }

  return {
    browseFavorites, browseFavoriteNext, browseFavoritesLoading, favoriteBrowseScope,
    favoriteResultScope, favoriteListLoading, loadBrowseFavorites, invalidateFavorites,
  }
}
