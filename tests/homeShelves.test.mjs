import test from 'node:test'
import assert from 'node:assert/strict'
import { mergeHomeShelves } from '../src/utils/homeShelves.ts'

// 验证失败来源保留快照，成功返回空列表或已不可见的来源不再显示旧货架。
test('home shelf refresh only falls back for visible sources that failed', () => {
  const previous = [
    { id: 'old-a', sourceId: 'a' },
    { id: 'old-b', sourceId: 'b' },
    { id: 'old-c', sourceId: 'c' },
    { id: 'removed', sourceId: 'removed' },
  ]
  const results = [
    { sourceId: 'b', unavailable: true },
    { sourceId: 'c' },
    { sourceId: 'a', shelves: [{ id: 'new-a', sourceId: 'a' }] },
    { sourceId: 'd', unavailable: true },
  ]
  const reads = []
  const merged = mergeHomeShelves(results, previous, (sourceId) => {
    reads.push(sourceId)
    return [{ id: 'saved-d', sourceId }]
  })
  assert.deepEqual(reads, ['d'])
  assert.deepEqual(merged.map(shelf => shelf.id), ['old-b', 'new-a', 'saved-d'])
})
