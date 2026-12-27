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

// 轻量快捷过滤开关（切换关键词或重新搜索时自动复位）
const filterHighMatch = ref(false)
const filterSimplified = ref(false)
const filterAss = ref(false)

const contextSubtitleLabel = computed(() => {
  const title = (props.context.title || '').trim()
  if (!title) return ''
  if (props.context.mediaType === 'series' && props.context.episode > 0) {
    const s = String(Math.max(0, props.context.season || 0)).padStart(2, '0')
    const epNum = Number.isInteger(props.context.episode)
      ? String(props.context.episode).padStart(2, '0')
      : String(props.context.episode)
    return `${title} · S${s}E${epNum}`
  }
  return props.context.year ? `${title} (${props.context.year})` : title
})

const LANG_TAG_RE = /简体|繁体|简繁|双语|中文|英语|日语|Chinese|English|Japanese/i

function isSimplifiedRow(tags: string[], title: string): boolean {
  if (tags.some((t) => /简/.test(t))) return true
  return /简体|簡體|简中|简日|简英|\bchs\b|\bzh-hans\b/i.test(title)
}

function isAssFormat(format?: string, title?: string): boolean {
  const fmt = (format || '').toLowerCase()
  if (fmt === 'ass' || fmt === 'ssa') return true
  return /\.(?:ass|ssa)$/i.test(title || '')
}

// 只有真正存在的附加信息才参与排版。
const metadata = computed(() =>
  results.value.map((item) => {
    const meta = subtitleMetadata(item, props.context)
    const tags = meta.tags.filter((t): t is string => Boolean(t))
    const langTag = tags.find((t) => LANG_TAG_RE.test(t)) || ''
    const extraTags = tags.filter((t) => t !== langTag)
    const fmt = (item.format || '').trim().toUpperCase()
    return {
      item,
      langTag,
      extraTags,
      group: meta.group,
      format: fmt,
      isSimplified: isSimplifiedRow(tags, item.title || ''),
      isAss: isAssFormat(item.format, item.title),
    }
  }),
)

const hasHighAndLow = computed(
  () => results.value.some((it) => it.level >= 2) && results.value.some((it) => it.level < 2),
)
const hasSimplifiedOption = computed(
  () => metadata.value.some((m) => m.isSimplified) && metadata.value.some((m) => !m.isSimplified),
)
const hasAssOption = computed(
  () => metadata.value.some((m) => m.isAss) && metadata.value.some((m) => !m.isAss),
)

// 同一批结果共有的来源只在摘要区展示一次，减少逐行重复噪音。
const commonProvider = computed(() => {
  const items = results.value
  const first = items[0]
  if (!first || items.length < 2) return ''
  return items.every((it) => it.providerId === first.providerId)
    ? first.providerName.replace(/（内置）$/, '')
    : ''
})

const rows = computed(() =>
  metadata.value
    .filter((m) => {
      if (filterHighMatch.value && m.item.level < 2) return false
      if (filterSimplified.value && !m.isSimplified) return false
      if (filterAss.value && !m.isAss) return false
      return true
    })
    .map(({ item, langTag, extraTags, group, format }) => ({
      item,
      langTag,
      format,
      formatTone:
        format === 'ASS' || format === 'SSA'
          ? 'is-ass'
          : format === 'ZIP'
            ? 'is-zip'
            : 'is-other',
      details: [
        ...extraTags,
        group,
        !commonProvider.value && item.providerName.replace(/（内置）$/, ''),
        formatFileSize(item.fileSize || 0),
        subtitleDate(item.publishedAt),
      ].filter(Boolean) as string[],
    })),
)

const hasActiveFilter = computed(() => filterHighMatch.value || filterSimplified.value || filterAss.value)

