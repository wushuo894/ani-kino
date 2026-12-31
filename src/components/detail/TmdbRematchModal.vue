<script setup lang="ts">
import { imageURL } from '../../utils/imageURL'
import { computed, ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NIcon, useMessage } from 'naive-ui'
import {
  CheckmarkOutline,
  ChevronForwardOutline,
  CloseOutline,
  FilmOutline,
  SearchOutline,
} from '@vicons/ionicons5'
import EpisodeGroupInput from './EpisodeGroupInput.vue'
import { isComposingKey } from '../../utils/keyboard'
import {
  App,
  type MediaItem,
  type PlayDetail,
  type PluginScraperMeta,
  type TMDBEpisodeGroup,
  type TMDBSearchResult,
} from '../../mygo'

const props = defineProps<{
  show: boolean
  sourceId: string
  itemId: string
  item: MediaItem | null
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  applied: [updated: PlayDetail]
  'remote-applied': []
}>()

const message = useMessage()

const isRemoteServer = computed(() => {
  const t = props.item?.sourceType
  return t === 'emby' || t === 'jellyfin' || t === 'plex'
})

const scraperProviders = ref<PluginScraperMeta[]>([])
const selectedProviderId = ref('tmdb')

const activeProvider = computed(
  () => scraperProviders.value.find((p) => p.id === selectedProviderId.value) ?? null,
)
const isTMDBProvider = computed(() => isRemoteServer.value || selectedProviderId.value === 'tmdb')
const activeProviderLabel = computed(() => {
  if (isRemoteServer.value) return 'TMDB'
  return activeProvider.value?.name?.replace(/（内置）$/, '') || 'TMDB'
})

const identifyQuery = ref('')
const identifyYear = ref('')
const identifyType = ref<'movie' | 'series'>('series')
const identifyWriteNFO = ref(false)
const identifySearching = ref(false)
const identifyApplying = ref(false)
const identifyResults = ref<TMDBSearchResult[]>([])
const pickedCandidate = ref<TMDBSearchResult | null>(null)
const episodeGroupsLoading = ref(false)
const episodeGroupOptions = ref<TMDBEpisodeGroup[]>([])
const selectedEpisodeGroupId = ref('')

watch(
  () => props.show,
  async (vis) => {
    if (!vis || !props.item) return
    identifyWriteNFO.value = false
    identifyQuery.value = props.item.title || ''
    identifyYear.value = props.item.year ? String(props.item.year) : ''
    identifyType.value = props.item.mediaType === 'movie' ? 'movie' : 'series'
    identifyResults.value = []
    pickedCandidate.value = null
    episodeGroupOptions.value = []
    selectedEpisodeGroupId.value = ''
    if (!isRemoteServer.value) {
      try {
        const list = (await App.listScraperProvidersForSource(props.sourceId)) || []
        scraperProviders.value = list
        const ready = list.find((p) => p.configured) || list[0]
        selectedProviderId.value = ready?.id || 'tmdb'
      } catch {
        scraperProviders.value = []
        selectedProviderId.value = 'tmdb'
      }
    } else {
      selectedProviderId.value = 'tmdb'
    }
    void handleSearchIdentify()
  },
  // 异步组件首次挂载时弹窗已经打开。
  { immediate: true },
)

function selectProvider(id: string) {
  if (selectedProviderId.value === id) return
  selectedProviderId.value = id
  identifyResults.value = []
  pickedCandidate.value = null
  episodeGroupOptions.value = []
  selectedEpisodeGroupId.value = ''
  if (identifyQuery.value.trim()) {
    void handleSearchIdentify()
  }
}

function closeModal() {
  if (identifyApplying.value) return
  emit('update:show', false)
}

async function handleSearchIdentify() {
  const q = identifyQuery.value.trim()
  if (!q) return
  pickedCandidate.value = null
  episodeGroupOptions.value = []
  selectedEpisodeGroupId.value = ''
  // 若用户直接输入纯数字，按当前刮削源 ID 直接应用（TMDB 剧集先检查剧集组）
  if (/^\d{2,9}$/.test(q)) {
    const id = Number(q)
    await handlePickCandidate({
      providerId: selectedProviderId.value,
      externalId: q,
      tmdbId: isTMDBProvider.value ? id : 0,
      mediaType: identifyType.value,
      title: `${activeProviderLabel.value} #${q}`,
      originalTitle: '',
      year: 0,
      premiered: '',
      overview: '',
      rating: 0,
      posterUrl: '',
    })
    return
  }
  identifySearching.value = true
  try {
    const yr = parseInt(identifyYear.value.trim(), 10) || 0
    identifyResults.value = isRemoteServer.value
      ? await App.searchRemoteMatchCandidates(props.sourceId, q, identifyType.value, yr)
      : await App.searchScraperCandidates(selectedProviderId.value, q, identifyType.value, yr)
    if (identifyResults.value.length === 0) {
      message.warning(`未在 ${activeProviderLabel.value} 搜到匹配条目，可尝试去掉年份、切换电影/剧集类型或直接输入 ID`)
    }
  } catch (err: any) {
    message.error(err?.message || `${activeProviderLabel.value} 搜索失败`)
  } finally {
    identifySearching.value = false
  }
}

