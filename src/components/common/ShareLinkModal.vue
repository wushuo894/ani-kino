<script setup lang="ts">
import { imageURL } from '../../utils/imageURL'
import { computed, ref, watch } from 'vue'
import { refAutoReset } from '@vueuse/core'
import { NIcon, NModal, NSwitch, useMessage } from 'naive-ui'
import {
  CheckmarkOutline,
  CloseOutline,
  CopyOutline,
  DocumentTextOutline,
  LinkOutline,
} from '@vicons/ionicons5'
import { App, type MediaItem } from '../../mygo'
import { useCopy } from '../../composables/useCopy'
import {
  buildShareLink,
  buildShareSummary,
  buildSocialShareUrl,
  formatShareEpisodeTag,
  formatShareTimestamp,
  type SocialSharePlatform,
} from '../../utils/shareLink'

const props = defineProps<{
  show: boolean
  item?: Partial<MediaItem> | null
  sourceId?: string
  itemId?: string
  title?: string
  posterUrl?: string
  season?: number
  episode?: number
  episodeTitle?: string
  pos?: number
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
}>()

const message = useMessage()
const { copyText } = useCopy()

const includeEpisode = ref(true)
const includePos = ref(true)
// 复制成功提示 1.8 秒后自动复位
const copiedKind = refAutoReset<'' | 'url' | 'text'>('', 1800)

const isSeries = computed(() => props.item?.mediaType !== 'movie')
const hasEpisode = computed(() => isSeries.value && typeof props.episode === 'number' && props.episode > 0)
const hasPos = computed(() => typeof props.pos === 'number' && Number.isFinite(props.pos) && props.pos >= 1)

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      includeEpisode.value = hasEpisode.value
      includePos.value = hasPos.value
      copiedKind.value = ''
    }
  },
)

const displayTitle = computed(() => (props.item?.title || props.title || '未命名作品').trim())
const displayPoster = computed(() => (props.posterUrl || props.item?.posterUrl || '').trim())
const episodeTag = computed(() => formatShareEpisodeTag(props.season, props.episode))
const posLabel = computed(() => (hasPos.value ? formatShareTimestamp(props.pos || 0) : ''))

const shareResult = computed(() =>
  buildShareLink({
    item: props.item,
    sourceId: props.sourceId,
    itemId: props.itemId,
    season: hasEpisode.value && includeEpisode.value ? props.season : undefined,
    episode: hasEpisode.value && includeEpisode.value ? props.episode : undefined,
    pos: hasPos.value && includePos.value ? props.pos : undefined,
  }),
)

const shareSummary = computed(() =>
  buildShareSummary({
    title: displayTitle.value,
    season: hasEpisode.value && includeEpisode.value ? props.season : undefined,
    episode: hasEpisode.value && includeEpisode.value ? props.episode : undefined,
    pos: hasPos.value && includePos.value ? props.pos : undefined,
  }),
)

const shareFullText = computed(() => `${shareSummary.value}\n${shareResult.value.url}`)

const modeBadge = computed(() => {
  if (shareResult.value.mode === 'tmdb') return { label: 'TMDB 通用', cls: 'badge-tmdb' }
  if (shareResult.value.mode === 'bangumi') return { label: 'Bangumi 通用', cls: 'badge-bgm' }
  return { label: '本机链接', cls: 'badge-local' }
})

async function handleCopyUrl() {
  const ok = await copyText(shareResult.value.url)
  if (!ok) {
    message.error('复制链接失败')
    return
  }
  copiedKind.value = 'url'
  message.success('已复制分享链接')
}

async function handleCopyText() {
  const ok = await copyText(shareFullText.value)
  if (!ok) {
    message.error('复制推荐文案失败')
    return
  }
  copiedKind.value = 'text'
  message.success('已复制推荐文案，可直接粘贴到聊天或动态')
}

