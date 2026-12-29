<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { NButton, NIcon, NInput, NSwitch, useMessage } from 'naive-ui'
import {
  CheckmarkCircleOutline,
  CloseOutline,
  CloudUploadOutline,
  ImageOutline,
  ShuffleOutline,
} from '@vicons/ionicons5'
import { App, type MediaShelf } from '../../mygo'
import MyMediaCoverCard from './MyMediaCoverCard.vue'
import {
  MY_MEDIA_COVER_STYLES,
  exportCanvasDataURL,
  inferCoverSubtitle,
  renderLibraryCoverToCanvas,
} from '../../utils/coverRenderer'

const props = defineProps<{
  show: boolean
  shelf: MediaShelf | null
  defaultStyle?: string
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  updated: []
}>()

const message = useMessage()
const canvasRef = ref<HTMLCanvasElement | null>(null)
const fileInputRef = ref<HTMLInputElement | null>(null)

const selectedStyle = ref('wall')
const showTitleOnCover = ref(true)
const showCountOnCover = ref(false)
const customTitle = ref('')
const customSubtitle = ref('')
const realTotalCount = ref(0)
const rendering = ref(false)
const uploading = ref(false)
const customDataURL = ref('')
const customFileName = ref('')
const posterPool = ref<string[]>([])
const activePosters = ref<string[]>([])
const activeAmbient = ref('')
let renderSeq = 0

// 当媒体库作品海报不足 6 张时使用内置渐变 SVG 补齐，保证预览和生成不空缺
const FALLBACK_POSTERS = [
  ['#4f46e5', '#06b6d4'],
  ['#ec4899', '#8b5cf6'],
  ['#f59e0b', '#ef4444'],
  ['#10b981', '#0ea5e9'],
  ['#6366f1', '#a855f7'],
  ['#14b8a6', '#2563eb'],
].map(([c1, c2], idx) => {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="600" viewBox="0 0 400 600"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0%" stop-color="${c1}"/><stop offset="100%" stop-color="${c2}"/></linearGradient></defs><rect width="400" height="600" fill="url(#g)"/><circle cx="${100 + idx * 36}" cy="${170 + idx * 24}" r="120" fill="rgba(255,255,255,0.14)"/></svg>`
  return `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`
})

const serverLabel = computed(() => {
  const t = (props.shelf?.sourceType || props.shelf?.items?.[0]?.sourceType || '').toLowerCase()
  if (t === 'jellyfin') return 'Jellyfin'
  return 'Emby'
})

const previewShelf = computed<MediaShelf>(() => {
  const sh = props.shelf
  return {
    id: sh?.id || 'preview',
    sourceId: sh?.sourceId || '',
    sourceType: sh?.sourceType,
    title: customTitle.value.trim() || sh?.title || '媒体库',
    coverUrl: sh?.coverUrl || '',
    collection: sh?.collection || '',
    canScan: Boolean(sh?.canScan),
    items: sh?.items || [],
  }
})

function extractShelfPosters(sh: MediaShelf | null) {
  const seen = new Set<string>()
  const pool: string[] = []
  let ambient = ''
  for (const it of sh?.items || []) {
    if (!ambient && (it.backdropUrl || it.posterUrl)) {
      ambient = it.backdropUrl || it.posterUrl
    }
    const p = (it.posterUrl || '').trim()
    if (p && !seen.has(p)) {
      seen.add(p)
      pool.push(p)
    }
  }
  posterPool.value = pool
  const picked: string[] = []
  for (let i = 0; i < 9; i++) {
    if (pool.length > 0) {
      picked.push(pool[i % pool.length])
    } else {
      picked.push(FALLBACK_POSTERS[i % FALLBACK_POSTERS.length])
    }
  }
  activePosters.value = picked
  activeAmbient.value = ambient || picked[0] || ''
}

function shufflePosters() {
  customDataURL.value = ''
  customFileName.value = ''
  const pool = [...posterPool.value]
  if (pool.length <= 1) {
    message.info('当前媒体库可用于轮换的海报数量较少')
    return
  }
  for (let i = pool.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1))
    const tmp = pool[i]
    pool[i] = pool[j]
    pool[j] = tmp
  }
  const picked: string[] = []
  for (let i = 0; i < 9; i++) {
    picked.push(pool[i % pool.length])
  }
  activePosters.value = picked
  activeAmbient.value = picked[0] || activeAmbient.value
}

