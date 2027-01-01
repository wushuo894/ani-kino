<script setup lang="ts">
import { computed, ref } from 'vue'
import { LayersOutline } from '@vicons/ionicons5'
import { getPluginIcon } from '../../composables/usePluginIcons'
import { imageURL } from '../../utils/imageURL'

const props = withDefaults(
  defineProps<{
    type: string
    size?: number
    radius?: number
    iconUrl?: string
  }>(),
  {
    size: 34,
    radius: 0,
    iconUrl: '',
  },
)

const COLOR_MAP: Record<string, string> = {
  anikino: '#7068ef',
  emby: '#52b54b',
  jellyfin: '#aa5cc3',
  plex: '#e5a00d',
  anirss: '#6366f1',
  webdav: '#0ea5e9',
  openlist: '#06b6d4',
  smb: '#14b8a6',
  nfs: '#f97316',
  local: '#38bdf8',
}

const accentColor = computed(() => COLOR_MAP[props.type] || '#6366f1')
const boxRadius = computed(() => (props.radius > 0 ? props.radius : Math.round(props.size * 0.3)))
const iconPx = computed(() => Math.round(props.size * 0.56))
// 普通播放源优先使用显式图标，其次读取插件图标。
const resolvedIcon = computed(() => props.type === 'all' ? '' : imageURL(props.iconUrl || getPluginIcon(props.type)) || '')
const failedIcon = ref('')
</script>

