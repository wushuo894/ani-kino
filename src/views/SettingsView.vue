<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  NButton,
  NIcon,
  NInput,
  NInputNumber,
  NPopconfirm,
  NProgress,
  NSelect,
  NSpace,
  NSwitch,
  NTag,
  useMessage,
} from 'naive-ui'
import {
  CheckmarkCircleOutline,
  CloudDownloadOutline,
  ColorPaletteOutline,
  DesktopOutline,
  FolderOpenOutline,
  HardwareChipOutline,
  KeypadOutline,
  MoonOutline,
  PlayCircleOutline,
  SaveOutline,
  SparklesOutline,
  SunnyOutline,
  TrashOutline,
} from '@vicons/ionicons5'
import { useTheme, type ThemeMode } from '../composables/useTheme'
import { App, type AppSettings, type ImageCacheStats, type PlayerPreset, type PlayerRuntimeStatus } from '../mygo'
import { formatFileSize } from '../utils/externalPlayer'

type SettingGroup = 'appearance' | 'engine' | 'playback' | 'system'

const props = defineProps<{
  presets: PlayerPreset[]
}>()

const emit = defineEmits<{
  'settings-saved': [cfg: AppSettings]
  'status-updated': [status: PlayerRuntimeStatus]
}>()

const message = useMessage()
const { themeMode, setThemeMode } = useTheme()

const DEFAULT_SETTINGS: AppSettings = {
  theme: 'system',
  qualityPreset: 'anime4k',
  libmpvPath: '',
  audioNormalize: true,
  audioPassthrough: false,
  maxVolume: 150,
  demuxerCacheMb: 256,
  preferAudioLang: 'jpn,ja,jp',
  preferSubtitleLang: 'zho,chi,chs,sc,zh',
  autoPlayNext: true,
  skipIntroEnabled: true,
  danmakuEnabled: true,
  danmakuOpacity: 80,
  danmakuFontSize: 38,
  downloadProxy: '',
}

const activeGroup = ref<SettingGroup>('appearance')
const settings = ref<AppSettings>({ ...DEFAULT_SETTINGS })
const status = ref<PlayerRuntimeStatus | null>(null)
const cacheStats = ref<ImageCacheStats>({ fileCount: 0, totalSize: 0 })
const saving = ref(false)
const clearingCache = ref(false)
const clearingAssets = ref(false)
let pollTimer: ReturnType<typeof setInterval> | null = null

const navGroups: { id: SettingGroup; label: string; icon: any }[] = [
  { id: 'appearance', label: '外观主题', icon: ColorPaletteOutline },
  { id: 'engine', label: '内核与画质', icon: HardwareChipOutline },
  { id: 'playback', label: '播放与弹幕', icon: PlayCircleOutline },
  { id: 'system', label: '快捷键与缓存', icon: KeypadOutline },
]

const themeOptions: { id: ThemeMode; label: string; desc: string; icon: any }[] = [
  { id: 'system', label: '跟随系统', desc: '自动随 macOS / Windows 浅深色切换', icon: DesktopOutline },
  { id: 'light', label: '浅色模式', desc: '通透亮白毛玻璃与柔和氛围底图', icon: SunnyOutline },
  { id: 'dark', label: '深色模式', desc: '沉浸式深炭影院视觉，暗光更护眼', icon: MoonOutline },
]

const shortcuts = [
  { keys: 'F1 ~ F4', desc: '播放中实时切换 4 档画质 / 超分预设' },
  { keys: 'i', desc: '呼出实时播放统计浮层（硬解 / HDR / 码率 / 丢帧）' },
  { keys: 'z / x', desc: '外挂字幕时间轴延迟微调（±0.1s）' },
  { keys: 'Space', desc: '暂停 / 继续播放' },
  { keys: '← / →', desc: '快退 / 快进播放进度' },
  { keys: '↑ / ↓', desc: '调节音量大小' },
]

