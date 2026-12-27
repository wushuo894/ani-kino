<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { NButton, NIcon, NModal, NSpace, useMessage } from 'naive-ui'
import {
  CopyOutline,
  DesktopOutline,
  GlobeOutline,
  HardwareChipOutline,
  LayersOutline,
  LogoGithub,
  OpenOutline,
  SparklesOutline,
  TvOutline,
} from '@vicons/ionicons5'
import { useCopy } from '../../composables/useCopy'
import AboutEasterEgg from './AboutEasterEgg.vue'
import AboutTicketModal from './AboutTicketModal.vue'
import { App, type PlayerRuntimeStatus } from '../../mygo'

interface OpenSourceNoticeGroup {
  category: string
  items: {
    name: string
    license: string
    url: string
    note?: string
  }[]
}

const OPEN_SOURCE_NOTICES: OpenSourceNoticeGroup[] = [
  {
    category: '播放与渲染',
    items: [
      { name: 'mpv / libmpv', license: '动态加载', url: 'https://mpv.io/', note: '运行期外部动态库' },
      { name: 'Anime4K', license: 'MIT', url: 'https://github.com/bloc97/Anime4K' },
      { name: 'Source Han Sans (思源黑体)', license: 'OFL-1.1', url: 'https://github.com/adobe-fonts/source-han-sans' },
    ],
  },
  {
    category: '后端核心',
    items: [
      { name: 'MyGo', license: 'MIT', url: 'https://github.com/egoist/mygo' },
      { name: 'purego', license: 'Apache-2.0', url: 'https://github.com/ebitengine/purego' },
      { name: 'goja', license: 'MIT', url: 'https://github.com/dop251/goja', note: '纯 Go 插件 JS 沙箱引擎' },
      { name: 'golift/udf', license: 'MIT', url: 'https://github.com/golift/udf', note: '蓝光 ISO / UDF 镜像解析' },
      { name: 'nativewebp', license: 'BSD-2-Clause', url: 'https://github.com/HugoSmits86/nativewebp', note: '纯 Go WebP 图像编码' },
      { name: 'modernc.org/sqlite', license: 'BSD-3-Clause', url: 'https://gitlab.com/cznic/sqlite' },
      { name: 'go-smb2', license: 'BSD-2-Clause', url: 'https://github.com/hirochachacha/go-smb2' },
      { name: 'go-nfs-client', license: 'BSD-2-Clause', url: 'https://github.com/vmware/go-nfs-client' },
      { name: 'gojianfan', license: 'Unlicense', url: 'https://github.com/siongui/gojianfan' },
    ],
  },
  {
    category: '前端界面',
    items: [
      { name: 'Vue 3', license: 'MIT', url: 'https://vuejs.org/' },
      { name: 'Naive UI', license: 'MIT', url: 'https://www.naiveui.com/' },
      { name: 'VueUse', license: 'MIT', url: 'https://vueuse.org/' },
      { name: 'pinyin-pro', license: 'MIT', url: 'https://github.com/zh-lx/pinyin-pro' },
      { name: 'Ionicons', license: 'MIT', url: 'https://ionic.io/ionicons' },
    ],
  },
  {
    category: '元数据与社区服务',
    items: [
      { name: 'TMDB (The Movie Database)', license: 'API', url: 'https://www.themoviedb.org/', note: '影视元数据与剧照' },
      { name: 'Bangumi 番组计划', license: 'API', url: 'https://bgm.tv/', note: '番剧进度同步与刮削插件' },
      { name: 'AniList', license: 'API', url: 'https://anilist.co/', note: '动漫元数据与横幅剧照插件' },
      { name: 'TheTVDB', license: 'API', url: 'https://thetvdb.com/', note: '剧集分季与多语言刮削插件' },
      { name: 'TVmaze', license: 'API', url: 'https://www.tvmaze.com/', note: '欧美剧集与单集元数据插件' },
      { name: 'Jikan / MyAnimeList', license: 'API', url: 'https://jikan.moe/', note: 'MAL 社区评分与番剧插件' },
      { name: 'Fanart.tv', license: 'API', url: 'https://fanart.tv/', note: '高清 ClearLogo 与艺术图插件' },
    ],
  },
]

