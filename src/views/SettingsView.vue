<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  NButton,
  NIcon,
  NInput,
  NInputNumber,
  NPopconfirm,
  NProgress,
  NSpace,
  NSwitch,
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
  anime4kMode: 'fast',
  deband: true,
  hdrToneMapping: true,
  highQualityScale: true,
  hardwareDecode: true,
  libmpvPath: '',
  audioNormalize: true,
  audioPassthrough: false,
  maxVolume: 150,
  demuxerCacheMb: 256,
  preferAudioLang: 'jpn,ja,jp',
  preferSubtitleLang: 'chs,sc,zh-hans,zho,chi,zh',
  autoPlayNext: true,
  skipIntroEnabled: true,
  danmakuEnabled: true,
  danmakuApiEnabled: false,
  danmakuApiUrl: '',
  danmakuApiKey: '',
  danmakuOpacity: 80,
  danmakuFontSize: 38,
  downloadProxy: '',
}

const anime4kOptions = [
  { id: 'off', label: '关闭' },
  { id: 'fast', label: '轻量' },
  { id: 'hq', label: '高清' },
]

const activeGroup = ref<SettingGroup>('appearance')
const settings = ref<AppSettings>({ ...DEFAULT_SETTINGS })
const status = ref<PlayerRuntimeStatus | null>(null)
const cacheStats = ref<ImageCacheStats>({ fileCount: 0, totalSize: 0 })
const saving = ref(false)
const clearingCache = ref(false)
const clearingAssets = ref(false)
const testingDanmakuApi = ref(false)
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
  { keys: 'Space', desc: '暂停 / 继续播放' },
  { keys: 'f', desc: '进入 / 退出全屏播放' },
  { keys: 'Tab', desc: '片头 / 片尾阶段一键跳过' },
  { keys: 'i', desc: '呼出实时播放统计浮层（硬解 / 编码 / 分辨率 / 帧率）' },
  { keys: 'd', desc: '快速开启 / 关闭当前视频弹幕' },
  { keys: 'z / x', desc: '字幕时间轴延迟微调（±0.1s）' },
  { keys: '← / →', desc: '快退 / 快进 5 秒播放进度' },
  { keys: '↑ / ↓', desc: '调节播放音量大小' },
]

interface LangPreset {
  id: string
  label: string
  codes: string
  match: string[]
}

const audioLangPresets: LangPreset[] = [
  { id: 'ja', label: '日语', codes: 'jpn,ja,jp', match: ['jpn', 'ja', 'jp'] },
  { id: 'zh', label: '中文', codes: 'zho,chi,zh,cmn', match: ['zho', 'chi', 'zh', 'cmn', 'chs', 'cht'] },
  { id: 'en', label: '英语', codes: 'eng,en', match: ['eng', 'en'] },
  { id: 'ko', label: '韩语', codes: 'kor,ko', match: ['kor', 'ko'] },
  { id: 'auto', label: '默认', codes: '', match: [] },
]

const subLangPresets: LangPreset[] = [
  { id: 'chs', label: '简中', codes: 'chs,sc,zh-hans,zho,chi,zh', match: ['chs', 'sc', 'zh-hans', 'zho', 'chi', 'zh'] },
  { id: 'cht', label: '繁中', codes: 'cht,tc,zh-hant,zho,chi,zh', match: ['cht', 'tc', 'zh-hant'] },
  { id: 'ja', label: '日语', codes: 'jpn,ja,jp', match: ['jpn', 'ja', 'jp'] },
  { id: 'en', label: '英语', codes: 'eng,en', match: ['eng', 'en'] },
  { id: 'off', label: '关闭', codes: '', match: [] },
]

function detectLangPreset(raw: string, presets: LangPreset[], emptyId: string): string {
  const first = (raw || '')
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean)[0]
  if (!first) return emptyId
  for (const p of presets) {
    if (p.match.includes(first)) return p.id
  }
  return presets[0].id
}

const activeAudioLang = computed(() =>
  detectLangPreset(settings.value?.preferAudioLang || '', audioLangPresets, 'auto'),
)

const activeSubLang = computed(() =>
  detectLangPreset(settings.value?.preferSubtitleLang || '', subLangPresets, 'off'),
)

function selectAudioLang(preset: LangPreset) {
  settings.value.preferAudioLang = preset.codes
}

function selectSubLang(preset: LangPreset) {
  settings.value.preferSubtitleLang = preset.codes
}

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

