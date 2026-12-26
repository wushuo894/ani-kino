<script setup lang="ts">
import { ref, watch } from 'vue'
import { NButton, NIcon, NModal, useMessage } from 'naive-ui'
import {
  CloudUploadOutline,
  CopyOutline,
  FolderOpenOutline,
  OpenOutline,
} from '@vicons/ionicons5'
import { useCopy } from '../../composables/useCopy'
import { App, type PlayerAssetGuide, type PlayerRuntimeStatus } from '../../mygo'

const props = defineProps<{
  show: boolean
  status: PlayerRuntimeStatus | null
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  'status-updated': [status: PlayerRuntimeStatus]
}>()

const message = useMessage()
const { copyText } = useCopy()

const assetGuide = ref<PlayerAssetGuide | null>(null)
const importingKind = ref<'' | 'libmpv' | 'shaders' | 'font'>('')

watch(
  () => props.show,
  async (vis) => {
    if (!vis) return
    try {
      assetGuide.value = await App.getPlayerAssetGuide()
    } catch (err: any) {
      message.error(err?.message || '获取手动下载指引失败')
    }
  },
)

async function copyGuideText(text: string, label: string) {
  if (!text) return
  const ok = await copyText(text)
  if (ok) {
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

async function handleImportShaders() {
  importingKind.value = 'shaders'
  try {
    const count = await App.importPlayerShaders()
    if (!count) return
    await refreshPlayerStatus()
    message.success(`已成功导入 ${count} 个 Anime4K 超分着色器`)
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
      <div class="manual-import-head">
        <div class="manual-import-title">
          <span>手动下载与导入资源</span>
          <span v-if="assetGuide?.platformLabel" class="manual-platform-pill">
            {{ assetGuide.platformLabel }}
          </span>
        </div>
        <div class="manual-import-sub">
          网络受限时可先用浏览器自行下载资源包，再点击对应项目的导入按钮完成离线部署
        </div>
      </div>

      <div v-if="assetGuide" class="manual-import-list">
        <!-- 1. 播放内核 -->
        <div class="manual-item-card">
          <div class="manual-item-head">
            <div class="manual-item-title-row">
              <span class="manual-item-index">1</span>
              <span class="manual-item-name">播放内核（libmpv）</span>
              <span class="guide-status-pill" :class="{ ok: status?.libmpvReady }">
                <span class="guide-status-dot" />
                {{ status?.libmpvReady ? status.libmpvVersion || '已就绪' : '未安装' }}
              </span>
            </div>
            <div class="manual-item-actions">
              <NButton
                size="small"
                secondary
                title="打开官方下载页"
                @click="openGuideUrl(assetGuide.libmpvPageUrl)"
              >
                <template #icon><NIcon><OpenOutline /></NIcon></template>
                下载页
              </NButton>
              <NButton
                size="small"
                secondary
                title="复制下载页链接"
                @click="copyGuideText(assetGuide.libmpvPageUrl, '下载页链接')"
              >
                <template #icon><NIcon><CopyOutline /></NIcon></template>
              </NButton>
              <NButton
                size="small"
                type="primary"
                :loading="importingKind === 'libmpv'"
                :disabled="importingKind !== '' && importingKind !== 'libmpv'"
                @click="handleImportLibmpv"
              >
                <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
                导入内核
              </NButton>
            </div>
          </div>

          <div
            v-if="assetGuide.os === 'linux' && assetGuide.libmpvLinuxCmd"
            class="manual-hint-bar"
            title="点击复制安装命令"
            @click="copyGuideText(assetGuide.libmpvLinuxCmd, '安装命令')"
          >
            <span class="guide-template-tag">终端命令</span>
            <span class="guide-template-code">{{ assetGuide.libmpvLinuxCmd }}</span>
            <NIcon :size="14" class="guide-template-copy"><CopyOutline /></NIcon>
          </div>
          <div
            v-else
            class="manual-hint-bar"
            title="点击复制推荐文件名"
            @click="copyGuideText(assetGuide.libmpvFileHint, '文件名特征')"
          >
            <span class="guide-template-tag">推荐文件</span>
            <span class="guide-template-code">{{ assetGuide.libmpvFileHint }}</span>
            <NIcon :size="14" class="guide-template-copy"><CopyOutline /></NIcon>
          </div>
          <div class="manual-item-desc">{{ assetGuide.libmpvAcceptHint }}</div>
        </div>

        <!-- 2. Anime4K 超分着色器 -->
        <div class="manual-item-card">
          <div class="manual-item-head">
            <div class="manual-item-title-row">
              <span class="manual-item-index">2</span>
              <span class="manual-item-name">Anime4K 超分着色器</span>
              <span class="guide-status-pill" :class="{ ok: status?.shadersReady }">
                <span class="guide-status-dot" />
                {{ status?.shadersReady ? `${status.shaderCount} 个 GLSL` : '未安装' }}
              </span>
            </div>
            <div class="manual-item-actions">
              <NButton
                size="small"
                secondary
                title="浏览器直接下载"
                @click="openGuideUrl(assetGuide.shaderDownloadUrl)"
              >
                <template #icon><NIcon><OpenOutline /></NIcon></template>
                下载
              </NButton>
              <NButton
                size="small"
                secondary
                title="复制官方直链"
                @click="copyGuideText(assetGuide.shaderDownloadUrl, '着色器下载链接')"
              >
                <template #icon><NIcon><CopyOutline /></NIcon></template>
              </NButton>
              <NButton
                size="small"
                type="primary"
                :loading="importingKind === 'shaders'"
                :disabled="importingKind !== '' && importingKind !== 'shaders'"
                @click="handleImportShaders"
              >
                <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
                导入着色器
              </NButton>
            </div>
          </div>

          <div
            class="manual-hint-bar"
            title="点击复制直链地址"
            @click="copyGuideText(assetGuide.shaderDownloadUrl, '着色器下载链接')"
          >
            <span class="guide-template-tag">官方直链</span>
            <span class="guide-template-code">{{ assetGuide.shaderFileHint }}</span>
            <NIcon :size="14" class="guide-template-copy"><CopyOutline /></NIcon>
          </div>
          <div class="manual-item-desc">{{ assetGuide.shaderAcceptHint }}</div>
        </div>

        <!-- 3. 字幕兜底字体 -->
        <div class="manual-item-card">
          <div class="manual-item-head">
            <div class="manual-item-title-row">
              <span class="manual-item-index">3</span>
              <span class="manual-item-name">字幕兜底字体（思源黑体）</span>
              <span class="guide-status-pill" :class="{ ok: status?.fontReady }">
                <span class="guide-status-dot" />
                {{ status?.fontReady ? '已安装' : '未安装' }}
              </span>
            </div>
            <div class="manual-item-actions">
              <NButton
                size="small"
                secondary
                title="浏览器直接下载"
                @click="openGuideUrl(assetGuide.fontDownloadUrl)"
              >
                <template #icon><NIcon><OpenOutline /></NIcon></template>
                下载
              </NButton>
              <NButton
                size="small"
                secondary
                title="复制字体直链"
                @click="copyGuideText(assetGuide.fontDownloadUrl, '字体下载链接')"
              >
                <template #icon><NIcon><CopyOutline /></NIcon></template>
              </NButton>
              <NButton
                size="small"
                type="primary"
                :loading="importingKind === 'font'"
                :disabled="importingKind !== '' && importingKind !== 'font'"
                @click="handleImportFont"
              >
                <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
                导入字体
              </NButton>
            </div>
          </div>

          <div
            class="manual-hint-bar"
            title="点击复制字体下载链接"
            @click="copyGuideText(assetGuide.fontDownloadUrl, '字体下载链接')"
          >
            <span class="guide-template-tag">官方直链</span>
            <span class="guide-template-code">{{ assetGuide.fontFileHint }}</span>
            <NIcon :size="14" class="guide-template-copy"><CopyOutline /></NIcon>
          </div>
          <div class="manual-item-desc">{{ assetGuide.fontAcceptHint }}</div>
        </div>
      </div>

      <div class="manual-import-foot">
        <NButton size="small" secondary @click="handleOpenRuntimeDir">
          <template #icon><NIcon><FolderOpenOutline /></NIcon></template>
          打开资源目录
        </NButton>
        <NButton size="small" secondary @click="emit('update:show', false)">
          完成
        </NButton>
      </div>
    </div>
  </NModal>
</template>

<style scoped>
.manual-import-modal {
  width: min(680px, calc(100vw - 48px));
  max-height: calc(100vh - 80px);
  border-radius: 18px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface-strong);
  backdrop-filter: blur(28px);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.5);
  display: flex;
  flex-direction: column;
  overflow: hidden;
  user-select: none;
}

.manual-import-head {
  flex-shrink: 0;
  padding: 18px 22px 14px;
  border-bottom: 1px solid var(--border-subtle);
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

.manual-import-sub {
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.5;
  color: var(--ink-muted);
}

.manual-import-list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 14px 22px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.manual-import-list::-webkit-scrollbar {
  display: none;
}

.manual-item-card {
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.manual-item-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.manual-item-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex-wrap: wrap;
}

.manual-item-index {
  width: 20px;
  height: 20px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 11px;
  font-weight: 700;
  background: var(--accent-soft);
  color: var(--accent);
  flex-shrink: 0;
}

.manual-item-name {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink-primary);
}

.manual-item-desc {
  font-size: 11.5px;
  line-height: 1.4;
  color: var(--ink-muted);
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

.manual-hint-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 10px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  cursor: pointer;
  transition: border-color 0.15s ease;
}

.manual-hint-bar:hover {
  border-color: var(--accent-border);
}

.guide-template-tag {
  flex-shrink: 0;
  font-size: 10.5px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: 5px;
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

.guide-template-copy {
  flex-shrink: 0;
  color: var(--ink-muted);
  transition: color 0.15s ease;
}

.manual-hint-bar:hover .guide-template-copy {
  color: var(--accent);
}

.manual-item-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.manual-import-foot {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 22px;
  border-top: 1px solid var(--border-subtle);
  background: var(--bg-surface);
}
</style>