const audioLangOptions = [
  { label: '日语 (jpn)', value: 'jpn' },
  { label: '日语 (ja)', value: 'ja' },
  { label: '中文 (zho)', value: 'zho' },
  { label: '中文 (chi)', value: 'chi' },
  { label: '英语 (eng)', value: 'eng' },
  { label: '韩语 (kor)', value: 'kor' },
]

const subLangOptions = [
  { label: '简体中文 (chs)', value: 'chs' },
  { label: '简体中文 (sc)', value: 'sc' },
  { label: '繁体中文 (cht)', value: 'cht' },
  { label: '繁体中文 (tc)', value: 'tc' },
  { label: '中文通用 (zho)', value: 'zho' },
  { label: '中文通用 (chi)', value: 'chi' },
  { label: '中文 (zh)', value: 'zh' },
  { label: '日语 (jpn)', value: 'jpn' },
  { label: '英语 (eng)', value: 'eng' },
]

const audioLangList = computed<string[]>({
  get: () =>
    (settings.value?.preferAudioLang || '')
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean),
  set: (vals) => {
    if (settings.value) settings.value.preferAudioLang = vals.join(',')
  },
})

const subLangList = computed<string[]>({
  get: () =>
    (settings.value?.preferSubtitleLang || '')
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean),
  set: (vals) => {
    if (settings.value) settings.value.preferSubtitleLang = vals.join(',')
  },
})

function selectTheme(next: ThemeMode) {
  setThemeMode(next)
  if (settings.value) {
    settings.value.theme = next
  }
}

async function loadAll() {
  const [cfgRes, stRes, csRes] = await Promise.allSettled([
    App.getSettings(),
    App.getPlayerStatus(),
    App.getImageCacheStats(),
  ])
  if (cfgRes.status === 'fulfilled' && cfgRes.value) {
    settings.value = { ...DEFAULT_SETTINGS, ...cfgRes.value }
  } else if (cfgRes.status === 'rejected') {
    message.error(cfgRes.reason?.message || '读取设置失败，已展示默认配置')
  }
  if (stRes.status === 'fulfilled' && stRes.value) {
    status.value = stRes.value
    emit('status-updated', stRes.value)
  }
  if (csRes.status === 'fulfilled' && csRes.value) {
    cacheStats.value = csRes.value
  }
}

async function handleSave() {
  if (!settings.value) return
  saving.value = true
  try {
    await App.saveSettings(settings.value)
    const st = await App.getPlayerStatus()
    status.value = st
    emit('settings-saved', settings.value)
    emit('status-updated', st)
    message.success('设置已保存')
  } catch (err: any) {
    message.error(err?.message || '保存设置失败')
  } finally {
    saving.value = false
  }
}

async function handleClearCache() {
  clearingCache.value = true
  try {
    await App.clearImageCache()
    cacheStats.value = await App.getImageCacheStats()
    message.success('已清理本地图片缓存')
  } catch (err: any) {
    message.error(err?.message || '清理缓存失败')
  } finally {
    clearingCache.value = false
  }
}

async function pickLibmpv() {
  if (!settings.value) return
  const picked = await App.pickLibmpvFile()
  if (picked) {
    settings.value.libmpvPath = picked
  }
}

async function startDownloadAssets() {
  try {
    await App.downloadPlayerAssets()
    if (pollTimer) clearInterval(pollTimer)
    pollTimer = setInterval(async () => {
      const st = await App.getPlayerStatus()
      status.value = st
      emit('status-updated', st)
      if (!st.downloading) {
        if (pollTimer) {
          clearInterval(pollTimer)
          pollTimer = null
        }
        if (st.downloadError) {
          message.error(st.downloadError)
        } else {
          message.success(`播放内核、超分着色器（${st.shaderCount} 个 GLSL）与兜底字体已就绪`)
        }
      }
    }, 500)
  } catch (err: any) {
    message.error(err?.message || '启动下载失败')
  }
}

