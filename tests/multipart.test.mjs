import test from 'node:test'
import assert from 'node:assert/strict'
import { episodeCards, findEpisodeGroupVersions, getEpisodeParts, groupEpisodeVersions, mergeEpisodeParts, needsEpisodeParts, playbackQueue } from '../src/utils/episodes.ts'

// 两个剪辑版本的分卷数不同，之后是一集普通视频。
const episodes = [
  { id: 'a', partGroupId: 'a', partIndex: 1, partCount: 3 },
  { id: 'a2', partGroupId: 'a', partIndex: 2, partCount: 3 },
  { id: 'a3', partGroupId: 'a', partIndex: 3, partCount: 3 },
  { id: 'b', partGroupId: 'b', partIndex: 1, partCount: 2 },
  { id: 'b2', partGroupId: 'b', partIndex: 2, partCount: 2 },
  { id: 'next', episode: 2 },
].map(ep => ({ season: 1, episode: 1, ...ep }))

test('分卷不重复计为版本或分集', () => {
  const groups = groupEpisodeVersions(episodes)
  assert.deepEqual(groups.map(group => group.primary.id), ['a', 'next'])
  assert.deepEqual(findEpisodeGroupVersions(groups, episodes[4]).map(ep => ep.id), ['a', 'b'])
  assert.deepEqual(getEpisodeParts(episodes, episodes[4]).map(ep => ep.id), ['b', 'b2'])
  assert.deepEqual(getEpisodeParts(episodes, episodes[5]), [])
})

test('从任意分卷起播都先播完该版本，再进入下一集', () => {
  for (const ep of episodes.slice(0, 3)) {
    assert.deepEqual(playbackQueue(episodes, ep).map(item => item.id), ['a', 'a2', 'a3', 'next'])
  }
  for (const ep of episodes.slice(3, 5)) {
    assert.deepEqual(playbackQueue(episodes, ep).map(item => item.id), ['b', 'b2', 'next'])
  }
  assert.deepEqual(playbackQueue(episodes, episodes[5]).map(item => item.id), ['a', 'a2', 'a3', 'next'])
})

test('首卷已看时卡片定位下一卷，切换版本后按所选卷起播', () => {
  const list = episodes.map(ep => ({ ...ep, played: ep.id === 'a' }))
  const groups = groupEpisodeVersions(list)
  const [first] = episodeCards(list, groups)
  assert.equal(first.primary.id, 'a2')
  assert.equal(first.completed, false)
  assert.equal(episodeCards(list, groups, list[4])[0].primary.id, 'b2')
  list[3].played = list[4].played = true
  assert.equal(episodeCards(list, groups)[0].completed, true)
})

test('只替换选中版本的首卷，丢弃错位或重复返回的分卷', () => {
  const overview = [{ id: 'a', partCount: 3 }, { id: 'b', partCount: 2 }, episodes[5]]
  assert.equal(needsEpisodeParts(overview[1]), true)
  const parts = episodes.slice(3, 5)
  assert.equal(mergeEpisodeParts(overview, 'a', parts), overview)
  const list = mergeEpisodeParts(overview, 'b', parts)
  assert.deepEqual(list.map(ep => ep.id), ['a', 'b', 'b2', 'next'])
  assert.equal(needsEpisodeParts(list[1]), false)
  assert.equal(mergeEpisodeParts(list, 'b', parts), list)
  assert.equal(overview.length, 3)
})
