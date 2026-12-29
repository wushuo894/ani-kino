<script setup lang="ts">
import { applySortMove, useSortableList } from '../../composables/useSortableList'
import { computed, onMounted, ref } from 'vue'
import { NButton, NIcon, NModal, NSelect, NSpace, NSwitch, useMessage } from 'naive-ui'
import { isMyGo, runtime } from 'mygo-runtime'
import {
  CheckmarkCircleOutline,
  DesktopOutline,
  MoonOutline,
  ReorderTwoOutline,
  SunnyOutline,
} from '@vicons/ionicons5'
import { useTheme, type ThemeMode } from '../../composables/useTheme'
import { useAccent, ACCENT_PRESETS } from '../../composables/useAccent'
import { useCrossSourceGrouping } from '../../composables/useCrossSourceGrouping'
import MyMediaCoverCard from '../home/MyMediaCoverCard.vue'
import { App, type AppSettings, type MediaShelf } from '../../mygo'

const props = defineProps<{
  settings: AppSettings
  allHomeShelves: MediaShelf[]
  shelfVisibilitySummary: string
}>()

const emit = defineEmits<{
  'open-shelf-sort': []
  'open-shelf-visibility': []
}>()

const { themeMode, isDark, setThemeMode } = useTheme()
const { setAccentColor } = useAccent()
const groupAcrossSources = useCrossSourceGrouping()
const message = useMessage()
const linuxDesktop = isMyGo() && runtime().platform === 'linux'
const webViewAcceleration = ref<boolean | null>(null)
const savingWebViewAcceleration = ref(false)

onMounted(async () => {
  if (!linuxDesktop) return
  try {
    webViewAcceleration.value = await App.getWebViewHardwareAcceleration()
  } catch {
    message.error('读取界面硬件加速设置失败')
  }
})

// 硬件加速是本机启动选项，切换时单独保存，避免随其他设置同步到其他设备。
async function setWebViewAcceleration(enabled: boolean) {
  savingWebViewAcceleration.value = true
  try {
    await App.setWebViewHardwareAcceleration(enabled)
    webViewAcceleration.value = enabled
    message.success('已保存。完全退出 AniKino 后重新打开即可生效。')
  } catch {
    message.error('保存界面硬件加速设置失败')
  } finally {
    savingWebViewAcceleration.value = false
  }
}

const themeOptions: { id: ThemeMode; label: string; desc: string; icon: any }[] = [
  { id: 'system', label: '跟随系统', desc: '自动匹配 macOS / Windows 系统浅色与深色模式', icon: DesktopOutline },
  { id: 'light', label: '浅色模式', desc: '清爽通透磨砂玻璃，适合白天光线充足环境', icon: SunnyOutline },
  { id: 'dark', label: '深色模式', desc: '沉浸式深炭影院视觉，暗光更护眼', icon: MoonOutline },
]

function selectTheme(next: ThemeMode) {
  setThemeMode(next)
  props.settings.theme = next
}

function selectAccent(id: string) {
  props.settings.accentColor = id
  setAccentColor(id, isDark.value)
}

const heroIntervalOptions = [
  { label: '5 秒', value: 5 },
  { label: '8 秒', value: 8 },
  { label: '12 秒', value: 12 },
  { label: '15 秒', value: 15 },
]

const posterDensityOptions = [
  { id: 'compact', label: '紧凑' },
  { id: 'normal', label: '标准' },
  { id: 'large', label: '大海报' },
]

const defaultSortOptions = [
  { label: '最近更新', value: 'updated' },
  { label: '社区评分', value: 'rating' },
  { label: '首播年份', value: 'year' },
  { label: '标题名称', value: 'title' },
]

const myMediaCoverStyleOptions = [
  { id: 'wall', label: '倾斜海报墙' },
  { id: 'slant', label: '经典斜墙' },
  { id: 'fan', label: '扇形层叠' },
  { id: 'strips', label: '斜切切片' },
  { id: 'coverflow', label: '3D 画廊' },
  { id: 'filmstrip', label: '电影胶片' },
  { id: 'bento', label: '杂志拼贴' },
  { id: 'polaroid', label: '拍立得' },
  { id: 'vinyl', label: '黑胶唱片' },
  { id: 'mosaic', label: '六宫格' },
  { id: 'spotlight', label: '聚光卡叠' },
  { id: 'ticket', label: '影院票根' },
  { id: 'minimal', label: '极简图文' },
]

