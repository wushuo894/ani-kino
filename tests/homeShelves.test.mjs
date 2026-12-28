import test from 'node:test'
import assert from 'node:assert/strict'
import { mergeHomeShelves, pruneHomeShelfCatalog, readHomeShelfCatalog, updateHomeSourceShelves, writeHomeShelfCatalog } from '../src/utils/homeShelves.ts'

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

// 快源先发布；慢源失败、重试成功及返回空列表均只替换该来源。
test('home shelf updates publish each source without overwriting the others', () => {
  const ids = ['slow', 'fast']
  const readSaved = id => [{ id: 'saved-slow', sourceId: id }]
  const fast = { id: 'new-fast', sourceId: 'fast' }
  const slow = { id: 'new-slow', sourceId: 'slow' }
  const first = updateHomeSourceShelves(ids, [], { sourceId: 'fast', shelves: [fast] }, readSaved)
  assert.deepEqual(first, [fast])

  const partial = updateHomeSourceShelves(ids, first, { sourceId: 'slow', unavailable: true }, readSaved)
  assert.deepEqual(partial.map(shelf => shelf.id), ['saved-slow', 'new-fast'])
  const retried = updateHomeSourceShelves(ids, partial, { sourceId: 'slow', shelves: [slow] }, readSaved)
  assert.deepEqual(retried, [slow, fast])
  assert.deepEqual(updateHomeSourceShelves(ids, retried, { sourceId: 'slow', shelves: [] }, readSaved), [fast])
})

// 失败请求保留上次快照，成功空列表可以覆盖，隐藏来源从持久缓存清除。
test('home shelf catalog keeps the last successful public catalog', () => {
  const data = new Map()
  const storage = {
    get length() { return data.size },
    getItem: key => data.get(key) ?? null,
    setItem: (key, value) => data.set(key, value),
    removeItem: key => data.delete(key),
    key: index => [...data.keys()][index] ?? null,
  }
  const movieShelf = { id: 'movies', title: '电影', sourceId: 'public', items: [{ id: 'movie' }] }
  const sources = [{ id: 'public' }, { id: 'hidden', hidden: true }]
  writeHomeShelfCatalog([
    { sourceId: 'public', shelves: [movieShelf] },
    { sourceId: 'hidden', shelves: [{ ...movieShelf, sourceId: 'hidden' }] },
  ], sources, storage)
  writeHomeShelfCatalog([{ sourceId: 'public', unavailable: true }], sources, storage)
  const cached = readHomeShelfCatalog('public', storage)
  assert.equal(cached[0].id, 'movies')
  assert.deepEqual(cached[0].items, [])
  assert.equal(readHomeShelfCatalog('hidden', storage), null)

  writeHomeShelfCatalog([{ sourceId: 'public', shelves: [] }], sources, storage)
  assert.deepEqual(readHomeShelfCatalog('public', storage), [])
  pruneHomeShelfCatalog([{ id: 'public', hidden: true }], storage)
  assert.equal(readHomeShelfCatalog('public', storage), null)
})
