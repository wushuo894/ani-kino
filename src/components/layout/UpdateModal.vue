<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import { NButton, NIcon, NProgress, useMessage } from 'naive-ui'
import {
  ArrowForwardOutline,
  CheckmarkCircleOutline,
  CloseOutline,
  CloudDownloadOutline,
  OpenOutline,
  RefreshOutline,
  WarningOutline,
} from '@vicons/ionicons5'
import { App as Backend, type AppUpdateStatus } from '../../mygo'
import { formatFileSize } from '../../utils/externalPlayer'

const props = defineProps<{
  show: boolean
  status: AppUpdateStatus
}>()

const emit = defineEmits<{
  'update:show': [val: boolean]
  'status-change': [st: AppUpdateStatus]
}>()

const message = useMessage()
const installing = ref(false)

const isBusy = computed(() => props.status.state === 'checking' || props.status.state === 'downloading')

const headline = computed(() => {
  switch (props.status.state) {
    case 'checking':
      return '正在检查新版本...'
    case 'available':
      return `发现新版本 v${props.status.latestVersion}`
    case 'downloading':
      return `正在下载 v${props.status.latestVersion}`
    case 'ready':
      return '更新已准备就绪'
    case 'uptodate':
      return '当前已是最新版本'
    case 'error':
      return '检查或更新失败'
    default:
      return '软件更新'
  }
})

const subline = computed(() => {
  switch (props.status.state) {
    case 'checking':
      return '正在连接更新服务器获取最新版本信息'
    case 'available':
      return props.status.publishedAt ? `发布日期：${props.status.publishedAt}` : '建议立即升级以获取最新功能与修复'
    case 'downloading':
      if (props.status.total > 0) {
        return `${formatFileSize(props.status.downloaded)} / ${formatFileSize(props.status.total)}（${props.status.progressPct}%）`
      }
      return '正在建立安全下载连接...'
    case 'ready':
      return `v${props.status.latestVersion} 已校验并安装完毕，重启 AniKino 即可生效`
    case 'uptodate':
      return `AniKino v${props.status.currentVersion} 已处于最新状态`
    case 'error':
      return props.status.error || '网络连接异常，请稍后重试'
    default:
      return ''
  }
})

type InlineToken =
  | { kind: 'text'; text: string }
  | { kind: 'code'; text: string }
  | { kind: 'bold'; children: InlineToken[] }
  | { kind: 'italic'; text: string }
  | { kind: 'link'; text: string; url: string }

type NoteBlock =
  | { kind: 'h2' | 'h3' | 'li' | 'quote' | 'p'; tokens: InlineToken[] }
  | { kind: 'hr' }

function isSafeLinkUrl(raw: string): boolean {
  const s = raw.trim().toLowerCase()
  return s.startsWith('https://') || s.startsWith('http://') || s.startsWith('anikino://')
}

