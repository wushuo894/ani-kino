import { ref, type Ref } from 'vue'
import { useMessage } from 'naive-ui'
import { App, type MediaItem } from '../../mygo'
import { confirmAction } from '../useConfirmDialog'
import { mediaKey as favoriteKey } from '../app/mediaList'

/** 按来源和作品区分收藏操作，部分删除失败时保留仍可重试的候选。 */
export function useFavoriteActions(
  sourceNames: Readonly<Ref<Map<string, string>>>,
  openPosterSourceMenu: Ref<string>,
  refresh: () => void,
) {
  const message = useMessage()
  const favoriteChanges = new Set<string>()
  const favoriteRemovalShow = ref(false)
  const favoriteRemovalTitle = ref('')
  const favoriteRemovalItems = ref<MediaItem[]>([])
  const favoriteRemovalSelected = ref<string[]>([])
  const favoriteRemovalPending = ref(false)

  // 单条与批量取消共用幂等删除，避免同一来源和作品并发切换。
  async function persistFavoriteChange(item: MediaItem, remove: boolean) {
    const key = favoriteKey(item)
    if (favoriteChanges.has(key)) throw new Error('该来源的收藏正在更新')
    favoriteChanges.add(key)
    try {
      let fav = false
      if (remove) await App.removeFavorite(item.sourceId, item.id)
      else fav = await App.toggleFavorite(item.sourceId, item.id)
      item.favorite = fav
      return fav
    } finally {
      favoriteChanges.delete(key)
    }
  }

  // 单条操作沿用原有提示，批量操作由弹窗统一汇总结果。
  async function updateFavoriteForItem(item: MediaItem, remove = false) {
    try {
      const fav = await persistFavoriteChange(item, remove)
      message.success(fav ? `已收藏「${item.title}」` : `已取消收藏「${item.title}」`)
      refresh()
    } catch (err: any) {
      message.error(err?.message || '切换收藏失败')
    }
  }

  // 对话框固定这次右键选中的候选，默认只勾选封面所属来源。
  function openFavoriteRemoval(items: MediaItem[]) {
    favoriteRemovalTitle.value = items[0].title
    favoriteRemovalItems.value = items
    favoriteRemovalSelected.value = [favoriteKey(items[0])]
    favoriteRemovalShow.value = true
  }

  // 并发取消已勾选的来源。部分失败时保留失败项供重试，成功项只刷新一次。
  async function confirmFavoriteRemoval() {
    if (favoriteRemovalPending.value) return
    const selected = new Set(favoriteRemovalSelected.value)
    const targets = favoriteRemovalItems.value.filter(item => selected.has(favoriteKey(item)))
    if (!targets.length) return
    favoriteRemovalPending.value = true
    try {
      const results = await Promise.allSettled(targets.map(item => persistFavoriteChange(item, true)))
      const failed = targets.filter((_, index) => results[index].status === 'rejected')
      const succeededCount = targets.length - failed.length
      if (succeededCount) refresh()
      if (failed.length) {
        const succeeded = new Set(targets.filter((_, index) => results[index].status === 'fulfilled').map(favoriteKey))
        favoriteRemovalItems.value = favoriteRemovalItems.value.filter(item => !succeeded.has(favoriteKey(item)))
        favoriteRemovalSelected.value = failed.map(favoriteKey)
        const sourceList = failed.map(item => sourceNames.value.get(item.sourceId) || item.sourceId).join('、')
        message.error(succeededCount
          ? `已取消 ${succeededCount} 个来源的收藏，「${sourceList}」取消失败`
          : `「${sourceList}」取消收藏失败`)
      } else {
        favoriteRemovalShow.value = false
        message.success(`已取消 ${succeededCount} 个来源的收藏`)
      }
    } finally {
      favoriteRemovalPending.value = false
    }
  }

  // 确认框标明要取消收藏的来源，分组中其他来源的收藏继续保留。
  async function removeFavoriteFromSource(item: MediaItem) {
    openPosterSourceMenu.value = ''
    const name = sourceNames.value.get(item.sourceId) || item.sourceId
    const ok = await confirmAction({
      title: '取消收藏',
      content: `从「${name}」取消收藏《${item.title}》？`,
      tone: 'warning',
      confirmText: '取消收藏',
    })
    if (ok) await updateFavoriteForItem(item, true)
  }

  return {
    favoriteRemovalShow, favoriteRemovalTitle, favoriteRemovalItems, favoriteRemovalSelected,
    favoriteRemovalPending, openFavoriteRemoval, confirmFavoriteRemoval,
    updateFavoriteForItem, removeFavoriteFromSource,
  }
}
