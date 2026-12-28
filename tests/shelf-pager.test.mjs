import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { runInNewContext } from 'node:vm'

test('filtered shelf resumes after its read limit and preserves mid-page offsets', () => {
  const script = readFileSync(new URL('../internal/plugin/shelf_pager.js', import.meta.url), 'utf8')
  const anikino = {}
  runInNewContext(script, { anikino })
  const load = anikino.createFilteredShelfPager()
  const reads = []

  // 前四页只有一个匹配。第六页中途凑满结果，续页仍要读完第六页。
  function readPage(page) {
    reads.push(page)
    const length = page === 1 ? 1 : page < 5 ? 0 : page === 6 ? 4 : 47
    return {
      items: Array.from({ length }, (_, i) => page * 100 + i),
      next: page === 6 ? null : page + 1,
    }
  }
  const query = (start) => load('shelf', start, 1, readPage, (item) => item, '继续读取')

  assert.throws(() => query(0), /继续读取/)
  assert.deepEqual(reads, [1, 2, 3, 4])
  const first = query(0)
  assert.equal(first.items.length, 50)
  assert.equal(first.items[0], 100)
  assert.equal(first.items[49], 601)
  assert.equal(first.nextStart, 50)

  const last = query(first.nextStart)
  assert.deepEqual(Array.from(last.items), [602, 603])
  assert.equal(last.total, 52)
  assert.equal(last.nextStart, 0)
  assert.equal(query(0), first)
  assert.deepEqual(reads, [1, 2, 3, 4, 5, 6, 6])
})

test('poster expiry retains the page cursor and a new session can recover a missing offset', () => {
  const script = readFileSync(new URL('../internal/plugin/shelf_pager.js', import.meta.url), 'utf8')
  let now = 0
  const anikino = {}
  runInNewContext(script, { anikino, Date: { now: () => now } })
  const load = anikino.createFilteredShelfPager()
  const reads = []
  function readPage(offset) {
    reads.push(offset)
    return { items: Array.from({ length: 50 }, (_, i) => offset + i), next: offset + 50 }
  }
  const query = (key, offset) => load(key, offset, 0, readPage, item => item, '继续读取')
  query('shelf', 0)
  query('shelf', 50)
  query('shelf', 100)
  now = 60_001
  query('shelf', 0)
  assert.equal(query('shelf', 100).items[0], 100)
  assert.deepEqual(reads, [0, 50, 100, 0, 100])

  assert.throws(() => query('new session', 250), /继续读取/)
  assert.equal(query('new session', 250).items[0], 250)
  assert.deepEqual(reads.slice(-6), [0, 50, 100, 150, 200, 250])
})
