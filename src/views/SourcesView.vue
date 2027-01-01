<script setup lang="ts">
import { imageURL } from '../utils/imageURL'
import { applySortMove, useSortableList } from '../composables/useSortableList'
import { onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { NButton, NIcon, useMessage } from 'naive-ui'
import {
  AddOutline,
  ArrowBackOutline,
  ArrowForwardOutline,
  ArrowUpOutline,
  CheckmarkOutline,
  CreateOutline,
  EyeOffOutline,
  EyeOutline,
  FolderOpenOutline,
  GlobeOutline,
  LockClosedOutline,
  LockOpenOutline,
  RefreshOutline,
  ReorderThreeOutline,
  ServerOutline,
  SpeedometerOutline,
  SwapVerticalOutline,
  TrashOutline,
} from '@vicons/ionicons5'
import { App, events, type MediaSource, type PrivacyStatus, type ScanProgress, type SourceLine } from '../mygo'
import { confirmAction } from '../composables/useConfirmDialog'
import DeleteMetadataModal from '../components/common/DeleteMetadataModal.vue'
import SourceEditorModal, { type SourcePrefill } from '../components/sources/SourceEditorModal.vue'
import SourceTypeIcon from '../components/common/SourceTypeIcon.vue'

const props = defineProps<{
  sources: MediaSource[]
  privacyStatus?: PrivacyStatus
}>()

const emit = defineEmits<{
  updated: []
  'privacy-changed': [status: PrivacyStatus]
  'request-unlock': []
  'lock-privacy': []
  'open-source': [sourceId: string]
}>()

const message = useMessage()

// 清除本地播放源元数据弹窗状态
const delMetaShow = ref(false)
const delMetaSubmitting = ref(false)
const delMetaSource = ref<MediaSource | null>(null)

function openDeleteMetaModal(src: MediaSource) {
  delMetaSource.value = src
  delMetaShow.value = true
}

async function handleConfirmDeleteSourceMeta(payload: { deleteNfo: boolean; deleteImages: boolean }) {
  const src = delMetaSource.value
  if (!src || delMetaSubmitting.value) return
  delMetaSubmitting.value = true
  try {
    const msg = await App.deleteLocalSourceMetadata(src.id, payload.deleteNfo, payload.deleteImages)
    delMetaShow.value = false
    message.success(msg || '已清除本地元数据')
    emit('updated')
  } catch (err: any) {
    message.error(err?.message || '清除本地元数据失败')
  } finally {
    delMetaSubmitting.value = false
  }
}
const showModal = ref(false)
const editingSource = ref<MediaSource | null>(null)
const prefillDraft = ref<SourcePrefill | null>(null)
const scanMap = reactive<Record<string, ScanProgress>>({})
const failedAvatars = reactive<Record<string, boolean>>({})
let stopScanProgressListener: (() => void) | null = null

// 播放源排序状态（支持直接拖拽卡片与「调整排序」模式下的精确前移/后移/置顶）
const orderedSources = ref<MediaSource[]>([...props.sources])
const sortingMode = ref(false)
const savingOrder = ref(false)
const sourceListRef = ref<HTMLElement | null>(null)

watch(
  () => props.sources,
  (list) => {
    orderedSources.value = [...list]
    if (list.length <= 1) {
      sortingMode.value = false
    }
  },
  { immediate: true },
)

async function commitSourceOrder(nextList: MediaSource[]) {
  const prevList = [...orderedSources.value]
  orderedSources.value = nextList
  savingOrder.value = true
  try {
    await App.reorderSources(nextList.map((s) => s.id))
    emit('updated')
  } catch (err: any) {
    orderedSources.value = prevList
    message.error(err?.message || '保存播放源排序失败')
  } finally {
    savingOrder.value = false
  }
}

// 播放源仅在排序模式下允许拖拽，仍通过原有入口保存并回滚失败的顺序。
useSortableList(sourceListRef, {
  item: '.source-card',
  disabled: () => !sortingMode.value || savingOrder.value || orderedSources.value.length < 2,
  ghostClass: 'is-dragging',
}, move => {
  const next = applySortMove(orderedSources.value, source => source.id, move)
  if (next) void commitSourceOrder(next)
})

function moveSource(index: number, delta: number) {
  if (savingOrder.value) return
  const target = index + delta
  if (target < 0 || target >= orderedSources.value.length) return
  const next = [...orderedSources.value]
  const [moved] = next.splice(index, 1)
  next.splice(target, 0, moved)
  void commitSourceOrder(next)
}

function pinSourceTop(index: number) {
  if (savingOrder.value || index <= 0) return
  const next = [...orderedSources.value]
  const [moved] = next.splice(index, 1)
  next.unshift(moved)
  void commitSourceOrder(next)
}

const switchingLineKey = ref('')
const autoPickingSourceId = ref('')
const optimisticActiveLineMap = ref<Record<string, string>>({})

watch(
  () => props.sources,
  () => {
    optimisticActiveLineMap.value = {}
  },
)

function effectiveActiveLineId(src: MediaSource): string {
  return optimisticActiveLineMap.value[src.id] || src.activeLineId || ''
}

async function handleQuickSwitchLine(src: MediaSource, line: SourceLine) {
  if (switchingLineKey.value || effectiveActiveLineId(src) === line.id) return
  switchingLineKey.value = `${src.id}:${line.id}`
  optimisticActiveLineMap.value = { ...optimisticActiveLineMap.value, [src.id]: line.id }
  try {
    await App.switchSourceLine(src.id, line.id)
    message.success(`「${src.name}」已切换至线路「${line.name}」`)
    emit('updated')
  } catch (err: any) {
    const next = { ...optimisticActiveLineMap.value }
    delete next[src.id]
    optimisticActiveLineMap.value = next
    message.error(err?.message || '切换线路失败')
  } finally {
    switchingLineKey.value = ''
  }
}

async function handleAutoPickFastestLine(src: MediaSource) {
  if (autoPickingSourceId.value) return
  autoPickingSourceId.value = src.id
  try {
    const best = await App.autoSelectFastestSourceLine(src.id)
    message.success(`「${src.name}」已优选最快线路「${best.name}」（${best.latencyMs}ms）`)
    emit('updated')
  } catch (err: any) {
    message.error(err?.message || '测速优选失败')
  } finally {
    autoPickingSourceId.value = ''
  }
}

watch(
  () => props.sources.map((s) => `${s.id}:${s.avatarUrl || ''}`).join('|'),
  () => {
    for (const k of Object.keys(failedAvatars)) {
      delete failedAvatars[k]
    }
  },
)

import {
  BUILTIN_SOURCE_TYPE_CARDS as sourceTypeCards,
  getBuiltinSourceTypeMeta as getTypeMeta,
  displaySourceType,
  nativeFeatureLabels,
  isIndexedSourceType,
} from '../utils/sourceTypes'

function formatScrapeDelay(ms?: number): string {
  const v = ms || 0
  if (v <= 0) return ''
  if (v >= 1000 && v % 1000 === 0) return `流控 ${v / 1000}s`
  return `流控 ${v}ms`
}

function openCreate(prefill?: SourcePrefill | null) {
  const prefillId = prefill?.id?.trim()
  // 若传入的媒体源 ID 已存在，自动切换为编辑该已有源并合并预填信息，避免重复添加。
  editingSource.value = prefillId ? props.sources.find((s) => s.id === prefillId) ?? null : null
  prefillDraft.value = prefill ?? null
  showModal.value = true
}

function openEdit(src: MediaSource) {
  editingSource.value = src
  prefillDraft.value = null
  showModal.value = true
}

async function handleSourceSaved(saved: MediaSource, isCreate: boolean) {
  emit('updated')
  if (
    isCreate &&
    isIndexedSourceType(saved.type) &&
    saved.scrapeEnabled !== false &&
    (saved.localPaths?.length ?? 0) > 0
  ) {
    const ok = await confirmAction({
      title: '立即开始扫描与刮削？',
      content: `播放源「${saved.name}」已添加并开启自动刮削，是否立即扫描目录并拉取 TMDB 元数据？`,
      tone: 'info',
      confirmText: '立即开始',
      cancelText: '稍后再说',
    })
    if (ok) {
      void triggerScan(saved.id)
    }
  }
}

async function confirmDelete(src: MediaSource) {
  const ok = await confirmAction({
    title: '删除播放源',
    content: `确定删除播放源「${src.name}」？本地刮削索引与登录凭据将被一并移除。`,
    tone: 'danger',
    confirmText: '删除',
  })
  if (ok) {
    await handleDelete(src.id)
  }
}

async function handleDelete(id: string) {
  try {
    await App.deleteSource(id)
    message.success('已删除播放源')
    emit('updated')
  } catch (err: any) {
    message.error(err?.message || '删除失败')
  }
}

function applyScanProgress(prog: ScanProgress, notifyOnFinish: boolean) {
  if (!prog?.sourceId) return
  const wasRunning = Boolean(scanMap[prog.sourceId]?.running)
  scanMap[prog.sourceId] = prog
  if (notifyOnFinish && wasRunning && !prog.running) {
    if (prog.lastError) {
      message.error(prog.lastError)
    } else if (prog.message) {
      message.success(prog.message)
    }
    emit('updated')
  }
}

async function syncActiveScans() {
  try {
    const list = await App.listScanProgresses()
    if (!Array.isArray(list)) return
    for (const prog of list) {
      if (prog?.sourceId) {
        scanMap[prog.sourceId] = prog
      }
    }
  } catch {
    // 忽略非桌面环境或暂不可用时的初始化错误
  }
}

async function toggleSourceHidden(src: MediaSource) {
  const nextHidden = !src.hidden
  try {
    const status = await App.setSourceHidden(src.id, nextHidden)
    emit('privacy-changed', status)
    if (nextHidden) {
      message.success(`已隐藏播放源「${src.name}」，按 ⌘⇧P / Ctrl+Shift+P 可随时解锁查看`)
    } else {
      message.success(`已取消隐藏播放源「${src.name}」`)
    }
  } catch (err: any) {
    message.error(err?.message || '切换隐藏状态失败')
  }
}

async function triggerScan(sourceId: string) {
  try {
    await App.scanLocalSource(sourceId)
    message.info('已开始扫描媒体库目录')
    // 立即拉取一次当前状态，避免事件到达前按钮短暂可重复点击
    const prog = await App.getScanProgress(sourceId).catch(() => null)
    if (prog?.sourceId) {
      scanMap[sourceId] = prog
    }
  } catch (err: any) {
    message.error(err?.message || '启动扫描失败')
  }
}

onMounted(() => {
  void syncActiveScans()
  stopScanProgressListener = events.scanProgress.on((prog) => {
    applyScanProgress(prog, true)
  })
})

onBeforeUnmount(() => {
  if (stopScanProgressListener) {
    stopScanProgressListener()
    stopScanProgressListener = null
  }
})

defineExpose({ openCreate })
</script>

<template>
  <div class="sources-page">
    <div class="sources-container">
      <div class="page-header">
        <div>
          <div class="header-title-row">
            <h2>播放源管理</h2>
            <span v-if="sources.length > 0" class="header-count">{{ sources.length }} 个已配置</span>
          </div>
          <p>统一管理 Emby / Jellyfin / Plex / ANI-RSS 远端服务与本地刮削目录</p>
        </div>
        <div class="header-actions">
          <NButton
            v-if="orderedSources.length > 1"
            :type="sortingMode ? 'primary' : 'default'"
            :secondary="!sortingMode"
            round
            @click="sortingMode = !sortingMode"
          >
            <template #icon>
              <NIcon>
                <CheckmarkOutline v-if="sortingMode" />
                <SwapVerticalOutline v-else />
              </NIcon>
            </template>
            {{ sortingMode ? '完成排序' : '调整排序' }}
          </NButton>
          <NButton
            v-if="privacyStatus?.unlocked"
            secondary
            round
            @click="emit('lock-privacy')"
          >
            <template #icon>
              <NIcon><LockClosedOutline /></NIcon>
            </template>
            立即锁定
          </NButton>
          <NButton type="primary" round @click="openCreate()">
            <template #icon>
              <NIcon><AddOutline /></NIcon>
            </template>
            添加播放源
          </NButton>
        </div>
      </div>

      <!-- 空状态引导卡片 -->
      <div v-if="sources.length === 0" class="empty-sources-card">
        <div class="empty-icon-ring">
          <NIcon :size="28"><ServerOutline /></NIcon>
        </div>
        <h3>还没有配置播放源</h3>
        <p>连接你的 AniKino Server / Emby / Jellyfin / Plex / ANI-RSS 服务，或添加本地已刮削的番剧与电影目录，即可开始观影。</p>
        <div class="empty-badges">
          <span
            v-for="t in sourceTypeCards"
            :key="t.value"
            class="empty-type-pill"
          >
            <span class="mini-dot" :style="{ background: t.color }" />
            {{ t.label }}
          </span>
        </div>
        <NButton type="primary" size="large" round @click="openCreate()">
          <template #icon>
            <NIcon><AddOutline /></NIcon>
          </template>
          添加第一个播放源
        </NButton>
      </div>

      <!-- 播放源卡片列表 -->
      <div v-else ref="sourceListRef" class="source-cards">
        <article
          v-for="(src, idx) in orderedSources"
          :key="src.id"
          :data-id="src.id"
          class="source-card"
          :class="{
            'is-hidden-source': src.hidden,
            'is-sorting': sortingMode,
          }"
          :style="{ '--type-color': getTypeMeta(displaySourceType(src)).color }"
        >
          <div v-if="sortingMode" class="sort-bar">
            <div class="sort-bar-left">
              <NIcon :size="15" class="sort-drag-icon"><ReorderThreeOutline /></NIcon>
              <span class="sort-index-pill">{{ idx + 1 }}</span>
              <span class="sort-bar-hint">拖动卡片调整展示顺序</span>
            </div>
            <div class="sort-stepper">
              <button
                type="button"
                class="sort-step-btn"
                title="置顶"
                :disabled="idx === 0 || savingOrder"
                @click="pinSourceTop(idx)"
              >
                <NIcon :size="13"><ArrowUpOutline /></NIcon>
              </button>
              <button
                type="button"
                class="sort-step-btn"
                title="前移一位"
                :disabled="idx === 0 || savingOrder"
                @click="moveSource(idx, -1)"
              >
                <NIcon :size="13"><ArrowBackOutline /></NIcon>
              </button>
              <button
                type="button"
                class="sort-step-btn"
                title="后移一位"
                :disabled="idx === orderedSources.length - 1 || savingOrder"
                @click="moveSource(idx, 1)"
              >
                <NIcon :size="13"><ArrowForwardOutline /></NIcon>
              </button>
            </div>
          </div>

          <div class="card-head">
            <div class="card-identity" @click="emit('open-source', src.id)">
              <div class="card-avatar-wrap">
                <img
                  v-if="src.avatarUrl && !failedAvatars[src.id]"
                  :src="imageURL(src.avatarUrl)"
                  :alt="src.name"
                  class="card-avatar-img"
                  @error="failedAvatars[src.id] = true"
                />
                <SourceTypeIcon v-else :type="displaySourceType(src)" :size="42" :radius="11" />
              </div>

              <div class="card-title-meta">
                <div class="card-name-row">
                  <div class="card-name" :title="src.name">{{ src.name }}</div>
                  <span v-if="src.hidden" class="hidden-source-badge">已隐藏</span>
                </div>
                <div class="card-sub-meta">
                  <span class="card-type-chip" :title="nativeFeatureLabels(src.extra?.aniKinoFeatures).join(' · ')">
                    {{ getTypeMeta(displaySourceType(src)).label }}{{ src.extra?.aniKinoVersion ? ' v' + src.extra.aniKinoVersion : '' }}
                  </span>
                  <span class="card-sub-dot">·</span>
                  <span class="card-count">{{ src.itemCountUnknown ? '数量未知' : `${src.itemCount} 部作品` }}</span>
                  <template v-if="isIndexedSourceType(src.type) && src.scrapeThreads">
                    <span class="card-sub-dot">·</span>
                    <span>{{ src.scrapeThreads }} 线程</span>
                  </template>
                  <template v-if="isIndexedSourceType(src.type) && src.scrapeDelayMs">
                    <span class="card-sub-dot">·</span>
                    <span>{{ formatScrapeDelay(src.scrapeDelayMs) }}</span>
                  </template>
                  <template v-if="src.username">
                    <span class="card-sub-dot">·</span>
                    <span class="card-sub-user">{{ src.username }}</span>
                  </template>
                </div>
              </div>
            </div>

            <div class="card-actions">
              <button
                type="button"
                class="card-icon-btn"
                :class="{ 'is-active-hidden': src.hidden }"
                :title="src.hidden ? '取消隐藏播放源' : '隐藏此播放源'"
                @click="toggleSourceHidden(src)"
              >
                <NIcon :size="15">
                  <EyeOutline v-if="src.hidden" />
                  <EyeOffOutline v-else />
                </NIcon>
              </button>

              <button type="button" class="card-icon-btn" title="编辑播放源" @click="openEdit(src)">
                <NIcon :size="15"><CreateOutline /></NIcon>
              </button>

              <button
                type="button"
                class="card-icon-btn danger"
                title="删除播放源"
                @click="confirmDelete(src)"
              >
                <NIcon :size="15"><TrashOutline /></NIcon>
              </button>
            </div>
          </div>

          <div class="card-paths">
            <template v-if="src.type === 'local'">
              <div v-for="p in src.localPaths" :key="p" class="path-row" :title="p">
                <NIcon :size="14" class="path-icon"><FolderOpenOutline /></NIcon>
                <span class="path-text">{{ p }}</span>
                <span v-if="src.localPathTypes?.[p] === 'movie'" class="path-type-tag">电影</span>
                <span v-else-if="src.localPathTypes?.[p] === 'series'" class="path-type-tag">剧集</span>
              </div>
            </template>
            <div v-else class="path-row" :title="src.url">
              <NIcon :size="14" class="path-icon"><GlobeOutline /></NIcon>
              <span class="path-text">{{ src.url }}</span>
            </div>
            <!-- 多线路快捷切换与测速选最快 -->
            <div v-if="src.lines && src.lines.length > 1" class="card-lines-bar">
              <div class="card-lines-list">
                <button
                  v-for="line in src.lines"
                  :key="line.id"
                  type="button"
                  class="card-line-pill"
                  :class="{
                    active: effectiveActiveLineId(src) === line.id,
                    'is-switching': switchingLineKey === `${src.id}:${line.id}`,
                  }"
                  :disabled="Boolean(switchingLineKey) || autoPickingSourceId === src.id"
                  :aria-pressed="effectiveActiveLineId(src) === line.id"
                  :title="line.url"
                  @click="handleQuickSwitchLine(src, line)"
                >
                  <span class="card-line-dot" />
                  <span class="card-line-name">{{ line.name }}</span>
                </button>
              </div>
              <button
                type="button"
                class="card-line-auto-btn"
                :disabled="autoPickingSourceId === src.id || Boolean(switchingLineKey)"
                title="并发测速并自动切换到延迟最低的线路"
                @click="handleAutoPickFastestLine(src)"
              >
                <NIcon :size="12" :class="{ 'spin-icon': autoPickingSourceId === src.id }">
                  <SpeedometerOutline />
                </NIcon>
                <span>{{ autoPickingSourceId === src.id ? '测速中' : '选最快' }}</span>
              </button>
            </div>
          </div>

          <div v-if="scanMap[src.id]?.message" class="scan-status">
            {{ scanMap[src.id].message }}
          </div>

          <div class="card-foot">
            <span class="card-status-text" :class="{ online: src.online }">
              <span class="status-indicator" />
              <span>{{ src.online ? '连接就绪' : '待连接' }}</span>
            </span>
            <div class="card-foot-actions">
              <button
                v-if="src.type === 'local'"
                type="button"
                class="card-clean-btn"
                :disabled="scanMap[src.id]?.running || src.scanning"
                title="删除该目录下刮削生成的 .nfo 与本地图片（不删视频）"
                @click="openDeleteMetaModal(src)"
              >
                <NIcon :size="13"><TrashOutline /></NIcon>
                <span>清元数据</span>
              </button>

              <button
                v-if="isIndexedSourceType(src.type)"
                type="button"
                class="card-scan-btn"
                :disabled="scanMap[src.id]?.running || src.scanning"
                @click="triggerScan(src.id)"
              >
                <NIcon :size="13" :class="{ 'spin-icon': scanMap[src.id]?.running || src.scanning }">
                  <RefreshOutline />
                </NIcon>
                <span>{{ scanMap[src.id]?.running || src.scanning ? '扫描中' : '扫描' }}</span>
              </button>

              <button type="button" class="card-enter-btn" @click="emit('open-source', src.id)">
                <span>进入媒体库</span>
                <NIcon :size="14" class="enter-arrow"><ArrowForwardOutline /></NIcon>
              </button>
            </div>
          </div>
        </article>
      </div>
      <!-- 未解锁且存在隐藏源时，页面底部保留低调的解锁入口 -->
      <div
        v-if="!privacyStatus?.unlocked && (privacyStatus?.hiddenSourceCount || 0) > 0"
        class="hidden-sources-footer"
      >
        <button type="button" class="hidden-unlock-link" @click="emit('request-unlock')">
          <NIcon :size="14"><LockOpenOutline /></NIcon>
          <span>解锁已隐藏的播放源（⌘⇧P / Ctrl+Shift+P）</span>
        </button>
      </div>
    </div>

    <!-- 清除本地元数据确认弹窗 -->
    <DeleteMetadataModal
      v-model:show="delMetaShow"
      :title="`清除本地元数据 · ${delMetaSource?.name || ''}`"
      :submitting="delMetaSubmitting"
      @confirm="handleConfirmDeleteSourceMeta"
    />

    <!-- 新增 / 编辑播放源配置弹窗（内置远程目录浏览器） -->
    <SourceEditorModal
      v-model:show="showModal"
      :editing-source="editingSource"
      :prefill="prefillDraft"
      :default-sort-order="sources.length"
      @saved="handleSourceSaved"
    />
  </div>