async function handleClearAssets() {
  clearingAssets.value = true
  try {
    await App.clearPlayerAssets()
    const st = await App.getPlayerStatus()
    status.value = st
    emit('status-updated', st)
    message.success('已删除内置播放内核、超分着色器与兜底字体')
  } catch (err: any) {
    message.error(err?.message || '删除内核与资源失败')
  } finally {
    clearingAssets.value = false
  }
}

onMounted(loadAll)
onBeforeUnmount(() => {
  if (pollTimer) clearInterval(pollTimer)
})
</script>

<template>
  <div v-if="settings" class="settings-viewport">
    <div class="settings-container">
      <!-- 左侧轻量分组导航 -->
      <aside class="settings-nav">
        <div class="settings-nav-title">偏好设置</div>
        <button
          v-for="g in navGroups"
          :key="g.id"
          type="button"
          class="settings-nav-item"
          :class="{ active: activeGroup === g.id }"
          @click="activeGroup = g.id"
        >
          <NIcon :size="16"><component :is="g.icon" /></NIcon>
          <span>{{ g.label }}</span>
        </button>

        <div class="settings-nav-save">
          <NButton type="primary" block round :loading="saving" @click="handleSave">
            <template #icon>
              <NIcon><SaveOutline /></NIcon>
            </template>
            保存设置
          </NButton>
        </div>
      </aside>

      <!-- 右侧分组设置内容区 -->
      <div class="settings-body">
        <!-- 1. 外观主题 -->
        <section v-if="activeGroup === 'appearance'" class="setting-pane">
          <div class="pane-head">
            <h2>外观主题</h2>
            <p>自定义 AniKino 的明暗视觉模式，点击立即生效</p>
          </div>

          <div class="option-grid three-col">
            <div
              v-for="opt in themeOptions"
              :key="opt.id"
              class="select-tile"
              :class="{ active: themeMode === opt.id }"
              @click="selectTheme(opt.id)"
            >
              <div class="tile-top">
                <span class="tile-icon">
                  <NIcon :size="18"><component :is="opt.icon" /></NIcon>
                </span>
                <NIcon v-if="themeMode === opt.id" class="tile-check" :size="18">
                  <CheckmarkCircleOutline />
                </NIcon>
              </div>
              <div class="tile-title">{{ opt.label }}</div>
              <div class="tile-desc">{{ opt.desc }}</div>
            </div>
          </div>
        </section>

        <!-- 2. 内核与画质 -->
        <section v-else-if="activeGroup === 'engine'" class="setting-pane">
          <div class="pane-head">
            <h2>内核与画质</h2>
            <p>管理 libmpv 独立播放内核、Anime4K 超分着色器与默认 4 档画质预设</p>
          </div>

          <!-- 运行时状态卡 -->
          <div class="group-box">
            <div class="runtime-banner">
              <div class="runtime-badges">
                <div class="status-pill-row">
                  <span class="row-label">独立播放内核</span>
                  <NTag :type="status?.libmpvReady ? 'success' : 'warning'" size="small" round :bordered="false">
                    {{ status?.libmpvReady ? `已就绪${status.libmpvVersion ? ' · ' + status.libmpvVersion : ''}` : '未下载' }}
                  </NTag>
                </div>
                <div class="status-pill-row">
                  <span class="row-label">超分着色器</span>
                  <NTag :type="status?.shadersReady ? 'success' : 'default'" size="small" round :bordered="false">
                    {{ status?.shadersReady ? `${status.shaderCount} 个 GLSL` : '未安装' }}
                  </NTag>
                  <span class="row-label" style="margin-left: 8px">思源黑体兜底</span>
                  <NTag :type="status?.fontReady ? 'success' : 'default'" size="small" round :bordered="false">
                    {{ status?.fontReady ? '已就绪' : '未下载' }}
                  </NTag>
                </div>
                <div class="runtime-path">
                  {{ status?.libmpvPath || '仅使用应用内置独立播放内核，点击右侧按钮即可一键自动下载' }}
                </div>
              </div>

              <div class="runtime-actions">
                <NButton type="primary" round :loading="status?.downloading" @click="startDownloadAssets">
                  <template #icon>
                    <NIcon><CloudDownloadOutline /></NIcon>
                  </template>
                  {{ status?.libmpvReady && status?.shadersReady ? '补齐 / 检查资源' : '一键下载内核与资源' }}
                </NButton>
                <NButton v-if="status?.downloading" size="small" quaternary type="error" @click="App.cancelPlayerDownload()">
                  取消
                </NButton>
                <NPopconfirm
                  v-else-if="status?.libmpvReady || status?.shadersReady || status?.fontReady"
                  @positive-click="handleClearAssets"
                >
                  <template #trigger>
                    <NButton size="small" quaternary type="error" round :loading="clearingAssets">
                      <template #icon>
                        <NIcon><TrashOutline /></NIcon>
                      </template>
                      删除
                    </NButton>
                  </template>
                  确定删除已下载的独立播放内核、超分着色器与兜底字体？
                </NPopconfirm>
              </div>
            </div>

            <div v-if="status?.downloading" class="dl-bar">
              <div class="dl-stage">{{ status.downloadStage }}</div>
              <NProgress type="line" :percentage="status.downloadProgress" :show-indicator="true" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">自定义 libmpv 动态库路径</div>
                <div class="row-sub">留空则自动探测系统标准路径与运行目录</div>
              </div>
              <div class="row-control wide">
                <NInput v-model:value="settings.libmpvPath" size="small" placeholder="自动探测" />
                <NButton size="small" secondary @click="pickLibmpv">浏览</NButton>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">资源下载代理</div>
                <div class="row-sub">下载 GitHub 着色器包与思源黑体时使用（可选）</div>
              </div>
              <div class="row-control wide">
                <NInput v-model:value="settings.downloadProxy" size="small" placeholder="http://127.0.0.1:7890" />
              </div>
            </div>
          </div>

          <!-- 4 档画质预设 -->
          <div class="sub-heading">默认画质与超分预设（播放中可按 F1 ~ F4 热切换）</div>
          <div class="option-grid two-col">
            <div
              v-for="p in props.presets"
              :key="p.id"
              class="select-tile"
              :class="{ active: settings.qualityPreset === p.id }"
              @click="settings.qualityPreset = p.id"
            >
              <div class="tile-top">
                <span class="tile-icon">
                  <NIcon :size="16"><SparklesOutline /></NIcon>
                </span>
                <NIcon v-if="settings.qualityPreset === p.id" class="tile-check" :size="18">
                  <CheckmarkCircleOutline />
                </NIcon>
              </div>
              <div class="tile-title">{{ p.name }}</div>
              <div class="tile-desc">{{ p.description }}</div>
            </div>
          </div>
        </section>

        <!-- 3. 播放与弹幕 -->
        <section v-else-if="activeGroup === 'playback'" class="setting-pane">
          <div class="pane-head">
            <h2>播放与弹幕</h2>
            <p>配置音频直通、高码率内存缓冲、番剧智能跳过与 ASS 弹幕叠加</p>
          </div>

          <div class="sub-heading">音频与缓冲</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">多声道混音标准化</div>
                <div class="row-sub">5.1 / 7.1 声道下混为立体声时平衡人声音量</div>
              </div>
              <NSwitch v-model:value="settings.audioNormalize" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">音频源码直通（Passthrough）</div>
                <div class="row-sub">将 AC3 / EAC3 / TrueHD / DTS 原始音轨透传至功放</div>
              </div>
              <NSwitch v-model:value="settings.audioPassthrough" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">最大音量上限（%）</div>
                <div class="row-sub">允许软件增益超过 100% 应对低音量片源</div>
              </div>
              <NInputNumber v-model:value="settings.maxVolume" size="small" :min="100" :max="200" :step="10" style="width: 118px" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">高码率内存缓冲（MB）</div>
                <div class="row-sub">4K 原盘或远端高码率播放时减少拖拽卡顿</div>
              </div>
              <NInputNumber v-model:value="settings.demuxerCacheMb" size="small" :min="64" :max="2048" :step="64" style="width: 118px" />
            </div>
          </div>

          <div class="sub-heading">番剧偏好与 ASS 弹幕</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">单集播完自动连播下一集</div>
                <div class="row-sub">自动衔接下一集并在季末顺延至下一季</div>
              </div>
              <NSwitch v-model:value="settings.autoPlayNext" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">自动跳过 OP / ED</div>
                <div class="row-sub">识别 MKV 章节名称（OP / Opening / 片头 / ED / 片尾）</div>
              </div>
              <NSwitch v-model:value="settings.skipIntroEnabled" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">首选音轨语言</div>
                <div class="row-sub">按选择顺序优先匹配，支持直接输入自定义语言代码</div>
              </div>
              <NSelect
                v-model:value="audioLangList"
                multiple
                filterable
                tag
                size="small"
                placeholder="选择或输入音轨语言"
                :options="audioLangOptions"
                style="width: 280px"
              />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">首选字幕语言</div>
                <div class="row-sub">按选择顺序优先匹配，支持直接输入自定义语言代码</div>
              </div>
              <NSelect
                v-model:value="subLangList"
                multiple
                filterable
                tag
                size="small"
                placeholder="选择或输入字幕语言"
                :options="subLangOptions"
                style="width: 280px"
              />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">启用 ASS 弹幕叠加</div>
                <div class="row-sub">将同名本地 .xml 弹幕转换为防重叠 ASS 交由 libass 原生渲染</div>
              </div>
              <NSwitch v-model:value="settings.danmakuEnabled" />
            </div>

            <div v-if="settings.danmakuEnabled" class="setting-row">
              <div class="row-text">
                <div class="row-title">弹幕不透明度（%）与字号</div>
                <div class="row-sub">控制弹幕透光率与 1080P 基准字号大小</div>
              </div>
              <NSpace size="small">
                <NInputNumber v-model:value="settings.danmakuOpacity" size="small" :min="20" :max="100" :step="10" style="width: 96px" />
                <NInputNumber v-model:value="settings.danmakuFontSize" size="small" :min="24" :max="60" :step="2" style="width: 96px" />
              </NSpace>
            </div>
          </div>
        </section>

        <!-- 4. 快捷键与缓存 -->
        <section v-else class="setting-pane">
          <div class="pane-head">
            <h2>快捷键与缓存</h2>
            <p>独立播放窗常用快捷键速查、本地图片缓存与数据目录管理</p>
          </div>

          <div class="sub-heading">独立播放窗快捷键（libmpv）</div>
          <div class="group-box">
            <div v-for="sc in shortcuts" :key="sc.keys" class="setting-row compact">
              <span class="row-title">{{ sc.desc }}</span>
              <kbd class="keycap">{{ sc.keys }}</kbd>
            </div>
          </div>

          <div class="sub-heading">存储与缓存</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">远端海报 / 剧照本地磁盘缓存</div>
                <div class="row-sub">
                  当前已缓存 {{ cacheStats.fileCount }} 张图片，共占用 {{ formatFileSize(cacheStats.totalSize) || '0 B' }}
                </div>
              </div>
              <NButton size="small" secondary :loading="clearingCache" @click="handleClearCache">
                <template #icon>
                  <NIcon><TrashOutline /></NIcon>
                </template>
                清理缓存
              </NButton>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">本地配置与数据目录</div>
                <div class="row-sub">存放媒体索引、加密凭据与偏好设置</div>
              </div>
              <NButton size="small" secondary @click="App.openDataDirectory()">
                <template #icon>
                  <NIcon><FolderOpenOutline /></NIcon>
                </template>
                打开目录
              </NButton>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">应用与内核日志目录</div>
                <div class="row-sub">用于排查解码、HDR 色彩或网络异常</div>
              </div>
              <NButton size="small" secondary @click="App.openLogDirectory()">
                <template #icon>
                  <NIcon><FolderOpenOutline /></NIcon>
                </template>
                打开日志
              </NButton>
            </div>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.settings-viewport {
  height: 100%;
  overflow-y: auto;
  padding: 76px 36px 48px;
}