const props = defineProps<{
  appVersion: string
  status: PlayerRuntimeStatus | null
}>()

const emit = defineEmits<{
  'check-updates': []
  'export-diagnostics': []
}>()

const message = useMessage()
const { copyText } = useCopy()
const showLicensesModal = ref(false)

// Telegram 交流群链接（待配置后填写）
const TELEGRAM_GROUP_URL = ''

function handleOpenTelegram() {
  if (!TELEGRAM_GROUP_URL) {
    message.info('Telegram 交流群链接即将开放')
    return
  }
  App.openExternalURL(TELEGRAM_GROUP_URL)
}

const fallbackPlatformLabel = (() => {
  const ua = navigator.userAgent || ''
  const plat = navigator.platform || ''
  if (/Mac|Darwin/i.test(plat) || /Macintosh/i.test(ua)) return 'macOS'
  if (/Win/i.test(plat) || /Windows/i.test(ua)) return 'Windows'
  if (/Linux/i.test(plat) || /Linux/i.test(ua)) return 'Linux'
  return plat || 'Desktop'
})()

const platformLabel = computed(() => props.status?.platform || fallbackPlatformLabel)

const easterEggRef = ref<InstanceType<typeof AboutEasterEgg> | null>(null)
const logoCombo = ref(0)
const logoBouncing = ref(false)
let logoResetTimer: number | null = null
let logoBounceTimer: number | null = null

// 版本号连点 3 次解锁「影院实体纪念票根」彩蛋
const ticketShow = ref(false)
const versionClicks = ref(0)
let versionResetTimer: number | null = null

const ticketEngineSummary = computed(() =>
  props.status?.libmpvReady
    ? props.status.libmpvVersion || 'libmpv · Anime4K'
    : 'libmpv 待就绪',
)

function handleVersionEasterClick() {
  versionClicks.value += 1
  if (versionResetTimer) window.clearTimeout(versionResetTimer)
  versionResetTimer = window.setTimeout(() => {
    versionClicks.value = 0
  }, 1600)
  if (versionClicks.value >= 3) {
    versionClicks.value = 0
    ticketShow.value = true
  }
}

function handleLogoEasterClick(e: MouseEvent) {
  logoCombo.value += 1
  if (logoResetTimer) window.clearTimeout(logoResetTimer)
  logoResetTimer = window.setTimeout(() => {
    logoCombo.value = 0
  }, 2400)

  logoBouncing.value = false
  window.requestAnimationFrame(() => {
    logoBouncing.value = true
  })
  if (logoBounceTimer) window.clearTimeout(logoBounceTimer)
  logoBounceTimer = window.setTimeout(() => {
    logoBouncing.value = false
  }, 320)

  const target = e.currentTarget as HTMLElement | null
  const rect = target?.getBoundingClientRect()
  const cx = rect ? rect.left + rect.width / 2 : e.clientX
  const cy = rect ? rect.top + rect.height / 2 : e.clientY
  easterEggRef.value?.triggerBurst(cx, cy, logoCombo.value)
}

onBeforeUnmount(() => {
  if (logoResetTimer) window.clearTimeout(logoResetTimer)
  if (logoBounceTimer) window.clearTimeout(logoBounceTimer)
  if (versionResetTimer) window.clearTimeout(versionResetTimer)
})

async function handleCopyAppInfo() {
  const lines = [
    `AniKino v${props.appVersion} (${platformLabel.value})`,
    props.status?.cpu ? `处理器：${props.status.cpu}` : '',
    props.status?.gpu ? `显卡：${props.status.gpu}` : '',
    props.status?.memory ? `内存：${props.status.memory}` : '',
    `播放内核：${props.status?.libmpvReady ? props.status.libmpvVersion || 'libmpv 已就绪' : '未下载'}`,
    `超分着色器：${props.status?.shadersReady ? `${props.status.shaderCount} 个 GLSL` : '未安装'}`,
    `字幕字体：${props.status?.fontReady ? '思源黑体已就绪' : '未下载'}`,
  ].filter(Boolean)
  const ok = await copyText(lines.join('\n'))
  if (ok) message.success('已复制版本与环境信息')
  else message.error('复制失败')
}
</script>

