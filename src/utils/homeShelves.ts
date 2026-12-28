import type { HomeShelfSourceResult, MediaShelf } from '../mygo'

// 只为本次仍可见但刷新失败的来源补旧数据，成功返回空列表的来源应清空。
export function mergeHomeShelves(
  results: HomeShelfSourceResult[],
  previous: MediaShelf[],
  readSavedShelves: (sourceId: string) => MediaShelf[],
): MediaShelf[] {
  const previousBySource = new Map<string, MediaShelf[]>()
  for (const shelf of previous) {
    const group = previousBySource.get(shelf.sourceId)
    if (group) group.push(shelf)
    else previousBySource.set(shelf.sourceId, [shelf])
  }
  return results.flatMap(result => {
    if (!result.unavailable) return result.shelves ?? []
    return previousBySource.get(result.sourceId) ?? readSavedShelves(result.sourceId)
  })
}