function resetFilters() {
  filterHighMatch.value = false
  filterSimplified.value = false
  filterAss.value = false
}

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
    resetFilters()
    searchedOnce.value = false
    try {
      const sources = (await App.listOnlineSubtitleProviders()) || []
      if (seq !== searchSeq) return
      providers.value = sources
      if (!sources.some((p) => p.id === selectedProviderId.value)) selectedProviderId.value = ''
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
  resetFilters()
  const seq = searchSeq
  const active = () => seq === searchSeq
  const ctx = props.context
  const ids = selectedProviderId.value ? [selectedProviderId.value] : providers.value.map((p) => p.id)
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
      ctx,
      q,
      ids.length ? ids : [''],
      (provider, term) =>
        App.searchSubtitleTerm(
          id,
          provider,
          term,
          ctx.season,
          ctx.episode,
          props.tmdbId || 0,
          ctx.mediaType || '',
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
            <div class="osub-head-main">
              <h3 class="osub-title">在线搜索字幕</h3>
              <span v-if="contextSubtitleLabel" class="osub-context-pill" :title="contextSubtitleLabel">
                {{ contextSubtitleLabel }}
              </span>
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

          <div v-if="results.length" class="osub-summary" aria-live="polite">
            <div class="osub-summary-left">
              <span>
                {{ hasActiveFilter ? `${rows.length} / ${results.length} 条` : `${results.length} 条结果` }}
              </span>
              <span v-if="expanding" class="osub-expanding">正在补搜…</span>
              <span v-else-if="commonProvider" class="osub-common-src">来源：{{ commonProvider }}</span>
            </div>
            <div v-if="hasHighAndLow || hasSimplifiedOption || hasAssOption" class="osub-quick-filters">
              <button
                v-if="hasHighAndLow"
                type="button"
                class="osub-filter-chip"
                :class="{ active: filterHighMatch }"
                @click="filterHighMatch = !filterHighMatch"
              >
                仅高匹配
              </button>
              <button
                v-if="hasSimplifiedOption"
                type="button"
                class="osub-filter-chip"
                :class="{ active: filterSimplified }"
                @click="filterSimplified = !filterSimplified"
              >
                简体
              </button>
              <button
                v-if="hasAssOption"
                type="button"
                class="osub-filter-chip"
                :class="{ active: filterAss }"
                @click="filterAss = !filterAss"
              >
                ASS
              </button>
            </div>
          </div>

          <div class="osub-body">
            <div v-if="searching && !results.length" class="osub-empty">
              {{ expanding ? '正在补搜其他命名版本…' : '正在检索在线字幕…' }}
            </div>
            <div v-else-if="results.length === 0" class="osub-empty">
              {{ searchedOnce ? '未搜到匹配字幕，可尝试精简关键词或切换字幕源' : '输入片名后点击搜索' }}
            </div>
            <div v-else-if="rows.length === 0" class="osub-empty">
              当前筛选条件下暂无结果，
              <button type="button" class="osub-inline-reset" @click="resetFilters">清空筛选</button>
            </div>
            <div v-else class="osub-list">
              <div
                v-for="{ item, langTag, format, formatTone, details } in rows"
                :key="subtitleKey(item)"
                class="osub-row"
                :class="[`is-level-${item.level}`, { 'is-loading': loadingId === subtitleKey(item) }]"
                title="双击直接加载此字幕"
                @dblclick="handleLoad(item)"
              >
                <div class="osub-row-main">
                  <div class="osub-row-title" :title="item.title">{{ item.title }}</div>
                  <div class="osub-row-badges">
                    <span class="osub-badge osub-match-badge" :class="'match-' + item.level">
                      {{ matchLabels[item.level] }}
                    </span>
                    <span v-if="format" class="osub-badge osub-fmt-badge" :class="formatTone">
                      {{ format }}
                    </span>
                    <span v-if="langTag" class="osub-badge osub-lang-badge">
                      {{ langTag }}
                    </span>
                    <span
                      v-for="(detail, index) in details"
                      :key="index"
                      class="osub-meta-text"
                      :class="{ 'osub-commentary': detail === '评论音轨' }"
                    >{{ detail }}</span>
                    <span v-if="item.downloads" class="osub-meta-text" title="下载次数">
                      <NIcon :size="11"><DownloadOutline /></NIcon>{{ item.downloads.toLocaleString() }}
                    </span>
                    <span v-if="item.score" class="osub-meta-text" title="字幕源评分">
                      <NIcon :size="11"><StarOutline /></NIcon>{{ item.score }}
                    </span>
                  </div>
                </div>
                <NButton
                  size="small"
                  :type="item.level >= 3 ? 'primary' : 'default'"
                  :secondary="item.level < 3"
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
  width: 680px;
  max-width: 94vw;
  max-height: 82vh;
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
  padding: 16px 20px 13px;
  border-bottom: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.osub-head-main {
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 10px;
}

.osub-title {
  margin: 0;
  flex-shrink: 0;
  font-size: 15.5px;
  font-weight: 700;
  color: var(--ink-primary, #f8fafc);
}

.osub-context-pill {
  min-width: 0;
  max-width: 360px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  padding: 2px 9px;
  border-radius: 999px;
  background: var(--bg-surface, rgba(255, 255, 255, 0.06));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.1));
  color: var(--ink-muted, #94a3b8);
  font-size: 11.5px;
  font-weight: 500;
}

.osub-close {
  width: 30px;
  height: 30px;
  flex-shrink: 0;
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
  padding: 12px 20px;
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
  padding: 6px 20px 14px;
}

.osub-empty {
  padding: 48px 16px;
  text-align: center;
  font-size: 13px;
  color: var(--ink-muted, #94a3b8);
}

.osub-inline-reset {
  border: none;
  background: transparent;
  padding: 0 2px;
  color: var(--accent, #818cf8);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.osub-inline-reset:hover {
  text-decoration: underline;
}

.osub-summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 20px 6px;
  color: var(--ink-muted, #94a3b8);
  font-size: 12px;
  flex-shrink: 0;
}

.osub-summary-left {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.osub-expanding {
  color: var(--accent, #818cf8);
}

.osub-common-src {
  opacity: 0.85;
}

.osub-quick-filters {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
}

.osub-filter-chip {
  height: 22px;
  padding: 0 9px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.12));
  background: var(--bg-surface, rgba(255, 255, 255, 0.04));
  color: var(--ink-secondary, #cbd5e1);
  font-size: 11px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.15s ease;
}

.osub-filter-chip:hover {
  border-color: var(--border-strong, rgba(255, 255, 255, 0.24));
  color: var(--ink-primary, #ffffff);
}

.osub-filter-chip.active {
  background: color-mix(in srgb, var(--accent, #6366f1) 24%, transparent);
  border-color: var(--accent, #6366f1);
  color: var(--ink-primary, #ffffff);
  font-weight: 600;
}

.osub-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.osub-row {
  position: relative;
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 11px 12px;
  border-radius: 11px;
  border: 1px solid var(--border-subtle, rgba(148, 163, 184, 0.12));
  background: var(--bg-surface, rgba(255, 255, 255, 0.025));
  transition: background-color 0.14s ease, border-color 0.14s ease, opacity 0.14s ease;
  user-select: none;
}

.osub-row.is-level-3 {
  border-color: rgba(34, 183, 132, 0.28);
  background: color-mix(in srgb, #22b784 6%, var(--bg-surface, rgba(255, 255, 255, 0.025)));
}

.osub-row.is-level-3::before {
  content: '';
  position: absolute;
  left: 0;
  top: 10px;
  bottom: 10px;
  width: 3px;
  border-radius: 0 3px 3px 0;
  background: #22b784;
}

.osub-row.is-level-0 {
  opacity: 0.66;
}

.osub-row:hover,
.osub-row:focus-within {
  opacity: 1;
  border-color: color-mix(in srgb, var(--accent, #818cf8) 38%, transparent);
  background: color-mix(in srgb, var(--accent, #818cf8) 8%, var(--bg-surface, rgba(255, 255, 255, 0.03)));
}

.osub-row-main {
  min-width: 0;
  flex: 1;
}

.osub-row-title {
  color: var(--ink-primary, #f8fafc);
  font-size: 13px;
  font-weight: 550;
  line-height: 1.45;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-word;
}

.osub-row-badges {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px 7px;
  margin-top: 6px;
  font-variant-numeric: tabular-nums;
}

.osub-badge {
  display: inline-flex;
  align-items: center;
  height: 18px;
  padding: 0 6px;
  border-radius: 5px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1;
  white-space: nowrap;
}

.osub-match-badge.match-3 {
  background: rgba(34, 183, 132, 0.16);
  color: #22b784;
}

.osub-match-badge.match-2 {
  background: color-mix(in srgb, var(--accent, #818cf8) 18%, transparent);
  color: var(--accent, #818cf8);
}

.osub-match-badge.match-1,
.osub-match-badge.match-0 {
  background: rgba(148, 163, 184, 0.14);
  color: var(--ink-muted, #94a3b8);
  font-weight: 500;
}

.osub-fmt-badge,
.osub-lang-badge {
  background: var(--bg-surface, rgba(255, 255, 255, 0.06));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.1));
  color: var(--ink-secondary, #cbd5e1);
  font-weight: 500;
}

.osub-fmt-badge.is-zip {
  border-color: rgba(245, 158, 11, 0.28);
  color: #e5b567;
}

.osub-meta-text {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 11.5px;
  line-height: 16px;
  color: var(--ink-muted, #94a3b8);
  overflow-wrap: anywhere;
}

.osub-commentary {
  color: #d99738;
  font-weight: 500;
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
