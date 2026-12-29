import test from 'node:test'
import assert from 'node:assert/strict'
import { filterSearchPreviews, mergeHomeShelves, pruneHomeShelfCatalog, readHomeShelfCatalog, selectHomeHeroItems, updateHomeSourceShelves, writeHomeShelfCatalog } from '../src/utils/homeShelves.ts'

// 后端没有返回结果时，保留可见书架和其他来源的预览，继续隐藏被排除的作品。
test('search retains visible cached previews with a library exclusion', () => {
  const hidden = { id: 'hidden', sourceId: 'nas' }
  const visible = { id: 'visible', sourceId: 'nas' }
  const unknown = { id: 'unknown', sourceId: 'nas' }
  const other = { id: 'hidden', sourceId: 'other' }
  const shelves = [
    { sourceId: 'nas', id: 'excluded', items: [hidden] },
    { sourceId: 'nas', id: 'included', items: [visible] },
  ]
  assert.deepEqual(filterSearchPreviews([hidden, visible, unknown, other], shelves, new Set(['nas:excluded']), new Set()), [visible, other])
})

// 缓存和独立补图都不能把隐藏源或已排除媒体库的作品重新送进轮播。
test('home hero filters cached previews and independent artwork by source and shelf', () => {
  const hidden = { id: 'hidden', sourceId: 'private', posterUrl: 'hidden.jpg' }
  const excluded = { id: 'film', sourceId: 'server', libraryId: 'movies', posterUrl: 'film.jpg' }
  const unknown = { id: 'unknown', sourceId: 'server', posterUrl: 'unknown.jpg' }
  const allowed = { id: 'series', sourceId: 'server', posterUrl: 'series.jpg' }
  const artwork = { ...allowed, backdropUrl: 'series-wide.jpg' }
  const otherSource = { ...excluded, sourceId: 'other' }
  const result = selectHomeHeroItems({
    publicSourceIds: ['server', 'other'],
    excludedShelfKeys: ['server:movies'],
    shelves: [
      { id: 'movies', sourceId: 'server', items: [excluded] },
      { id: 'series', sourceId: 'server', items: [allowed] },
    ],
    items: [hidden, excluded, allowed, otherSource],
    enrichedItems: [hidden, excluded, unknown, artwork],
    continueWatching: [],
  })
  assert.deepEqual(result, [artwork, otherSource])
})

// 媒体库还未载入时，旧续播记录也需要符合公开来源和媒体库筛选。
test('home hero applies exclusions when falling back to shelf previews or resume records', () => {
  const hidden = { id: 'hidden', sourceId: 'private', posterUrl: 'hidden.jpg' }
  const excluded = { id: 'excluded', sourceId: 'server', posterUrl: 'excluded.jpg' }
  const allowed = { id: 'allowed', sourceId: 'server', posterUrl: 'allowed.jpg' }
  const resume = { id: 'resume', sourceId: 'other', posterUrl: 'resume.jpg' }
  const options = {
    publicSourceIds: ['server', 'other'],
    excludedShelfKeys: ['server:local-dir:server:0'],
    items: [],
    enrichedItems: [],
    continueWatching: [hidden, excluded, resume].map(item => ({ item })),
  }
  const excludedShelf = { id: 'local-dir:server:0', sourceId: 'server', items: [excluded] }
  const allowedShelf = { id: 'local-dir:server:1', sourceId: 'server', items: [allowed] }
  assert.deepEqual(selectHomeHeroItems({ ...options, shelves: [excludedShelf, allowedShelf] }), [allowed])
  assert.deepEqual(selectHomeHeroItems({ ...options, shelves: [] }), [resume])
  assert.deepEqual(selectHomeHeroItems({ ...options, shelves: [excludedShelf], continueWatching: [{ item: excluded }] }), [])
})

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
