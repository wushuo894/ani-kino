<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { NButton, NIcon, NInput, NSelect, useMessage } from 'naive-ui'
import { confirmAction } from '../../composables/useConfirmDialog'
import { ArrowDownOutline, ArrowUpOutline, SparklesOutline, TrashOutline } from '@vicons/ionicons5'
import { App, type AppSettings, type ImageCacheStats, type PluginScraperMeta } from '../../mygo'
import { formatFileSize } from '../../utils/externalPlayer'

const props = defineProps<{
  settings: AppSettings
  cacheStats: ImageCacheStats
}>()

const emit = defineEmits<{
  'open-sources': []
  'open-plugins': []
  'update:cacheStats': [stats: ImageCacheStats]
}>()

const message = useMessage()
const clearingCache = ref(false)
const providers = ref<PluginScraperMeta[]>([])

const tmdbLangOptions = [
  { label: '简体中文 (zh-CN)', value: 'zh-CN' },
  { label: '繁體中文 (zh-TW)', value: 'zh-TW' },
  { label: '日本語 (ja-JP)', value: 'ja-JP' },
  { label: 'English (en-US)', value: 'en-US' },
]

const cacheLimitOptions = [
  { label: '512 MB', value: 512 },
  { label: '1 GB', value: 1024 },
  { label: '2 GB', value: 2048 },
  { label: '4 GB', value: 4096 },
  { label: '8 GB', value: 8192 },
  { label: '不限制', value: 0 },
]

async function loadProviders() {
  try {
    providers.value = (await App.listScraperProviders()) || []
  } catch {
    providers.value = []
  }
}

function moveProvider(index: number, delta: -1 | 1) {
  const nextIdx = index + delta
  if (nextIdx < 0 || nextIdx >= providers.value.length) return
  const list = [...providers.value]
  const [picked] = list.splice(index, 1)
  list.splice(nextIdx, 0, picked)
  providers.value = list
  props.settings.scraperPriority = list.map((p) => p.id)
}

watch(
  () => props.settings.tmdbApiKey,
  (val) => {
    const tmdb = providers.value.find((p) => p.id === 'tmdb')
    if (tmdb) {
      tmdb.configured = Boolean((val || '').trim())
    }
  },
)

onMounted(() => {
  void loadProviders()
})

async function confirmClearCache() {
  const ok = await confirmAction({
    title: '清理本地缓存',
    content: `确定清理全部 ${props.cacheStats.fileCount} 个本地缓存文件（含海报、剧照、进度条缩略图与繁转简字幕）？清理后浏览时将按需重新生成。`,
    tone: 'warning',
    confirmText: '清理',
  })
  if (ok) {
    await handleClearCache()
  }
}

async function handleClearCache() {
  clearingCache.value = true
  try {
    await App.clearImageCache()
    const stats = await App.getImageCacheStats()
    emit('update:cacheStats', stats)
    message.success('已清理本地图片缓存')
  } catch (err: any) {
    message.error(err?.message || '清理缓存失败')
  } finally {
    clearingCache.value = false
  }
}
</script>

