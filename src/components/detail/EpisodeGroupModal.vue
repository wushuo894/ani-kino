<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NIcon, useMessage } from 'naive-ui'
import { CheckmarkOutline, CloseOutline, LayersOutline } from '@vicons/ionicons5'
import { App, type MediaItem, type PlayDetail, type TMDBEpisodeGroup } from '../../mygo'
import { isComposingKey } from '../../utils/keyboard'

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

const isEmby = computed(() => props.item?.sourceType === 'emby')
const egLoading = ref(false)
const egApplying = ref(false)
const egOptions = ref<TMDBEpisodeGroup[]>([])
const egSelectedId = ref('')
const egCurrentId = ref('')
const egWriteNFO = ref(false)
const embySupported = ref(true)
const embyProviderKey = ref('')
const resolvedTmdbId = ref(0)

watch(
  () => props.show,
  async (vis) => {
    const cur = props.item
    if (!vis || !cur) return
    egOptions.value = []
    embySupported.value = true
    embyProviderKey.value = ''
    resolvedTmdbId.value = cur.tmdbId || 0

    if (cur.sourceType === 'emby') {
      egSelectedId.value = ''
      egCurrentId.value = ''
      egLoading.value = true
      try {
        const info = await App.getEmbyEpisodeGroupInfo(props.sourceId, props.itemId)
        embySupported.value = Boolean(info?.supported)
        embyProviderKey.value = info?.providerKey || ''
        egCurrentId.value = (info?.currentGroupId || '').trim()
        egSelectedId.value = egCurrentId.value
        resolvedTmdbId.value = info?.tmdbId || cur.tmdbId || 0
        egOptions.value = info?.groups || []
      } catch (err: any) {
        embySupported.value = false
        message.error(err?.message || '检测 Emby 神医助手剧集组失败')
      } finally {
        egLoading.value = false
      }
      return
    }

    const tmdbId = cur.tmdbId
    if (!tmdbId) return
    egCurrentId.value = (cur.episodeGroupId || '').trim()
    egSelectedId.value = egCurrentId.value
    egLoading.value = true
    try {
      const [groups, sources] = await Promise.all([
        App.listTMDBEpisodeGroups(tmdbId),
        App.listSources().catch(() => []),
      ])
      egOptions.value = groups || []
      const matchedSrc = sources.find((s) => s.id === cur.sourceId)
      egWriteNFO.value = Boolean(matchedSrc?.scrapeWriteNfo)
    } catch (err: any) {
      message.error(err?.message || '获取 TMDB 剧集组列表失败')
    } finally {
      egLoading.value = false
    }
  },
  // 异步组件首次挂载时弹窗已经打开。
  { immediate: true },
)

function closeModal() {
  if (egApplying.value) return
  emit('update:show', false)
}