async function handleTestDanmakuApi() {
  if (!settings.value.danmakuApiUrl?.trim()) {
    message.warning('请先填写弹幕 API 地址')
    return
  }
  testingDanmakuApi.value = true
  try {
    await App.testDanmakuAPI(settings.value.danmakuApiUrl.trim(), settings.value.danmakuApiKey || '')
    message.success('弹幕 API 连接正常')
  } catch (err) {
    message.error(String(err))
  } finally {
    testingDanmakuApi.value = false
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
            <p>管理内置播放引擎、Anime4K 超分着色器与默认 4 档画质预设</p>
          </div>

          <!-- 运行时状态卡 -->
          <div class="group-box">
            <div class="runtime-panel">
              <div class="runtime-header">
                <div class="runtime-title-wrap">
                  <span
                    class="runtime-status-dot"
                    :class="status?.libmpvReady && status?.shadersReady && status?.fontReady ? 'ready' : 'pending'"
                  />
                  <div>
                    <div class="runtime-heading">内置播放引擎与资源</div>
                    <div class="runtime-sub" :title="status?.libmpvPath || ''">
                      {{ status?.libmpvPath || '尚未下载内置播放内核，点击右侧按钮一键自动部署' }}
                    </div>
                  </div>
                </div>

                <div class="runtime-actions">
                  <button
                    type="button"
                    class="runtime-btn primary"
                    :disabled="status?.downloading"
                    @click="startDownloadAssets"
                  >
                    <NIcon :size="15"><CloudDownloadOutline /></NIcon>
                    <span>
                      {{
                        status?.downloading
                          ? '下载中...'
                          : status?.libmpvReady && status?.shadersReady
                            ? '检查 / 补齐'
                            : '一键下载'
                      }}
                    </span>
                  </button>

                  <button
                    v-if="status?.downloading"
                    type="button"
                    class="runtime-btn danger"
                    @click="App.cancelPlayerDownload()"
                  >
                    取消
                  </button>

                  <NPopconfirm
                    v-else-if="status?.libmpvReady || status?.shadersReady || status?.fontReady"
                    @positive-click="handleClearAssets"
                  >
                    <template #trigger>
                      <button
                        type="button"
                        class="runtime-btn danger"
                        :disabled="clearingAssets"
                        title="删除已下载的内核与资源"
                      >
                        <NIcon :size="14"><TrashOutline /></NIcon>
                        <span>删除</span>
                      </button>
                    </template>
                    确定删除已下载的内置播放内核、超分着色器与兜底字体？
                  </NPopconfirm>
                </div>
              </div>

              <div class="runtime-metrics">
                <div class="metric-tile" :class="{ ready: status?.libmpvReady }">
                  <div class="metric-label">
                    <span class="metric-dot" />
                    <span>播放内核</span>
                  </div>
                  <div class="metric-val">
                    {{ status?.libmpvReady ? status.libmpvVersion || '已就绪' : '未下载' }}
                  </div>
                </div>

                <div class="metric-tile" :class="{ ready: status?.shadersReady }">
                  <div class="metric-label">
                    <span class="metric-dot" />
                    <span>超分着色器</span>
                  </div>
                  <div class="metric-val">
                    {{ status?.shadersReady ? `${status.shaderCount} 个 GLSL` : '未安装' }}
                  </div>
                </div>

                <div class="metric-tile" :class="{ ready: status?.fontReady }">
                  <div class="metric-label">
                    <span class="metric-dot" />
                    <span>字幕兜底字体</span>
                  </div>
                  <div class="metric-val">
                    {{ status?.fontReady ? '思源黑体' : '未下载' }}
                  </div>
                </div>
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

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">资源下载代理</div>
                <div class="row-sub">下载内核、超分着色器与字体时使用（可选）</div>
              </div>
              <div class="row-control wide">
                <NInput v-model:value="settings.downloadProxy" size="small" placeholder="http://127.0.0.1:7890" />
              </div>
            </div>
          </div>

          <!-- 独立画质与解码开关（可自由组合，播放中可随时热切换） -->
          <div class="sub-heading">画质增强与解码开关</div>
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
                <div class="row-title">去色带（Deband）</div>
                <div class="row-sub">消除动漫暗部渐变与低码率片源的色块断层</div>
              </div>
              <NSwitch v-model:value="settings.deband" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">HDR 动态色调映射</div>
                <div class="row-sub">启用峰值亮度计算与 Spline / Hybrid 色调映射，优化 HDR 与杜比视界观感</div>
              </div>
              <NSwitch v-model:value="settings.hdrToneMapping" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">高质量缩放</div>
                <div class="row-sub">使用 ewa_lanczossharp / mitchell 缩放算法，提升非超分场景清晰度</div>
              </div>
              <NSwitch v-model:value="settings.highQualityScale" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">硬件解码</div>
                <div class="row-sub">优先使用系统硬件加速解码降低功耗；极少数冷门片源异常时可关闭切软解</div>
              </div>
              <NSwitch v-model:value="settings.hardwareDecode" />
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

          <div class="sub-heading">番剧偏好与语言</div>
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
                <div class="row-sub">开播时自动优先匹配对应语种音轨</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="首选音轨语言">
                <button
                  v-for="p in audioLangPresets"
                  :key="p.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: activeAudioLang === p.id }"
                  @click="selectAudioLang(p)"
                >
                  {{ p.label }}
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">首选字幕语言</div>
                <div class="row-sub">自动匹配内封与外挂字幕轨道，繁简均自动兼容</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="首选字幕语言">
                <button
                  v-for="p in subLangPresets"
                  :key="p.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: activeSubLang === p.id }"
                  @click="selectSubLang(p)"
                >
                  {{ p.label }}
                </button>
              </div>
            </div>
          </div>

          <div class="sub-heading">弹幕与在线弹幕 API</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">启用弹幕叠加</div>
                <div class="row-sub">以独立副字幕轨渲染弹幕，不干扰主字幕显示，播放中可随时开关</div>
              </div>
              <NSwitch v-model:value="settings.danmakuEnabled" />
            </div>

            <template v-if="settings.danmakuEnabled">
              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">启用在线弹幕 API</div>
                  <div class="row-sub">无本地 .xml 弹幕时自动通过弹弹Play 兼容接口按剧集匹配并加载在线弹幕</div>
                </div>
                <NSwitch v-model:value="settings.danmakuApiEnabled" />
              </div>

              <template v-if="settings.danmakuApiEnabled">
                <div class="setting-row">
                  <div class="row-text">
                    <div class="row-title">弹幕 API 地址</div>
                    <div class="row-sub">填写弹弹Play 兼容服务基础地址（如 https://api.dandanplay.net 或自建地址）</div>
                  </div>
                  <div class="row-control wide">
                    <NInput
                      v-model:value="settings.danmakuApiUrl"
                      size="small"
                      placeholder="https://danmaku.example.com"
                    />
                    <NButton
                      size="small"
                      secondary
                      :loading="testingDanmakuApi"
                      @click="handleTestDanmakuApi"
                    >
                      测试
                    </NButton>
                  </div>
                </div>

                <div class="setting-row">
                  <div class="row-text">
                    <div class="row-title">API 密钥 / Token</div>
                    <div class="row-sub">若弹幕服务需要鉴权则填写，公开服务可留空</div>
                  </div>
                  <div class="row-control wide">
                    <NInput
                      v-model:value="settings.danmakuApiKey"
                      type="password"
                      show-password-on="click"
                      size="small"
                      placeholder="可选"
                    />
                  </div>
                </div>
              </template>

              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">弹幕不透明度（%）与字号</div>
                  <div class="row-sub">控制弹幕透光率与 1080P 基准字号大小</div>
                </div>
                <NSpace size="small">
                  <NInputNumber v-model:value="settings.danmakuOpacity" size="small" :min="20" :max="100" :step="10" style="width: 96px" />
                  <NInputNumber v-model:value="settings.danmakuFontSize" size="small" :min="24" :max="60" :step="2" style="width: 96px" />
                </NSpace>
              </div>
            </template>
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
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex: 1;
}

.runtime-status-dot {
  width: 9px;
  height: 9px;
  border-radius: 999px;
  flex-shrink: 0;
}

.runtime-status-dot.ready {
  background: var(--accent);
  box-shadow: 0 0 0 4px var(--accent-soft);
}

.runtime-status-dot.pending {
  background: #f59e0b;
  box-shadow: 0 0 0 4px rgba(245, 158, 11, 0.16);
}

.runtime-heading {
  font-size: 14px;
  font-weight: 600;
  color: var(--ink-primary);
}

.runtime-sub {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 440px;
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

.runtime-btn.danger {
  background: rgba(239, 68, 68, 0.08);
  border-color: rgba(239, 68, 68, 0.22);
  color: #f87171;
}

.runtime-btn.danger:hover:not(:disabled) {
  background: rgba(239, 68, 68, 0.16);
  border-color: rgba(239, 68, 68, 0.36);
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
  gap: 4px;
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
  opacity: 0.55;
}

.metric-tile.ready .metric-dot {
  background: var(--accent);
  opacity: 1;
}

.metric-val {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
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

.lang-segment {
  display: inline-flex;
  align-items: center;
  padding: 3px;
  gap: 2px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  flex-shrink: 0;
}

.lang-seg-btn {
  min-width: 46px;
  height: 28px;
  padding: 0 10px;
  border: none;
  border-radius: 7px;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.lang-seg-btn:hover:not(.active) {
  color: var(--ink-primary);
  background: rgba(128, 128, 148, 0.12);
}

.lang-seg-btn.active {
  background: var(--accent);
  color: #ffffff;
  font-weight: 600;
  box-shadow: 0 2px 8px rgba(79, 70, 229, 0.35);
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
