<script setup lang="ts">
import { computed } from 'vue'
import { NButton, NIcon, NInput, NProgress, NSlider, NSwitch } from 'naive-ui'
import { CloudDownloadOutline, CloudUploadOutline, TrashOutline } from '@vicons/ionicons5'
import { App, type AppSettings, type PlayerRuntimeStatus } from '../../mygo'
import { hdrModeOptions, resolveHDRMode, type HDRMode } from '../../utils/playbackHDR'

const props = defineProps<{
  settings: AppSettings
  status: PlayerRuntimeStatus | null
  clearingAssets: boolean
}>()

const emit = defineEmits<{
  'start-download': []
  'open-manual-import': []
  'confirm-clear-assets': []
}>()

const anime4kOptions = [
  { id: 'off', label: '关闭' },
  { id: 'fast', label: '轻量' },
  { id: 'hq', label: '高清' },
]

const engineOptions = [
  { id: 'libmpv', label: 'libmpv' },
  { id: 'avplayer', label: 'AVPlayer' },
]
// 修改待保存的首选内核，当前播放仍由实际内核完成。
const prefersAVPlayer = computed(() => props.settings.playbackEngine === 'avplayer')

const hwdecOptions = [
  { id: 'auto-safe', label: '自动安全' },
  { id: 'auto-copy', label: '显存拷贝' },
  { id: 'no', label: '软解' },
]

const aspectOptions = [
  { id: 'auto', label: '原比例' },
  { id: 'fill', label: '裁剪铺满' },
  { id: 'stretch', label: '拉伸' },
]

const hdrMode = computed(() => resolveHDRMode(props.settings.hdrMode, props.settings.hdrToneMapping))
const hdrDescription = computed(() => hdrModeOptions.find(option => option.id === hdrMode.value)?.description)

// 同步旧版开关，设置在不同版本间迁移时仍能正确读取。
function selectHDRMode(mode: HDRMode) {
  props.settings.hdrMode = mode
  props.settings.hdrToneMapping = mode === 'tone-map'
}

const runtimeSummary = computed(() => {
  const st = props.status
  if (!st) return '正在检测内置播放引擎与资源状态...'
  const readyCount = [st.libmpvReady, st.shadersReady, st.fontReady].filter(Boolean).length
  if (readyCount === 3) {
    return '播放内核、超分着色器与兜底字体已全部就绪'
  }
  if (readyCount > 0) {
    return `已就绪 ${readyCount} / 3 项资源，可一键补齐或手动导入`
  }
  return '尚未安装 libmpv 资源，可一键下载或手动导入'
})

async function pickLibmpv() {
  const picked = await App.pickLibmpvFile()
  if (picked) {
    props.settings.libmpvPath = picked
  }
}

function resetVideoColors() {
  props.settings.videoBrightness = 0
  props.settings.videoContrast = 0
  props.settings.videoSaturation = 0
  props.settings.videoGamma = 0
}
</script>

