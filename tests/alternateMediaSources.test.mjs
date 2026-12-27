import assert from 'node:assert/strict'
import test from 'node:test'
import { alternateWorkMatch, catalogWorkIdentity, groupContinueWatching, groupCrossSourceWorks, groupWatchHistory } from '../src/utils/alternateMediaSources.ts'

const series = { mediaType: 'series', title: '星空 第2季', originalTitle: 'Starfield Season 2', year: 2024 }

test('元数据 ID 相同可匹配译名不同的版本', () => {
  assert.equal(alternateWorkMatch({ ...series, tmdbId: 99 }, {
    ...series, title: '别名', originalTitle: '', year: 2025, tmdbId: 99,
  }), 3)
})

test('片名和年份必须完全相等，年份缺失时排除', () => {
  assert.equal(alternateWorkMatch(series, { ...series }), 2)
  assert.equal(alternateWorkMatch(series, { ...series, title: '星空 第２季' }), 0)
  assert.equal(alternateWorkMatch(series, { ...series, title: '星空第2季' }), 0)
  assert.equal(alternateWorkMatch(series, { ...series, title: series.originalTitle }), 0)
  assert.equal(alternateWorkMatch(series, { ...series, title: '星空 第3季', originalTitle: '' }), 0)
  assert.equal(alternateWorkMatch(series, { ...series, year: 0 }), 0)
  assert.equal(alternateWorkMatch({ ...series, year: 0 }, { ...series, year: 0 }), 0)
  assert.equal(alternateWorkMatch(series, { ...series, year: 2022 }), 0)
  assert.equal(alternateWorkMatch(series, { ...series, mediaType: 'movie' }), 0)
  assert.equal(alternateWorkMatch({ ...series, bangumiId: 1 }, { ...series, bangumiId: 2 }), 0)
})

test('合并卡以最近观看为主，并保留各来源自己的分集与进度', () => {
  const a = { item: { ...series, sourceId: 'a' }, updatedAt: 1, episodeId: 'a-2', positionSec: 60 }
  const b = { item: { ...series, sourceId: 'b' }, updatedAt: 9, episodeId: 'b-5', positionSec: 175 }
  const c = { item: { ...series, sourceId: 'c', year: 0 }, updatedAt: 2 }
  assert.deepEqual(groupContinueWatching([a, b, c]), [[b, a], [c]])
})

test('缺少 ID 的记录不能把元数据 ID 冲突的两部作品连成一组', () => {
  const a = { item: { ...series, sourceId: 'a', tmdbId: 1 }, updatedAt: 3 }
  const b = { item: { ...series, sourceId: 'b' }, updatedAt: 2 }
  const c = { item: { ...series, sourceId: 'c', tmdbId: 2 }, updatedAt: 1 }
  assert.deepEqual(groupContinueWatching([a, b, c]), [[a, b], [c]])
})

test('搜索结果按来源合并，保留排序首项及其他可打开的候选', () => {
  const first = { ...series, sourceId: 'nas', id: '1', tmdbId: 99 }
  const alternate = { ...series, sourceId: 'emby', id: '1', tmdbId: 99, title: '译名' }
  const sameSource = { ...first, id: '2' }
  const remake = { ...series, sourceId: 'plex', id: '1', year: 2005 }
  assert.deepEqual(groupCrossSourceWorks([first, remake, alternate, sameSource], item => item), [
    [first, alternate],
    [remake],
    [sameSource],
  ])
})

test('观看记录跨源折叠时保留同源各分集，并按实际观看时间排序', () => {
  const first = { item: { ...series, sourceId: 'nas', id: '1' }, historyId: 'nas-1', episode: 1, updatedAt: 1700000000000 }
  const latest = { ...first, historyId: 'nas-2', episode: 2, updatedAt: 1700000004 }
  const alternate = { item: { ...series, sourceId: 'plex', id: '1', year: 0 }, historyId: 'plex-1', episode: 3, updatedAt: 1700000003000 }
  const other = { ...first, item: { ...first.item, id: '2', year: 2020 }, historyId: 'nas-3', updatedAt: 1700000002000 }
  const identity = item => catalogWorkIdentity(item, item.sourceId === 'plex' ? { ...item, year: 2024 } : undefined)
  assert.deepEqual(groupWatchHistory([first, other, alternate, latest], identity), [
    [latest, alternate, first],
    [other],
  ])
  assert.deepEqual(groupWatchHistory([first, latest]), [[latest], [first]])
})