</template>

<style scoped>
.sources-page {
  height: 100%;
  overflow-y: auto;
  overscroll-behavior-y: none;
  padding: 78px 36px 56px;
}

.sources-container {
  max-width: 960px;
  margin: 0 auto;
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.card-name-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.hidden-source-badge {
  flex-shrink: 0;
  font-size: 11px;
  font-weight: 600;
  padding: 2px 7px;
  border-radius: 999px;
  color: var(--accent, #818cf8);
  background: var(--accent-soft, rgba(99, 102, 241, 0.14));
  border: 1px solid var(--accent-border, rgba(99, 102, 241, 0.32));
}

.source-card.is-hidden-source {
  border-style: dashed;
  border-color: var(--accent-border, rgba(99, 102, 241, 0.36));
}

.card-icon-btn.is-active-hidden {
  color: var(--accent, #818cf8);
}

.hidden-sources-footer {
  margin-top: 28px;
  display: flex;
  justify-content: center;
}

.hidden-unlock-link {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 16px;
  border-radius: 999px;
  border: 1px dashed var(--border-strong);
  background: var(--bg-surface);
  color: var(--ink-muted);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: color 0.18s ease, border-color 0.18s ease, background-color 0.18s ease, transform 0.18s ease;
}

.hidden-unlock-link:hover {
  color: var(--accent);
  border-color: var(--accent-border);
  background: var(--accent-soft);
  transform: translateY(-1px);
}

.page-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 24px;
}

.header-title-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.page-header h2 {
  margin: 0;
  font-size: 22px;
  font-weight: 700;
  color: var(--ink-primary);
}

.header-count {
  padding: 2px 9px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 12px;
  font-weight: 600;
}

.page-header p {
  margin: 5px 0 0;
  font-size: 13px;
  color: var(--ink-muted);
}

.empty-sources-card {
  margin-top: 28px;
  padding: 48px 28px;
  border-radius: 20px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(20px);
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
}

.empty-icon-ring {
  width: 60px;
  height: 60px;
  border-radius: 18px;
  background: var(--accent-soft);
  color: var(--accent);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 16px;
}

.empty-sources-card h3 {
  margin: 0;
  font-size: 18px;
  font-weight: 700;
  color: var(--ink-primary);
}

.empty-sources-card p {
  margin: 8px 0 18px;
  max-width: 440px;
  font-size: 13px;
  line-height: 1.65;
  color: var(--ink-muted);
}

.empty-badges {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-bottom: 22px;
}

.empty-type-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 12px;
  border-radius: 999px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  font-size: 12px;
  font-weight: 500;
  color: var(--ink-secondary);
}

.mini-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
}