<template>
  <section class="setting-pane">
    <div class="about-hero">
      <div
        class="about-app-icon"
        :class="{ 'is-bouncing': logoBouncing, 'is-charged': logoCombo >= 3 }"
        @click="handleLogoEasterClick"
      >
        <img src="/favicon.svg" alt="AniKino" draggable="false" />
      </div>
      <AboutEasterEgg ref="easterEggRef" />
      <AboutTicketModal
        v-model:show="ticketShow"
        :app-version="appVersion"
        :platform-label="platformLabel"
        :engine-summary="ticketEngineSummary"
      />
      <div class="about-title-row">
        <h2>AniKino</h2>
        <span class="about-version-pill" @click="handleVersionEasterClick">v{{ appVersion }}</span>
      </div>
      <p class="about-tagline">多源影院级桌面媒体库与播放器</p>
      <div class="about-hero-links">
        <button
          type="button"
          class="about-hero-chip is-website"
          @click="App.openExternalURL('https://ani-kino.wushuo.top')"
        >
          <NIcon :size="14"><GlobeOutline /></NIcon>
          <span>官方网站</span>
        </button>
        <button
          type="button"
          class="about-hero-chip"
          @click="App.openExternalURL('https://github.com/wushuo894/ani-kino')"
        >
          <NIcon :size="14"><LogoGithub /></NIcon>
          <span>GitHub 仓库</span>
        </button>
        <button
          type="button"
          class="about-hero-chip"
          @click="App.openExternalURL('https://github.com/wushuo894/ani-kino/releases')"
        >
          <NIcon :size="14"><SparklesOutline /></NIcon>
          <span>更新日志</span>
        </button>
        <button
          type="button"
          class="about-hero-chip is-telegram"
          @click="handleOpenTelegram"
        >
          <svg class="tg-icon" viewBox="0 0 24 24" aria-hidden="true">
            <path
              fill="currentColor"
              d="M21.94 4.66a1.15 1.15 0 0 0-1.22-.18L2.86 11.4a1.1 1.1 0 0 0 .06 2.06l4.46 1.47 1.72 5.38a1.05 1.05 0 0 0 1.74.43l2.48-2.46 4.78 3.51a1.2 1.2 0 0 0 1.88-.72l2.9-14.95a1.15 1.15 0 0 0-.94-1.46Zm-4.08 4.02-8.1 7.26-.63 2.52-1.15-3.6 9.88-6.18Z"
            />
          </svg>
          <span>Telegram 群</span>
        </button>
      </div>
    </div>

    <div class="afdian-card">
      <div class="afdian-copy">
        <div class="afdian-title">支持 AniKino 持续维护</div>
        <div class="afdian-desc">
          如果 AniKino 为你的追番与观影体验带来了便利，欢迎通过爱发电请作者喝杯咖啡。
        </div>
      </div>
      <button
        type="button"
        class="afdian-cta"
        title="前往爱发电支持"
        @click="App.openExternalURL('https://ifdian.net/a/wushuo894')"
      >
        <img src="/support_aifadian.svg" alt="在爱发电支持我" draggable="false" />
      </button>
    </div>

    <div class="sub-heading">运行环境</div>
    <div class="env-panel">
      <!-- 第一排：播放内核与渲染组件状态（3 列紧凑状态卡） -->
      <div class="env-runtime-grid">
        <div class="env-mini-card">
          <div class="env-mini-head">
            <i class="env-dot" :class="{ ready: status?.libmpvReady }" />
            <span>播放内核</span>
          </div>
          <div
            class="env-mini-val"
            :class="{ muted: !status?.libmpvReady }"
            :title="status?.libmpvReady ? status.libmpvVersion || 'libmpv 已就绪' : '未下载'"
          >
            {{ status?.libmpvReady ? status.libmpvVersion || 'libmpv 已就绪' : '未下载' }}
          </div>
        </div>

        <div class="env-mini-card">
          <div class="env-mini-head">
            <i class="env-dot" :class="{ ready: status?.shadersReady }" />
            <span>超分着色器</span>
          </div>
          <div
            class="env-mini-val"
            :class="{ muted: !status?.shadersReady }"
            :title="status?.shadersReady ? `Anime4K · ${status.shaderCount} 个 GLSL` : '未安装'"
          >
            {{ status?.shadersReady ? `Anime4K · ${status.shaderCount} GLSL` : '未安装' }}
          </div>
        </div>

        <div class="env-mini-card">
          <div class="env-mini-head">
            <i class="env-dot" :class="{ ready: status?.fontReady }" />
            <span>字幕兜底字体</span>
          </div>
          <div class="env-mini-val" :class="{ muted: !status?.fontReady }">
            {{ status?.fontReady ? '思源黑体 · 已就绪' : '未下载' }}
          </div>
        </div>
      </div>

      <!-- 第二排：主机系统与硬件规格（2x2 精致信息网格） -->
      <div class="env-hw-grid">
        <div class="env-hw-cell">
          <NIcon :size="14" class="env-hw-icon"><DesktopOutline /></NIcon>
          <div class="env-hw-text">
            <span class="env-hw-label">运行平台</span>
            <span class="env-hw-val" :title="platformLabel">{{ platformLabel }}</span>
          </div>
        </div>

        <div v-if="status?.memory" class="env-hw-cell">
          <NIcon :size="14" class="env-hw-icon"><LayersOutline /></NIcon>
          <div class="env-hw-text">
            <span class="env-hw-label">物理内存</span>
            <span class="env-hw-val" :title="status.memory">{{ status.memory }}</span>
          </div>
        </div>

        <div v-if="status?.cpu" class="env-hw-cell">
          <NIcon :size="14" class="env-hw-icon"><HardwareChipOutline /></NIcon>
          <div class="env-hw-text">
            <span class="env-hw-label">处理器</span>
            <span class="env-hw-val" :title="status.cpu">{{ status.cpu }}</span>
          </div>
        </div>

        <div v-if="status?.gpu" class="env-hw-cell">
          <NIcon :size="14" class="env-hw-icon"><TvOutline /></NIcon>
          <div class="env-hw-text">
            <span class="env-hw-label">显卡</span>
            <span class="env-hw-val" :title="status.gpu">{{ status.gpu }}</span>
          </div>
        </div>
      </div>
    </div>

    <div class="sub-heading">更新与诊断</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">检查新版本</div>
          <div class="row-sub">通过 MyGo 自动更新检查最新发行版本</div>
        </div>
        <NButton size="small" secondary @click="emit('check-updates')">检查更新</NButton>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">诊断与问题反馈</div>
          <div class="row-sub">复制当前版本与播放内核状态，或导出脱敏诊断包</div>
        </div>
        <NSpace size="small">
          <NButton size="small" secondary @click="handleCopyAppInfo">
            <template #icon>
              <NIcon><CopyOutline /></NIcon>
            </template>
            复制环境信息
          </NButton>
          <NButton size="small" secondary @click="emit('export-diagnostics')">导出诊断包</NButton>
        </NSpace>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">本地配置与日志目录</div>
          <div class="row-sub">快速定位应用数据、凭据与运行日志</div>
        </div>
        <NSpace size="small">
          <NButton size="small" secondary @click="App.openDataDirectory()">数据目录</NButton>
          <NButton size="small" secondary @click="App.openLogDirectory()">日志目录</NButton>
        </NSpace>
      </div>
    </div>

    <div class="sub-heading">许可与致谢</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">许可协议 · CC BY-NC-ND 4.0</div>
          <div class="row-sub">署名-非商业性使用-禁止演绎 · 个人免费使用，禁止商用与二改衍生分发</div>
        </div>
        <NSpace size="small">
          <NButton
            size="small"
            secondary
            @click="App.openExternalURL('https://creativecommons.org/licenses/by-nc-nd/4.0/deed.zh-hans')"
          >
            协议摘要
          </NButton>
          <NButton
            size="small"
            secondary
            @click="App.openExternalURL('https://github.com/wushuo894/ani-kino/blob/main/LICENSE')"
          >
            查看 LICENSE
          </NButton>
        </NSpace>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">第三方开源许可与致谢</div>
          <div class="row-sub">libmpv · Anime4K · MyGo · purego · goja · UDF · SQLite · Vue 3 · Naive UI 等</div>
        </div>
        <NButton size="small" secondary @click="showLicensesModal = true">查看清单</NButton>
      </div>
    </div>

    <div class="about-disclaimer">
      <p>本应用内置及官方插件接入 TMDB、Bangumi、AniList、TheTVDB、TVmaze、Jikan (MAL) 与 Fanart.tv 等公开数据服务，均未经对应官方认可或认证。</p>
      <p>AniKino 仅作为本地及个人媒体库管理与播放工具，不提供、不存储任何影视、直播或弹幕内容。</p>
    </div>

    <NModal v-model:show="showLicensesModal" :mask-closable="true">
      <div class="license-modal">
        <div class="license-modal-head">
          <div>
            <h3>第三方开源组件许可</h3>
            <p>感谢以下开源项目为 AniKino 提供底层技术支持</p>
          </div>
          <NButton size="small" quaternary @click="showLicensesModal = false">关闭</NButton>
        </div>

        <div class="license-modal-body">
          <div v-for="group in OPEN_SOURCE_NOTICES" :key="group.category" class="license-group">
            <div class="license-group-title">{{ group.category }}</div>
            <div class="license-list">
              <button
                v-for="item in group.items"
                :key="item.name"
                type="button"
                class="license-item"
                @click="App.openExternalURL(item.url)"
              >
                <div class="license-item-main">
                  <span class="license-item-name">{{ item.name }}</span>
                  <span v-if="item.note" class="license-item-note">{{ item.note }}</span>
                </div>
                <div class="license-item-right">
                  <span class="license-badge">{{ item.license }}</span>
                  <NIcon :size="13" class="license-ext-icon"><OpenOutline /></NIcon>
                </div>
              </button>
            </div>
          </div>
        </div>
      </div>
    </NModal>
  </section>