<template>
  <section class="setting-pane">
    <div class="pane-head">
      <h2>内核与画质</h2>
      <p>管理内置播放引擎、Anime4K 超分着色器与画质解码开关</p>
    </div>

    <div v-if="status?.avPlayerAvailable" class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">首选播放内核</div>
          <div class="row-sub">
            保存后，下次起播生效。{{ prefersAVPlayer ? 'AVPlayer 可使用 libass 渲染 ASS/SSA 特效，并通过 FFmpeg 显示图形字幕。不会自动切换内核，如需播放不受支持的片源请手动切回 libmpv。' : 'libmpv 支持 Anime4K、外挂字幕与更多媒体格式。' }}
          </div>
        </div>
        <div class="lang-segment" role="group" aria-label="首选播放内核">
          <button
            v-for="engine in engineOptions"
            :key="engine.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.playbackEngine || 'libmpv') === engine.id }"
            :aria-pressed="(settings.playbackEngine || 'libmpv') === engine.id"
            @click="settings.playbackEngine = engine.id"
          >
            {{ engine.label }}
          </button>
        </div>
      </div>
    </div>

    <!-- 运行时状态卡 -->
    <div class="group-box">
      <div class="runtime-panel">
        <div class="runtime-header">
          <div class="runtime-title-wrap">
            <div class="runtime-heading">libmpv 内核与资源</div>
            <div class="runtime-sub" :title="status?.libmpvPath || ''">
              {{ runtimeSummary }}
            </div>
          </div>

          <div class="runtime-actions">
            <button
              type="button"
              class="runtime-btn primary"
              :disabled="status?.downloading"
              @click="emit('start-download')"
            >
              <NIcon :size="15"><CloudDownloadOutline /></NIcon>
              <span>
                {{
                  status?.downloading
                    ? '下载中...'
                    : status?.libmpvReady && status?.shadersReady && status?.fontReady
                      ? '检查 / 补齐'
                      : status?.libmpvReady || status?.shadersReady || status?.fontReady
                        ? '补齐缺失'
                        : '一键下载'
                }}
              </span>
            </button>

            <button
              v-if="!status?.downloading"
              type="button"
              class="runtime-btn secondary"
              title="自行下载离线安装包并手动导入"
              @click="emit('open-manual-import')"
            >
              <NIcon :size="15"><CloudUploadOutline /></NIcon>
              <span>手动导入</span>
            </button>

            <button
              v-if="status?.downloading"
              type="button"
              class="runtime-btn danger"
              @click="App.cancelPlayerDownload()"
            >
              取消
            </button>

            <button
              v-else-if="status?.libmpvReady || status?.shadersReady || status?.fontReady"
              type="button"
              class="runtime-btn danger icon-only"
              :disabled="clearingAssets"
              title="删除已下载的内核与资源"
              aria-label="删除已下载的内核与资源"
              @click="emit('confirm-clear-assets')"
            >
              <NIcon :size="15"><TrashOutline /></NIcon>
            </button>
          </div>
        </div>

        <div class="runtime-metrics">
          <button
            type="button"
            class="metric-tile"
            :class="{ ready: status?.libmpvReady }"
            :title="status?.libmpvPath ? `当前路径：${status.libmpvPath}（点击手动导入）` : '点击查看手动下载与导入指引'"
            @click="emit('open-manual-import')"
          >
            <div class="metric-label">
              <span class="metric-dot" />
              <span>播放内核</span>
            </div>
            <div class="metric-val">
              {{ status?.libmpvReady ? status.libmpvVersion || '已就绪' : '未安装' }}
            </div>
          </button>

          <button
            type="button"
            class="metric-tile"
            :class="{ ready: status?.shadersReady }"
            title="点击查看 Anime4K 着色器手动下载与导入指引"
            @click="emit('open-manual-import')"
          >
            <div class="metric-label">
              <span class="metric-dot" />
              <span>超分着色器</span>
            </div>
            <div class="metric-val">
              {{ status?.shadersReady ? `${status.shaderCount} 个 GLSL` : '未安装' }}
            </div>
          </button>

          <button
            type="button"
            class="metric-tile"
            :class="{ ready: status?.fontReady }"
            title="点击查看字幕兜底字体手动下载与导入指引"
            @click="emit('open-manual-import')"
          >
            <div class="metric-label">
              <span class="metric-dot" />
              <span>字幕兜底字体</span>
            </div>
            <div class="metric-val">
              {{ status?.fontReady ? '已安装' : '未安装' }}
            </div>
          </button>
        </div>

        <div v-if="!status?.downloading && status?.downloadError" class="runtime-error-bar">
          <span class="runtime-error-text">{{ status.downloadError }}</span>
          <button type="button" class="runtime-error-link" @click="emit('open-manual-import')">
            改用手动导入
          </button>
        </div>
      </div>

      <div v-if="status?.downloading" class="dl-bar">
        <div class="dl-stage">{{ status.downloadStage }}</div>
        <NProgress type="line" :percentage="status.downloadProgress" :show-indicator="true" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">自定义动态库路径</div>
          <div class="row-sub">留空则自动使用应用内置下载的播放内核</div>
        </div>
        <div class="row-control wide">
          <NInput v-model:value="settings.libmpvPath" size="small" placeholder="使用内置内核" />
          <NButton size="small" secondary @click="pickLibmpv">浏览</NButton>
        </div>
      </div>
    </div>

    <div class="sub-heading">libmpv 画质增强与解码开关</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">Anime4K 动漫超分</div>
          <div class="row-sub">实时 GLSL 神经网络超分锐化线条与细节，轻量省电 / 高清更锐利</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="Anime4K 超分模式">
          <button
            v-for="opt in anime4kOptions"
            :key="opt.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.anime4kMode || 'off') === opt.id }"
            @click="settings.anime4kMode = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">去色带</div>
          <div class="row-sub">消除动漫暗部渐变与低码率片源的色块断层</div>
        </div>
        <NSwitch v-model:value="settings.deband" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">HDR 输出</div>
          <div class="row-sub">{{ hdrDescription }}</div>
        </div>
        <div class="lang-segment" role="group" aria-label="HDR 输出">
          <button
            v-for="option in hdrModeOptions"
            :key="option.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: hdrMode === option.id }"
            :aria-pressed="hdrMode === option.id"
            :title="option.description"
            @click="selectHDRMode(option.id)"
          >
            {{ option.label }}
          </button>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">高质量缩放</div>
          <div class="row-sub">使用高精度缩放算法，提升非超分场景下的画面清晰度</div>
        </div>
        <NSwitch v-model:value="settings.highQualityScale" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">补帧防抖动</div>
          <div class="row-sub">改善 24fps 横移镜头在 60/120Hz 屏幕上的画面抖动</div>
        </div>
        <NSwitch v-model:value="settings.interpolation" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">ICC 广色域自动色彩管理</div>
          <div class="row-sub">自动读取系统屏幕 ICC 配置文件，防止 P3 广色域屏幕下动漫过饱和</div>
        </div>
        <NSwitch v-model:value="settings.iccProfileAuto" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">硬件解码模式</div>
          <div class="row-sub">自动安全最省电；显存拷贝兼容更多自定义滤镜；极少数冷门片源异常时切软解</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="硬件解码模式">
          <button
            v-for="opt in hwdecOptions"
            :key="opt.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.hwdecMode || 'auto-safe') === opt.id }"
            @click="settings.hwdecMode = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">默认画面填充模式</div>
          <div class="row-sub">控制宽屏或 4:3 片源的窗口适配方式（播放中可随时热切）</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="画面填充模式">
          <button
            v-for="opt in aspectOptions"
            :key="opt.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.aspectMode || 'auto') === opt.id }"
            @click="settings.aspectMode = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>
    </div>

    <div class="sub-heading-row">
      <span class="sub-heading" style="margin: 0">默认画面色彩微调</span>
      <button
        v-if="settings.videoBrightness || settings.videoContrast || settings.videoSaturation || settings.videoGamma"
        type="button"
        class="reset-link-btn"
        @click="resetVideoColors"
      >
        重置默认
      </button>
    </div>
    <div class="group-box">
      <div class="color-slider-grid">
        <div class="color-item">
          <div class="color-item-head">
            <span>亮度</span>
            <span class="color-val">{{ settings.videoBrightness }}</span>
          </div>
          <NSlider v-model:value="settings.videoBrightness" :min="-50" :max="50" :step="1" :tooltip="false" />
        </div>
        <div class="color-item">
          <div class="color-item-head">
            <span>对比度</span>
            <span class="color-val">{{ settings.videoContrast }}</span>
          </div>
          <NSlider v-model:value="settings.videoContrast" :min="-50" :max="50" :step="1" :tooltip="false" />
        </div>
        <div class="color-item">
          <div class="color-item-head">
            <span>饱和度</span>
            <span class="color-val">{{ settings.videoSaturation }}</span>
          </div>
          <NSlider v-model:value="settings.videoSaturation" :min="-50" :max="50" :step="1" :tooltip="false" />
        </div>
        <div class="color-item">
          <div class="color-item-head">
            <span>伽马（Gamma）</span>
            <span class="color-val">{{ settings.videoGamma }}</span>
          </div>
          <NSlider v-model:value="settings.videoGamma" :min="-50" :max="50" :step="1" :tooltip="false" />
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped src="./pane-common.css"></style>
<style scoped>
.runtime-panel {
  padding: 16px 18px;
  border-bottom: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.runtime-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.runtime-title-wrap {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
  overflow: hidden;
}

.runtime-heading {
  font-size: 14px;
  font-weight: 600;
  color: var(--ink-primary);
}

.runtime-sub {
  margin-top: 3px;
  font-size: 12px;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
}

.runtime-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.runtime-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 32px;
  padding: 0 13px;
  border-radius: 9px;
  font-size: 12.5px;
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
  cursor: pointer;
  border: 1px solid transparent;
  transition: background-color 0.16s ease, border-color 0.16s ease, color 0.16s ease, opacity 0.16s ease;
}