async function handlePickCandidate(cand: TMDBSearchResult) {
  if (identifyApplying.value) return
  // 服务端更改匹配直接提交 TMDB ID 触发服务端重刮（Emby 神医助手剧集组由独立入口维护）
  if (isRemoteServer.value) {
    await handleApplyRemoteRematch(cand)
    return
  }
  const provId = cand.providerId || selectedProviderId.value || 'tmdb'
  const extId = cand.externalId || (cand.tmdbId ? String(cand.tmdbId) : '')
  if (provId === 'tmdb' && cand.mediaType === 'series' && cand.tmdbId > 0) {
    // 即使没有官方候选组也提供自定义 JSON 入口，避免查询失败时静默改回默认分季。
    pickedCandidate.value = cand
    selectedEpisodeGroupId.value = cand.tmdbId === props.item?.tmdbId ? props.item?.episodeGroupId || '' : ''
    episodeGroupOptions.value = []
    episodeGroupsLoading.value = true
    try {
      episodeGroupOptions.value = (await App.listTMDBEpisodeGroups(cand.tmdbId)) || []
    } catch {
      message.warning('TMDB 列表暂时不可用，仍可选择默认播出季或使用 JSON')
    } finally {
      episodeGroupsLoading.value = false
    }
    return
  }
  await handleApplyIdentify(provId, extId, cand.mediaType, '')
}

async function handleApplyRemoteRematch(cand: TMDBSearchResult) {
  if (!props.item || identifyApplying.value) return
  identifyApplying.value = true
  try {
    await App.rematchRemoteItem(
      props.sourceId,
      props.itemId,
      cand.mediaType,
      cand.tmdbId,
      cand.title,
      cand.year || 0,
    )
    emit('update:show', false)
    message.success(`已向服务端提交 TMDB #${cand.tmdbId} 匹配并触发重刮，稍后自动更新`)
    emit('remote-applied')
  } catch (err: any) {
    message.error(err?.message || '更改服务端匹配失败')
  } finally {
    identifyApplying.value = false
  }
}

async function handleApplyIdentify(providerId: string, externalId: string, mediaType: string, episodeGroupId = '') {
  if (!props.item || identifyApplying.value) return
  identifyApplying.value = true
  try {
    const updated = await App.manualScrapeLocalItemWithProvider(
      props.sourceId,
      props.itemId,
      providerId,
      externalId,
      mediaType,
      episodeGroupId,
      identifyWriteNFO.value,
    )
    emit('update:show', false)
    message.success(
      episodeGroupId ? '已按所选剧集组更新元数据并锁定' : '已更新元数据并自动锁定（后续扫描不会覆盖）',
    )
    if (updated) {
      emit('applied', updated)
    }
  } catch (err: any) {
    message.error(err?.message || '重新识别失败')
  } finally {
    identifyApplying.value = false
  }
}

useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if (!props.show || e.defaultPrevented || isComposingKey(e)) return
  if (e.key === 'Escape') {
    e.preventDefault()
    closeModal()
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="identify-modal-fade" :duration="180">
      <div v-if="show" class="identify-modal-layer">
        <div class="identify-modal-mask" @mousedown="closeModal" />
        <div class="identify-modal-card" role="dialog" aria-modal="true" aria-label="手动重新识别（TMDB）">
          <div class="identify-modal-head">
            <div class="identify-head-left">
              <div class="identify-head-icon">
                <NIcon :size="19"><SearchOutline /></NIcon>
              </div>
              <div class="identify-head-copy">
                <h3 class="identify-modal-title">
                  {{ isRemoteServer ? '更改服务端匹配（TMDB）' : `手动重新识别（${activeProviderLabel}）` }}
                </h3>
                <p class="identify-modal-sub">
                  {{
                    isRemoteServer
                      ? '支持输入片名搜索，或直接输入纯数字 TMDB ID；应用后将触发服务端重新刮削'
                      : '支持切换刮削源按片名搜索，或直接输入条目 ID 精准匹配；识别后自动锁定元数据'
                  }}
                </p>
              </div>
            </div>
            <button
              type="button"
              class="identify-close-btn"
              :disabled="identifyApplying"
              aria-label="关闭"
              @click="closeModal"
            >
              <NIcon :size="16"><CloseOutline /></NIcon>
            </button>
          </div>

          <div v-if="!isRemoteServer && scraperProviders.length > 1" class="identify-provider-row">
            <span class="identify-provider-label">刮削源</span>
            <div class="identify-provider-pills">
              <button
                v-for="prov in scraperProviders"
                :key="prov.id"
                type="button"
                class="identify-provider-pill"
                :class="{ active: selectedProviderId === prov.id, unconfigured: !prov.configured }"
                :disabled="!prov.configured"
                :title="prov.configured ? prov.name : `${prov.name}（未配置 API Key）`"
                @click="selectProvider(prov.id)"
              >
                {{ prov.name.replace(/（内置）$/, '') }}
              </button>
            </div>
          </div>

          <div class="identify-search-bar">
            <div class="identify-type-seg">
              <button
                type="button"
                class="identify-seg-btn"
                :class="{ active: identifyType === 'series' }"
                @click="identifyType = 'series'"
              >
                剧集
              </button>
              <button
                type="button"
                class="identify-seg-btn"
                :class="{ active: identifyType === 'movie' }"
                @click="identifyType = 'movie'"
              >
                电影
              </button>
            </div>
            <input
              v-model="identifyQuery"
              type="text"
              class="identify-input"
              placeholder="输入片名或 TMDB ID（如 19995）"
              @keyup.enter="handleSearchIdentify"
            />
            <input
              v-model="identifyYear"
              type="text"
              class="identify-input year"
              placeholder="年份"
              @keyup.enter="handleSearchIdentify"
            />
            <button
              type="button"
              class="identify-submit-btn"
              :disabled="identifySearching || identifyApplying"
              @click="handleSearchIdentify"
            >
              {{ identifySearching ? '搜索中...' : /^\d{2,9}$/.test(identifyQuery.trim()) ? '按 ID 应用' : '搜索' }}
            </button>
          </div>

          <label v-if="item?.sourceType === 'local'" class="identify-nfo-opt">
            <input v-model="identifyWriteNFO" type="checkbox" />
            <span>同时在本地作品目录写入 movie.nfo / tvshow.nfo</span>
          </label>

          <div v-if="pickedCandidate && !episodeGroupsLoading" class="identify-group-step">
            <div class="identify-group-banner">
              <div>
                <div class="identify-group-title">已选择：{{ pickedCandidate.title }}（TMDB {{ pickedCandidate.tmdbId }}）</div>
                <div class="identify-group-sub">选择与本地分季一致的顺序，也可粘贴 GitHub 上的剧集组 JSON 链接</div>
              </div>
              <button
                type="button"
                class="identify-back-link"
                @click="pickedCandidate = null; episodeGroupOptions = []"
              >
                返回重选
              </button>
            </div>

            <EpisodeGroupInput v-model="selectedEpisodeGroupId" allow-json :disabled="identifyApplying" />
            <div class="identify-results">
              <button
                type="button"
                class="identify-item"
                :class="{ selected: selectedEpisodeGroupId === '' }"
                @click="selectedEpisodeGroupId = ''"
              >
                <div class="identify-meta">
                  <div class="identify-item-title">
                    <span>默认播出季（Aired Order）</span>
                    <span class="identify-id-tag">默认</span>
                  </div>
                  <div class="identify-overview">按 TMDB 默认 TV 首播季号与集号匹配</div>
                </div>
                <span class="identify-radio" :class="{ checked: selectedEpisodeGroupId === '' }">
                  <NIcon v-if="selectedEpisodeGroupId === ''" :size="12"><CheckmarkOutline /></NIcon>
                </span>
              </button>

              <button
                v-for="grp in episodeGroupOptions"
                :key="grp.id"
                type="button"
                class="identify-item"
                :class="{ selected: selectedEpisodeGroupId === grp.id }"
                @click="selectedEpisodeGroupId = grp.id"
              >
                <div class="identify-meta">
                  <div class="identify-item-title">
                    <span>{{ grp.name }}</span>
                    <span class="identify-year-tag">{{ grp.typeLabel }}</span>
                    <span class="identify-id-tag">{{ grp.groupCount }} 组 · {{ grp.episodeCount }} 集</span>
                  </div>
                  <div class="identify-overview">{{ grp.description || '按该剧集组分季与组内顺序回填单集元数据' }}</div>
                </div>
                <span class="identify-radio" :class="{ checked: selectedEpisodeGroupId === grp.id }">
                  <NIcon v-if="selectedEpisodeGroupId === grp.id" :size="12"><CheckmarkOutline /></NIcon>
                </span>
              </button>
            </div>

            <div class="identify-group-actions">
              <button
                type="button"
                class="identify-submit-btn"
                :disabled="identifyApplying"
                @click="handleApplyIdentify('tmdb', String(pickedCandidate.tmdbId), pickedCandidate.mediaType, selectedEpisodeGroupId)"
              >
                {{ identifyApplying ? '正在应用...' : '确认应用' }}
              </button>
            </div>
          </div>

          <div v-else class="identify-results">
            <div v-if="identifySearching || episodeGroupsLoading" class="identify-empty">
              {{ episodeGroupsLoading ? '正在检查可用剧集组...' : `正在查询 ${activeProviderLabel}...` }}
            </div>
            <div v-else-if="identifyResults.length === 0" class="identify-empty">
              暂无候选结果，请输入片名或条目 ID 后点击搜索
            </div>
            <button
              v-for="cand in identifyResults"
              :key="(cand.providerId || selectedProviderId) + ':' + (cand.externalId || cand.tmdbId)"
              type="button"
              class="identify-item"
              :disabled="identifyApplying"
              @click="handlePickCandidate(cand)"
            >
              <img v-if="cand.posterUrl" :src="imageURL(cand.posterUrl)" :alt="cand.title" class="identify-poster" />
              <div v-else class="identify-poster placeholder">
                <NIcon :size="20"><FilmOutline /></NIcon>
              </div>
              <div class="identify-meta">
                <div class="identify-item-title">
                  <span>{{ cand.title }}</span>
                  <span v-if="cand.year" class="identify-year-tag">{{ cand.year }}</span>
                  <span class="identify-id-tag">{{ activeProviderLabel }} {{ cand.externalId || cand.tmdbId }}</span>
                </div>
                <div v-if="cand.originalTitle && cand.originalTitle !== cand.title" class="identify-orig">
                  {{ cand.originalTitle }}
                </div>
                <div class="identify-overview">{{ cand.overview || '暂无简介' }}</div>
              </div>
              <NIcon :size="15" class="identify-item-arrow"><ChevronForwardOutline /></NIcon>
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.identify-modal-layer {
  position: fixed;
  inset: 0;
  z-index: 2600;
  display: flex;
  align-items: center;
  justify-content: center;
}

.identify-modal-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .identify-modal-mask {
  background: rgba(6, 10, 18, 0.56);
}

.identify-modal-card {
  position: relative;
  z-index: 1;
  width: min(640px, calc(100vw - 36px));
  max-height: min(78vh, 660px);
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 20px 22px;
  border-radius: 20px;
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  box-shadow: 0 24px 60px rgba(15, 23, 42, 0.16);
  color: var(--ink-primary);
}

:root[data-appearance="dark"] .identify-modal-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.5);
}

