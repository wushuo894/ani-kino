import test from 'node:test'
import assert from 'node:assert/strict'
import { searchSubtitleBatches, rankSubtitles, subtitleQueries, subtitleMetadata } from '../src/utils/subtitleSearch.ts'

const series = { title: '葬送的芙莉莲', originalTitle: '葬送のフリーレン', mediaType: 'series', season: 1, episode: 7 }

// 用不同字幕源的返回结构覆盖时间、名称、重复项和跨源顺序。
function rank(ctx, titles, query = subtitleQueries(ctx)[0]) {
  const items = titles.map((title, i) => ({ title, providerId: 'test', id: String(i), publishedAt: i }))
  return rankSubtitles(items, query, ctx)
}

test('默认词保留原始片名，补搜仅取视频文件名', () => {
  const ctx = { ...series, title: '标题 · 副标题', fileName: '/nas/私人目录/[组] 标题 - 07.mkv' }
  assert.deepEqual(subtitleQueries(ctx), [
    '标题 · 副标题 07', '标题 · 副标题 S01E07', '葬送のフリーレン 07', '[组] 标题 - 07', '标题 · 副标题',
  ])
  assert.equal(subtitleQueries({ ...series, title: '咒术回战 第二季', season: 2 })[0], '咒术回战 第二季 07')
  assert.equal(subtitleQueries({ ...series, originalTitle: 'Breaking Bad', title: '绝命毒师', season: 2 })[0], '绝命毒师 S02E07')
  assert.equal(subtitleQueries({ ...series, season: 0, episode: 1 })[0], '葬送的芙莉莲 SP01')
  assert.equal(subtitleQueries({ ...series, episode: 7.5 })[0], '葬送的芙莉莲 07.5')
})

test('集数识别、编码排除和错集降级', () => {
  for (const ep of ['S01E07', 'E07.1080p', 'EP07', '[07]', '[7]', '- 07', '第07集', '第7话', '第七話']) {
    assert.ok(rank(series, [series.title + ' ' + ep])[0].level >= 2, ep)
  }
  assert.equal(rank(series, ['葬送のフリーレン 第07話'])[0].level, 2)
  assert.equal(rank(series, ['葬送的芙莉莲 2024 1080p x264 10bit'])[0].level, 1)
  assert.equal(rank({ ...series, title: '86' }, ['86 - 07.ass'])[0].level, 2)
  for (const wrong of ['S02E07', '第八集', '[08]', 'SP07']) {
    assert.equal(rank(series, [series.title + ' ' + wrong])[0].level, 0)
  }
})

test('同名电影按年份区分，同级最新优先，跨轮相同链接只保留一条', () => {
  const movie = { title: '沙丘', year: 2021, mediaType: 'movie', season: 1, episode: 1 }
  assert.equal(subtitleQueries(movie)[0], '沙丘 2021')
  const rows = rank(movie, ['沙丘 2021 A', '沙丘 2021 B', '沙丘 1984'])
  assert.deepEqual(rows.map(r => r.id), ['1', '0', '2'])
  const duplicates = rows.map(r => ({ ...r, downloadUrl: 'https://example.org/a.srt' }))
  assert.equal(rankSubtitles(duplicates, '沙丘', movie).length, 1)
})

test('字幕组、语言、发行版本、分辨率和单集标签', () => {
  const title = '[喵萌奶茶屋] 葬送的芙莉莲 [07][BDRip][1080P].chs_jpn.ass'
  assert.deepEqual(subtitleMetadata({ title }, series), {
    group: '喵萌奶茶屋', tags: ['简日双语', 'BDRip', '1080p', '单集'],
  })
})