.source-cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 420px), 1fr));
  gap: 16px;
}

/* 卡片用统一底色区分页面背景，不给内部信息块叠加描边。 */
.source-card {
  position: relative;
  overflow: hidden;
  min-width: 0;
  padding: 16px;
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(20px);
  display: flex;
  flex-direction: column;
  gap: 12px;
  transition: border-color 0.2s ease, transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), box-shadow 0.2s ease, opacity 0.16s ease;
}

.source-card:hover:not(.is-sorting) {
  border-color: var(--accent-border);
  transform: translateY(-2px);
  box-shadow: 0 10px 26px rgba(15, 23, 42, 0.09);
}

:root[data-appearance="dark"] .source-card:hover:not(.is-sorting) {
  box-shadow: 0 12px 30px rgba(0, 0, 0, 0.34);
}

.source-card.is-sorting {
  cursor: grab;
}

.source-card.is-dragging {
  opacity: 0.48;
  transform: scale(0.985);
}


.sort-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 8px 6px 10px;
  border-radius: 11px;
  border: 1px solid var(--accent-border);
  background: color-mix(in srgb, var(--accent) 8%, var(--bg-nav-hover));
}

.sort-bar-left {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}

.sort-drag-icon {
  color: var(--accent);
  flex-shrink: 0;
}

