import { computed, onBeforeUnmount, ref, watch, type Ref } from 'vue'
import { watchDebounced } from '@vueuse/core'
import { App as Backend, events, type MediaShelf, type MediaSource, type RemoteSearchResult } from '../../mygo'
import { trackFirstBatch } from '../../utils/loadTiming'
import { mediaKey, useMediaList } from './mediaList'

/** 协调本地分页和远端预览，按搜索上下文取消过期请求。 */
export function useAppSearch({
  activeSourceId, activeShelf, sources, searchHiddenShelves,
  searchVisible,
}: {
  activeSourceId: Ref<string>
  activeShelf: Ref<MediaShelf | null>
  sources: Ref<MediaSource[]>
  searchHiddenShelves: Ref<Set<string>>
  searchVisible: () => boolean
}) {
  const actorFilter = ref('')
  const searchKeyword = ref('')
  const searchAll = ref(false)
  const searchIncludeHidden = ref(false)
  const searchShelfBlocked = computed(() => Boolean(activeShelf.value && searchKeyword.value.trim() && !searchIncludeHidden.value &&
    searchHiddenShelves.value.has(`${activeShelf.value.sourceId}:${activeShelf.value.id}`)))
  const localSearchScope = computed(() => activeShelf.value ? '当前媒体库' : activeSourceId.value ? '当前播放源' : undefined)
  const globalSearchActive = computed(() => searchAll.value && Boolean(searchKeyword.value.trim()))
  const shelfSearchKey = computed(() => activeShelf.value && !globalSearchActive.value
    ? JSON.stringify([activeShelf.value.sourceId, activeShelf.value.id])
    : '')
  const searchVisibilityEpoch = ref(0)
  const searchPending = ref(false)
  const searchFailedSources = ref(0)
  const allLocalSearchItems = useMediaList()
  const remoteSearchItems = useMediaList()

  const visibleSearchSources = computed(() => JSON.stringify(sources.value.map(source => source.id).sort()))
  const searchContext = () => [
    searchKeyword.value,
    activeSourceId.value,
    shelfSearchKey.value,
    globalSearchActive.value,
    searchVisibilityEpoch.value,
    visibleSearchSources.value,
  ] as const

  const indexedSearchNext = ref(0)
  const indexedSearchLoading = ref(false)
  const indexedSearchFailed = ref(false)
  let searchGeneration = 0
  let searchAbort = new AbortController()
  let reportFirstSearchBatch: (() => void) | undefined

  // 关键词、演职员、来源或隐私状态变化都会使旧响应失效。
  const indexedSearchContext = () => [...searchContext(), actorFilter.value, searchIncludeHidden.value] as const
  watch(indexedSearchContext, ([value, , shelfKey, , , , actor]) => {
    const generation = ++searchGeneration
    searchAbort.abort()
    searchAbort = new AbortController()
    reportFirstSearchBatch = trackFirstBatch('search', () => generation === searchGeneration && searchVisible())
    remoteSearchItems.value = []
    allLocalSearchItems.value = []
    indexedSearchNext.value = 0
    indexedSearchLoading.value = false
    indexedSearchFailed.value = false
    searchFailedSources.value = 0
    searchPending.value = Boolean((value.trim() || actor) && !shelfKey)
    if (!value.trim()) searchAll.value = false
    if (!value.trim() && !actor) searchIncludeHidden.value = false
  }, { flush: 'sync' })

  // 本地索引和演职员查询独立续页，普通远端关键词结果不会重复请求。
  async function loadIndexedSearchPage(start = 0) {
    const [value, sourceId, shelfKey, all, , , actor, includeHidden] = indexedSearchContext()
    if ((!value.trim() && !actor) || shelfKey || indexedSearchLoading.value) return
    const generation = searchGeneration
    indexedSearchLoading.value = true
    indexedSearchFailed.value = false
    try {
      const page = await Backend.searchIndexedPage.with({ signal: searchAbort.signal })(all ? '' : sourceId, value.trim(), actor, start, includeHidden)
      if (generation !== searchGeneration) return
      const entries = [...allLocalSearchItems.value, ...(page.items ?? [])]
      allLocalSearchItems.value = [...new Map(entries.map(item => [mediaKey(item), item])).values()]
      indexedSearchNext.value = page.nextStart
      if (page.items.length) reportFirstSearchBatch?.()
    } catch {
      if (generation === searchGeneration) indexedSearchFailed.value = true
    } finally {
      if (generation === searchGeneration) indexedSearchLoading.value = false
    }
  }

  // 远端结果与本地索引并行，远端快照包含当前已完成来源的累计结果。
  watchDebounced(indexedSearchContext, async ([value, sourceId, shelfKey, all, , , actor, includeHidden]) => {
    const keyword = value.trim()
    if ((!keyword && !actor) || shelfKey) return
    const generation = searchGeneration
    const indexed = loadIndexedSearchPage()
    if (keyword && !actor) {
      const applyRemote = (result: RemoteSearchResult) => {
        if (generation !== searchGeneration) return
        remoteSearchItems.value = result.items
        searchFailedSources.value = result.failedSources
        if (result.items.length) reportFirstSearchBatch?.()
      }
      const stop = events.browseUpdated.on((update) => {
        if (update.revision === generation && update.search) applyRemote(update.search)
      })
      try {
        applyRemote(await Backend.refreshRemoteSearch.with({ signal: searchAbort.signal })(all ? '' : sourceId, keyword, includeHidden, generation))
      } catch {
        if (generation === searchGeneration) searchFailedSources.value++
      } finally {
        stop()
      }
    }
    await indexed
    if (generation === searchGeneration) searchPending.value = false
  }, { debounce: 320 })

  // 令尚未完成的本地和远程请求同时失效。
  onBeforeUnmount(() => {
    searchGeneration++
    searchAbort.abort()
  })

  return {
    actorFilter, searchKeyword, searchAll, searchIncludeHidden,
    searchShelfBlocked, localSearchScope, globalSearchActive, searchVisibilityEpoch,
    searchPending, searchFailedSources, allLocalSearchItems, remoteSearchItems,
    indexedSearchNext, indexedSearchLoading, indexedSearchFailed, loadIndexedSearchPage,
  }
}