.identify-modal-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.identify-head-left {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  min-width: 0;
}

.identify-head-icon {
  width: 40px;
  height: 40px;
  border-radius: 12px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--accent, #6366f1);
  background: radial-gradient(circle at 30% 30%, var(--accent-soft, rgba(99, 102, 241, 0.24)), rgba(99, 102, 241, 0.06));
  border: 1px solid color-mix(in srgb, var(--accent, #6366f1) 24%, transparent);
}

.identify-head-copy {
  min-width: 0;
}

.identify-modal-title {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
  line-height: 1.3;
}

.identify-modal-sub {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
  line-height: 1.45;
}

.identify-close-btn {
  width: 28px;
  height: 28px;
  flex-shrink: 0;
  border: none;
  border-radius: 8px;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.identify-close-btn:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.identify-search-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.identify-type-seg {
  display: inline-flex;
  padding: 3px;
  border-radius: 9px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.identify-seg-btn {
  height: 28px;
  padding: 0 11px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12.5px;
  cursor: pointer;
}

.identify-seg-btn.active {
  background: var(--accent);
  color: #ffffff;
  font-weight: 600;
}

.identify-input {
  flex: 1;
  min-width: 160px;
  height: 34px;
  padding: 0 11px;
  border-radius: 9px;
  border: 1px solid var(--border-strong);
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  font-size: 13px;
  outline: none;
}

.identify-input:focus {
  border-color: var(--accent);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--accent, #6366f1) 18%, transparent);
}

.identify-input.year {
  flex: 0 0 74px;
  min-width: 74px;
}

.identify-submit-btn {
  height: 34px;
  padding: 0 15px;
  border: none;
  border-radius: 10px;
  background: var(--accent);
  color: #ffffff;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  box-shadow: 0 6px 16px rgba(99, 102, 241, 0.24);
  transition: filter 0.15s ease, opacity 0.15s ease;
}

.identify-submit-btn:hover:not(:disabled) {
  filter: brightness(1.06);
}

.identify-submit-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.identify-nfo-opt {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12px;
  color: var(--ink-muted);
  cursor: pointer;
}

.identify-results {
  display: block;
  flex: 1;
  min-height: 160px;
  max-height: 380px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.identify-empty {
  padding: 36px 12px;
  text-align: center;
  font-size: 13px;
  color: var(--ink-muted);
}

.identify-item {
  width: 100%;
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid var(--border-subtle);
  border-radius: 13px;
  background: color-mix(in srgb, var(--bg-nav-hover) 62%, transparent);
  color: var(--ink-primary);
  text-align: left;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease;
}

.identify-item + .identify-item {
  margin-top: 8px;
}

.identify-item:hover:not(:disabled) {
  border-color: color-mix(in srgb, var(--accent, #6366f1) 46%, transparent);
  background: var(--bg-nav-hover);
}

.identify-item-arrow {
  flex-shrink: 0;
  color: var(--ink-muted);
  opacity: 0.6;
  transition: transform 0.16s ease, color 0.16s ease, opacity 0.16s ease;
}

.identify-item:hover:not(:disabled) .identify-item-arrow {
  color: var(--accent, #6366f1);
  opacity: 1;
  transform: translateX(2px);
}

.identify-radio {
  width: 18px;
  height: 18px;
  border-radius: 50%;
  flex-shrink: 0;
  border: 1.5px solid var(--border-strong);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  transition: background-color 0.16s ease, border-color 0.16s ease;
}

.identify-radio.checked {
  background: var(--accent, #6366f1);
  border-color: var(--accent, #6366f1);
}

.identify-provider-row {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 12px;
}

.identify-provider-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-muted);
  flex-shrink: 0;
}

.identify-provider-pills {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.identify-provider-pill {
  padding: 4px 11px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.16s ease;
}

.identify-provider-pill:hover:not(:disabled) {
  border-color: var(--border-strong);
  color: var(--ink-primary);
}

.identify-provider-pill.active {
  background: var(--accent-soft);
  border-color: var(--accent);
  color: var(--accent);
  font-weight: 600;
}

.identify-provider-pill.unconfigured {
  opacity: 0.45;
  cursor: not-allowed;
}

.identify-item.selected {
  background: var(--accent-soft);
  border-color: var(--accent);
}

.identify-poster {
  width: 54px;
  height: 80px;
  border-radius: 7px;
  object-fit: cover;
  flex-shrink: 0;
  background: var(--bg-nav-hover);
}

.identify-poster.placeholder {
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 11px;
  color: var(--ink-muted);
}

.identify-meta {
  flex: 1;
  min-width: 0;
}

.identify-item-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 14px;
  font-weight: 600;
  color: var(--ink-primary);
}

.identify-year-tag,
.identify-id-tag {
  font-size: 11px;
  font-weight: 500;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  color: var(--ink-secondary);
}

.identify-orig {
  margin-top: 2px;
  font-size: 12px;
  color: var(--ink-muted);
}

.identify-overview {
  margin-top: 5px;
  font-size: 12px;
  line-height: 1.45;
  color: var(--ink-secondary);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.identify-group-step {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.identify-group-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.identify-group-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
}

.identify-group-sub {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-muted);
}

.identify-back-link {
  border: none;
  background: transparent;
  color: var(--accent);
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  flex-shrink: 0;
}

.identify-group-actions {
  display: flex;
  justify-content: flex-end;
}

.identify-modal-fade-enter-active .identify-modal-mask,
.identify-modal-fade-leave-active .identify-modal-mask {
  transition: opacity 0.18s ease;
}

.identify-modal-fade-enter-active .identify-modal-card,
.identify-modal-fade-leave-active .identify-modal-card {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.identify-modal-fade-enter-from .identify-modal-mask,
.identify-modal-fade-leave-to .identify-modal-mask {
  opacity: 0;
}

.identify-modal-fade-enter-from .identify-modal-card,
.identify-modal-fade-leave-to .identify-modal-card {
  opacity: 0;
  transform: scale(0.96) translateY(6px);
}
</style>