.sort-index-pill {
  min-width: 20px;
  height: 20px;
  padding: 0 6px;
  border-radius: 999px;
  background: var(--accent);
  color: #fff;
  font-size: 11px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.sort-bar-hint {
  font-size: 11.5px;
  color: var(--ink-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.sort-stepper {
  display: inline-flex;
  align-items: center;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  overflow: hidden;
  flex-shrink: 0;
}

.sort-step-btn {
  width: 26px;
  height: 24px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.sort-step-btn + .sort-step-btn {
  border-left: 1px solid var(--border-subtle);
}

.sort-step-btn:hover:not(:disabled) {
  background: var(--accent-soft);
  color: var(--accent);
}

.sort-step-btn:disabled {
  opacity: 0.32;
  cursor: not-allowed;
}

.card-icon-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.card-lines-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 0 2px;
}

.card-lines-list {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
  min-width: 0;
  flex: 1;
}

.card-line-pill {
  height: 24px;
  max-width: 140px;
  padding: 0 9px;
  border-radius: 8px;
  border: 0;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 11.5px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: all 0.14s ease;
}

.card-line-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
  opacity: 0.4;
  flex-shrink: 0;
}

.card-line-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.card-line-pill:hover:not(:disabled) {
  background: color-mix(in srgb, var(--ink-primary) 6%, transparent);
  color: var(--ink-primary);
}

.card-line-pill.active {
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 600;
}

.card-line-pill.active .card-line-dot {
  background: #10b981;
  opacity: 1;
}

.card-line-pill.is-switching .card-line-dot {
  animation: line-pulse 0.8s ease-in-out infinite;
}

.card-line-auto-btn {
  height: 24px;
  padding: 0 9px;
  border-radius: 999px;
  border: 0;
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  font-size: 11px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
  cursor: pointer;
  transition: all 0.14s ease;
}

.card-line-auto-btn:hover:not(:disabled) {
  background: var(--accent-soft);
  color: var(--accent);
}

.card-line-pill:disabled,
.card-line-auto-btn:disabled {
  opacity: 0.52;
  cursor: not-allowed;
}

@keyframes line-pulse {
  0%, 100% { opacity: 1; transform: scale(1); }
  50% { opacity: 0.35; transform: scale(0.75); }
}

.source-card:hover {
  border-color: color-mix(in srgb, var(--type-color, var(--accent)) 36%, var(--border-strong));
  transform: translateY(-2px);
  box-shadow: 0 16px 36px rgba(0, 0, 0, 0.18);
}

.card-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}

.card-identity {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 10px;
  cursor: pointer;
}

.card-avatar-wrap {
  width: 42px;
  height: 42px;
  flex-shrink: 0;
}

.card-avatar-img {
  display: block;
  width: 100%;
  height: 100%;
  border-radius: 11px;
  object-fit: cover;
}

.card-title-meta {
  flex: 1;
  min-width: 0;
}

.card-name {
  font-size: 16px;
  font-weight: 700;
  line-height: 1.3;
  letter-spacing: -0.01em;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.card-sub-meta {
  margin-top: 5px;
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--ink-muted);
  min-width: 0;
}

.card-type-chip {
  padding: 1px 7px;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.45;
  color: var(--type-color);
  background: color-mix(in srgb, var(--type-color) 13%, transparent);
  flex-shrink: 0;
}

.card-count {
  font-variant-numeric: tabular-nums;
}

.card-sub-dot {
  opacity: 0.45;
}

.card-sub-user {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.card-actions {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.card-icon-btn {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}

.card-icon-btn:hover {
  background: var(--bg-nav-hover);
  border-color: var(--border-subtle);
  color: var(--ink-primary);
}

.card-icon-btn.danger:hover {
  background: rgba(239, 68, 68, 0.12);
  border-color: rgba(239, 68, 68, 0.24);
  color: #ef4444;
}

.card-paths {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.path-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 9px;
  border-radius: 8px;
  background: var(--bg-nav-hover);
  font-size: 12px;
  color: var(--ink-secondary);
}

.path-icon {
  color: var(--ink-muted);
  flex-shrink: 0;
}

.path-text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
}

.path-type-tag {
  flex-shrink: 0;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 10.5px;
  font-weight: 600;
  line-height: 1.5;
}

.scan-status {
  padding: 6px 10px;
  border-radius: 8px;
  background: var(--accent-soft);
  font-size: 12px;
  color: var(--accent);
}

/* 同排卡片的连接状态和操作按钮对齐，线路与目录条数可以不同。 */
.card-foot {
  margin-top: auto;
  padding-top: 10px;
  border-top: 1px solid var(--border-subtle);
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}

.card-status-text {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12px;
  color: var(--ink-muted);
  white-space: nowrap;
}

.status-indicator {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--status-offline);
}

.card-status-text.online .status-indicator {
  background: #22c55e;
}

.card-foot-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 6px;
  margin-left: auto;
}