test('区分合集与全集，不能把压缩包或分辨率当作集数和组名', () => {
  assert.deepEqual(subtitleMetadata({ title: '[1080P] 葬送的芙莉莲.zip' }, series), {
    group: '', tags: ['1080p'],
  })
  assert.deepEqual(subtitleMetadata({ title: '葬送的芙莉莲 01-28 WEB-DL.zip' }, series).tags, ['WEB-DL', '合集'])
  assert.deepEqual(subtitleMetadata({ title: '葬送的芙莉莲 全集.zip' }, series).tags, ['全集'])
  assert.deepEqual(subtitleMetadata({ title: '字幕.ass' }, series), { group: '', tags: [] })
})

// 同季同集的评论音轨不能挤占普通字幕的精准匹配名额。
test('物语系列正片优先，手动搜索评论音轨时恢复正常排名', () => {
  const ctx = { title: '物语系列', mediaType: 'series', season: 4, episode: 3 }
  const names = [
    '物语系列 第四季 猫物语(白) 03.tc.ass',
    '物语系列.S04E03.chs(评论音轨).ass',
    '物语系列.S04E03.Chinese Simplified (subfonts).default.ass',
    'Nekomonogatari.Shiro.03.CASO.ass',
  ]
  const rows = rank(ctx, names)
  assert.deepEqual(rows.map(row => row.level), [3, 3, 1, 0])
  assert.deepEqual(subtitleMetadata(rows[2], ctx).tags, ['简体', '评论音轨', '单集'])
  assert.deepEqual(subtitleMetadata({ title: names[0] }, ctx).tags, ['繁体', '单集'])
  assert.equal(rank(ctx, names, '评论音轨')[0].title, names[1])
  assert.equal(rank(ctx, names, 'Nekomonogatari Shiro')[2].title, names[3])
})

// 控制每个请求的完成顺序，验证先返回先展示，命中足够时不补搜。
test('首批同时发出三个词，乱序返回时立即展示并跳过第二批', async () => {
  const calls = []
  const displays = []
  const run = searchSubtitleBatches(series, subtitleQueries(series)[0], ['one'],
    (_, term) => new Promise(resolve => calls.push({ term, resolve })),
    () => true, rows => displays.push(rows.length))
  assert.equal(calls.length, 3)
  // 使用不同发布名称模拟独立候选，重复候选仍应跨批合并。
  const result = id => ({ id, providerId: 'one', title: `葬送的芙莉莲 S01E07 ${id}` })
  calls[2].resolve([result('c')])
  await Promise.resolve()
  assert.deepEqual(displays, [1])
  calls[0].resolve([result('a'), result('c')])
  calls[1].resolve([result('b')])
  await run
  // 同时到达的后两批合并展示，首个结果依然立即可见。
  assert.deepEqual(displays, [1, 3])
  assert.equal(calls.length, 3)
})

// 统计跨源峰值，模拟单个来源报错和用户中途切换关键词。
test('跨源限流、补搜容错、手动词与取消', async () => {
  const ctx = { ...series, fileName: 'video.mkv' }
  const calls = []
  let active = true
  let inFlight = 0
  let peak = 0
  const search = async (provider, term) => {
    calls.push(term)
    peak = Math.max(peak, ++inFlight)
    await Promise.resolve()
    inFlight--
    if (provider === 'bad') throw new Error('unavailable')
    return [{ title: '普通候选', providerId: provider, id: term }]
  }
  const sources = ['one', 'bad']
  const q = subtitleQueries(ctx)[0]
  await searchSubtitleBatches(ctx, q, sources, search, () => active, () => {})
  assert.equal(peak, 3)
  assert.equal(calls.length, 10)
  assert.deepEqual(calls.slice(6), ['video', 'video', series.title, series.title])
  calls.length = 0
  await searchSubtitleBatches(ctx, '自定义', sources, search, () => active, () => {})
  assert.deepEqual(calls, ['自定义', '自定义'])
  calls.length = 0
  const pending = searchSubtitleBatches(ctx, q, sources, search, () => active, () => assert.fail('取消后不应更新列表'))
  active = false
  await pending
  assert.equal(calls.length, 3)
})
