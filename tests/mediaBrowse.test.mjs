import test from 'node:test'
import assert from 'node:assert/strict'
import { computed, isReactive, ref } from 'vue'
import { createMediaMatcher, getTitleInitial } from '../src/utils/search.ts'
import { useMediaList } from '../src/composables/app/mediaList.ts'
import { useLazyMount } from '../src/composables/useLazyMount.ts'

test('词典按需加载后自动补全全拼、首字母和中文排序', async () => {
  const item = { title: '星际大战', actors: [{ name: '演员' }] }
  const matcher = computed(() => createMediaMatcher('xjdz'))
  const initial = computed(() => getTitleInitial(item))
  assert.equal(createMediaMatcher('演员')(item), true)
  assert.equal(createMediaMatcher('星際大戰')(item), true)
  // 先触发首次渲染，再等待本地词典模块就绪。
  matcher.value(item)
  void initial.value
  await import('pinyin-pro')
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(matcher.value(item), true)
  assert.equal(createMediaMatcher('xingjidazhan')(item), true)
  assert.equal(initial.value, 'X')
})

test('分页快照仅代理顶层，收藏仍会触发重新计算', () => {
  const rows = useMediaList()
  rows.value = [{ id: 'm', favorite: false, actors: [{ name: '演员' }] }]
  const favorites = computed(() => rows.value.filter(item => item.favorite))
  assert.equal(isReactive(rows.value[0].actors), false)
  assert.equal(favorites.value.length, 0)
  rows.value[0].favorite = true
  assert.equal(favorites.value.length, 1)
  rows.value = []
  assert.equal(favorites.value.length, 0)
})

test('低频弹窗首次开启后保持挂载用于关闭动画', () => {
  const visible = ref(false)
  const mounted = useLazyMount(() => visible.value)
  assert.equal(mounted.value, false)
  visible.value = true
  assert.equal(mounted.value, true)
  visible.value = false
  assert.equal(mounted.value, true)
})
