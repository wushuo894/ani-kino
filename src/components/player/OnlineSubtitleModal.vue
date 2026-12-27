<script setup lang="ts">
import { ref, watch } from 'vue'
import { onKeyStroke } from '@vueuse/core'
import { NButton, NIcon, NInput, useMessage } from 'naive-ui'
import { CloseOutline, CloudDownloadOutline, SearchOutline } from '@vicons/ionicons5'
import { App, type OnlineSubtitleItem, type PluginSubtitleMeta } from '../../mygo'

const props = defineProps<{
  show: boolean
  defaultQuery: string
  season?: number
  episode?: number
  tmdbId?: number
  mediaType?: string
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  loaded: [fileName: string]
}>()

const message = useMessage()

const providers = ref<PluginSubtitleMeta[]>([])
const selectedProviderId = ref('') // 空字符串表示聚合搜索全部启用源
const query = ref('')
const searching = ref(false)
const loadingId = ref('')
const results = ref<OnlineSubtitleItem[]>([])
const searchedOnce = ref(false)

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
  () => props.show,
  async (vis) => {
    if (!vis) return
    query.value = (props.defaultQuery || '').trim()
    results.value = []
    searchedOnce.value = false
    try {
      providers.value = (await App.listOnlineSubtitleProviders()) || []
    } catch {
      providers.value = []
    }
    if (query.value) {
      void handleSearch()
    }
  },
)

function selectProvider(id: string) {
  if (selectedProviderId.value === id) return
  selectedProviderId.value = id
  if (query.value.trim()) {
    void handleSearch()
  }
}

async function handleSearch() {
  const q = query.value.trim()
  if (!q || searching.value) return
  searching.value = true
  searchedOnce.value = true
  try {
    results.value =
      (await App.searchOnlineSubtitles(
        selectedProviderId.value,
        q,
        props.season || 0,
        props.episode || 0,
        props.tmdbId || 0,
        props.mediaType || '',
      )) || []
  } catch (err: any) {
    results.value = []
    message.error(err?.message || '在线字幕搜索失败')
  } finally {
    searching.value = false
  }
}

async function handleLoad(item: OnlineSubtitleItem) {
  if (loadingId.value) return
  const key = `${item.providerId}:${item.id}`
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
              <p class="osub-sub">支持内置迅雷字幕与已安装的字幕插件，下载后自动解压并热挂载</p>
            </div>
            <button type="button" class="osub-close" :disabled="Boolean(loadingId)" @click="closeModal">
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
                v-model:value="query"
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
            <div v-if="searching" class="osub-empty">正在检索在线字幕...</div>
            <div v-else-if="results.length === 0" class="osub-empty">
              {{ searchedOnce ? '未搜到匹配字幕，可尝试精简关键词或切换字幕源' : '输入片名后点击搜索' }}
            </div>
            <div v-else class="osub-list">
              <div
                v-for="item in results"
                :key="item.providerId + ':' + item.id"
                class="osub-row"
              >
                <div class="osub-row-main">
                  <div class="osub-row-title" :title="item.title">{{ item.title }}</div>
                  <div class="osub-row-meta">
                    <span class="osub-tag src">{{ item.providerName.replace(/（内置）$/, '') }}</span>
                    <span v-if="item.format" class="osub-tag fmt">{{ item.format.toUpperCase() }}</span>
                    <span v-if="item.language" class="osub-meta-text">{{ item.language }}</span>
                    <span v-if="item.downloads" class="osub-meta-text">{{ item.downloads }} 次下载</span>
                  </div>
                </div>
                <NButton
                  size="small"
                  secondary
                  round
                  :loading="loadingId === item.providerId + ':' + item.id"
                  :disabled="Boolean(loadingId) && loadingId !== item.providerId + ':' + item.id"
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
  width: 600px;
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

.osub-sub {
  margin: 3px 0 0;
  font-size: 12px;
  color: var(--ink-muted, #94a3b8);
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
  min-height: 220px;
  overflow-y: auto;
  padding: 12px 20px 18px;
}

.osub-empty {
  padding: 48px 16px;
  text-align: center;
  font-size: 13px;
  color: var(--ink-muted, #94a3b8);
}

.osub-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.osub-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border-radius: 11px;
  background: var(--bg-surface, rgba(255, 255, 255, 0.04));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.osub-row-main {
  min-width: 0;
  flex: 1;
}

.osub-row-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary, #f8fafc);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.osub-row-meta {
  margin-top: 4px;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.osub-tag {
  font-size: 10.5px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: 5px;
}

.osub-tag.src {
  background: color-mix(in srgb, var(--accent, #6366f1) 18%, transparent);
  color: var(--accent, #818cf8);
}

.osub-tag.fmt {
  background: rgba(34, 197, 94, 0.14);
  color: #22c55e;
}

.osub-meta-text {
  font-size: 11px;
  color: var(--ink-muted, #94a3b8);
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