// 解析行内 Markdown（支持行内代码、链接、裸 URL、加粗、斜体），纯 Token 渲染无 XSS 风险
function parseInlineTokens(input: string, allowBold = true): InlineToken[] {
  const tokens: InlineToken[] = []
  let rest = input
  const pushText = (t: string) => {
    if (!t) return
    const last = tokens[tokens.length - 1]
    if (last && last.kind === 'text') last.text += t
    else tokens.push({ kind: 'text', text: t })
  }

  const pattern = /`([^`]+)`|\[([^\]]+)\]\(([^)\s]+)\)|\*\*([^*]+)\*\*|(?<!\*)\*([^*]+)\*(?!\*)|(https?:\/\/[^\s<>()]+|anikino:\/\/[^\s<>()]+)/g
  let lastIndex = 0
  let m: RegExpExecArray | null
  while ((m = pattern.exec(rest)) !== null) {
    if (m.index > lastIndex) {
      pushText(rest.slice(lastIndex, m.index))
    }
    if (m[1] !== undefined) {
      tokens.push({ kind: 'code', text: m[1] })
    } else if (m[2] !== undefined && m[3] !== undefined) {
      const url = m[3].trim()
      if (isSafeLinkUrl(url)) {
        tokens.push({ kind: 'link', text: m[2], url })
      } else {
        pushText(m[0])
      }
    } else if (m[4] !== undefined && allowBold) {
      tokens.push({ kind: 'bold', children: parseInlineTokens(m[4], false) })
    } else if (m[5] !== undefined) {
      tokens.push({ kind: 'italic', text: m[5] })
    } else if (m[6] !== undefined) {
      // 剥离裸 URL 末尾可能粘连的中英文标点
      let url = m[6]
      let trailing = ''
      const punct = url.match(/[.,;:!?，。；：！？、）)]+$/)
      if (punct) {
        trailing = punct[0]
        url = url.slice(0, -trailing.length)
      }
      if (isSafeLinkUrl(url)) {
        tokens.push({ kind: 'link', text: url, url })
      } else {
        pushText(url)
      }
      if (trailing) pushText(trailing)
    } else {
      pushText(m[0])
    }
    lastIndex = pattern.lastIndex
  }
  if (lastIndex < rest.length) {
    pushText(rest.slice(lastIndex))
  }
  return tokens
}

// 将 Markdown 更新日志解析为结构化块与行内 Token（标题 / 分隔线 / 引用 / 列表 / 链接 / 粗体 / 代码）
const formattedNotes = computed<NoteBlock[]>(() => {
  const raw = (props.status.releaseNotes || '').replace(/\r\n/g, '\n').trim()
  if (!raw) return []
  const out: NoteBlock[] = []
  for (const rawLine of raw.split('\n')) {
    const line = rawLine.trim()
    if (!line) continue
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(line)) {
      out.push({ kind: 'hr' })
      continue
    }
    if (line.startsWith('### ')) {
      out.push({ kind: 'h3', tokens: parseInlineTokens(line.slice(4)) })
      continue
    }
    if (line.startsWith('## ')) {
      out.push({ kind: 'h2', tokens: parseInlineTokens(line.slice(3)) })
      continue
    }
    if (line.startsWith('# ')) {
      out.push({ kind: 'h2', tokens: parseInlineTokens(line.slice(2)) })
      continue
    }
    if (line.startsWith('> ')) {
      out.push({ kind: 'quote', tokens: parseInlineTokens(line.slice(2)) })
      continue
    }
    if (/^[-*•]\s+/.test(line)) {
      out.push({ kind: 'li', tokens: parseInlineTokens(line.replace(/^[-*•]\s+/, '')) })
      continue
    }
    if (/^\d+\.\s+/.test(line)) {
      out.push({ kind: 'li', tokens: parseInlineTokens(line.replace(/^\d+\.\s+/, '')) })
      continue
    }
    out.push({ kind: 'p', tokens: parseInlineTokens(line) })
  }
  return out
})

function handleOpenExternalLink(url: string) {
  if (!isSafeLinkUrl(url)) return
  Backend.openExternalURL(url).catch(() => {})
}

const { resume: startPolling, pause: stopPolling } = useIntervalFn(
  async () => {
    try {
      const st = await Backend.getUpdateStatus()
      emit('status-change', st)
      if (st.state !== 'downloading' && st.state !== 'checking') {
        stopPolling()
      }
    } catch {
      stopPolling()
    }
  },
  350,
  { immediate: false },
)

watch(
  () => [props.show, props.status.state],
  ([visible, st]) => {
    if (visible && st === 'downloading') {
      startPolling()
    } else if (!visible) {
      stopPolling()
    }
  },
  { immediate: true },
)

function closeModal() {
  if (props.status.state === 'downloading') return
  emit('update:show', false)
}

async function handleRecheck() {
  emit('status-change', { ...props.status, state: 'checking', error: '' })
  try {
    const st = await Backend.checkForUpdates()
    emit('status-change', st)
  } catch (err: any) {
    emit('status-change', {
      ...props.status,
      state: 'error',
      error: err?.message || '检查更新失败',
    })
  }
}

async function handleInstall() {
  if (!props.status.builtinEnabled) {
    handleOpenReleasePage()
    return
  }
  installing.value = true
  try {
    await Backend.installAppUpdate()
    const st = await Backend.getUpdateStatus()
    emit('status-change', st)
    startPolling()
  } catch (err: any) {
    message.error(err?.message || '启动更新下载失败')
  } finally {
    installing.value = false
  }
}

async function handleCancelDownload() {
  await Backend.cancelAppUpdate().catch(() => {})
  const st = await Backend.getUpdateStatus()
  emit('status-change', st)
  stopPolling()
}

function handleRelaunch() {
  Backend.relaunchApp().catch(() => {})
}

function handleOpenReleasePage() {
  const url = props.status.releaseUrl || 'https://github.com/wushuo894/ani-kino/releases/latest'
  Backend.openExternalURL(url).catch(() => {})
}
</script>

<template>
  <Teleport to="body">
    <div v-if="show" class="upd-backdrop" @click.self="closeModal">
      <div class="upd-dialog" role="dialog" aria-modal="true" aria-label="AniKino 软件更新">
        <button
          v-if="status.state !== 'downloading'"
          type="button"
          class="upd-close-btn"
          title="关闭"
          @click="closeModal"
        >
          <NIcon :size="16"><CloseOutline /></NIcon>
        </button>

        <!-- 顶部品牌图标与状态 -->
        <div class="upd-hero">
          <div class="upd-app-icon" :class="{ pulse: isBusy }">
            <img src="/favicon.svg" alt="AniKino" draggable="false" />
          </div>

          <div class="upd-title-row">
            <NIcon v-if="status.state === 'uptodate' || status.state === 'ready'" :size="19" color="#818cf8">
              <CheckmarkCircleOutline />
            </NIcon>
            <NIcon v-else-if="status.state === 'error'" :size="19" color="#f87171">
              <WarningOutline />
            </NIcon>
            <h3>{{ headline }}</h3>
          </div>

          <p class="upd-sub">{{ subline }}</p>

          <!-- 版本对比胶囊 -->
          <div
            v-if="status.latestVersion && status.latestVersion !== status.currentVersion"
            class="upd-ver-pill"
          >
            <span>v{{ status.currentVersion }}</span>
            <NIcon :size="13"><ArrowForwardOutline /></NIcon>
            <span class="ver-new">v{{ status.latestVersion }}</span>
          </div>
        </div>

        <!-- 更新日志区 -->
        <div v-if="formattedNotes.length > 0 && status.state !== 'checking'" class="upd-notes-box">
          <div class="upd-notes-head">
            <span class="upd-notes-label">更新内容</span>
            <button type="button" class="upd-release-link" @click="handleOpenReleasePage">
              <span>发布页</span>
              <NIcon :size="12"><OpenOutline /></NIcon>
            </button>
          </div>
          <div class="upd-notes-scroll selectable-text">
            <template v-for="(block, idx) in formattedNotes" :key="idx">
              <hr v-if="block.kind === 'hr'" class="note-hr" />
              <div v-else-if="block.kind === 'h2'" class="note-h2">
                <template v-for="(tok, ti) in block.tokens" :key="ti">
                  <code v-if="tok.kind === 'code'" class="note-code">{{ tok.text }}</code>
                  <a v-else-if="tok.kind === 'link'" :href="tok.url" class="note-link" @click.prevent="handleOpenExternalLink(tok.url)">{{ tok.text }}</a>
                  <strong v-else-if="tok.kind === 'bold'" class="note-bold">
                    <template v-for="(sub, si) in tok.children" :key="si">
                      <code v-if="sub.kind === 'code'" class="note-code">{{ sub.text }}</code>
                      <a v-else-if="sub.kind === 'link'" :href="sub.url" class="note-link" @click.prevent="handleOpenExternalLink(sub.url)">{{ sub.text }}</a>
                      <template v-else>{{ sub.kind === 'text' || sub.kind === 'italic' ? sub.text : '' }}</template>
                    </template>
                  </strong>
                  <em v-else-if="tok.kind === 'italic'">{{ tok.text }}</em>
                  <template v-else>{{ tok.text }}</template>
                </template>
              </div>
              <div v-else-if="block.kind === 'h3'" class="note-h3">
                <template v-for="(tok, ti) in block.tokens" :key="ti">
                  <code v-if="tok.kind === 'code'" class="note-code">{{ tok.text }}</code>
                  <a v-else-if="tok.kind === 'link'" :href="tok.url" class="note-link" @click.prevent="handleOpenExternalLink(tok.url)">{{ tok.text }}</a>
                  <strong v-else-if="tok.kind === 'bold'" class="note-bold">
                    <template v-for="(sub, si) in tok.children" :key="si">
                      <code v-if="sub.kind === 'code'" class="note-code">{{ sub.text }}</code>
                      <a v-else-if="sub.kind === 'link'" :href="sub.url" class="note-link" @click.prevent="handleOpenExternalLink(sub.url)">{{ sub.text }}</a>
                      <template v-else>{{ sub.kind === 'text' || sub.kind === 'italic' ? sub.text : '' }}</template>
                    </template>
                  </strong>
                  <em v-else-if="tok.kind === 'italic'">{{ tok.text }}</em>
                  <template v-else>{{ tok.text }}</template>
                </template>
              </div>
              <div v-else-if="block.kind === 'quote'" class="note-quote">
                <template v-for="(tok, ti) in block.tokens" :key="ti">
                  <code v-if="tok.kind === 'code'" class="note-code">{{ tok.text }}</code>
                  <a v-else-if="tok.kind === 'link'" :href="tok.url" class="note-link" @click.prevent="handleOpenExternalLink(tok.url)">{{ tok.text }}</a>
                  <strong v-else-if="tok.kind === 'bold'" class="note-bold">
                    <template v-for="(sub, si) in tok.children" :key="si">
                      <code v-if="sub.kind === 'code'" class="note-code">{{ sub.text }}</code>
                      <a v-else-if="sub.kind === 'link'" :href="sub.url" class="note-link" @click.prevent="handleOpenExternalLink(sub.url)">{{ sub.text }}</a>
                      <template v-else>{{ sub.kind === 'text' || sub.kind === 'italic' ? sub.text : '' }}</template>
                    </template>
                  </strong>
                  <em v-else-if="tok.kind === 'italic'">{{ tok.text }}</em>
                  <template v-else>{{ tok.text }}</template>
                </template>
              </div>
              <div v-else-if="block.kind === 'li'" class="note-li">
                <span class="note-li-dot" aria-hidden="true" />
                <span class="note-li-body">
                  <template v-for="(tok, ti) in block.tokens" :key="ti">
                    <code v-if="tok.kind === 'code'" class="note-code">{{ tok.text }}</code>
                    <a v-else-if="tok.kind === 'link'" :href="tok.url" class="note-link" @click.prevent="handleOpenExternalLink(tok.url)">{{ tok.text }}</a>
                    <strong v-else-if="tok.kind === 'bold'" class="note-bold">
                      <template v-for="(sub, si) in tok.children" :key="si">
                        <code v-if="sub.kind === 'code'" class="note-code">{{ sub.text }}</code>
                        <a v-else-if="sub.kind === 'link'" :href="sub.url" class="note-link" @click.prevent="handleOpenExternalLink(sub.url)">{{ sub.text }}</a>
                        <template v-else>{{ sub.kind === 'text' || sub.kind === 'italic' ? sub.text : '' }}</template>
                      </template>
                    </strong>
                    <em v-else-if="tok.kind === 'italic'">{{ tok.text }}</em>
                    <template v-else>{{ tok.text }}</template>
                  </template>
                </span>
              </div>
              <p v-else class="note-p">
                <template v-for="(tok, ti) in block.tokens" :key="ti">
                  <code v-if="tok.kind === 'code'" class="note-code">{{ tok.text }}</code>
                  <a v-else-if="tok.kind === 'link'" :href="tok.url" class="note-link" @click.prevent="handleOpenExternalLink(tok.url)">{{ tok.text }}</a>
                  <strong v-else-if="tok.kind === 'bold'" class="note-bold">
                    <template v-for="(sub, si) in tok.children" :key="si">
                      <code v-if="sub.kind === 'code'" class="note-code">{{ sub.text }}</code>
                      <a v-else-if="sub.kind === 'link'" :href="sub.url" class="note-link" @click.prevent="handleOpenExternalLink(sub.url)">{{ sub.text }}</a>
                      <template v-else>{{ sub.kind === 'text' || sub.kind === 'italic' ? sub.text : '' }}</template>
                    </template>
                  </strong>
                  <em v-else-if="tok.kind === 'italic'">{{ tok.text }}</em>
                  <template v-else>{{ tok.text }}</template>
                </template>
              </p>
            </template>
          </div>
        </div>

        <!-- 下载进度条 -->
        <div v-if="status.state === 'downloading'" class="upd-progress-box">
          <NProgress
            type="line"
            :percentage="status.progressPct"
            :show-indicator="false"
            :height="7"
            border-radius="999px"
            color="#6366f1"
          />
        </div>

        <!-- 底部操作区 -->
        <div class="upd-footer">
          <template v-if="status.state === 'available'">
            <NButton secondary @click="closeModal">稍后再说</NButton>
            <NButton
              v-if="status.builtinEnabled"
              type="primary"
              :loading="installing"
              @click="handleInstall"
            >
              <template #icon><NIcon><CloudDownloadOutline /></NIcon></template>
              立即更新
            </NButton>
            <NButton v-else type="primary" @click="handleOpenReleasePage">
              <template #icon><NIcon><OpenOutline /></NIcon></template>
              前往 GitHub 下载
            </NButton>
          </template>

          <template v-else-if="status.state === 'downloading'">
            <NButton secondary type="error" @click="handleCancelDownload">取消下载</NButton>
          </template>

          <template v-else-if="status.state === 'ready'">
            <NButton secondary @click="closeModal">稍后重启</NButton>
            <NButton type="primary" @click="handleRelaunch">立即重启生效</NButton>
          </template>

          <template v-else-if="status.state === 'checking'">
            <NButton secondary disabled>检查中...</NButton>
          </template>

          <template v-else>
            <NButton secondary @click="handleRecheck">
              <template #icon><NIcon><RefreshOutline /></NIcon></template>
              重新检查
            </NButton>
            <NButton type="primary" @click="closeModal">知道了</NButton>
          </template>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.upd-backdrop {
  position: fixed;
  inset: 0;
  z-index: 2600;
  background: rgba(8, 10, 18, 0.58);
  backdrop-filter: blur(8px);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
}

.upd-dialog {
  position: relative;
  width: min(496px, 92vw);
  border-radius: 18px;
  background: var(--bg-surface-strong, rgba(20, 24, 36, 0.96));
  border: 1px solid var(--border-subtle);
  box-shadow: 0 24px 60px rgba(0, 0, 0, 0.48);
  padding: 26px 24px 22px;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.upd-close-btn {
  position: absolute;
  top: 14px;
  right: 14px;
  width: 28px;
  height: 28px;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.upd-close-btn:hover {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.upd-hero {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
}

.upd-app-icon {
  width: 64px;
  height: 64px;
  border-radius: 17px;
  background: linear-gradient(180deg, #6366f1 0%, #4338ca 100%);
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 10px 24px rgba(79, 70, 229, 0.34);
  margin-bottom: 14px;
}

.upd-app-icon img {
  width: 50px;
  height: 50px;
  display: block;
}

.upd-title-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.upd-title-row h3 {
  margin: 0;
  font-size: 17px;
  font-weight: 700;
  color: var(--ink-primary);
}

.upd-sub {
  margin: 6px 0 0;
  font-size: 12.5px;
  color: var(--ink-muted);
  line-height: 1.5;
  word-break: break-word;
}

.upd-ver-pill {
  margin-top: 12px;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 12px;
  border-radius: 999px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  font-size: 12px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: var(--ink-secondary);
}

.ver-new {
  color: var(--accent);
  font-weight: 700;
}

.upd-notes-box {
  border-radius: 12px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  padding: 12px 14px;
}

.upd-notes-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 8px;
}

.upd-notes-label {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--ink-muted);
}

.upd-release-link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 2px 7px;
  border: none;
  border-radius: 999px;
  background: transparent;
  color: var(--accent);
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.14s ease;
}

.upd-release-link:hover {
  background: var(--accent-soft);
}

.upd-notes-scroll {
  max-height: 240px;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 12.5px;
  color: var(--ink-secondary);
  line-height: 1.62;
  word-break: break-word;
}

.note-hr {
  width: 100%;
  height: 1px;
  margin: 4px 0;
  border: none;
  background: var(--border-subtle);
}

.note-h2 {
  font-size: 13.5px;
  font-weight: 700;
  color: var(--ink-primary);
  margin-top: 4px;
}

.note-h3 {
  font-size: 12.5px;
  font-weight: 700;
  color: var(--ink-primary);
  margin-top: 4px;
}

.note-quote {
  padding: 6px 10px;
  border-left: 3px solid var(--accent-border);
  border-radius: 0 8px 8px 0;
  background: color-mix(in srgb, var(--accent) 7%, transparent);
  color: var(--ink-secondary);
}

.note-li {
  display: flex;
  align-items: flex-start;
  gap: 7px;
  padding-left: 2px;
}

.note-li-dot {
  width: 5px;
  height: 5px;
  margin-top: 8px;
  border-radius: 50%;
  background: var(--accent);
  flex-shrink: 0;
  opacity: 0.85;
}

.note-li-body {
  flex: 1;
  min-width: 0;
}

.note-p {
  margin: 0;
}

.note-bold {
  font-weight: 650;
  color: var(--ink-primary);
}

.note-code {
  padding: 1px 5px;
  margin: 0 1px;
  border-radius: 5px;
  border: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--ink-primary) 7%, transparent);
  color: var(--ink-primary);
  font-size: 11.5px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.note-link {
  color: var(--accent);
  text-decoration: underline;
  text-decoration-color: color-mix(in srgb, var(--accent) 45%, transparent);
  text-underline-offset: 2px;
  cursor: pointer;
  transition: color 0.14s ease, text-decoration-color 0.14s ease;
}

.note-link:hover {
  text-decoration-color: var(--accent);
  filter: brightness(1.08);
}

.upd-progress-box {
  padding: 2px 2px 4px;
}

.upd-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 2px;
}
</style>