<template>
  <section class="setting-pane">
    <div class="pane-head">
      <h2>刮削与媒体</h2>
      <p>刮削源优先级、TMDB 凭据、默认语言与封面缓存管理</p>
    </div>

    <div class="sub-heading-row">
      <div class="sub-heading">刮削源与优先级</div>
      <NButton size="tiny" quaternary @click="emit('open-plugins')">获取更多刮削插件</NButton>
    </div>
    <div class="group-box">
      <div v-for="(prov, idx) in providers" :key="prov.id" class="setting-row">
        <div class="prov-left">
          <div class="prov-rank">{{ idx + 1 }}</div>
          <div class="prov-icon" :class="{ 'has-img': Boolean(prov.iconDataUrl) }">
            <img v-if="prov.iconDataUrl" :src="prov.iconDataUrl" :alt="prov.name" />
            <NIcon v-else :size="16"><SparklesOutline /></NIcon>
          </div>
          <div class="row-text">
            <div class="row-title prov-title-line">
              <span>{{ prov.name }}</span>
              <span v-if="prov.version" class="prov-ver">v{{ prov.version }}</span>
              <span class="prov-status" :class="prov.configured ? 'ok' : 'warn'">
                {{ prov.configured ? '已就绪' : '未配置 Key' }}
              </span>
            </div>
            <div class="row-sub">{{ prov.description || '在线元数据刮削源，按顺序优先匹配并在未命中时自动回退' }}</div>
          </div>
        </div>
        <div class="prov-ops">
          <NButton
            size="tiny"
            quaternary
            circle
            :disabled="idx === 0"
            title="提高优先级"
            @click="moveProvider(idx, -1)"
          >
            <template #icon><NIcon><ArrowUpOutline /></NIcon></template>
          </NButton>
          <NButton
            size="tiny"
            quaternary
            circle
            :disabled="idx === providers.length - 1"
            title="降低优先级"
            @click="moveProvider(idx, 1)"
          >
            <template #icon><NIcon><ArrowDownOutline /></NIcon></template>
          </NButton>
        </div>
      </div>
      <div v-if="providers.length <= 1" class="setting-row prov-hint-row">
        <div class="row-sub">可在「插件与商店」安装 Bangumi 等刮削插件，自动按上方顺序链式匹配与回退</div>
      </div>
    </div>

    <div class="sub-heading">TMDB 在线刮削</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">TMDB API Key</div>
          <div class="row-sub">支持 TMDB v3 API Key 或 v4 Read Access Token，自动复用程序全局代理设置</div>
        </div>
        <div class="row-control wide">
          <NInput
            v-model:value="settings.tmdbApiKey"
            type="password"
            show-password-on="click"
            size="small"
            placeholder="填写 TMDB API Key 或 Bearer Token"
          />
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">默认刮削语言</div>
          <div class="row-sub">作为各本地与远程播放源的默认刮削语言，可在单个播放源配置中单独覆盖</div>
        </div>
        <div class="row-control" style="width: 190px">
          <NSelect v-model:value="settings.tmdbLanguage" size="small" :options="tmdbLangOptions" />
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">播放源独立刮削策略</div>
          <div class="row-sub">单源自动刮削开关、并发线程、请求间隔、增量扫描、NFO / 图像落盘与背景图数量均按播放源独立配置</div>
        </div>
        <NButton size="small" secondary @click="emit('open-sources')">前往管理</NButton>
      </div>
    </div>

    <div class="sub-heading">媒体图片缓存</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">图片与缩略图缓存</div>
          <div class="row-sub">
            已缓存 {{ cacheStats.fileCount }} 个文件，共占用 {{ formatFileSize(cacheStats.totalSize) || '0 B' }}
          </div>
        </div>
        <NButton size="small" secondary :loading="clearingCache" @click="confirmClearCache">
          <template #icon>
            <NIcon><TrashOutline /></NIcon>
          </template>
          清理缓存
        </NButton>
      </div>
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">缓存容量上限</div>
          <div class="row-sub">超出上限时自动清理最久未访问的缓存图片</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="缓存容量上限">
          <button
            v-for="opt in cacheLimitOptions"
            :key="opt.value"
            type="button"
            class="lang-seg-btn"
            :class="{
              active:
                ([0, 512, 1024, 2048, 4096, 8192].includes(settings.imageCacheMaxMb)
                  ? settings.imageCacheMaxMb
                  : 2048) === opt.value,
            }"
            @click="settings.imageCacheMaxMb = opt.value"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
@import './pane-common.css';

.sub-heading-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 22px;
  margin-bottom: 8px;
}

.sub-heading-row .sub-heading {
  margin: 0;
}

.prov-left {
  display: flex;
  align-items: center;
  gap: 11px;
  min-width: 0;
  flex: 1;
}

.prov-rank {
  width: 20px;
  height: 20px;
  border-radius: 6px;
  background: var(--bg-surface-strong);
  color: var(--ink-secondary);
  font-size: 11px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.prov-icon {
  width: 32px;
  height: 32px;
  border-radius: 9px;
  background: color-mix(in srgb, var(--accent) 14%, transparent);
  color: var(--accent);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  flex-shrink: 0;
}

.prov-icon.has-img {
  background: transparent;
}

.prov-icon img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.prov-title-line {
  display: flex;
  align-items: center;
  gap: 7px;
  flex-wrap: wrap;
}

.prov-ver {
  font-size: 11px;
  font-weight: 500;
  color: var(--ink-muted);
}

.prov-status {
  font-size: 11px;
  font-weight: 600;
  padding: 1px 7px;
  border-radius: 999px;
}

.prov-status.ok {
  background: rgba(34, 197, 94, 0.14);
  color: #22c55e;
}

.prov-status.warn {
  background: rgba(245, 158, 11, 0.14);
  color: #f59e0b;
}

.prov-ops {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
}

.prov-hint-row {
  padding-top: 10px;
  padding-bottom: 10px;
}
</style>