async function handleShareTo(platform: SocialSharePlatform) {
  const { primary, fallback } = buildSocialShareUrl(platform, {
    title: displayTitle.value,
    summary: shareSummary.value,
    url: shareResult.value.url,
  })
  try {
    await App.openExternalURL(primary)
  } catch (err: any) {
    if (fallback) {
      try {
        await App.openExternalURL(fallback)
        return
      } catch {
        // 回退仍失败时抛出原错误
      }
    }
    message.error(err?.message || '打开分享页面失败')
  }
}

const socialChannels: { id: SocialSharePlatform; label: string; color: string }[] = [
  { id: 'telegram', label: 'Telegram', color: '#26A5E4' },
  { id: 'x', label: 'X / Twitter', color: '#94A3B8' },
  { id: 'weibo', label: '微博', color: '#E6162D' },
  { id: 'qq', label: 'QQ', color: '#12B7F5' },
  { id: 'reddit', label: 'Reddit', color: '#FF4500' },
  { id: 'email', label: '邮件', color: '#818CF8' },
]
</script>

<template>
  <NModal
    :show="show"
    :z-index="2600"
    :mask-closable="true"
    @update:show="(v) => emit('update:show', v)"
  >
    <div class="share-sheet" role="dialog" aria-modal="true" aria-labelledby="share-sheet-title">
      <header class="share-head">
        <div class="share-head-text">
          <h3 id="share-sheet-title">分享作品</h3>
          <p>生成 AniKino 直达链接，好友点击即可打开</p>
        </div>
        <button type="button" class="share-close-btn" aria-label="关闭" @click="emit('update:show', false)">
          <NIcon :size="16"><CloseOutline /></NIcon>
        </button>
      </header>

      <!-- 作品摘要卡 -->
      <div class="share-hero">
        <img v-if="displayPoster" class="share-poster" :src="imageURL(displayPoster)" :alt="displayTitle" />
        <div v-else class="share-poster share-poster-fallback">
          <NIcon :size="20"><LinkOutline /></NIcon>
        </div>
        <div class="share-meta">
          <div class="share-title-row">
            <span class="share-title" :title="displayTitle">{{ displayTitle }}</span>
            <span class="share-mode-badge" :class="modeBadge.cls">{{ modeBadge.label }}</span>
          </div>
          <div class="share-sub">
            <template v-if="hasEpisode && includeEpisode">
              <span>{{ episodeTag }}</span>
              <span v-if="episodeTitle" class="share-ep-title">· {{ episodeTitle }}</span>
            </template>
            <template v-else>
              <span>整部作品直达链接</span>
            </template>
            <span v-if="hasPos && includePos" class="share-pos-pill">{{ posLabel }}</span>
          </div>
        </div>
      </div>

      <!-- 分享粒度选项：合并为单一圆角分组列表，去多层套娃 -->
      <div v-if="hasEpisode || hasPos" class="share-group">
        <div v-if="hasEpisode" class="share-group-row" @click="includeEpisode = !includeEpisode">
          <div class="share-toggle-text">
            <span class="share-toggle-label">附带季与集号定位</span>
            <span class="share-toggle-desc">对方点击后直接定位到 {{ episodeTag }}</span>
          </div>
          <NSwitch v-model:value="includeEpisode" size="small" @click.stop />
        </div>
        <div v-if="hasPos" class="share-group-row" @click="includePos = !includePos">
          <div class="share-toggle-text">
            <span class="share-toggle-label">附带当前时间点</span>
            <span class="share-toggle-desc">对方点击后直接从 {{ posLabel }} 起播</span>
          </div>
          <NSwitch v-model:value="includePos" size="small" @click.stop />
        </div>
      </div>

      <!-- 链接预览与快捷复制 -->
      <div class="share-section">
        <div class="share-section-head">
          <span class="share-section-label">直达链接</span>
          <button
            type="button"
            class="share-text-copy-link"
            :class="{ 'is-done': copiedKind === 'text' }"
            @click="handleCopyText"
          >
            <NIcon :size="13">
              <CheckmarkOutline v-if="copiedKind === 'text'" />
              <DocumentTextOutline v-else />
            </NIcon>
            <span>{{ copiedKind === 'text' ? '已复制推荐文案' : '复制推荐文案' }}</span>
          </button>
        </div>

        <div class="share-link-bar">
          <span class="share-link-code" :title="shareResult.url">{{ shareResult.url }}</span>
          <button
            type="button"
            class="share-copy-pill"
            :class="{ 'is-done': copiedKind === 'url' }"
            @click="handleCopyUrl"
          >
            <NIcon :size="14">
              <CheckmarkOutline v-if="copiedKind === 'url'" />
              <CopyOutline v-else />
            </NIcon>
            <span>{{ copiedKind === 'url' ? '已复制' : '复制链接' }}</span>
          </button>
        </div>
      </div>

      <!-- 社交媒体一键分享 -->
      <div class="share-section">
        <span class="share-section-label">分享到</span>
        <div class="share-social-grid">
          <button
            v-for="ch in socialChannels"
            :key="ch.id"
            type="button"
            class="social-btn"
            :style="{ '--brand': ch.color }"
            @click="handleShareTo(ch.id)"
          >
            <span class="social-icon">
              <!-- Telegram -->
              <svg v-if="ch.id === 'telegram'" viewBox="0 0 24 24" width="16" height="16" fill="currentColor">
                <path
                  d="M20.665 3.717l-17.73 6.837c-1.21.486-1.203 1.161-.222 1.462l4.552 1.42 10.532-6.645c.498-.303.953-.14.579.192l-8.533 7.701h-.002l.002.001-.314 4.692c.46 0 .663-.211.921-.46l2.211-2.15 4.599 3.397c.848.467 1.457.227 1.668-.785l3.019-14.228c.309-1.239-.473-1.8-1.282-1.434z"
                />
              </svg>
              <!-- X / Twitter -->
              <svg v-else-if="ch.id === 'x'" viewBox="0 0 24 24" width="14" height="14" fill="currentColor">
                <path
                  d="M18.244 2.25h3.308l-7.227 8.26 8.502 11.24H16.17l-5.214-6.817L4.99 21.75H1.68l7.73-8.835L1.254 2.25H8.08l4.713 6.231zm-1.161 17.52h1.833L7.084 4.126H5.117z"
                />
              </svg>
              <!-- 微博 -->
              <svg v-else-if="ch.id === 'weibo'" viewBox="0 0 24 24" width="16" height="16" fill="currentColor">
                <path
                  d="M9.8 18.8c-4.3 0-7.8-2.2-7.8-5 0-1.6 1.2-3.5 3.1-5.3 2.3-2.2 4.8-3.2 5.6-2.3.4.4.4 1.2.1 2.1-.1.3.2.4.4.3 1.7-.7 3.3-.6 3.9.2.4.5.3 1.3-.1 2.1-.1.2 0 .4.2.4 1.9.5 3.2 1.6 3.2 3 0 2.5-3.9 4.5-8.6 4.5zm-.4-6.9c-2.3.2-4.1 1.5-4 3 .1 1.5 2 2.5 4.3 2.3 2.3-.2 4.1-1.5 4-3-.1-1.5-2-2.5-4.3-2.3zm-.7 3.8c-.7.1-1.3-.2-1.4-.7-.1-.5.4-1 1.1-1.1.7-.1 1.3.2 1.4.7.1.5-.4 1-1.1 1.1zm7.9-9.9c2.2.5 3.8 2.4 3.7 4.7 0 .5-.4.8-.9.8s-.8-.4-.8-.9c.1-1.4-.9-2.7-2.3-3-.5-.1-.8-.6-.7-1 .1-.5.6-.7 1-.6zm1-2.6c3.7.8 6.4 4.1 6.2 7.9 0 .5-.4.8-.9.8s-.8-.4-.8-.9c.2-3-1.9-5.6-4.9-6.2-.5-.1-.8-.5-.7-1 .1-.5.6-.7 1.1-.6z"
                />
              </svg>
              <!-- QQ -->
              <svg v-else-if="ch.id === 'qq'" viewBox="0 0 24 24" width="15" height="15" fill="currentColor">
                <path
                  d="M12 2c-3.9 0-6.2 2.9-6.2 6.8 0 .6.1 1.2.2 1.8-.9 1.1-1.7 2.8-1.9 4.3-.1.9.3 1.2.9.8.6-.4 1.2-1.1 1.6-1.8.4 1.3 1.2 2.4 2.2 3.1-.8.4-1.7.9-1.7 1.7 0 .9 1.3 1.3 3.2 1.3 1.1 0 1.7-.3 1.7-.3s.6.3 1.7.3c1.9 0 3.2-.4 3.2-1.3 0-.8-.9-1.3-1.7-1.7 1-.7 1.8-1.8 2.2-3.1.4.7 1 1.4 1.6 1.8.6.4 1 .1.9-.8-.2-1.5-1-3.2-1.9-4.3.1-.6.2-1.2.2-1.8C18.2 4.9 15.9 2 12 2z"
                />
              </svg>
              <!-- Reddit -->
              <svg v-else-if="ch.id === 'reddit'" viewBox="0 0 24 24" width="16" height="16" fill="currentColor">
                <path
                  d="M12 22c5.523 0 10-4.477 10-10S17.523 2 12 2 2 6.477 2 12s4.477 10 10 10zm5.7-10.6c.4.3.7.8.7 1.3 0 1-.8 1.8-1.7 1.8-.2 0-.5-.1-.7-.2-.8 1.5-2.6 2.5-4.7 2.5s-3.9-1-4.7-2.5c-.2.1-.5.2-.7.2-1 0-1.7-.8-1.7-1.8 0-.5.3-1 .7-1.3-.1-.3-.1-.6-.1-.9 0-2.1 2.2-3.8 5-4l1-3.1c.1-.3.4-.5.7-.4l2.3.5c.3-.5.8-.8 1.4-.8.9 0 1.6.7 1.6 1.6s-.7 1.6-1.6 1.6c-.8 0-1.5-.6-1.6-1.4l-1.9-.4-.8 2.5c2.7.2 4.9 1.9 4.9 4 0 .3 0 .6-.1.9zM9.8 11.8c-.6 0-1.1.5-1.1 1.1s.5 1.1 1.1 1.1 1.1-.5 1.1-1.1-.5-1.1-1.1-1.1zm4.4 0c-.6 0-1.1.5-1.1 1.1s.5 1.1 1.1 1.1 1.1-.5 1.1-1.1-.5-1.1-1.1-1.1zm-4.5 3.6c.7.6 1.5.9 2.3.9s1.6-.3 2.3-.9c.2-.2.5-.2.7 0 .2.2.2.5 0 .7-.9.8-1.9 1.1-3 1.1s-2.1-.4-3-1.1c-.2-.2-.2-.5 0-.7.2-.2.5-.2.7 0z"
                />
              </svg>
              <!-- 邮件 -->
              <svg v-else viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <rect x="3" y="5" width="18" height="14" rx="2" />
                <path d="M3 7l9 6 9-6" />
              </svg>
            </span>
            <span class="social-label">{{ ch.label }}</span>
          </button>
        </div>
      </div>
    </div>
  </NModal>