async function handleApplyEpisodeGroup() {
  const cur = props.item
  if (!cur || egApplying.value) return
  const targetGroupId = egSelectedId.value.trim()
  egApplying.value = true
  try {
    if (cur.sourceType === 'emby') {
      if (!embySupported.value) return
      await App.setEmbyEpisodeGroup(props.sourceId, props.itemId, targetGroupId)
      emit('update:show', false)
      message.success(
        targetGroupId
          ? '已写入 Emby 剧集组 ID 并触发服务端强制刷新'
          : '已清空 Emby 剧集组 ID 并触发服务端强制刷新',
      )
      emit('remote-applied')
      return
    }
    if (!cur.tmdbId) return
    const updated = await App.manualScrapeLocalItem(
      props.sourceId,
      props.itemId,
      cur.tmdbId,
      'series',
      targetGroupId,
      egWriteNFO.value,
    )
    emit('update:show', false)
    message.success(
      targetGroupId
        ? '已切换剧集组并更新分季元数据（后续强制重刮将自动保留）'
        : '已恢复为 TMDB 默认播出季并更新分季元数据',
    )
    if (updated) {
      emit('applied', updated)
    }
  } catch (err: any) {
    message.error(err?.message || '应用剧集组失败')
  } finally {
    egApplying.value = false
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
    <Transition name="eg-modal-fade" :duration="180">
      <div v-if="show && item" class="eg-modal-layer">
        <div class="eg-modal-mask" @mousedown="closeModal" />
        <div class="eg-modal-card" role="dialog" aria-modal="true" aria-label="维护剧集组">
          <div class="eg-modal-head">
            <div class="eg-head-left">
              <div class="eg-head-icon">
                <NIcon :size="19"><LayersOutline /></NIcon>
              </div>
              <div class="eg-head-copy">
                <h3 class="eg-modal-title">{{ isEmby ? '维护 Emby 剧集组（神医助手）' : '维护剧集组' }}</h3>
                <p class="eg-modal-sub">
                  <template v-if="isEmby">
                    {{ item.title }}
                    <template v-if="resolvedTmdbId">（TMDB #{{ resolvedTmdbId }}）</template>
                    <template v-if="embyProviderKey">· 字段 {{ embyProviderKey }}</template>
                    · 修改后自动触发 Emby 强制刷新元数据
                  </template>
                  <template v-else>
                    {{ item.title }}（TMDB #{{ item.tmdbId }}）· 绑定后写入 &lt;tmdbegid&gt;，强制重刮不会覆盖
                  </template>
                    </p>
              </div>
            </div>
            <button
              type="button"
              class="eg-close-btn"
              :disabled="egApplying"
              aria-label="关闭"
              @click="closeModal"
            >
              <NIcon :size="16"><CloseOutline /></NIcon>
            </button>
          </div>

          <div v-if="isEmby && !egLoading && !embySupported" class="eg-empty">
            未在 Emby 服务端检测到神医助手（StrmAssistant）的 TMDB 剧集组外部 ID 字段。请先在 Emby 插件设置中开启「支持剧集组刮削 TMDB」后再试。
          </div>

          <template v-else>
            <div class="eg-custom-row">
              <input
                v-model="egSelectedId"
                type="text"
                class="eg-input"
                placeholder="可选：直接粘贴 TMDB 剧集组 ID（留空表示恢复默认播出季）"
                :disabled="egApplying"
              />
              <button
                v-if="egSelectedId.trim()"
                type="button"
                class="eg-clear-btn"
                :disabled="egApplying"
                @click="egSelectedId = ''"
              >
                清空
              </button>
            </div>

            <label v-if="!isEmby" class="eg-nfo-opt">
              <input v-model="egWriteNFO" type="checkbox" :disabled="egApplying" />
              <span>同步写入本地 .nfo（更新 tvshow.nfo 的 &lt;tmdbegid&gt;、season.nfo 与单集 .nfo）</span>
            </label>

            <div class="eg-results">
              <div v-if="egLoading" class="eg-empty">
                {{ isEmby ? '正在检测 Emby 神医助手字段与剧集组...' : '正在从 TMDB 获取可用剧集组...' }}
              </div>
              <template v-else>
                <button
                  type="button"
                  class="eg-item"
                  :class="{ selected: egSelectedId.trim() === '' }"
                  :disabled="egApplying"
                  @click="egSelectedId = ''"
                >
                  <div class="eg-meta">
                    <div class="eg-item-title">
                      <span>默认播出季（Aired Order）</span>
                      <span class="eg-id-tag">默认</span>
                      <span v-if="!egCurrentId" class="eg-current-tag">当前</span>
                    </div>
                    <div class="eg-overview">按 TMDB 默认 TV 首播季号与集号匹配</div>
                  </div>
                  <span class="eg-radio" :class="{ checked: egSelectedId.trim() === '' }">
                    <NIcon v-if="egSelectedId.trim() === ''" :size="12"><CheckmarkOutline /></NIcon>
                  </span>
                </button>

                <button
                  v-for="grp in egOptions"
                  :key="grp.id"
                  type="button"
                  class="eg-item"
                  :class="{ selected: egSelectedId.trim() === grp.id }"
                  :disabled="egApplying"
                  @click="egSelectedId = grp.id"
                >
                  <div class="eg-meta">
                    <div class="eg-item-title">
                      <span>{{ grp.name }}</span>
                      <span class="eg-year-tag">{{ grp.typeLabel }}</span>
                      <span class="eg-id-tag">{{ grp.groupCount }} 组 · {{ grp.episodeCount }} 集</span>
                      <span v-if="egCurrentId === grp.id" class="eg-current-tag">当前</span>
                    </div>
                    <div class="eg-overview">
                      {{ grp.description || '按该剧集组分季与组内顺序回填单集元数据' }}
                    </div>
                  </div>
                  <span class="eg-radio" :class="{ checked: egSelectedId.trim() === grp.id }">
                    <NIcon v-if="egSelectedId.trim() === grp.id" :size="12"><CheckmarkOutline /></NIcon>
                  </span>
                </button>

                <div v-if="egOptions.length === 0" class="eg-empty">
                  {{
                    isEmby
                      ? '暂无可点选列表（可在设置中配置本地 TMDB API Key 自动拉取列表），或直接在上方粘贴 TMDB 剧集组 ID'
                      : 'TMDB 暂未收录该剧集的公开剧集组，你也可以在上方手动输入剧集组 ID'
                  }}
                </div>
              </template>
            </div>
          </template>

          <div class="eg-modal-footer">
            <button type="button" class="eg-cancel-btn" :disabled="egApplying" @click="closeModal">取消</button>
            <button
              type="button"
              class="eg-submit-btn"
              :disabled="egApplying || egLoading || (isEmby && !embySupported)"
              @click="handleApplyEpisodeGroup"
            >
              {{ egApplying ? '正在应用...' : '确定' }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.eg-modal-layer {
  position: fixed;
  inset: 0;
  z-index: 2600;
  display: flex;
  align-items: center;
  justify-content: center;
}

.eg-modal-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .eg-modal-mask {
  background: rgba(6, 10, 18, 0.56);
}

.eg-modal-card {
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

:root[data-appearance="dark"] .eg-modal-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.5);
}

.eg-modal-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.eg-head-left {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  min-width: 0;
}

.eg-head-icon {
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

.eg-head-copy {
  min-width: 0;
}

.eg-modal-title {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
  line-height: 1.3;
}

.eg-modal-sub {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
  line-height: 1.45;
}

.eg-close-btn {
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

.eg-close-btn:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.eg-custom-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.eg-input {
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

.eg-input:focus {
  border-color: var(--accent);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--accent, #6366f1) 18%, transparent);
}

.eg-clear-btn {
  flex-shrink: 0;
  padding: 0 12px;
  height: 34px;
  border-radius: 9px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  font-size: 12.5px;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease;
}

.eg-clear-btn:hover:not(:disabled) {
  border-color: var(--border-strong);
  color: var(--ink-primary);
}

.eg-nfo-opt {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12px;
  color: var(--ink-muted);
  cursor: pointer;
}

.eg-results {
  display: block;
  flex: 1;
  min-height: 160px;
  max-height: 380px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.eg-empty {
  padding: 36px 12px;
  text-align: center;
  font-size: 13px;
  color: var(--ink-muted);
}

.eg-item {
  width: 100%;
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 11px 12px;
  border: 1px solid var(--border-subtle);
  border-radius: 13px;
  background: color-mix(in srgb, var(--bg-nav-hover) 62%, transparent);
  color: var(--ink-primary);
  text-align: left;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease;
}

.eg-item + .eg-item {
  margin-top: 8px;
}

.eg-item:hover:not(:disabled) {
  border-color: color-mix(in srgb, var(--accent, #6366f1) 46%, transparent);
  background: var(--bg-nav-hover);
}

.eg-item.selected {
  background: color-mix(in srgb, var(--accent, #6366f1) 10%, transparent);
  border-color: color-mix(in srgb, var(--accent, #6366f1) 50%, transparent);
}

.eg-radio {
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

.eg-radio.checked {
  background: var(--accent, #6366f1);
  border-color: var(--accent, #6366f1);
}

.eg-current-tag {
  font-size: 11px;
  font-weight: 600;
  padding: 1px 7px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--accent, #6366f1) 16%, transparent);
  color: var(--accent, #6366f1);
}

.eg-meta {
  flex: 1;
  min-width: 0;
}

.eg-item-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 14px;
  font-weight: 600;
  color: var(--ink-primary);
}

.eg-year-tag,
.eg-id-tag {
  font-size: 11px;
  font-weight: 500;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  color: var(--ink-secondary);
}

.eg-overview {
  margin-top: 5px;
  font-size: 12px;
  line-height: 1.45;
  color: var(--ink-secondary);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.eg-modal-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  padding-top: 4px;
}

.eg-cancel-btn {
  height: 34px;
  padding: 0 15px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease, border-color 0.16s ease;
}

.eg-cancel-btn:hover:not(:disabled) {
  border-color: var(--border-strong);
  color: var(--ink-primary);
}

.eg-submit-btn {
  height: 34px;
  padding: 0 16px;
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

.eg-submit-btn:hover:not(:disabled) {
  filter: brightness(1.06);
}

.eg-submit-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.eg-modal-fade-enter-active .eg-modal-mask,
.eg-modal-fade-leave-active .eg-modal-mask {
  transition: opacity 0.18s ease;
}

.eg-modal-fade-enter-active .eg-modal-card,
.eg-modal-fade-leave-active .eg-modal-card {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.eg-modal-fade-enter-from .eg-modal-mask,
.eg-modal-fade-leave-to .eg-modal-mask {
  opacity: 0;
}

.eg-modal-fade-enter-from .eg-modal-card,
.eg-modal-fade-leave-to .eg-modal-card {
  opacity: 0;
  transform: scale(0.96) translateY(6px);
}
</style>
