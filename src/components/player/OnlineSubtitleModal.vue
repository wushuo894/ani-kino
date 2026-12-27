<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { formatFileSize } from '../../utils/externalPlayer'
import { subtitleMetadata, matchLabels, searchSubtitleBatches, subtitleKey, subtitleQueries, type RankedSubtitle, type SubtitleContext } from '../../utils/subtitleSearch'
import { onKeyStroke } from '@vueuse/core'
import { NButton, NIcon, NInput, useMessage } from 'naive-ui'
import { StarOutline, DownloadOutline, CloseOutline, CloudDownloadOutline, SearchOutline } from '@vicons/ionicons5'
import { App, type OnlineSubtitleItem, type PluginSubtitleMeta } from '../../mygo'

const props = defineProps<{
  show: boolean
  context: SubtitleContext
  tmdbId?: number
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  loaded: [fileName: string]
}>()

const message = useMessage()

// 统一按本地日期显示字幕源返回的毫秒时间戳，缺失时隐藏日期。
function subtitleDate(timestamp?: number) {
  if (!timestamp) return ''
  const date = new Date(timestamp)
  if (Number.isNaN(date.getTime())) return ''
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${date.getFullYear()}-${month}-${day}`
}

const providers = ref<PluginSubtitleMeta[]>([])
const selectedProviderId = defineModel<string>('provider', { required: true }) // 空字符串表示聚合搜索全部启用源
const query = ref('')
const searching = ref(false)
const loadingId = ref('')
const results = ref<RankedSubtitle[]>([])
// 同一批结果共有的来源、格式与单集标识只展示一次，逐行突出实际差异。
const summary = computed(() => {
  const items = results.value
  const first = items[0]
  if (!first || items.length < 2) return { provider: '', format: '', scope: '' }
  const provider = items.every(it => it.providerId === first.providerId)
    ? first.providerName.replace(/（内置）$/, '') : ''
  const format = items.every(it => it.format === first.format) ? first.format?.toUpperCase() : ''
  const scope = metadata.value.every(row => row.tags.includes('单集')) ? '单集' : ''
  return { provider, format, scope }
})

// 只有真正存在的附加信息才参与排版。
const metadata = computed(() => results.value.map(item => ({
  item,
  ...subtitleMetadata(item, props.context),
})))
const rows = computed(() => metadata.value.map(({ item, tags, group }) => ({
  item,
  details: [
    ...tags.filter(tag => tag !== summary.value.scope),
    group,
    !summary.value.format && item.format?.toUpperCase(),
    !summary.value.provider && item.providerName.replace(/（内置）$/, ''),
    formatFileSize(item.fileSize || 0),
    subtitleDate(item.publishedAt),
  ].filter(Boolean),
})))
const candidates = computed(() => subtitleQueries(props.context))
const expanding = ref(false)
const searchedOnce = ref(false)
let searchSeq = 0
let searchId = ''

// 先作废本地回调，再中止后台 HTTP 请求及尚未启动的补搜任务。
function cancelSearch() {
  searchSeq++
  if (searchId) void App.cancelSubtitleSearch(searchId).catch(() => {})
  searchId = ''
  searching.value = false
  expanding.value = false
}

onBeforeUnmount(cancelSearch)

onKeyStroke('Escape', (e) => {
  if (props.show && !loadingId.value) {
    e.preventDefault()
    emit('update:show', false)
  }
})

function closeModal() {
  if (loadingId.value) return
  emit('update:show', false)
}

watch(
  [() => props.show, candidates],
  async ([vis]) => {
    // 切集或关闭时作废旧请求，避免慢响应覆盖新一集的结果。
    cancelSearch()
    const seq = searchSeq
    if (!vis) return
    query.value = candidates.value[0] || ''
    results.value = []
    searchedOnce.value = false
    try {
      const sources = (await App.listOnlineSubtitleProviders()) || []
      if (seq !== searchSeq) return
      providers.value = sources
      if (!sources.some(p => p.id === selectedProviderId.value)) selectedProviderId.value = ''
    } catch {
      if (seq !== searchSeq) return
      providers.value = []
    }
    if (seq === searchSeq && query.value) {
      void handleSearch()
    }
  },
  // 异步挂载时弹窗已经可见，首次渲染直接启动默认搜索。
  { immediate: true },
)

function selectProvider(id: string) {
  if (selectedProviderId.value === id) return
  selectedProviderId.value = id
  if (query.value.trim()) {
    void handleSearch()
  }
}

// 用户编辑时停止自动补搜。已发出的旧请求即使返回也不再覆盖列表。
function editQuery(value: string) {
  query.value = value
  cancelSearch()
}

// 单次会话覆盖首批与补搜；改词、切源、切集时按会话隔离结果。
async function handleSearch() {
  const q = query.value.trim()
  if (!q || loadingId.value) return
  cancelSearch()
  const seq = searchSeq
  const active = () => seq === searchSeq
  const ctx = props.context
  const ids = selectedProviderId.value ? [selectedProviderId.value] : providers.value.map(p => p.id)
  results.value = []
  searching.value = true
  searchedOnce.value = true
  try {
    const id = await App.beginSubtitleSearch()
    if (!active()) {
      void App.cancelSubtitleSearch(id).catch(() => {})
      return
    }
    searchId = id
    await searchSubtitleBatches(
      ctx, q, ids.length ? ids : [''],
      (provider, term) => App.searchSubtitleTerm(
        id, provider, term, ctx.season, ctx.episode, props.tmdbId || 0, ctx.mediaType || '',
      ),
      active,
      (items, more) => {
        results.value = items
        expanding.value = more
      },
    )
  } catch (err: any) {
    if (active() && !results.value.length) message.error(err?.message || '在线字幕搜索失败')
  } finally {
    if (active()) cancelSearch()
  }
}

async function handleLoad(item: OnlineSubtitleItem) {
  if (loadingId.value) return
  // 用户已选定结果，冻结列表以免下载时继续重排。
  cancelSearch()
  const key = subtitleKey(item)
  loadingId.value = key
  try {
    const fileName = await App.playerDownloadAndLoadSubtitle(item)
    emit('loaded', fileName)
    emit('update:show', false)
  } catch (err: any) {
    message.error(err?.message || '下载并挂载字幕失败')
  } finally {
    loadingId.value = ''
  }
}
</script>

<template>
  <Teleport to="body">
    <Transition name="osub-fade">
      <div v-if="show" class="osub-mask" @mousedown.self="closeModal">
        <div class="osub-card" role="dialog" aria-modal="true" aria-label="在线搜索字幕">
          <div class="osub-head">
            <div>
              <h3 class="osub-title">在线搜索字幕</h3>

            </div>
            <button type="button" class="osub-close" aria-label="关闭" :disabled="Boolean(loadingId)" @click="closeModal">
              <NIcon :size="17"><CloseOutline /></NIcon>
            </button>
          </div>

          <div class="osub-controls">
            <div v-if="providers.length > 1" class="osub-prov-row">
              <button
                type="button"
                class="osub-pill"
                :class="{ active: selectedProviderId === '' }"
                @click="selectProvider('')"
              >
                全部源
              </button>
              <button
                v-for="p in providers"
                :key="p.id"
                type="button"
                class="osub-pill"
                :class="{ active: selectedProviderId === p.id }"
                @click="selectProvider(p.id)"
              >
                {{ p.name.replace(/（内置）$/, '') }}
              </button>
            </div>

            <div class="osub-search-bar">
              <NInput
                :value="query"
                @update:value="editQuery"
                size="medium"
                placeholder="输入片名、番名或集数关键词（如 葬送的芙莉莲 S01E01）"
                @keyup.enter="handleSearch"
              />
              <NButton type="primary" size="medium" :loading="searching" @click="handleSearch">
                <template #icon><NIcon><SearchOutline /></NIcon></template>
                搜索
              </NButton>
            </div>
          </div>

          <div class="osub-body">
            <div v-if="results.length" class="osub-summary" aria-live="polite">
              <span>{{ results.length }} 条结果</span>
              <span v-if="expanding">正在补搜…</span>
              <span class="osub-common">{{ [summary.provider, summary.format, summary.scope].filter(Boolean).join(' · ') }}</span>
            </div>
            <div v-if="searching && !results.length" class="osub-empty">{{ expanding ? '正在补搜其他命名版本…' : '正在检索在线字幕…' }}</div>
            <div v-else-if="results.length === 0" class="osub-empty">
              {{ searchedOnce ? '未搜到匹配字幕，可尝试精简关键词或切换字幕源' : '输入片名后点击搜索' }}
            </div>
            <div v-else class="osub-list">
              <div
                v-for="{ item, details } in rows"
                :key="subtitleKey(item)"
                class="osub-row"
              >
                <div class="osub-row-main">
                  <div class="osub-row-title" :title="item.title">{{ item.title }}</div>
                  <div class="osub-row-meta">
                    <span class="osub-match" :class="'match-' + item.level">{{ matchLabels[item.level] }}</span>
                    <span
                      v-for="(detail, index) in details"
                      :key="index"
                      :class="{ 'osub-commentary': detail === '评论音轨' }"
                    >{{ detail }}</span>
                    <span v-if="item.downloads" title="下载次数">
                      <NIcon :size="12"><DownloadOutline /></NIcon>{{ item.downloads.toLocaleString() }}
                    </span>
                    <span v-if="item.score" title="字幕源评分">
                      <NIcon :size="12"><StarOutline /></NIcon>{{ item.score }}
                    </span>
                  </div>
                </div>
                <NButton
                  size="small"
                  secondary
                  round
                  :loading="loadingId === subtitleKey(item)"
                  :disabled="Boolean(loadingId) && loadingId !== subtitleKey(item)"
                  @click="handleLoad(item)"
                >
                  <template #icon><NIcon><CloudDownloadOutline /></NIcon></template>
                  加载
                </NButton>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.osub-mask {
  position: fixed;
  inset: 0;
  z-index: 2500;
  background: rgba(6, 10, 18, 0.62);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.osub-card {
  width: 640px;
  max-width: 94vw;
  max-height: 80vh;
  display: flex;
  flex-direction: column;
  border-radius: 18px;
  background: var(--bg-floating-popover, #131926);
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.1));
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
  overflow: hidden;
}

.osub-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 18px 20px 14px;
  border-bottom: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.osub-title {
  margin: 0;
  font-size: 15.5px;
  font-weight: 700;
  color: var(--ink-primary, #f8fafc);
}

.osub-close {
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--ink-muted, #94a3b8);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.osub-close:hover:not(:disabled) {
  background: var(--bg-nav-hover, rgba(255, 255, 255, 0.08));
  color: var(--ink-primary, #f8fafc);
}

.osub-controls {
  padding: 14px 20px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  border-bottom: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.osub-prov-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.osub-pill {
  padding: 4px 11px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.12));
  background: var(--bg-surface, rgba(255, 255, 255, 0.04));
  color: var(--ink-secondary, #cbd5e1);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.16s ease;
}

.osub-pill.active {
  background: color-mix(in srgb, var(--accent, #6366f1) 24%, transparent);
  border-color: var(--accent, #6366f1);
  color: var(--ink-primary, #ffffff);
  font-weight: 600;
}

.osub-search-bar {
  display: flex;
  gap: 8px;
}

.osub-body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 0 20px 10px;
}

.osub-empty {
  padding: 48px 16px;
  text-align: center;
  font-size: 13px;
  color: var(--ink-muted, #94a3b8);
}

.osub-summary {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 12px 0 4px;
  color: var(--ink-muted, #94a3b8);
  font-size: 12px;
}

.osub-common {
  margin-left: auto;
}

.osub-row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 13px 10px;
  margin: 0 -10px;
  border-radius: 9px;
}

.osub-row + .osub-row {
  border-top: 1px solid var(--border-subtle, rgba(148, 163, 184, 0.13));
}

.osub-row:hover,
.osub-row:focus-within {
  background: color-mix(in srgb, var(--accent, #818cf8) 7%, transparent);
}

.osub-row-main {
  min-width: 0;
  flex: 1;
}

.osub-row-title {
  color: var(--ink-primary, #f8fafc);
  font-size: 13px;
  font-weight: 550;
  line-height: 1.5;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.osub-row-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 3px 10px;
  margin-top: 5px;
  font-size: 11.5px;
  line-height: 16px;
  color: var(--ink-muted, #94a3b8);
  font-variant-numeric: tabular-nums;
}

.osub-row-meta > span {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  overflow-wrap: anywhere;
}

.osub-match {
  font-weight: 550;
}

.osub-match::before {
  content: '';
  width: 6px;
  height: 6px;
  margin-right: 2px;
  border-radius: 50%;
  background: currentColor;
}

.osub-match.match-3 {
  color: #22b784;
}

.osub-match.match-2 {
  color: var(--accent, #818cf8);
}

.osub-commentary {
  color: #d99738;
}

.osub-fade-enter-active,
.osub-fade-leave-active {
  transition: opacity 0.18s ease;
}

.osub-fade-enter-from,
.osub-fade-leave-to {
  opacity: 0;
}
</style>
