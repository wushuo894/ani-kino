<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NButton, NIcon, NModal, NSwitch, useMessage } from 'naive-ui'
import { CheckmarkOutline, CopyOutline, DocumentTextOutline, LinkOutline } from '@vicons/ionicons5'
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
const copiedKind = ref<'' | 'url' | 'text'>('')
let copiedTimer: number | null = null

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

function markCopied(kind: 'url' | 'text') {
  copiedKind.value = kind
  if (copiedTimer) window.clearTimeout(copiedTimer)
  copiedTimer = window.setTimeout(() => {
    copiedKind.value = ''
  }, 1800)
}

async function handleCopyUrl() {
  const ok = await copyText(shareResult.value.url)
  if (!ok) {
    message.error('复制链接失败')
    return
  }
  markCopied('url')
  message.success('已复制分享链接')
}

async function handleCopyText() {
  const ok = await copyText(shareFullText.value)
  if (!ok) {
    message.error('复制推荐文案失败')
    return
  }
  markCopied('text')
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
    preset="card"
    title="分享作品"
    style="width: 480px; max-width: 92vw; border-radius: 16px"
    :z-index="2600"
    @update:show="(v) => emit('update:show', v)"
  >
    <div class="share-modal-body">
      <!-- 作品摘要卡 -->
      <div class="share-hero">
        <img v-if="displayPoster" class="share-poster" :src="displayPoster" :alt="displayTitle" />
        <div v-else class="share-poster share-poster-fallback">
          <NIcon :size="20"><LinkOutline /></NIcon>
        </div>
        <div class="share-meta">
          <div class="share-title-row">
            <span class="share-title">{{ displayTitle }}</span>
            <span class="share-mode-badge" :class="modeBadge.cls">{{ modeBadge.label }}</span>
          </div>
          <div class="share-sub">
            <template v-if="hasEpisode && includeEpisode">
              <span>{{ episodeTag }}</span>
              <span v-if="episodeTitle">· {{ episodeTitle }}</span>
            </template>
            <template v-else>
              <span>整部作品直达链接</span>
            </template>
            <span v-if="hasPos && includePos" class="share-pos-pill">{{ posLabel }}</span>
          </div>
        </div>
      </div>

      <!-- 分享粒度选项（单集 / 时间点） -->
      <div v-if="hasEpisode || hasPos" class="share-toggles">
        <div v-if="hasEpisode" class="share-toggle-row" @click="includeEpisode = !includeEpisode">
          <div class="share-toggle-text">
            <span class="share-toggle-label">附带季与集号定位</span>
            <span class="share-toggle-desc">对方点击后直接定位到 {{ episodeTag }}</span>
          </div>
          <NSwitch v-model:value="includeEpisode" size="small" @click.stop />
        </div>
        <div v-if="hasPos" class="share-toggle-row" @click="includePos = !includePos">
          <div class="share-toggle-text">
            <span class="share-toggle-label">附带当前时间点</span>
            <span class="share-toggle-desc">对方点击后直接从 {{ posLabel }} 起播</span>
          </div>
          <NSwitch v-model:value="includePos" size="small" @click.stop />
        </div>
      </div>

      <!-- 链接预览与快捷复制 -->
      <div class="share-link-section">
        <div class="share-section-label">AniKino 直达链接</div>
        <div class="share-link-box" :title="shareResult.url">
          <span class="share-link-code">{{ shareResult.url }}</span>
        </div>
        <div class="share-copy-actions">
          <NButton type="primary" size="small" class="share-copy-btn" @click="handleCopyUrl">
            <template #icon>
              <NIcon :size="15">
                <CheckmarkOutline v-if="copiedKind === 'url'" />
                <CopyOutline v-else />
              </NIcon>
            </template>
            {{ copiedKind === 'url' ? '已复制链接' : '复制链接' }}
          </NButton>
          <NButton size="small" secondary class="share-copy-btn" @click="handleCopyText">
            <template #icon>
              <NIcon :size="15">
                <CheckmarkOutline v-if="copiedKind === 'text'" />
                <DocumentTextOutline v-else />
              </NIcon>
            </template>
            {{ copiedKind === 'text' ? '已复制文案' : '复制推荐文案' }}
          </NButton>
        </div>
      </div>

      <!-- 社交媒体一键分享 -->
      <div class="share-social-section">
        <div class="share-section-label">分享到社交平台</div>
        <div class="share-social-grid">
          <button
            v-for="ch in socialChannels"
            :key="ch.id"
            type="button"
            class="social-btn"
            @click="handleShareTo(ch.id)"
          >
            <span class="social-icon" :style="{ '--brand': ch.color }">
              <!-- Telegram -->
              <svg v-if="ch.id === 'telegram'" viewBox="0 0 24 24" width="18" height="18" fill="currentColor">
                <path
                  d="M20.665 3.717l-17.73 6.837c-1.21.486-1.203 1.161-.222 1.462l4.552 1.42 10.532-6.645c.498-.303.953-.14.579.192l-8.533 7.701h-.002l.002.001-.314 4.692c.46 0 .663-.211.921-.46l2.211-2.15 4.599 3.397c.848.467 1.457.227 1.668-.785l3.019-14.228c.309-1.239-.473-1.8-1.282-1.434z"
                />
              </svg>
              <!-- X / Twitter -->
              <svg v-else-if="ch.id === 'x'" viewBox="0 0 24 24" width="16" height="16" fill="currentColor">
                <path
                  d="M18.244 2.25h3.308l-7.227 8.26 8.502 11.24H16.17l-5.214-6.817L4.99 21.75H1.68l7.73-8.835L1.254 2.25H8.08l4.713 6.231zm-1.161 17.52h1.833L7.084 4.126H5.117z"
                />
              </svg>
              <!-- 微博 -->
              <svg v-else-if="ch.id === 'weibo'" viewBox="0 0 24 24" width="18" height="18" fill="currentColor">
                <path
                  d="M9.8 18.8c-4.3 0-7.8-2.2-7.8-5 0-1.6 1.2-3.5 3.1-5.3 2.3-2.2 4.8-3.2 5.6-2.3.4.4.4 1.2.1 2.1-.1.3.2.4.4.3 1.7-.7 3.3-.6 3.9.2.4.5.3 1.3-.1 2.1-.1.2 0 .4.2.4 1.9.5 3.2 1.6 3.2 3 0 2.5-3.9 4.5-8.6 4.5zm-.4-6.9c-2.3.2-4.1 1.5-4 3 .1 1.5 2 2.5 4.3 2.3 2.3-.2 4.1-1.5 4-3-.1-1.5-2-2.5-4.3-2.3zm-.7 3.8c-.7.1-1.3-.2-1.4-.7-.1-.5.4-1 1.1-1.1.7-.1 1.3.2 1.4.7.1.5-.4 1-1.1 1.1zm7.9-9.9c2.2.5 3.8 2.4 3.7 4.7 0 .5-.4.8-.9.8s-.8-.4-.8-.9c.1-1.4-.9-2.7-2.3-3-.5-.1-.8-.6-.7-1 .1-.5.6-.7 1-.6zm1-2.6c3.7.8 6.4 4.1 6.2 7.9 0 .5-.4.8-.9.8s-.8-.4-.8-.9c.2-3-1.9-5.6-4.9-6.2-.5-.1-.8-.5-.7-1 .1-.5.6-.7 1.1-.6z"
                />
              </svg>
              <!-- QQ -->
              <svg v-else-if="ch.id === 'qq'" viewBox="0 0 24 24" width="17" height="17" fill="currentColor">
                <path
                  d="M12 2c-3.9 0-6.2 2.9-6.2 6.8 0 .6.1 1.2.2 1.8-.9 1.1-1.7 2.8-1.9 4.3-.1.9.3 1.2.9.8.6-.4 1.2-1.1 1.6-1.8.4 1.3 1.2 2.4 2.2 3.1-.8.4-1.7.9-1.7 1.7 0 .9 1.3 1.3 3.2 1.3 1.1 0 1.7-.3 1.7-.3s.6.3 1.7.3c1.9 0 3.2-.4 3.2-1.3 0-.8-.9-1.3-1.7-1.7 1-.7 1.8-1.8 2.2-3.1.4.7 1 1.4 1.6 1.8.6.4 1 .1.9-.8-.2-1.5-1-3.2-1.9-4.3.1-.6.2-1.2.2-1.8C18.2 4.9 15.9 2 12 2z"
                />
              </svg>
              <!-- Reddit -->
              <svg v-else-if="ch.id === 'reddit'" viewBox="0 0 24 24" width="18" height="18" fill="currentColor">
                <path
                  d="M12 22c5.523 0 10-4.477 10-10S17.523 2 12 2 2 6.477 2 12s4.477 10 10 10zm5.7-10.6c.4.3.7.8.7 1.3 0 1-.8 1.8-1.7 1.8-.2 0-.5-.1-.7-.2-.8 1.5-2.6 2.5-4.7 2.5s-3.9-1-4.7-2.5c-.2.1-.5.2-.7.2-1 0-1.7-.8-1.7-1.8 0-.5.3-1 .7-1.3-.1-.3-.1-.6-.1-.9 0-2.1 2.2-3.8 5-4l1-3.1c.1-.3.4-.5.7-.4l2.3.5c.3-.5.8-.8 1.4-.8.9 0 1.6.7 1.6 1.6s-.7 1.6-1.6 1.6c-.8 0-1.5-.6-1.6-1.4l-1.9-.4-.8 2.5c2.7.2 4.9 1.9 4.9 4 0 .3 0 .6-.1.9zM9.8 11.8c-.6 0-1.1.5-1.1 1.1s.5 1.1 1.1 1.1 1.1-.5 1.1-1.1-.5-1.1-1.1-1.1zm4.4 0c-.6 0-1.1.5-1.1 1.1s.5 1.1 1.1 1.1 1.1-.5 1.1-1.1-.5-1.1-1.1-1.1zm-4.5 3.6c.7.6 1.5.9 2.3.9s1.6-.3 2.3-.9c.2-.2.5-.2.7 0 .2.2.2.5 0 .7-.9.8-1.9 1.1-3 1.1s-2.1-.4-3-1.1c-.2-.2-.2-.5 0-.7.2-.2.5-.2.7 0z"
                />
              </svg>
              <!-- 邮件 -->
              <svg v-else viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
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
.share-modal-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.share-hero {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 12px;
  border-radius: 12px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.share-poster {
  width: 44px;
  height: 62px;
  border-radius: 8px;
  object-fit: cover;
  flex-shrink: 0;
  background: rgba(148, 163, 184, 0.14);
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
  font-weight: 600;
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
  background: rgba(148, 163, 184, 0.16);
}

.share-sub {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 12px;
  color: var(--ink-muted);
}

.share-pos-pill {
  font-variant-numeric: tabular-nums;
  font-size: 11px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: 6px;
  color: #818cf8;
  background: rgba(129, 140, 248, 0.16);
}

.share-toggles {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.share-toggle-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 9px 12px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  cursor: pointer;
  user-select: none;
  transition: border-color 0.16s ease;
}

.share-toggle-row:hover {
  border-color: var(--border-strong);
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

.share-link-section,
.share-social-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.share-section-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-muted);
}

.share-link-box {
  padding: 9px 11px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  overflow: hidden;
}

.share-link-code {
  display: block;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  color: var(--ink-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  user-select: all;
}

.share-copy-actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px;
}

.share-copy-btn {
  width: 100%;
  border-radius: 9px;
}

.share-social-grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 8px;
}

.social-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  padding: 9px 10px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: border-color 0.16s ease, background 0.16s ease, transform 0.14s ease;
}

.social-btn:hover {
  border-color: var(--border-strong);
  transform: translateY(-1px);
}

.social-btn:active {
  transform: translateY(0);
}

.social-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--brand);
  flex-shrink: 0;
}

.social-label {
  white-space: nowrap;
}
</style>