</template>

<style scoped>
@import './pane-common.css';

.about-hero {
  position: relative;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 28px 20px 24px;
  margin-bottom: 18px;
  border-radius: 16px;
  background:
    radial-gradient(60% 75% at 50% 0%, rgba(99, 102, 241, 0.14) 0%, rgba(99, 102, 241, 0) 100%),
    var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.about-app-icon {
  width: 76px;
  height: 76px;
  border-radius: 20px;
  background: linear-gradient(180deg, #6366f1 0%, #4338ca 100%);
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 10px 26px rgba(79, 70, 229, 0.32);
  margin-bottom: 14px;
  cursor: pointer;
  user-select: none;
  -webkit-user-select: none;
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), box-shadow 0.25s ease;
}

.about-app-icon:hover {
  transform: translateY(-2px) scale(1.03);
}

.about-app-icon.is-charged {
  box-shadow:
    -6px 0 22px rgba(244, 63, 94, 0.45),
    6px 0 22px rgba(6, 182, 212, 0.48),
    0 12px 28px rgba(79, 70, 229, 0.42);
}

.about-app-icon.is-bouncing {
  animation: about-logo-pop 0.32s cubic-bezier(0.22, 1, 0.36, 1);
}

@keyframes about-logo-pop {
  0% { transform: scale(1); }
  35% { transform: scale(0.86) rotate(-5deg); }
  70% { transform: scale(1.1) rotate(3deg); }
  100% { transform: scale(1); }
}

.about-app-icon img {
  width: 60px;
  height: 60px;
  display: block;
}

.about-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.about-title-row h2 {
  margin: 0;
  font-size: 20px;
  font-weight: 700;
  color: var(--ink-primary);
}

.about-version-pill {
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--accent);
  background: var(--accent-soft);
  border: 1px solid var(--accent-border);
}