<template>
  <img
    v-if="resolvedIcon && resolvedIcon !== failedIcon"
    :src="resolvedIcon"
    :style="{
      width: `${size}px`,
      height: `${size}px`,
      borderRadius: `${boxRadius}px`,
    }"
    class="src-type-plugin-img"
    alt=""
    aria-hidden="true"
    @error="failedIcon = resolvedIcon"
  />
  <span
    v-else
    class="src-type-icon"
    :class="{ 'src-type-icon-all': type === 'all' }"
    :style="{
      '--sti-color': accentColor,
      width: `${size}px`,
      height: `${size}px`,
      borderRadius: `${boxRadius}px`,
    }"
    aria-hidden="true"
  >
    <!-- 全部播放源与详情页的切换来源入口共用叠层图标。 -->
    <LayersOutline v-if="type === 'all'" :style="{ width: `${iconPx}px`, height: `${iconPx}px` }" />
    <!-- 原生连接沿用客户端图标。 -->
    <img v-else-if="type === 'anikino'" src="/favicon.svg" alt="" :width="size" :height="size"
      style="background: linear-gradient(140deg, #8273ff, #3935a6); border-radius: inherit" />
    <!-- Emby：经典绿色菱形播放标志 -->
    <svg v-else-if="type === 'emby'" :width="iconPx" :height="iconPx" viewBox="0 0 24 24" fill="none">
      <path
        d="M11.15 2.35a1.2 1.2 0 0 1 1.7 0l8.8 8.8a1.2 1.2 0 0 1 0 1.7l-8.8 8.8a1.2 1.2 0 0 1-1.7 0l-8.8-8.8a1.2 1.2 0 0 1 0-1.7l8.8-8.8Z"
        fill="currentColor"
        fill-opacity="0.22"
        stroke="currentColor"
        stroke-width="1.8"
      />
      <path
        d="M10.1 8.65c0-.58.63-.94 1.13-.64l5.22 3.15a.75.75 0 0 1 0 1.28l-5.22 3.15a.75.75 0 0 1-1.13-.64V8.65Z"
        fill="currentColor"
      />
    </svg>

    <!-- Jellyfin：经典双环水母三叶标志 -->
    <svg v-else-if="type === 'jellyfin'" :width="iconPx" :height="iconPx" viewBox="0 0 24 24" fill="none">
      <path
        d="M12 2.6c-2.55 0-9.15 12.1-7.88 14.62 1.26 2.52 14.5 2.52 15.76 0C21.15 14.7 14.55 2.6 12 2.6Z"
        fill="currentColor"
        fill-opacity="0.2"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linejoin="round"
      />
      <path
        d="M12 7.8c-1.35 0-4.85 6.4-4.18 7.75.67 1.34 7.7 1.34 8.36 0C16.85 14.2 13.35 7.8 12 7.8Z"
        fill="currentColor"
      />
    </svg>

    <!-- Plex：经典琥珀金折角箭头 -->
    <svg v-else-if="type === 'plex'" :width="iconPx" :height="iconPx" viewBox="0 0 24 24" fill="none">
      <path
        d="M7.2 4.2h4.45l5.95 7.8-5.95 7.8H7.2l5.85-7.8L7.2 4.2Z"
        fill="currentColor"
      />
    </svg>

    <!-- ANI-RSS：订阅脉冲波 -->
    <svg v-else-if="type === 'anirss'" :width="iconPx" :height="iconPx" viewBox="0 0 24 24" fill="none">
      <circle cx="6.2" cy="17.8" r="2.1" fill="currentColor" />
      <path
        d="M4.5 11.2a8.3 8.3 0 0 1 8.3 8.3"
        stroke="currentColor"
        stroke-width="2.2"
        stroke-linecap="round"
      />
      <path
        d="M4.5 5.2a14.3 14.3 0 0 1 14.3 14.3"
        stroke="currentColor"
        stroke-width="2.2"
        stroke-linecap="round"
      />
    </svg>

    <!-- WebDAV：云端存储 -->
    <svg v-else-if="type === 'webdav'" :width="iconPx" :height="iconPx" viewBox="0 0 24 24" fill="none">
      <path
        d="M7.2 18.5h10.1a4.2 4.2 0 0 0 .8-8.32 5.6 5.6 0 0 0-10.72-1.56A4.1 4.1 0 0 0 7.2 18.5Z"
        fill="currentColor"
        fill-opacity="0.2"
        stroke="currentColor"
        stroke-width="1.9"
        stroke-linejoin="round"
      />
      <path
        d="M9.5 13.5h5M12 11v5"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linecap="round"
      />
    </svg>

    <!-- OpenList / AList：云盘聚合列表 -->
    <svg v-else-if="type === 'openlist'" :width="iconPx" :height="iconPx" viewBox="0 0 24 24" fill="none">
      <rect
        x="3.5"
        y="4.5"
        width="17"
        height="15"
        rx="3.2"
        fill="currentColor"
        fill-opacity="0.18"
        stroke="currentColor"
        stroke-width="1.8"
      />
      <circle cx="8" cy="9.5" r="1.35" fill="currentColor" />
      <circle cx="8" cy="14.5" r="1.35" fill="currentColor" />
      <path
        d="M11.5 9.5h5.2M11.5 14.5h5.2"
        stroke="currentColor"
        stroke-width="1.9"
        stroke-linecap="round"
      />
    </svg>

    <!-- SMB：局域网共享节点 -->
    <svg v-else-if="type === 'smb'" :width="iconPx" :height="iconPx" viewBox="0 0 24 24" fill="none">
      <path
        d="M3.5 7.5a2 2 0 0 1 2-2h4.1l1.8 2h7.1a2 2 0 0 1 2 2v5.5a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2v-7.5Z"
        fill="currentColor"
        fill-opacity="0.2"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linejoin="round"
      />
      <path
        d="M12 17v3M7.5 20h9"
        stroke="currentColor"
        stroke-width="1.9"
        stroke-linecap="round"
      />
    </svg>

    <!-- NFS：NAS / 服务器机架存储 -->
    <svg v-else-if="type === 'nfs'" :width="iconPx" :height="iconPx" viewBox="0 0 24 24" fill="none">
      <rect
        x="3.5"
        y="4.5"
        width="17"
        height="6.2"
        rx="1.8"
        fill="currentColor"
        fill-opacity="0.2"
        stroke="currentColor"
        stroke-width="1.8"
      />
      <rect
        x="3.5"
        y="13.3"
        width="17"
        height="6.2"
        rx="1.8"
        fill="currentColor"
        fill-opacity="0.2"
        stroke="currentColor"
        stroke-width="1.8"
      />
      <circle cx="7.4" cy="7.6" r="1.1" fill="currentColor" />
      <circle cx="7.4" cy="16.4" r="1.1" fill="currentColor" />
      <path d="M11.5 7.6h5.5M11.5 16.4h5.5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" />
    </svg>

    <!-- 本地目录：文件夹 -->
    <svg v-else :width="iconPx" :height="iconPx" viewBox="0 0 24 24" fill="none">
      <path
        d="M3.5 7.2a2 2 0 0 1 2-2h4.2l1.9 2.2h6.9a2 2 0 0 1 2 2v7.4a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2V7.2Z"
        fill="currentColor"
        fill-opacity="0.22"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linejoin="round"
      />
    </svg>
  </span>
</template>

<style scoped>
.src-type-plugin-img {
  object-fit: cover;
  flex-shrink: 0;
  display: block;
}

.src-type-icon {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--sti-color);
  background: linear-gradient(
    145deg,
    color-mix(in srgb, var(--sti-color) 24%, transparent),
    color-mix(in srgb, var(--sti-color) 10%, transparent)
  );
}

.src-type-icon-all {
  color: var(--accent);
  background: var(--accent-soft);
}
</style>