async function redrawCanvas() {
  if (!props.show || customDataURL.value) return
  await nextTick()
  const canvas = canvasRef.value
  if (!canvas || !props.shelf) return
  const seq = ++renderSeq
  rendering.value = true
  try {
    await renderLibraryCoverToCanvas(canvas, {
      style: selectedStyle.value,
      title: customTitle.value.trim() || props.shelf.title,
      subtitle: customSubtitle.value,
      count: realTotalCount.value,
      posters: activePosters.value,
      ambient: activeAmbient.value,
      showTitle: showTitleOnCover.value,
      showCount: showCountOnCover.value,
    })
  } finally {
    if (seq === renderSeq) {
      rendering.value = false
    }
  }
}

watch(
  () => [props.show, props.shelf?.id, props.shelf?.sourceId] as const,
  async ([vis]) => {
    if (!vis) return
    customDataURL.value = ''
    customFileName.value = ''
    selectedStyle.value = props.defaultStyle || 'wall'
    showTitleOnCover.value = true
    showCountOnCover.value = false
    customTitle.value = props.shelf?.title || ''
    customSubtitle.value = inferCoverSubtitle(props.shelf?.title || '')
    const knownTotal =
      typeof props.shelf?.totalCount === 'number' && props.shelf.totalCount > 0
        ? props.shelf.totalCount
        : props.shelf?.items?.length || 0
    realTotalCount.value = knownTotal
    extractShelfPosters(props.shelf)
    void redrawCanvas()

    // 若货架未携带 totalCount，异步向服务端拉取该媒体库的真实总作品数
    const sh = props.shelf
    if (sh?.sourceId && sh?.id && !(typeof sh.totalCount === 'number' && sh.totalCount > 0)) {
      try {
        const total = await App.countShelfItems(sh.sourceId, sh.id)
        if (props.show && props.shelf?.id === sh.id && total > 0) {
          realTotalCount.value = total
          if (showCountOnCover.value && !customDataURL.value) {
            void redrawCanvas()
          }
        }
      } catch {
        // 查询失败时沿用当前货架数量兜底
      }
    }
  },
  { immediate: true },
)

watch(
  [selectedStyle, showTitleOnCover, showCountOnCover, customTitle, customSubtitle, realTotalCount, activePosters],
  () => {
    if (props.show && !customDataURL.value) {
      void redrawCanvas()
    }
  },
)

function selectStyle(styleId: string) {
  customDataURL.value = ''
  customFileName.value = ''
  selectedStyle.value = styleId
}

function triggerFilePick() {
  fileInputRef.value?.click()
}

function handleFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  if (!file.type.startsWith('image/')) {
    message.warning('请选择 PNG、JPG 或 WebP 格式的图片文件')
    return
  }
  if (file.size > 12 * 1024 * 1024) {
    message.warning('图片文件过大，请选择 12MB 以内的图片')
    return
  }
  const reader = new FileReader()
  reader.onload = () => {
    if (typeof reader.result === 'string') {
      customDataURL.value = reader.result
      customFileName.value = file.name
    }
  }
  reader.onerror = () => message.error('读取本地图片失败')
  reader.readAsDataURL(file)
}

function clearCustomImage() {
  customDataURL.value = ''
  customFileName.value = ''
  void redrawCanvas()
}

function closeModal() {
  if (uploading.value) return
  emit('update:show', false)
}

async function handleApply() {
  const sh = props.shelf
  if (!sh || uploading.value) return
  let dataURL = customDataURL.value
  if (!dataURL) {
    const canvas = canvasRef.value
    if (!canvas) {
      message.error('封面画布尚未就绪，请稍后重试')
      return
    }
    try {
      dataURL = exportCanvasDataURL(canvas, 0.92)
    } catch {
      message.error('导出生成封面失败，请重试或从本地选择图片')
      return
    }
  }

  uploading.value = true
  try {
    await App.updateLibraryCoverImage(sh.sourceId, sh.id, dataURL)
    message.success(`已成功更换「${sh.title}」的服务端封面`)
    emit('updated')
    emit('update:show', false)
  } catch (err: any) {
    message.error(err?.message || '更换媒体库封面失败')
  } finally {
    uploading.value = false
  }
}
</script>