.settings-container {
  max-width: 960px;
  margin: 0 auto;
  display: grid;
  grid-template-columns: 196px minmax(0, 1fr);
  gap: 28px;
  align-items: start;
}

.settings-nav {
  position: sticky;
  top: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 14px 10px;
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
}

.settings-nav-title {
  padding: 2px 10px 10px;
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 0.04em;
  color: var(--ink-muted);
}

.settings-nav-item {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 9px 12px;
  border-radius: 10px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 13.5px;
  font-weight: 500;
  cursor: pointer;
  text-align: left;
  transition: all 0.16s ease;
}

.settings-nav-item:hover {
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
}

.settings-nav-item.active {
  color: var(--accent);
  background: var(--accent-soft);
  font-weight: 600;
}

.settings-nav-save {
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--border-subtle);
}

.settings-body {
  min-width: 0;
}

.setting-pane {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.pane-head h2 {
  margin: 0 0 4px;
  font-size: 20px;
  font-weight: 700;
  color: var(--ink-primary);
}

.pane-head p {
  margin: 0;
  font-size: 13px;
  color: var(--ink-muted);
}

.sub-heading {
  margin-top: 4px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-muted);
  padding-left: 4px;
}

.option-grid {
  display: grid;
  gap: 12px;
}

.option-grid.three-col {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.option-grid.two-col {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.select-tile {
  padding: 16px;
  border-radius: 14px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
  cursor: pointer;
  transition: border-color 0.18s ease, background 0.18s ease, transform 0.16s ease;
}

.select-tile:hover {
  border-color: var(--border-strong);
  transform: translateY(-1px);
}

.select-tile.active {
  background: var(--accent-soft);
  border-color: var(--accent-border);
}

.tile-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}

.tile-icon {
  width: 32px;
  height: 32px;
  border-radius: 9px;
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.select-tile.active .tile-icon {
  background: var(--accent);
  color: #ffffff;
}

.tile-check {
  color: var(--accent);
}

.tile-title {
  font-size: 14px;
  font-weight: 700;
  color: var(--ink-primary);
}

.tile-desc {
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.55;
  color: var(--ink-muted);
}

.group-box {
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
  overflow: hidden;
}

.runtime-banner {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding: 16px 18px;
  border-bottom: 1px solid var(--border-subtle);
}

.runtime-badges {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}

.status-pill-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.row-label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-secondary);
}

.runtime-path {
  font-size: 12px;
  color: var(--ink-muted);
  word-break: break-all;
}

.runtime-actions {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 6px;
  flex-shrink: 0;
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

.setting-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 14px 18px;
  border-bottom: 1px solid var(--border-subtle);
}

.setting-row:last-child {
  border-bottom: none;
}

.setting-row.compact {
  padding: 11px 18px;
}

.row-text {
  min-width: 0;
}

.row-title {
  font-size: 13.5px;
  font-weight: 500;
  color: var(--ink-primary);
}

.row-sub {
  margin-top: 2px;
  font-size: 12px;
  color: var(--ink-muted);
}

.row-control.wide {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 280px;
  flex-shrink: 0;
}

.keycap {
  padding: 3px 9px;
  border-radius: 7px;
  font-size: 12px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-weight: 600;
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  flex-shrink: 0;
}
</style>
