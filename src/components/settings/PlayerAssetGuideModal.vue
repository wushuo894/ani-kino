<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NButton, NIcon, NModal, useMessage } from 'naive-ui'
import {
  CheckmarkCircle,
  CheckmarkOutline,
  CloseOutline,
  CloudUploadOutline,
  CopyOutline,
  CubeOutline,
  FilmOutline,
  FolderOpenOutline,
  OpenOutline,
  SparklesOutline,
  TextOutline,
} from '@vicons/ionicons5'
import { useCopy } from '../../composables/useCopy'
import { App, type PlayerAssetGuide, type PlayerRuntimeStatus } from '../../mygo'

const props = defineProps<{
  show: boolean
  status: PlayerRuntimeStatus | null
  isAvPlayer?: boolean
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  'status-updated': [status: PlayerRuntimeStatus]
}>()

const message = useMessage()
const { copyText } = useCopy()

const assetGuide = ref<PlayerAssetGuide | null>(null)
const loadingGuide = ref(false)
const importingKind = ref<'' | 'libmpv' | 'ffmpeg' | 'shaders' | 'font'>('')
const scopeTab = ref<'recommended' | 'all'>('recommended')
const copiedKey = ref('')
let copiedTimer: ReturnType<typeof setTimeout> | null = null

watch(
  () => props.show,
  async (vis) => {
    if (!vis) return
    scopeTab.value = props.isAvPlayer ? 'recommended' : 'all'
    loadingGuide.value = !assetGuide.value
    try {
      assetGuide.value = await App.getPlayerAssetGuide()
    } catch (err: any) {
      message.error(err?.message || '获取手动下载指引失败')
    } finally {
      loadingGuide.value = false
    }
  },
)

const showAllCards = computed(() => !props.isAvPlayer || scopeTab.value === 'all')

const summaryInfo = computed(() => {
  const st = props.status
  if (!st) return { ready: 0, total: showAllCards.value ? 4 : 2, allReady: false }
  const flags = showAllCards.value
    ? [st.libmpvReady, st.ffmpegReady, st.shadersReady, st.fontReady]
    : [st.ffmpegReady, st.fontReady]
  const ready = flags.filter(Boolean).length
  return { ready, total: flags.length, allReady: ready === flags.length }
})

async function copyGuideText(key: string, text: string, label: string) {
  if (!text) return
  const ok = await copyText(text)
  if (ok) {
    copiedKey.value = key
    if (copiedTimer) clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => {
      if (copiedKey.value === key) copiedKey.value = ''
    }, 1500)
    message.success(`已复制${label}`)
  } else {
    message.error(`复制${label}失败`)
  }
}

async function openGuideUrl(url: string) {
  if (!url) return
  try {
    await App.openExternalURL(url)
  } catch (err: any) {
    message.error(err?.message || '打开链接失败')
  }
}

async function refreshPlayerStatus() {
  const st = await App.getPlayerStatus()
  emit('status-updated', st)
}

async function handleImportLibmpv() {
  importingKind.value = 'libmpv'
  try {
    const importedPath = await App.importPlayerLibmpv()
    if (!importedPath) return
    await refreshPlayerStatus()
    message.success('播放内核导入成功，已就绪')
  } catch (err: any) {
    message.error(err?.message || '导入播放内核失败')
  } finally {
    importingKind.value = ''
  }
}

async function handleImportFFmpeg() {
  importingKind.value = 'ffmpeg'
  try {
    const importedPath = await App.importPlayerFFmpeg()
    if (!importedPath) return
    await refreshPlayerStatus()
    message.success('FFmpeg 媒体组件导入并自检通过')
  } catch (err: any) {
    message.error(err?.message || '导入 FFmpeg 失败')
  } finally {
    importingKind.value = ''
  }
}

async function handleImportShaders() {
  importingKind.value = 'shaders'
  try {
    const count = await App.importPlayerShaders()
    if (!count) return
    await refreshPlayerStatus()
    message.success(`已导入 ${count} 个 Anime4K 超分着色器`)
  } catch (err: any) {
    message.error(err?.message || '导入超分着色器失败')
  } finally {
    importingKind.value = ''
  }
}

