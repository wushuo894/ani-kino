import { toValue, watch, type MaybeRefOrGetter, type Ref } from 'vue'
import Sortable from 'sortablejs'

interface SortMove {
  movedKey: string
  targetKey: string
  after: boolean
}

// 按目标项插入，筛选后的拖拽仍能应用到包含隐藏项的原始列表。
export function applySortMove<T>(items: readonly T[], keyOf: (item: T) => string, move: SortMove): T[] | null {
  const from = items.findIndex(item => keyOf(item) === move.movedKey)
  if (from < 0 || move.movedKey === move.targetKey) return null
  const next = [...items]
  const [moved] = next.splice(from, 1)
  const target = next.findIndex(item => keyOf(item) === move.targetKey)
  if (target < 0) return null
  next.splice(target + Number(move.after), 0, moved)
  return next
}

// 交互由 SortableJS 管理，放下后把 DOM 交还给 Vue 根据数据顺序重排。
export function useSortableList(
  list: Ref<HTMLElement | null>,
  options: { item: string; disabled?: MaybeRefOrGetter<boolean>; ghostClass?: string },
  onMove: (move: SortMove) => void,
) {
  let sortable: Sortable | null = null
  watch(list, (element, _, cleanup) => {
    if (!element) return
    let startingKeys: string[] = []
    const instance = Sortable.create(element, {
      animation: 140,
      draggable: options.item,
      disabled: Boolean(toValue(options.disabled)),
      ghostClass: options.ghostClass,
      filter: 'button, input, select, textarea, a, [role="switch"]',
      preventOnFilter: false,
      onStart: () => { startingKeys = instance.toArray() },
      onEnd: (event) => {
        const { item, from, oldIndex, newIndex, newDraggableIndex } = event
        if (oldIndex === undefined || newIndex === oldIndex) return
        const movedKey = item.dataset.id
        const fromIndex = movedKey ? startingKeys.indexOf(movedKey) : -1
        const targetKey = newDraggableIndex === undefined ? undefined : startingKeys[newDraggableIndex]

        item.remove()
        from.insertBefore(item, from.children.item(oldIndex))
        if (movedKey && targetKey && newDraggableIndex !== undefined && fromIndex >= 0 &&
          movedKey !== targetKey && !toValue(options.disabled)) {
          onMove({ movedKey, targetKey, after: fromIndex < newDraggableIndex })
        }
      },
    })
    sortable = instance
    cleanup(() => {
      instance.destroy()
      sortable = null
    })
  }, { flush: 'post', immediate: true })
  watch(() => toValue(options.disabled), disabled => sortable?.option('disabled', Boolean(disabled)))
}