.runtime-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.runtime-btn.primary {
  background: var(--accent);
  color: #ffffff;
}

.runtime-btn.primary:hover:not(:disabled) {
  opacity: 0.9;
}

.runtime-btn.secondary {
  background: var(--bg-nav-hover);
  border-color: var(--border-subtle);
  color: var(--ink-primary);
}

.runtime-btn.secondary:hover:not(:disabled) {
  border-color: var(--accent-border);
  color: var(--accent);
}

.runtime-btn.danger {
  background: rgba(239, 68, 68, 0.08);
  border-color: rgba(239, 68, 68, 0.22);
  color: #f87171;
}

.runtime-btn.danger:hover:not(:disabled) {
  background: rgba(239, 68, 68, 0.16);
  border-color: rgba(239, 68, 68, 0.36);
}

.runtime-btn.icon-only {
  width: 32px;
  padding: 0;
  justify-content: center;
}

.runtime-metrics {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}

.metric-tile {
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  text-align: left;
  gap: 4px;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease;
}

.metric-tile:hover {
  border-color: var(--accent-border);
}

.metric-label {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  color: var(--ink-muted);
}

.metric-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--ink-muted);
  opacity: 0.45;
  flex-shrink: 0;
}

.metric-tile.ready .metric-dot {
  background: var(--accent);
  opacity: 1;
}