async function handleImportFont() {
  importingKind.value = 'font'
  try {
    const fontName = await App.importPlayerFont()
    if (!fontName) return
    await refreshPlayerStatus()
    message.success(`兜底字幕字体导入成功（${fontName}）`)
  } catch (err: any) {
    message.error(err?.message || '导入兜底字体失败')
  } finally {
    importingKind.value = ''
  }
}

async function handleOpenRuntimeDir() {
  try {
    await App.openRuntimeDirectory()
  } catch (err: any) {
    message.error(err?.message || '打开资源目录失败')
  }
}
</script>

<template>
  <NModal
    :show="show"
    :mask-closable="true"
    :animated="false"
    transform-origin="center"
    @update:show="(v) => emit('update:show', v)"
  >
    <div class="manual-import-modal">
      <!-- 顶部标题栏 -->
      <div class="manual-import-head">
        <div class="manual-head-top">
          <div class="manual-import-title">
            <span>离线资源与手动导入</span>
            <span v-if="assetGuide?.platformLabel" class="manual-platform-pill">
              {{ assetGuide.platformLabel }}
            </span>
            <span class="manual-summary-pill" :class="{ ok: summaryInfo.allReady }">
              <NIcon v-if="summaryInfo.allReady" :size="12"><CheckmarkCircle /></NIcon>
              <span v-else class="summary-dot" />
              <span>已就绪 {{ summaryInfo.ready }} / {{ summaryInfo.total }}</span>
            </span>
          </div>

          <button
            type="button"
            class="manual-close-btn"
            aria-label="关闭"
            @click="emit('update:show', false)"
          >
            <NIcon :size="17"><CloseOutline /></NIcon>
          </button>
        </div>

        <div class="manual-head-bottom">
          <p class="manual-import-sub">
            网络受限时可用浏览器下载对应压缩包或文件，再点击下方按钮完成离线部署与自动校验
          </p>

          <div v-if="isAvPlayer" class="scope-segment" role="tablist" aria-label="组件筛选">
            <button
              type="button"
              role="tab"
              class="scope-seg-btn"
              :class="{ active: scopeTab === 'recommended' }"
              @click="scopeTab = 'recommended'"
            >
              AVPlayer 所需
            </button>
            <button
              type="button"
              role="tab"
              class="scope-seg-btn"
              :class="{ active: scopeTab === 'all' }"
              @click="scopeTab = 'all'"
            >
              全部组件
            </button>
          </div>
        </div>
      </div>

      <!-- 加载占位 -->
      <div v-if="loadingGuide && !assetGuide" class="manual-loading">
        <div class="skeleton-card" />
        <div class="skeleton-card" />
      </div>

      <!-- 资源卡片列表 -->
      <div v-else-if="assetGuide" class="manual-import-list">
        <!-- FFmpeg 媒体组件（双内核通用，AVPlayer 模式下置顶） -->
        <div class="manual-item-card" :class="{ ready: status?.ffmpegReady }">
          <div class="card-header">
            <div class="card-icon ffmpeg">
              <NIcon :size="18"><FilmOutline /></NIcon>
            </div>
            <div class="card-meta">
              <div class="card-title-row">
                <span class="card-name">FFmpeg 媒体组件</span>
                <span class="guide-status-pill" :class="{ ok: status?.ffmpegReady }">
                  <span class="guide-status-dot" />
                  {{ status?.ffmpegReady ? (status.ffmpegBundled ? '内置就绪' : '系统就绪') : '未安装' }}
                </span>
              </div>
              <div class="card-purpose">
                用于 MKV 播放、图形字幕解码与双内核进度条缩略图预览
              </div>
            </div>
          </div>

          <div v-if="assetGuide.ffmpegDownloadUrl" class="link-rows">
            <div
              class="manual-hint-bar"
              title="点击复制 FFmpeg 下载直链"
              @click="copyGuideText('ffmpeg', assetGuide.ffmpegDownloadUrl, 'FFmpeg 下载链接')"
            >
              <span class="guide-template-tag">ffmpeg</span>
              <span class="guide-template-code">{{ assetGuide.ffmpegProbeUrl ? 'ffmpeg.zip（静态构建）' : assetGuide.ffmpegFileHint }}</span>
              <span class="hint-actions" @click.stop>
                <button
                  type="button"
                  class="hint-mini-btn"
                  title="浏览器打开下载"
                  @click="openGuideUrl(assetGuide.ffmpegDownloadUrl)"
                >
                  <NIcon :size="13"><OpenOutline /></NIcon>
                  <span>下载</span>
                </button>
                <button
                  type="button"
                  class="hint-mini-btn"
                  :class="{ copied: copiedKey === 'ffmpeg' }"
                  title="复制下载链接"
                  @click="copyGuideText('ffmpeg', assetGuide.ffmpegDownloadUrl, 'FFmpeg 下载链接')"
                >
                  <NIcon :size="13">
                    <CheckmarkOutline v-if="copiedKey === 'ffmpeg'" />
                    <CopyOutline v-else />
                  </NIcon>
                </button>
              </span>
            </div>

            <div
              v-if="assetGuide.ffmpegProbeUrl"
              class="manual-hint-bar"
              title="点击复制 ffprobe 下载直链"
              @click="copyGuideText('ffprobe', assetGuide.ffmpegProbeUrl, 'ffprobe 下载链接')"
            >
              <span class="guide-template-tag">ffprobe</span>
              <span class="guide-template-code">ffprobe.zip（轨道探测必需）</span>
              <span class="hint-actions" @click.stop>
                <button
                  type="button"
                  class="hint-mini-btn"
                  title="浏览器打开下载"
                  @click="openGuideUrl(assetGuide.ffmpegProbeUrl)"
                >
                  <NIcon :size="13"><OpenOutline /></NIcon>
                  <span>下载</span>
                </button>
                <button
                  type="button"
                  class="hint-mini-btn"
                  :class="{ copied: copiedKey === 'ffprobe' }"
                  title="复制下载链接"
                  @click="copyGuideText('ffprobe', assetGuide.ffmpegProbeUrl, 'ffprobe 下载链接')"
                >
                  <NIcon :size="13">
                    <CheckmarkOutline v-if="copiedKey === 'ffprobe'" />
                    <CopyOutline v-else />
                  </NIcon>
                </button>
              </span>
            </div>
          </div>

          <div class="card-footer">
            <span class="manual-item-desc">{{ assetGuide.ffmpegAcceptHint }}</span>
            <NButton
              size="small"
              :type="status?.ffmpegReady ? 'default' : 'primary'"
              :secondary="Boolean(status?.ffmpegReady)"
              :loading="importingKind === 'ffmpeg'"
              :disabled="importingKind !== '' && importingKind !== 'ffmpeg'"
              @click="handleImportFFmpeg"
            >
              <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
              {{ status?.ffmpegReady ? '重新导入' : '导入 FFmpeg' }}
            </NButton>
          </div>
        </div>

        <!-- 字幕兜底字体（双内核通用） -->
        <div class="manual-item-card" :class="{ ready: status?.fontReady }">
          <div class="card-header">
            <div class="card-icon font">
              <NIcon :size="18"><TextOutline /></NIcon>
            </div>
            <div class="card-meta">
              <div class="card-title-row">
                <span class="card-name">字幕兜底字体（思源黑体）</span>
                <span class="guide-status-pill" :class="{ ok: status?.fontReady }">
                  <span class="guide-status-dot" />
                  {{ status?.fontReady ? '已安装' : '未安装' }}
                </span>
              </div>
              <div class="card-purpose">
                防止 ASS 番剧字幕缺少中文字体时出现方框乱码
              </div>
            </div>
          </div>

          <div
            class="manual-hint-bar"
            title="点击复制字体下载链接"
            @click="copyGuideText('font', assetGuide.fontDownloadUrl, '字体下载链接')"
          >
            <span class="guide-template-tag">官方直链</span>
            <span class="guide-template-code">{{ assetGuide.fontFileHint }}</span>
            <span class="hint-actions" @click.stop>
              <button
                type="button"
                class="hint-mini-btn"
                title="浏览器直接下载"
                @click="openGuideUrl(assetGuide.fontDownloadUrl)"
              >
                <NIcon :size="13"><OpenOutline /></NIcon>
                <span>下载</span>
              </button>
              <button
                type="button"
                class="hint-mini-btn"
                :class="{ copied: copiedKey === 'font' }"
                title="复制字体下载链接"
                @click="copyGuideText('font', assetGuide.fontDownloadUrl, '字体下载链接')"
              >
                <NIcon :size="13">
                  <CheckmarkOutline v-if="copiedKey === 'font'" />
                  <CopyOutline v-else />
                </NIcon>
              </button>
            </span>
          </div>

          <div class="card-footer">
            <span class="manual-item-desc">{{ assetGuide.fontAcceptHint }}</span>
            <NButton
              size="small"
              :type="status?.fontReady ? 'default' : 'primary'"
              :secondary="Boolean(status?.fontReady)"
              :loading="importingKind === 'font'"
              :disabled="importingKind !== '' && importingKind !== 'font'"
              @click="handleImportFont"
            >
              <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
              {{ status?.fontReady ? '重新导入' : '导入字体' }}
            </NButton>
          </div>
        </div>

        <!-- libmpv 播放内核 -->
        <div v-if="showAllCards" class="manual-item-card" :class="{ ready: status?.libmpvReady }">
          <div class="card-header">
            <div class="card-icon mpv">
              <NIcon :size="18"><CubeOutline /></NIcon>
            </div>
            <div class="card-meta">
              <div class="card-title-row">
                <span class="card-name">libmpv 播放内核</span>
                <span class="guide-status-pill" :class="{ ok: status?.libmpvReady }">
                  <span class="guide-status-dot" />
                  {{ status?.libmpvReady ? status.libmpvVersion || '已就绪' : '未安装' }}
                </span>
              </div>
              <div class="card-purpose">
                支持 Anime4K 超分、HDR 色调映射、双字幕与更广格式兼容
              </div>
            </div>
          </div>

          <div
            v-if="assetGuide.os === 'linux' && assetGuide.libmpvLinuxCmd"
            class="manual-hint-bar"
            title="点击复制安装命令"
            @click="copyGuideText('libmpv-cmd', assetGuide.libmpvLinuxCmd, '安装命令')"
          >
            <span class="guide-template-tag">终端命令</span>
            <span class="guide-template-code">{{ assetGuide.libmpvLinuxCmd }}</span>
            <span class="hint-actions" @click.stop>
              <button
                type="button"
                class="hint-mini-btn"
                :class="{ copied: copiedKey === 'libmpv-cmd' }"
                title="复制命令"
                @click="copyGuideText('libmpv-cmd', assetGuide.libmpvLinuxCmd, '安装命令')"
              >
                <NIcon :size="13">
                  <CheckmarkOutline v-if="copiedKey === 'libmpv-cmd'" />
                  <CopyOutline v-else />
                </NIcon>
                <span>{{ copiedKey === 'libmpv-cmd' ? '已复制' : '复制' }}</span>
              </button>
            </span>
          </div>
          <div
            v-else
            class="manual-hint-bar"
            title="点击复制推荐文件名"
            @click="copyGuideText('libmpv', assetGuide.libmpvPageUrl, '下载页链接')"
          >
            <span class="guide-template-tag">推荐文件</span>
            <span class="guide-template-code">{{ assetGuide.libmpvFileHint }}</span>
            <span class="hint-actions" @click.stop>
              <button
                type="button"
                class="hint-mini-btn"
                title="打开官方发布页"
                @click="openGuideUrl(assetGuide.libmpvPageUrl)"
              >
                <NIcon :size="13"><OpenOutline /></NIcon>
                <span>下载页</span>
              </button>
              <button
                type="button"
                class="hint-mini-btn"
                :class="{ copied: copiedKey === 'libmpv' }"
                title="复制下载页链接"
                @click="copyGuideText('libmpv', assetGuide.libmpvPageUrl, '下载页链接')"
              >
                <NIcon :size="13">
                  <CheckmarkOutline v-if="copiedKey === 'libmpv'" />
                  <CopyOutline v-else />
                </NIcon>
              </button>
            </span>
          </div>

          <div class="card-footer">
            <span class="manual-item-desc">{{ assetGuide.libmpvAcceptHint }}</span>
            <NButton
              size="small"
              :type="status?.libmpvReady ? 'default' : 'primary'"
              :secondary="Boolean(status?.libmpvReady)"
              :loading="importingKind === 'libmpv'"
              :disabled="importingKind !== '' && importingKind !== 'libmpv'"
              @click="handleImportLibmpv"
            >
              <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
              {{ status?.libmpvReady ? '重新导入' : '导入内核' }}
            </NButton>
          </div>
        </div>

        <!-- Anime4K 超分着色器 -->
        <div v-if="showAllCards" class="manual-item-card" :class="{ ready: status?.shadersReady }">
          <div class="card-header">
            <div class="card-icon shader">
              <NIcon :size="18"><SparklesOutline /></NIcon>
            </div>
            <div class="card-meta">
              <div class="card-title-row">
                <span class="card-name">Anime4K 超分着色器</span>
                <span class="guide-status-pill" :class="{ ok: status?.shadersReady }">
                  <span class="guide-status-dot" />
                  {{ status?.shadersReady ? `${status.shaderCount} 个 GLSL` : '未安装' }}
                </span>
              </div>
              <div class="card-purpose">
                为 libmpv 提供实时动漫线条锐化与高清超分滤镜
              </div>
            </div>
          </div>

          <div
            class="manual-hint-bar"
            title="点击复制着色器下载直链"
            @click="copyGuideText('shaders', assetGuide.shaderDownloadUrl, '着色器下载链接')"
          >
            <span class="guide-template-tag">官方直链</span>
            <span class="guide-template-code">{{ assetGuide.shaderFileHint }}</span>
            <span class="hint-actions" @click.stop>
              <button
                type="button"
                class="hint-mini-btn"
                title="浏览器直接下载"
                @click="openGuideUrl(assetGuide.shaderDownloadUrl)"
              >
                <NIcon :size="13"><OpenOutline /></NIcon>
                <span>下载</span>
              </button>
              <button
                type="button"
                class="hint-mini-btn"
                :class="{ copied: copiedKey === 'shaders' }"
                title="复制直链"
                @click="copyGuideText('shaders', assetGuide.shaderDownloadUrl, '着色器下载链接')"
              >
                <NIcon :size="13">
                  <CheckmarkOutline v-if="copiedKey === 'shaders'" />
                  <CopyOutline v-else />
                </NIcon>
              </button>
            </span>
          </div>

          <div class="card-footer">
            <span class="manual-item-desc">{{ assetGuide.shaderAcceptHint }}</span>
            <NButton
              size="small"
              :type="status?.shadersReady ? 'default' : 'primary'"
              :secondary="Boolean(status?.shadersReady)"
              :loading="importingKind === 'shaders'"
              :disabled="importingKind !== '' && importingKind !== 'shaders'"
              @click="handleImportShaders"
            >
              <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
              {{ status?.shadersReady ? '重新导入' : '导入着色器' }}
            </NButton>
          </div>
        </div>
      </div>

      <!-- 底部操作栏 -->
      <div class="manual-import-foot">
        <div class="foot-left">
          <NButton size="small" secondary @click="handleOpenRuntimeDir">
            <template #icon><NIcon><FolderOpenOutline /></NIcon></template>
            打开资源目录
          </NButton>
          <span v-if="assetGuide?.runtimeDir" class="foot-dir-hint" :title="assetGuide.runtimeDir">
            {{ assetGuide.runtimeDir }}
          </span>
        </div>
        <NButton size="small" type="primary" secondary @click="emit('update:show', false)">
          完成
        </NButton>
      </div>
    </div>
  </NModal>