.about-tagline {
  margin: 6px 0 0;
  font-size: 13px;
  color: var(--ink-muted);
}

.about-hero-links {
  margin-top: 16px;
  display: inline-flex;
  flex-wrap: wrap;
  justify-content: center;
  align-items: center;
  gap: 8px;
}

.about-hero-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 14px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  background: rgba(255, 255, 255, 0.045);
  color: var(--ink-secondary);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: transform 0.16s ease, border-color 0.16s ease, color 0.16s ease, background 0.16s ease;
}

.about-hero-chip:hover {
  transform: translateY(-1px);
  color: var(--ink-primary);
  border-color: var(--accent-border);
  background: var(--accent-soft);
}

.about-hero-chip.is-website {
  color: var(--accent);
  border-color: var(--accent-border);
  background: var(--accent-soft);
}

.about-hero-chip.is-website:hover {
  color: var(--ink-primary);
  border-color: var(--accent);
}

.about-hero-chip.is-telegram {
  color: #38bdf8;
  border-color: rgba(56, 189, 248, 0.28);
  background: rgba(56, 189, 248, 0.08);
}

.about-hero-chip.is-telegram:hover {
  color: #7dd3fc;
  border-color: rgba(56, 189, 248, 0.5);
  background: rgba(56, 189, 248, 0.15);
}