const coverStyleModalOpen = ref(false)
const currentCoverStyleId = computed(() => props.settings?.myMediaCoverStyle || 'wall')
const currentCoverStyleLabel = computed(
  () => myMediaCoverStyleOptions.find((o) => o.id === currentCoverStyleId.value)?.label || '倾斜海报墙',
)

const FALLBACK_PREVIEW_POSTERS = [
  ['#4f46e5', '#06b6d4'],
  ['#ec4899', '#8b5cf6'],
  ['#f59e0b', '#ef4444'],
  ['#10b981', '#0ea5e9'],
  ['#6366f1', '#a855f7'],
  ['#14b8a6', '#2563eb'],
].map(([c1, c2], idx) => {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="300" viewBox="0 0 200 300"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0%" stop-color="${c1}"/><stop offset="100%" stop-color="${c2}"/></linearGradient></defs><rect width="200" height="300" fill="url(#g)"/><circle cx="${50 + idx * 18}" cy="${85 + idx * 12}" r="62" fill="rgba(255,255,255,0.16)"/><rect x="24" y="218" width="110" height="12" rx="6" fill="rgba(255,255,255,0.45)"/><rect x="24" y="240" width="72" height="8" rx="4" fill="rgba(255,255,255,0.28)"/></svg>`
  return `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`
})

const previewCoverData = computed(() => {
  const posters: string[] = []
  const seen = new Set<string>()
  let ambient = ''
  let sampleTitle = '番剧'
  let sampleCount = 24
  for (const sh of props.allHomeShelves) {
    if (sh.id.startsWith('local-dir:') && sh.title) {
      sampleTitle = sh.title
      if (sh.totalCount && sh.totalCount > 0) sampleCount = sh.totalCount
      else if (sh.items?.length) sampleCount = sh.items.length
    }
    for (const it of sh.items || []) {
      if (!ambient && (it.backdropUrl || it.posterUrl)) {
        ambient = it.backdropUrl || it.posterUrl
      }
      const p = (it.posterUrl || '').trim()
      if (!p || seen.has(p)) continue
      seen.add(p)
      posters.push(p)
      if (posters.length >= 6) break
    }
    if (posters.length >= 6) break
  }
  while (posters.length < 6) {
    posters.push(FALLBACK_PREVIEW_POSTERS[posters.length % FALLBACK_PREVIEW_POSTERS.length])
  }
  const shelf: MediaShelf = {
    id: 'local-dir:preview',
    sourceId: 'preview',
    title: sampleTitle,
    coverUrl: '',
    collection: 'tvshows',
    canScan: false,
    items: Array.from({ length: sampleCount }, (_, i) => ({
      id: String(i),
      sourceId: 'preview',
      sourceType: 'local',
      mediaType: 'series',
      title: sampleTitle,
      originalTitle: '',
      plot: '',
      rating: 0,
      year: 0,
      premiered: '',
      runtime: 0,
      genres: [],
      collection: '',
      actors: [],
      posterUrl: '',
      posterPath: '',
      backdropUrl: '',
      backdropPath: '',
      backdropUrls: [],
      logoUrl: '',
      logoPath: '',
      dirPath: '',
      totalEpisodes: 0,
      episodeCount: 0,
      played: false,
      favorite: false,
      updatedAt: 0,
      tmdbId: 0,
      scrapeStatus: '',
      metadataLocked: false,
      fingerprint: '',
      lastScrapedAt: 0,
      episodeGroupId: '',
    })),
  }
  return { shelf, posters, ambient: ambient || posters[0] }
})

const DEFAULT_HOME_SECTIONS = [
  { key: 'continue', title: '继续观看', desc: '最近未看完的续播横图卡片' },
  { key: 'schedule', title: '追番时间表', desc: 'ANI-RSS 按周几分组的今日更新表' },
  { key: 'mymedia', title: '我的媒体', desc: '各媒体库入口横向封面卡片' },
  { key: 'shelves', title: '媒体库海报行', desc: '按每个媒体库分排展示的横向海报墙' },
] as const

type HomeSectionKey = (typeof DEFAULT_HOME_SECTIONS)[number]['key']

const orderedHomeSections = computed(() => {
  const raw = props.settings.homeSectionOrder || []
  const seen = new Set<string>()
  const out: (typeof DEFAULT_HOME_SECTIONS)[number][] = []
  for (const k of raw) {
    const found = DEFAULT_HOME_SECTIONS.find((s) => s.key === k)
    if (found && !seen.has(found.key)) {
      seen.add(found.key)
      out.push(found)
    }
  }
  for (const s of DEFAULT_HOME_SECTIONS) {
    if (!seen.has(s.key)) out.push(s)
  }
  return out
})

function isHomeSectionEnabled(key: HomeSectionKey): boolean {
  if (key === 'continue') return Boolean(props.settings.homeShowContinue)
  if (key === 'schedule') return Boolean(props.settings.homeShowSchedule)
  if (key === 'mymedia') return Boolean(props.settings.homeShowMyMedia)
  return true
}

function toggleHomeSectionEnabled(key: HomeSectionKey, val: boolean) {
  if (key === 'continue') props.settings.homeShowContinue = val
  else if (key === 'schedule') props.settings.homeShowSchedule = val
  else if (key === 'mymedia') props.settings.homeShowMyMedia = val
}

const homeSectionListRef = ref<HTMLElement | null>(null)
useSortableList(homeSectionListRef, { item: '.sortable-row', ghostClass: 'dragging' }, move => {
  const next = applySortMove(orderedHomeSections.value, section => section.key, move)
  if (next) props.settings.homeSectionOrder = next.map(section => section.key)
})

function resetHomeSectionOrder() {
  props.settings.homeSectionOrder = DEFAULT_HOME_SECTIONS.map((s) => s.key)
}
</script>

<template>
  <section class="setting-pane">
    <div class="pane-head">
      <h2>外观与首页</h2>
      <p>自定义应用色彩主题、莫奈氛围背景、首页模块排序与海报墙密度</p>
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

    <div class="sub-heading">强调色与氛围背景</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">主题强调色</div>
          <div class="row-sub">自定义按钮、选中态与进度条高亮色彩，点击即时生效</div>
        </div>
        <div class="accent-swatches" role="radiogroup" aria-label="主题强调色">
          <button
            v-for="acc in ACCENT_PRESETS"
            :key="acc.id"
            type="button"
            class="accent-swatch"
            :class="{ active: (settings.accentColor || 'indigo') === acc.id }"
            :title="acc.label"
            :style="{ '--swatch': isDark ? acc.dark : acc.light }"
            @click="selectAccent(acc.id)"
          >
            <span class="swatch-dot" />
          </button>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">动态莫奈氛围底图</div>
          <div class="row-sub">在首页与详情页底层叠加随剧照变化的柔和模糊光晕，关闭后更省电纯粹</div>
        </div>
        <NSwitch v-model:value="settings.enableMonetBg" />
      </div>

      <div v-if="linuxDesktop" class="setting-row">
        <div class="row-text">
          <div class="row-title">界面硬件加速</div>
          <div class="row-sub">强制使用 GPU 渲染界面。更改会自动保存，重启应用后生效。</div>
        </div>
        <NSwitch
          :value="webViewAcceleration ?? false"
          :disabled="webViewAcceleration === null"
          :loading="savingWebViewAcceleration"
          aria-label="界面硬件加速"
          @update:value="setWebViewAcceleration"
        />
      </div>
    </div>

    <div class="sub-heading-row">
      <div class="sub-heading">首页模块与排序</div>
      <NButton size="tiny" quaternary @click="resetHomeSectionOrder">恢复默认顺序</NButton>
    </div>
    <div ref="homeSectionListRef" class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">显示 Hero 大图轮播</div>
          <div class="row-sub">首页顶部固定全屏移轴剧照轮播区</div>
        </div>
        <NSwitch v-model:value="settings.homeShowHero" />
      </div>

      <template v-if="settings.homeShowHero">
        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">Hero 自动轮播</div>
            <div class="row-sub">自动切换推荐剧照，鼠标悬停在剧照区域时自动暂停</div>
          </div>
          <NSpace size="small" align="center">
            <NSelect
              v-if="settings.heroAutoPlay"
              v-model:value="settings.heroAutoPlaySec"
              size="small"
              :options="heroIntervalOptions"
              style="width: 96px"
            />
            <NSwitch v-model:value="settings.heroAutoPlay" />
          </NSpace>
        </div>
      </template>

      <div
        v-for="sec in orderedHomeSections"
        :key="sec.key"
        class="setting-row sortable-row"
        :data-id="sec.key"
      >
        <div class="sortable-left">
          <span class="drag-handle" title="拖拽调整顺序">
            <NIcon :size="15"><ReorderTwoOutline /></NIcon>
          </span>
          <div class="row-text">
            <div class="row-title">{{ sec.title }}</div>
            <div class="row-sub">{{ sec.desc }}</div>
          </div>
        </div>
        <div class="sortable-controls">
          <NSwitch
            v-if="sec.key !== 'shelves'"
            :value="isHomeSectionEnabled(sec.key)"
            @update:value="(v) => toggleHomeSectionEnabled(sec.key, v)"
          />
          <NButton
            v-else
            size="tiny"
            secondary
            @click="emit('open-shelf-sort')"
          >
            排序
          </NButton>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">跨源合并</div>
          <div class="row-sub">合并继续观看、搜索、收藏和观看记录里的同一作品，并允许详情推荐从其他播放源补充。</div>
        </div>
        <NSwitch v-model:value="groupAcrossSources" aria-label="跨源合并" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">首页媒体库排序</div>
          <div class="row-sub">调整海报行和「我的媒体」的展示顺序</div>
        </div>
        <NButton size="small" secondary @click="emit('open-shelf-sort')">自定义</NButton>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">媒体库隐藏管理</div>
          <div class="row-sub">{{ shelfVisibilitySummary }}</div>
        </div>
        <NButton size="small" secondary @click="emit('open-shelf-visibility')">管理</NButton>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">「我的媒体」封面样式</div>
          <div class="row-sub">
            当前：{{ currentCoverStyleLabel }} · 共 {{ myMediaCoverStyleOptions.length }} 款风格（本地 / 网盘 / ANI-RSS）
          </div>
        </div>
        <div class="cover-style-inline-ctrl">
          <button
            type="button"
            class="cover-style-mini-trigger"
            :title="`当前样式：${currentCoverStyleLabel}，点击更换`"
            @click="coverStyleModalOpen = true"
          >
            <MyMediaCoverCard
              :shelf="previewCoverData.shelf"
              :style-mode="currentCoverStyleId"
              :posters="previewCoverData.posters"
              :ambient="previewCoverData.ambient"
            />
          </button>
          <NButton size="small" secondary @click="coverStyleModalOpen = true">更换样式</NButton>
        </div>
      </div>
    </div>

    <NModal v-model:show="coverStyleModalOpen" :mask-closable="true">
      <div class="cover-style-modal">
        <div class="cover-style-modal-head">
          <div>
            <h3>选择「我的媒体」封面样式</h3>
            <p>当前选中：{{ currentCoverStyleLabel }} · 实时预览本地、网盘与 ANI-RSS 媒体库卡片效果</p>
          </div>
          <NButton size="small" type="primary" @click="coverStyleModalOpen = false">完成</NButton>
        </div>
        <div class="cover-style-modal-body">
          <div class="cover-style-grid" role="radiogroup" aria-label="我的媒体封面样式">
            <button
              v-for="opt in myMediaCoverStyleOptions"
              :key="opt.id"
              type="button"
              class="cover-style-card"
              :class="{ active: currentCoverStyleId === opt.id }"
              @click="settings.myMediaCoverStyle = opt.id"
            >
              <div class="cover-style-preview">
                <MyMediaCoverCard
                  :shelf="previewCoverData.shelf"
                  :style-mode="opt.id"
                  :posters="previewCoverData.posters"
                  :ambient="previewCoverData.ambient"
                />
                <span v-if="currentCoverStyleId === opt.id" class="cover-style-check">
                  <NIcon :size="14"><CheckmarkCircleOutline /></NIcon>
                </span>
              </div>
              <span class="cover-style-label">{{ opt.label }}</span>
            </button>
          </div>
        </div>
      </div>
    </NModal>

    <div class="sub-heading">海报墙与展示细节</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">海报卡片密度</div>
          <div class="row-sub">控制媒体库、收藏与搜索结果页的默认海报网格大小</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="海报卡片密度">
          <button
            v-for="opt in posterDensityOptions"
            :key="opt.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.posterDensity || 'normal') === opt.id }"
            @click="settings.posterDensity = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">默认排序方式</div>
          <div class="row-sub">进入媒体库和收藏页时的默认排序规则</div>
        </div>
        <div class="row-control" style="min-width: 160px">
          <NSelect
            v-model:value="settings.defaultSortBy"
            size="small"
            :options="defaultSortOptions"
          />
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">显示集数与已看角标</div>
          <div class="row-sub">在海报右上角显示剧集总数圆点或已看完对勾</div>
        </div>
        <NSwitch v-model:value="settings.showPosterBadges" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">显示社区评分角标</div>
          <div class="row-sub">在海报左下角与追番时间表中展示作品评分</div>
        </div>
        <NSwitch v-model:value="settings.showRatingBadge" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">显示日语原名 / 副标题</div>
          <div class="row-sub">在海报卡片标题下方与详情页展示作品原名，方便追番对照</div>
        </div>
        <NSwitch v-model:value="settings.showOriginalTitle" />
      </div>
    </div>
  </section>
</template>

<style scoped src="./pane-common.css"></style>
<style scoped>
.option-grid {
  display: grid;
  gap: 12px;
}

.option-grid.three-col {
  grid-template-columns: repeat(3, minmax(0, 1fr));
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

.accent-swatches {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.accent-swatch {
  width: 28px;
  height: 28px;
  padding: 3px;
  border-radius: 999px;
  border: 2px solid transparent;
  background: transparent;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  transition: transform 0.15s ease, border-color 0.15s ease;
}

.accent-swatch:hover {
  transform: scale(1.08);
}

.accent-swatch.active {
  border-color: var(--swatch);
}

.accent-swatch .swatch-dot {
  width: 100%;
  height: 100%;
  border-radius: 999px;
  background: var(--swatch);
}

.sub-heading-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 22px;
  margin-bottom: 10px;
}

.sub-heading-row .sub-heading {
  margin: 0;
}

.sortable-row {
  position: relative;
  transition: background 0.15s ease, opacity 0.15s ease, transform 0.15s ease;
}

.sortable-row.dragging {
  opacity: 0.42;
  background: var(--accent-soft);
  outline: 1.5px dashed var(--accent-border);
  outline-offset: -2px;
  border-radius: 10px;
}





.sortable-left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex: 1;
}

.drag-handle {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 6px;
  color: var(--ink-muted);
  cursor: grab;
  flex-shrink: 0;
}

.drag-handle:hover {
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
}

.sortable-controls {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.cover-style-inline-ctrl {
  display: inline-flex;
  align-items: center;
  gap: 12px;
  flex-shrink: 0;
}

.cover-style-mini-trigger {
  position: relative;
  width: 96px;
  aspect-ratio: 16 / 9;
  padding: 0;
  border-radius: 8px;
  overflow: hidden;
  border: 1px solid var(--border-strong);
  background: var(--bg-canvas);
  cursor: pointer;
  transition: transform 0.16s ease, border-color 0.16s ease;
}

.cover-style-mini-trigger:hover {
  transform: scale(1.04);
  border-color: var(--accent);
}

.cover-style-modal {
  width: min(820px, 92vw);
  max-height: 82vh;
  display: flex;
  flex-direction: column;
  border-radius: 16px;
  background: var(--bg-surface-strong);
  border: 1px solid var(--border-subtle);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
  overflow: hidden;
}

.cover-style-modal-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 18px 22px 14px;
  border-bottom: 1px solid var(--border-subtle);
}

.cover-style-modal-head h3 {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
}

.cover-style-modal-head p {
  margin: 4px 0 0;
  font-size: 12.5px;
  color: var(--ink-muted);
}

.cover-style-modal-body {
  padding: 18px 22px 22px;
  overflow-y: auto;
}

.cover-style-grid {
  width: 100%;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(176px, 1fr));
  gap: 14px;
}