.metric-val {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
}

.metric-tile.ready .metric-val {
  color: var(--ink-primary);
}

.runtime-error-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 12px;
  border-radius: 9px;
  background: rgba(239, 68, 68, 0.08);
  border: 1px solid rgba(239, 68, 68, 0.2);
}

.runtime-error-text {
  font-size: 12px;
  color: #f87171;
  line-height: 1.4;
  min-width: 0;
  flex: 1;
}

.runtime-error-link {
  background: none;
  border: none;
  padding: 0;
  font-size: 12px;
  font-weight: 600;
  color: var(--accent);
  cursor: pointer;
  white-space: nowrap;
  flex-shrink: 0;
}

.runtime-error-link:hover {
  text-decoration: underline;
}

.dl-bar {
  padding: 10px 18px 14px;
  border-bottom: 1px solid var(--border-subtle);
}

.dl-stage {
  font-size: 12px;
  color: var(--ink-secondary);
  margin-bottom: 6px;
}

.sub-heading-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin: 18px 0 8px;
}

.reset-link-btn {
  border: none;
  background: transparent;
  color: var(--accent);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  padding: 2px 6px;
  border-radius: 6px;
}

.reset-link-btn:hover {
  background: var(--accent-soft);
}

.color-slider-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px 24px;
  padding: 16px 18px;
}

.color-item {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.color-item-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12.5px;
  color: var(--ink-secondary);
}

.color-val {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  color: var(--ink-primary);
}
</style>