.tg-icon {
  width: 14px;
  height: 14px;
  display: block;
  flex-shrink: 0;
}

.env-panel {
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin-bottom: 18px;
}

.env-runtime-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}

.env-mini-card {
  padding: 11px 13px;
  border-radius: 12px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  min-width: 0;
}

.env-mini-head {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  color: var(--ink-muted);
}

.env-mini-val {
  margin-top: 6px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.env-mini-val.muted {
  font-weight: 500;
  color: var(--ink-muted);
}

.env-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: rgba(148, 163, 184, 0.45);
  flex-shrink: 0;
}

.env-dot.ready {
  background: #34d399;
}

.env-hw-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  padding: 12px 14px;
  border-radius: 14px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.env-hw-cell {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  padding: 4px 2px;
}

.env-hw-icon {
  color: var(--accent);
  flex-shrink: 0;
  opacity: 0.88;
}

.env-hw-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  gap: 2px;
}

.env-hw-label {
  font-size: 11px;
  color: var(--ink-muted);
  line-height: 1.2;
}

.env-hw-val {
  font-size: 12.5px;
  font-weight: 500;
  color: var(--ink-primary);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.afdian-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
  padding: 16px 20px;
  margin-bottom: 18px;
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.afdian-copy {
  min-width: 0;
  flex: 1;
}

.afdian-title {
  font-size: 14.5px;
  font-weight: 700;
  color: var(--ink-primary);
}

.afdian-desc {
  margin-top: 4px;
  font-size: 12.5px;
  color: var(--ink-muted);
  line-height: 1.55;
}

.afdian-cta {
  border: none;
  background: transparent;
  padding: 0;
  flex-shrink: 0;
  cursor: pointer;
  border-radius: 10px;
  overflow: hidden;
  transition: transform 0.16s ease, opacity 0.16s ease;
}

.afdian-cta:hover {
  transform: translateY(-1px);
  opacity: 0.92;
}

.afdian-cta img {
  display: block;
  height: 44px;
  width: auto;
}

.about-disclaimer {
  margin-top: 14px;
  padding: 0 4px;
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--ink-muted);
}

.about-disclaimer p {
  margin: 0;
}

.about-disclaimer p + p {
  margin-top: 3px;
}

.license-modal {
  width: min(560px, 92vw);
  max-height: 78vh;
  display: flex;
  flex-direction: column;
  border-radius: 16px;
  background: var(--bg-elevated, #151926);
  border: 1px solid var(--border-subtle);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
  overflow: hidden;
}

.license-modal-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 18px 20px 14px;
  border-bottom: 1px solid var(--border-subtle);
}

.license-modal-head h3 {
  margin: 0;
  font-size: 15.5px;
  font-weight: 700;
  color: var(--ink-primary);
}

.license-modal-head p {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
}

.license-modal-body {
  padding: 14px 20px 18px;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.license-group-title {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--ink-muted);
  margin-bottom: 8px;
}

.license-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.license-item {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 9px 12px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--ink-primary);
  cursor: pointer;
  text-align: left;
  transition: border-color 0.15s ease, background 0.15s ease;
}

.license-item:hover {
  border-color: var(--accent-border);
  background: var(--accent-soft);
}

.license-item-main {
  display: flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
}

.license-item-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
}

.license-item-note {
  font-size: 11.5px;
  color: var(--ink-muted);
}

.license-item-right {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.license-badge {
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: var(--accent);
  background: var(--accent-soft);
}

.license-ext-icon {
  color: var(--ink-muted);
}
</style>