.cover-style-card {
  border: 1.5px solid var(--border-subtle);
  border-radius: 12px;
  padding: 6px 6px 8px;
  background: var(--bg-nav-hover);
  cursor: pointer;
  display: flex;
  flex-direction: column;
  gap: 7px;
  text-align: left;
  transition: border-color 0.18s ease, background 0.18s ease, transform 0.18s ease;
}

.cover-style-card:hover {
  border-color: color-mix(in srgb, var(--accent) 48%, var(--border-subtle));
  background: color-mix(in srgb, var(--ink-primary) 8%, transparent);
  transform: translateY(-2px);
}

.cover-style-card.active {
  border-color: var(--accent);
  background: color-mix(in srgb, var(--accent-soft) 65%, var(--bg-nav-hover));
}

.cover-style-preview {
  position: relative;
  width: 100%;
  aspect-ratio: 16 / 9;
  border-radius: 8px;
  overflow: hidden;
}

.cover-style-check {
  position: absolute;
  top: 6px;
  right: 6px;
  z-index: 6;
  width: 22px;
  height: 22px;
  border-radius: 999px;
  background: var(--accent);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 3px 10px rgba(0, 0, 0, 0.35);
}

.cover-style-label {
  padding: 0 4px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
}

.cover-style-card.active .cover-style-label {
  color: var(--accent);
}
</style>