</template>

<style scoped>
.share-sheet {
  width: min(464px, calc(100vw - 32px));
  padding: 20px;
  border-radius: 20px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.34);
  color: var(--ink-primary);
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.share-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.share-head-text h3 {
  margin: 0;
  font-size: 16.5px;
  font-weight: 700;
  line-height: 1.25;
  color: var(--ink-primary);
}

.share-head-text p {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
}

.share-close-btn {
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: none;
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.share-close-btn:hover {
  background: color-mix(in srgb, var(--ink-primary) 12%, transparent);
  color: var(--ink-primary);
}

.share-hero {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 12px;
  border-radius: 13px;
  background:
    radial-gradient(200px 90px at 0% 0%, color-mix(in srgb, var(--accent) 10%, transparent), transparent 72%),
    var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.share-poster {
  width: 42px;
  height: 58px;
  border-radius: 8px;
  object-fit: cover;
  flex-shrink: 0;
  background: color-mix(in srgb, var(--ink-primary) 8%, transparent);
}

.share-poster-fallback {
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--ink-muted);
}

.share-meta {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
  flex: 1;
}

.share-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.share-title {
  font-size: 14px;
  font-weight: 650;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.share-mode-badge {
  flex-shrink: 0;
  font-size: 10.5px;
  font-weight: 600;
  padding: 2px 7px;
  border-radius: 999px;
}

.badge-tmdb {
  color: #38bdf8;
  background: rgba(56, 189, 248, 0.14);
}

.badge-bgm {
  color: #fb7185;
  background: rgba(251, 113, 133, 0.14);
}

.badge-local {
  color: var(--ink-muted);
  background: color-mix(in srgb, var(--ink-primary) 8%, transparent);
}

.share-sub {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  font-size: 12px;
  color: var(--ink-secondary);
}

.share-ep-title {
  max-width: 210px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.share-pos-pill {
  font-variant-numeric: tabular-nums;
  font-size: 11px;
  font-weight: 600;
  padding: 1px 7px;
  border-radius: 999px;
  color: var(--accent);
  background: var(--accent-soft);
}

.share-group {
  border-radius: 13px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  overflow: hidden;
}

.share-group-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 13px;
  cursor: pointer;
  user-select: none;
  transition: background-color 0.14s ease;
}

.share-group-row + .share-group-row {
  border-top: 1px solid var(--border-subtle);
}

.share-group-row:hover {
  background: color-mix(in srgb, var(--ink-primary) 4%, transparent);
}

.share-toggle-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.share-toggle-label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
}

.share-toggle-desc {
  font-size: 11.5px;
  color: var(--ink-muted);
}

.share-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.share-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.share-section-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-muted);
}