<template>
  <Teleport to="body">
    <Transition name="cover-modal-fade" :duration="180">
      <div v-if="show && shelf" class="cover-modal-layer">
        <div class="cover-modal-mask" @click="closeModal" />
        <div class="cover-modal-panel" role="dialog" aria-modal="true" aria-label="更换媒体库封面">
          <div class="cover-modal-head">
            <div class="head-copy">
              <div class="head-title">更换媒体库封面 · {{ shelf.title }}</div>
              <div class="head-sub">
                使用当前媒体库海报生成 16:9 艺术封面，或选择本地图片直接上传替换 {{ serverLabel }} 服务端主封面
              </div>
            </div>
            <button type="button" class="head-close" aria-label="关闭" @click="closeModal">
              <NIcon :size="18"><CloseOutline /></NIcon>
            </button>
          </div>

          <div class="cover-modal-body">
            <!-- 高清所见即所得预览 -->
            <div class="stage-section">
              <div class="stage-canvas-wrap">
                <img v-if="customDataURL" :src="customDataURL" alt="自定义封面预览" class="stage-custom-img" />
                <canvas v-else ref="canvasRef" class="stage-canvas" />
                <div v-if="rendering && !customDataURL" class="stage-loading">正在渲染高清预览...</div>
                <div v-if="customDataURL" class="stage-custom-badge">
                  <span>本地图片：{{ customFileName }}</span>
                  <button type="button" class="badge-reset" @click="clearCustomImage">切回样式生成</button>
                </div>
              </div>

              <div class="stage-toolbar">
                <div class="toolbar-left">
                  <NButton size="small" secondary :disabled="posterPool.length <= 1" @click="shufflePosters">
                    <template #icon>
                      <NIcon :size="15"><ShuffleOutline /></NIcon>
                    </template>
                    换一批海报
                  </NButton>
                  <label class="title-toggle">
                    <NSwitch v-model:value="showTitleOnCover" size="small" :disabled="Boolean(customDataURL)" />
                    <span>显示标题</span>
                  </label>
                  <label class="title-toggle">
                    <NSwitch v-model:value="showCountOnCover" size="small" :disabled="Boolean(customDataURL)" />
                    <span>显示作品数量</span>
                  </label>
                </div>
                <div class="toolbar-right">
                  <input
                    ref="fileInputRef"
                    type="file"
                    accept="image/png,image/jpeg,image/webp,image/gif"
                    class="hidden-file-input"
                    @change="handleFileChange"
                  />
                  <NButton size="small" secondary @click="triggerFilePick">
                    <template #icon>
                      <NIcon :size="15"><ImageOutline /></NIcon>
                    </template>
                    从本地选图
                  </NButton>
                </div>
              </div>

              <div v-if="showTitleOnCover && !customDataURL" class="stage-text-inputs">
                <div class="text-input-field">
                  <span class="field-label">主标题</span>
                  <NInput
                    v-model:value="customTitle"
                    size="small"
                    placeholder="输入封面主标题"
                    clearable
                  />
                </div>
                <div class="text-input-field">
                  <span class="field-label">英文副标</span>
                  <NInput
                    v-model:value="customSubtitle"
                    size="small"
                    placeholder="如 MOVIE / ANIME（留空隐藏）"
                    clearable
                  />
                </div>
              </div>
            </div>

            <!-- 艺术风格快速切换画廊 -->
            <div class="styles-section">
              <div class="styles-heading">选择生成样式</div>
              <div class="styles-grid">
                <button
                  v-for="opt in MY_MEDIA_COVER_STYLES"
                  :key="opt.id"
                  type="button"
                  class="style-item"
                  :class="{ active: !customDataURL && selectedStyle === opt.id }"
                  @click="selectStyle(opt.id)"
                >
                  <div class="style-thumb">
                    <MyMediaCoverCard
                      :shelf="previewShelf"
                      :style-mode="opt.id"
                      :posters="activePosters"
                      :ambient="activeAmbient"
                      :force-art="true"
                      :show-title="showTitleOnCover"
                      :show-count="showCountOnCover"
                      :total-count="realTotalCount"
                      :custom-subtitle="customSubtitle"
                    />
                    <span v-if="!customDataURL && selectedStyle === opt.id" class="style-check">
                      <NIcon :size="14"><CheckmarkCircleOutline /></NIcon>
                    </span>
                  </div>
                  <span class="style-name">{{ opt.label }}</span>
                </button>
              </div>
            </div>
          </div>

          <div class="cover-modal-foot">
            <span class="foot-hint">需 {{ serverLabel }} 管理员权限 · 输出分辨率 1280×720</span>
            <div class="foot-actions">
              <NButton size="small" :disabled="uploading" @click="closeModal">取消</NButton>
              <NButton size="small" type="primary" :loading="uploading" @click="handleApply">
                <template #icon>
                  <NIcon :size="15"><CloudUploadOutline /></NIcon>
                </template>
                应用到服务端
              </NButton>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.cover-modal-layer {
  position: fixed;
  inset: 0;
  z-index: 1200;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.cover-modal-mask {
  position: absolute;
  inset: 0;
  background: rgba(6, 9, 16, 0.72);
  backdrop-filter: blur(10px);
  -webkit-backdrop-filter: blur(10px);
}

.cover-modal-panel {
  position: relative;
  z-index: 1;
  width: min(760px, 94vw);
  max-height: 88vh;
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  background: var(--bg-modal-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(28px) saturate(170%);
  -webkit-backdrop-filter: blur(28px) saturate(170%);
  box-shadow: 0 28px 64px rgba(15, 23, 42, 0.24);
  overflow: hidden;
}

:root[data-appearance="dark"] .cover-modal-panel {
  box-shadow: 0 28px 64px rgba(0, 0, 0, 0.56);
}

.cover-modal-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 18px 20px 14px;
  border-bottom: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.head-copy {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.head-title {
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
  line-height: 1.3;
}

.head-sub {
  font-size: 12px;
  color: var(--ink-muted);
  line-height: 1.45;
}

.head-close {
  width: 30px;
  height: 30px;
  border: none;
  border-radius: 999px;
  background: var(--bg-nav-hover);
  color: var(--ink-muted);
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
  transition: background 0.18s ease, color 0.18s ease;
}

.head-close:hover {
  background: color-mix(in srgb, var(--ink-primary) 10%, transparent);
  color: var(--ink-primary);
}

.cover-modal-body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 16px 20px 18px;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.stage-section {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.stage-canvas-wrap {
  position: relative;
  width: min(460px, 100%);
  aspect-ratio: 16 / 9;
  margin: 0 auto;
  border-radius: 12px;
  overflow: hidden;
  background: #0d111d;
  box-shadow: 0 14px 32px rgba(0, 0, 0, 0.42);
}

.stage-canvas,
.stage-custom-img {
  width: 100%;
  height: 100%;
  display: block;
  object-fit: cover;
}

.stage-loading {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(9, 12, 20, 0.56);
  color: #ffffff;
  font-size: 12px;
  font-weight: 500;
}

.stage-custom-badge {
  position: absolute;
  left: 10px;
  right: 10px;
  bottom: 10px;
  padding: 6px 10px;
  border-radius: 8px;
  background: rgba(10, 14, 24, 0.78);
  backdrop-filter: blur(8px);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  font-size: 11.5px;
  color: rgba(255, 255, 255, 0.9);
}

.stage-custom-badge span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.badge-reset {
  border: none;
  background: rgba(255, 255, 255, 0.14);
  color: #ffffff;
  font-size: 11px;
  font-weight: 600;
  padding: 3px 8px;
  border-radius: 6px;
  cursor: pointer;
  flex-shrink: 0;
}

.badge-reset:hover {
  background: rgba(255, 255, 255, 0.24);
}

.stage-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}

.toolbar-left,
.toolbar-right {
  display: flex;
  align-items: center;
  gap: 12px;
}

.title-toggle {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12.5px;
  color: var(--ink-secondary);
  cursor: pointer;
  user-select: none;
}

.hidden-file-input {
  display: none;
}

.stage-text-inputs {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.text-input-field {
  display: flex;
  align-items: center;
  gap: 8px;
}

.field-label {
  font-size: 12px;
  color: var(--ink-secondary);
  white-space: nowrap;
  flex-shrink: 0;
}

.styles-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.styles-heading {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-secondary);
}

.styles-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}

@media (max-width: 640px) {
  .styles-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.style-item {
  border: 1.5px solid transparent;
  background: transparent;
  padding: 3px;
  border-radius: 11px;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: border-color 0.18s ease, background 0.18s ease, transform 0.18s ease;
}

.style-item:hover {
  background: var(--bg-nav-hover);
  transform: translateY(-1px);
}

.style-item.active {
  border-color: var(--accent);
  background: var(--accent-soft);
}

.style-thumb {
  position: relative;
  width: 100%;
  aspect-ratio: 16 / 9;
  border-radius: 8px;
  overflow: hidden;
  background: #0d111d;
}

.style-check {
  position: absolute;
  right: 5px;
  top: 5px;
  z-index: 6;
  width: 20px;
  height: 20px;
  border-radius: 999px;
  background: var(--accent);
  color: #ffffff;
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.35);
}

.style-name {
  font-size: 11.5px;
  font-weight: 500;
  color: var(--ink-secondary);
  line-height: 1.25;
}

.style-item.active .style-name {
  color: var(--ink-primary);
  font-weight: 600;
}

.cover-modal-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 20px;
  border-top: 1px solid var(--border-subtle);
}

.foot-hint {
  font-size: 11.5px;
  color: var(--ink-muted);
}

.foot-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.cover-modal-fade-enter-active .cover-modal-mask,
.cover-modal-fade-leave-active .cover-modal-mask {
  transition: opacity 0.18s ease;
}

.cover-modal-fade-enter-active .cover-modal-panel,
.cover-modal-fade-leave-active .cover-modal-panel {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.cover-modal-fade-enter-from .cover-modal-mask,
.cover-modal-fade-leave-to .cover-modal-mask {
  opacity: 0;
}

.cover-modal-fade-enter-from .cover-modal-panel,
.cover-modal-fade-leave-to .cover-modal-panel {
  opacity: 0;
  transform: scale(0.96) translateY(6px);
}
</style>
