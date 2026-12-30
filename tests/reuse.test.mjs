import test from 'node:test'
import assert from 'node:assert/strict'
import { findEpisodeGroupVersions, getEpisodeGroupKey, getEpisodeSeasons, groupEpisodeVersions } from '../src/utils/episodes.ts'
import { applySortMove } from '../src/composables/useSortableList.ts'
import { supportsNativeTitleIndex } from '../src/utils/sourceTypes.ts'
import { arePlayerAssetsComplete } from '../src/utils/playerAssets.ts'

test('AVPlayer 和 libmpv 按各自的开播组件清单判断就绪', () => {
  const nativeAssets = { ffmpegReady: true, libassReady: true, fontReady: true }
  const avPlayer = { avPlayerAvailable: true, preferredEngine: 'avplayer', ...nativeAssets }
  // 原生内核仍需要转封装、字幕渲染和字体组件。
  assert.equal(arePlayerAssetsComplete(avPlayer), true)
  assert.equal(arePlayerAssetsComplete({ ...avPlayer, ffmpegReady: false }), false)
  const mpv = { ...avPlayer, preferredEngine: 'libmpv' }
  assert.equal(arePlayerAssetsComplete(mpv), false)
  assert.equal(arePlayerAssetsComplete({ ...mpv, libmpvReady: true, shadersReady: true }), true)
})

test('分集分组保留首个版本和输入顺序，两种特别篇排序均可使用', () => {
  const special = { id: 'special', season: 0, episode: 1 }
  const main = { id: 'main', season: 1, seasonTitle: '第一季', episode: 1 }
  const alternative = { ...main, id: 'alt', seasonTitle: '不同版本的季名' }
  const groups = groupEpisodeVersions([special, main, alternative])
  assert.deepEqual(groups.map(group => group.primary), [special, main])
  assert.deepEqual(groups[1].versions, [main, alternative])
  const primary = groups.map(group => group.primary)
  assert.deepEqual(getEpisodeSeasons(primary).map(season => season.season), [0, 1])
  assert.deepEqual(getEpisodeSeasons(primary, true), [
    { season: 1, title: '第一季', count: 1 },
    { season: 0, title: '特别篇', count: 1 },
  ])
})

test('同集多版本按统一分组键查找，并与多集单文件隔离', () => {
  const main = { id: 'ep13', season: 1, episode: 13, episodeEnd: 0, versionLabel: '1080p' }
  const ncVer = { id: 'ep13::ms2', season: 1, episode: 13, episodeEnd: 0, versionLabel: 'NC.ver' }
  const singleEp1 = { id: 'ep1', season: 1, episode: 1, episodeEnd: 0, versionLabel: '单集' }
  const mergedEp1To2 = { id: 'ep1-2', season: 1, episode: 1, episodeEnd: 2, versionLabel: '合并集 A' }
  const mergedEp1To2Alt = { id: 'ep1-2-alt', season: 1, episode: 1, episodeEnd: 2, versionLabel: '合并集 B' }

  const groups = groupEpisodeVersions([main, ncVer, singleEp1, mergedEp1To2, mergedEp1To2Alt])
  assert.equal(groups.length, 3)
  assert.equal(getEpisodeGroupKey(main), '1:13:0')
  assert.equal(getEpisodeGroupKey(mergedEp1To2), '1:1:2')

  // 普通单集多版本都能查出全部版本（如 Jellyfin 同集两个 MediaSources）
  assert.deepEqual(findEpisodeGroupVersions(groups, main), [main, ncVer])
  assert.deepEqual(findEpisodeGroupVersions(groups, ncVer), [main, ncVer])

  // 多集单文件与普通单集各自隔离，不误合并
  assert.deepEqual(findEpisodeGroupVersions(groups, singleEp1), [singleEp1])
  assert.deepEqual(findEpisodeGroupVersions(groups, mergedEp1To2), [mergedEp1To2, mergedEp1To2Alt])
  assert.deepEqual(findEpisodeGroupVersions(groups, null), [])
})

test('Emby 与 Jellyfin 均启用服务端标题首字母索引', () => {
  assert.equal(supportsNativeTitleIndex('emby'), true)
  assert.equal(supportsNativeTitleIndex('jellyfin'), true)
  assert.equal(supportsNativeTitleIndex('local'), false)
  assert.equal(supportsNativeTitleIndex('plex'), false)
  assert.equal(supportsNativeTitleIndex(''), false)
})

test('筛选媒体库后的拖拽仍保留全部条目', () => {
  const initial = ['A', 'hidden', 'B', 'C']
  const keyOf = value => value
  assert.deepEqual(applySortMove(initial, keyOf, { movedKey: 'A', targetKey: 'B', after: true }), ['hidden', 'B', 'A', 'C'])
  assert.deepEqual(applySortMove(initial, keyOf, { movedKey: 'C', targetKey: 'A', after: false }), ['C', 'A', 'hidden', 'B'])
  assert.equal(applySortMove(initial, keyOf, { movedKey: 'A', targetKey: 'missing', after: true }), null)
  assert.deepEqual(initial, ['A', 'hidden', 'B', 'C'])
})