.share-text-copy-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 7px;
  border: none;
  border-radius: 999px;
  background: transparent;
  color: var(--accent);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.share-text-copy-link:hover {
  background: var(--accent-soft);
}

.share-text-copy-link.is-done {
  color: #10b981;
}

.share-link-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 5px 5px 5px 12px;
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
}

.share-link-code {
  flex: 1;
  min-width: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  color: var(--ink-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  user-select: all;
}

.share-copy-pill {
  height: 30px;
  padding: 0 12px;
  border-radius: 9px;
  border: none;
  background: var(--accent);
  color: #fff;
  font-size: 12px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
  cursor: pointer;
  transition: filter 0.14s ease, background-color 0.14s ease;
}

.share-copy-pill:hover {
  filter: brightness(1.06);
}

.share-copy-pill.is-done {
  background: #10b981;
}

.share-social-grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 8px;
}

.social-btn {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 10px;
  border-radius: 11px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease, transform 0.14s ease;
}

.social-btn:hover {
  border-color: color-mix(in srgb, var(--brand) 42%, var(--border-strong));
  background: color-mix(in srgb, var(--brand) 10%, var(--bg-nav-hover));
  transform: translateY(-1px);
}

.social-btn:active {
  transform: translateY(0);
}

.social-icon {
  width: 26px;
  height: 26px;
  border-radius: 8px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--brand);
  background: color-mix(in srgb, var(--brand) 14%, transparent);
  flex-shrink: 0;
}

.social-label {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