</template>

<style scoped>
.manual-import-modal {
  width: min(700px, calc(100vw - 44px));
  max-height: calc(100vh - 76px);
  border-radius: 20px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  box-shadow: 0 28px 72px rgba(0, 0, 0, 0.48);
  display: flex;
  flex-direction: column;
  overflow: hidden;
  user-select: none;
}

.manual-import-head {
  flex-shrink: 0;
  padding: 18px 22px 14px;
  border-bottom: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.manual-head-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.manual-import-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
}

.manual-platform-pill {
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background: var(--accent-soft);
  color: var(--accent);
}

.manual-summary-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  color: #f59e0b;
  background: rgba(245, 158, 11, 0.14);
}

.manual-summary-pill.ok {
  color: #34d399;
  background: rgba(52, 211, 153, 0.14);
}

.summary-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
}

.manual-close-btn {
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
  flex-shrink: 0;
  transition: background 0.15s ease, color 0.15s ease;
}

.manual-close-btn:hover {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.manual-head-bottom {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.manual-import-sub {
  margin: 0;
  font-size: 12px;
  line-height: 1.5;
  color: var(--ink-muted);
}

.scope-segment {
  display: inline-flex;
  align-items: center;
  padding: 2px;
  border-radius: 9px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  flex-shrink: 0;
}

.scope-seg-btn {
  height: 24px;
  padding: 0 10px;
  border: none;
  border-radius: 7px;
  background: transparent;
  color: var(--ink-muted);
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease;
}

.scope-seg-btn.active {
  background: var(--bg-surface-strong);
  color: var(--ink-primary);
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.16);
}

.manual-loading {
  padding: 16px 22px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.skeleton-card {
  height: 126px;
  border-radius: 14px;
  background: var(--bg-nav-hover);
  opacity: 0.6;
}

.manual-import-list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 16px 22px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.manual-import-list::-webkit-scrollbar {
  width: 6px;
}

.manual-import-list::-webkit-scrollbar-thumb {
  border-radius: 999px;
  background: var(--border-subtle);
}

.manual-item-card {
  padding: 14px 16px;
  border-radius: 14px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  display: flex;
  flex-direction: column;
  gap: 10px;
  transition: border-color 0.18s ease, box-shadow 0.18s ease;
}

.manual-item-card:hover {
  border-color: var(--border-strong);
}

.manual-item-card.ready {
  border-color: rgba(52, 211, 153, 0.28);
}

.card-header {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}

.card-icon {
  width: 36px;
  height: 36px;
  border-radius: 10px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.card-icon.ffmpeg {
  background: rgba(56, 189, 248, 0.14);
  color: #38bdf8;
}

.card-icon.font {
  background: rgba(167, 139, 250, 0.14);
  color: #a78bfa;
}

.card-icon.mpv {
  background: var(--accent-soft);
  color: var(--accent);
}

.card-icon.shader {
  background: rgba(251, 191, 36, 0.14);
  color: #fbbf24;
}

.card-meta {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.card-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.card-name {
  font-size: 14px;
  font-weight: 650;
  color: var(--ink-primary);
}

.card-purpose {
  font-size: 12px;
  color: var(--ink-muted);
  line-height: 1.45;
}

.guide-status-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  color: var(--ink-muted);
  background: var(--bg-nav-hover);
}

.guide-status-pill.ok {
  color: #34d399;
  background: rgba(52, 211, 153, 0.14);
}

.guide-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
}

.link-rows {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.manual-hint-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px 6px 10px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  cursor: pointer;
  transition: border-color 0.15s ease, background 0.15s ease;
}

.manual-hint-bar:hover {
  border-color: var(--accent-border);
}

.guide-template-tag {
  flex-shrink: 0;
  font-size: 10.5px;
  font-weight: 650;
  padding: 2px 7px;
  border-radius: 6px;
  background: var(--accent-soft);
  color: var(--accent);
}

.guide-template-code {
  flex: 1;
  min-width: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: var(--ink-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hint-actions {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.hint-mini-btn {
  height: 24px;
  padding: 0 8px;
  border-radius: 6px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--ink-secondary);
  font-size: 11.5px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  transition: border-color 0.15s ease, color 0.15s ease, background 0.15s ease;
}

.hint-mini-btn:hover {
  border-color: var(--accent-border);
  color: var(--accent);
}

.hint-mini-btn.copied {
  border-color: rgba(52, 211, 153, 0.4);
  color: #34d399;
}

.card-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-top: 2px;
}

.manual-item-desc {
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--ink-muted);
  flex: 1;
  min-width: 0;
}

.manual-import-foot {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 22px;
  border-top: 1px solid var(--border-subtle);
  background: var(--bg-surface);
}

.foot-left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex: 1;
}

.foot-dir-hint {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11px;
  color: var(--ink-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
