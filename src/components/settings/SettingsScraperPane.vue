<script setup lang="ts">
import { ref } from 'vue'
import { NButton, NIcon, NInput, NSelect, useMessage } from 'naive-ui'
import { confirmAction } from '../../composables/useConfirmDialog'
import { TrashOutline } from '@vicons/ionicons5'
import { App, type AppSettings, type ImageCacheStats } from '../../mygo'
import { formatFileSize } from '../../utils/externalPlayer'

const props = defineProps<{
  settings: AppSettings
  cacheStats: ImageCacheStats
}>()

const emit = defineEmits<{
  'open-sources': []
  'update:cacheStats': [stats: ImageCacheStats]
}>()

const message = useMessage()
const clearingCache = ref(false)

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
      <p>TMDB 在线刮削凭据、默认语言与封面图片缓存管理</p>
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
          <div class="row-sub">作为各本地与远程播放源的默认 TMDB 刮削语言，可在单个播放源配置中单独覆盖</div>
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
          <div class="row-title">本地图片与缩略图缓存</div>
          <div class="row-sub">
            当前已缓存 {{ cacheStats.fileCount }} 个文件，共占用 {{ formatFileSize(cacheStats.totalSize) || '0 B' }}（含远端海报/剧照、TMDB 图与进度条缩略图）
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
          <div class="row-sub">超出上限时后台自动按最久未访问顺序清理至 85% 水位，避免磁盘无限增长</div>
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
</style>