.card-clean-btn {
  height: 30px;
  padding: 0 11px;
  border-radius: 9px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--ink-muted);
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: border-color 0.16s ease, background 0.16s ease, color 0.16s ease;
}

.card-clean-btn:hover:not(:disabled) {
  border-color: rgba(239, 68, 68, 0.28);
  background: rgba(239, 68, 68, 0.1);
  color: #f87171;
}

.card-clean-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.card-scan-btn {
  height: 30px;
  padding: 0 12px;
  border-radius: 9px;
  border: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-nav-hover) 90%, transparent);
  color: var(--ink-secondary);
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: border-color 0.16s ease, background 0.16s ease, color 0.16s ease;
}

.card-scan-btn:hover:not(:disabled) {
  border-color: var(--border-strong);
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.card-scan-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.card-enter-btn {
  height: 30px;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 0 12px;
  border-radius: 9px;
  border: 1px solid color-mix(in srgb, var(--accent) 26%, transparent);
  background: color-mix(in srgb, var(--accent) 12%, transparent);
  color: var(--accent);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: background 0.16s ease, border-color 0.16s ease, transform 0.16s ease;
}

.card-enter-btn:hover {
  background: color-mix(in srgb, var(--accent) 20%, transparent);
  border-color: color-mix(in srgb, var(--accent) 42%, transparent);
}

.enter-arrow {
  transition: transform 0.16s ease;
}

.card-enter-btn:hover .enter-arrow {
  transform: translateX(2px);
}

.spin-icon {
  animation: src-spin 0.85s linear infinite;
}

@keyframes src-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

</style>
