<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { onKeyStroke } from '@vueuse/core'
import {
  NButton,
  NIcon,
  NInput,
  NSelect,
  NSwitch,
  useDialog,
  useMessage,
} from 'naive-ui'
import {
  AddOutline,
  ArrowForwardOutline,
  CheckmarkCircleOutline,
  ChevronDownOutline,
  CloseOutline,
  CreateOutline,
  FolderOpenOutline,
  GlobeOutline,
  KeyOutline,
  PersonOutline,
  RefreshOutline,
  ServerOutline,
  TrashOutline,
  WifiOutline,
} from '@vicons/ionicons5'
import { App, events, type MediaSource, type RemoteDirEntry, type ScanProgress } from '../mygo'
import DeleteMetadataModal from '../components/DeleteMetadataModal.vue'
import SourceTypeIcon from '../components/SourceTypeIcon.vue'

const props = defineProps<{
  sources: MediaSource[]
}>()

const emit = defineEmits<{
  updated: []
  'open-source': [sourceId: string]
}>()

const message = useMessage()
const dialog = useDialog()

// 清除本地播放源元数据弹窗状态
const delMetaShow = ref(false)
const delMetaSubmitting = ref(false)
const delMetaSource = ref<MediaSource | null>(null)

function openDeleteMetaModal(src: MediaSource) {
  delMetaSource.value = src
  delMetaShow.value = true
}

async function handleConfirmDeleteSourceMeta(payload: { deleteNfo: boolean; deleteImages: boolean }) {
  const src = delMetaSource.value
  if (!src || delMetaSubmitting.value) return
  delMetaSubmitting.value = true
  try {
    const msg = await App.deleteLocalSourceMetadata(src.id, payload.deleteNfo, payload.deleteImages)
    delMetaShow.value = false
    message.success(msg || '已清除本地元数据')
    emit('updated')
  } catch (err: any) {
    message.error(err?.message || '清除本地元数据失败')
  } finally {
    delMetaSubmitting.value = false
  }
}
const showModal = ref(false)
const saving = ref(false)
const testing = ref(false)
const authMode = ref<'password' | 'apikey'>('password')
const showAdvanced = ref(false)
type SourceProxyMode = 'global' | 'direct' | 'custom'
const proxyMode = ref<SourceProxyMode>('global')
const customProxyUrl = ref('')
const globalProxyInfo = ref<{ enabled: boolean; url: string }>({ enabled: false, url: '' })
const plexPinCode = ref('')
const plexPinPolling = ref(false)
let plexPinTimer: ReturnType<typeof setInterval> | null = null
const scanMap = reactive<Record<string, ScanProgress>>({})
const failedAvatars = reactive<Record<string, boolean>>({})
let stopScanProgressListener: (() => void) | null = null

watch(
  () => props.sources.map((s) => `${s.id}:${s.avatarUrl || ''}`).join('|'),
  () => {
    for (const k of Object.keys(failedAvatars)) {
      delete failedAvatars[k]
    }
  },
)

type SourceTypeGroup = 'server' | 'storage'

const sourceTypeGroups: { id: SourceTypeGroup; label: string }[] = [
  { id: 'server', label: '媒体服务器' },
  { id: 'storage', label: '网络与本地存储' },
]

const sourceTypeCards: {
  value: string
  label: string
  badge: string
  color: string
  desc: string
  group: SourceTypeGroup
  disabled?: boolean
}[] = [
  { value: 'emby', label: 'Emby', badge: 'EM', color: '#52b54b', desc: '媒体服务器', group: 'server' },
  { value: 'jellyfin', label: 'Jellyfin', badge: 'JF', color: '#aa5cc3', desc: '开源媒体库', group: 'server' },
  { value: 'plex', label: 'Plex', badge: 'PX', color: '#e5a00d', desc: 'Token 接入', group: 'server' },
  { value: 'anirss', label: 'ANI-RSS', badge: 'AR', color: '#6366f1', desc: 'API Key 接入', group: 'server' },
  { value: 'openlist', label: 'OpenList', badge: 'OL', color: '#06b6d4', desc: '网盘聚合 / AList', group: 'storage' },
  { value: 'webdav', label: 'WebDAV', badge: 'WD', color: '#0ea5e9', desc: '网盘 / NAS', group: 'storage' },
  { value: 'smb', label: 'SMB', badge: 'SM', color: '#14b8a6', desc: '局域网共享', group: 'storage' },
  { value: 'nfs', label: 'NFS', badge: 'NF', color: '#f97316', desc: 'Linux / NAS', group: 'storage' },
  { value: 'local', label: '本地目录', badge: '本', color: '#38bdf8', desc: '读取刮削文件', group: 'storage' },
]

const activeTypeGroup = ref<SourceTypeGroup>('server')
const visibleTypeCards = computed(() => sourceTypeCards.filter((t) => t.group === activeTypeGroup.value))

function switchTypeGroup(group: SourceTypeGroup) {
  activeTypeGroup.value = group
  const curMeta = getTypeMeta(form.value.type)
  if (curMeta.group !== group) {
    const first = sourceTypeCards.find((t) => t.group === group && !t.disabled)
    if (first) selectSourceType(first.value)
  }
}

function isRemoteFSType(t: string): boolean {
  return t === 'webdav' || t === 'openlist' || t === 'smb' || t === 'nfs'
}

function isIndexedSourceType(t: string): boolean {
  return t === 'local' || isRemoteFSType(t)
}

function getTypeMeta(type: string) {
  return sourceTypeCards.find((t) => t.value === type) ?? sourceTypeCards[sourceTypeCards.length - 1]
}

const localScrapeThreadOptions = [
  { label: '4 线程（默认）', value: 0 },
  { label: '1 线程（低负载 / 网盘）', value: 1 },
  { label: '2 线程（推荐网盘）', value: 2 },
  { label: '3 线程', value: 3 },
  { label: '4 线程', value: 4 },
  { label: '6 线程', value: 6 },
  { label: '8 线程', value: 8 },
  { label: '12 线程', value: 12 },
  { label: '16 线程', value: 16 },
]

const localScrapeMaxBackdropOptions = [
  { label: '3 张（默认）', value: 0 },
  { label: '1 张', value: 1 },
  { label: '2 张', value: 2 },
  { label: '3 张', value: 3 },
  { label: '5 张', value: 5 },
  { label: '8 张', value: 8 },
  { label: '10 张', value: 10 },
]

const globalTMDBLanguage = ref('zh-CN')

const TMDB_LANG_LABELS: Record<string, string> = {
  'zh-CN': '简体中文 (zh-CN)',
  'zh-TW': '繁體中文 (zh-TW)',
  'ja-JP': '日本語 (ja-JP)',
  'en-US': 'English (en-US)',
}

const sourceScrapeLangOptions = computed(() => [
  { label: `跟随全局（${TMDB_LANG_LABELS[globalTMDBLanguage.value] || globalTMDBLanguage.value}）`, value: '' },
  { label: '简体中文 (zh-CN)', value: 'zh-CN' },
  { label: '繁體中文 (zh-TW)', value: 'zh-TW' },
  { label: '日本語 (ja-JP)', value: 'ja-JP' },
  { label: 'English (en-US)', value: 'en-US' },
])

const localScrapeDelayOptions = [
  { label: '不限速（默认）', value: 0 },
  { label: '200 ms（~5 次/秒）', value: 200 },
  { label: '500 ms（~2 次/秒）', value: 500 },
  { label: '1 秒', value: 1000 },
  { label: '2 秒', value: 2000 },
  { label: '3 秒', value: 3000 },
  { label: '5 秒', value: 5000 },
]

function formatScrapeDelay(ms?: number): string {
  const v = ms || 0
  if (v <= 0) return ''
  if (v >= 1000 && v % 1000 === 0) return `流控 ${v / 1000}s`
  return `流控 ${v}ms`
}

function emptyForm(): MediaSource {
  return {
    id: '',
    name: '',
    type: 'emby',
    url: '',
    username: '',
    password: '',
    apiKey: '',
    token: '',
    userId: '',
    skipTlsVerify: false,
    proxyUrl: '',
    localPaths: [],
    scrapeEnabled: true,
    scrapeLanguage: '',
    scrapeThreads: 0,
    scrapeDelayMs: 0,
    scrapeSkipExisting: true,
    scrapeWriteNfo: false,
    scrapeDownloadImages: false,
    scrapeMaxBackdrops: 0,
    sortOrder: props.sources.length,
    online: true,
    scanning: false,
    itemCount: 0,
    createdAt: 0,
    updatedAt: 0,
  }
}

const form = ref<MediaSource>(emptyForm())

function supportsHTTPAdvancedOptions(type: string): boolean {
  return (
    type === 'emby' ||
    type === 'jellyfin' ||
    type === 'plex' ||
    type === 'anirss' ||
    type === 'webdav' ||
    type === 'openlist'
  )
}

async function refreshGlobalProxyInfo() {
  try {
    const cfg = await App.getSettings()
    globalProxyInfo.value = {
      enabled: Boolean(cfg?.proxyEnabled && cfg?.proxyUrl?.trim()),
      url: (cfg?.proxyUrl || '').trim(),
    }
    globalTMDBLanguage.value = (cfg?.tmdbLanguage || 'zh-CN').trim() || 'zh-CN'
  } catch {
    globalProxyInfo.value = { enabled: false, url: '' }
  }
}

function initProxyModeFromForm(rawProxy?: string) {
  const trimmed = (rawProxy || '').trim()
  if (trimmed.toLowerCase() === 'direct') {
    proxyMode.value = 'direct'
    customProxyUrl.value = ''
  } else if (trimmed !== '') {
    proxyMode.value = 'custom'
    customProxyUrl.value = trimmed
  } else {
    proxyMode.value = 'global'
    customProxyUrl.value = ''
  }
}

function setProxyMode(mode: SourceProxyMode) {
  proxyMode.value = mode
  if (mode === 'global') {
    form.value.proxyUrl = ''
  } else if (mode === 'direct') {
    form.value.proxyUrl = 'direct'
  } else {
    form.value.proxyUrl = customProxyUrl.value.trim()
  }
}

watch(customProxyUrl, (val) => {
  if (proxyMode.value === 'custom') {
    form.value.proxyUrl = val.trim()
  }
})

function openCreate() {
  form.value = emptyForm()
  activeTypeGroup.value = 'server'
  authMode.value = 'password'
  initProxyModeFromForm('')
  showAdvanced.value = false
  showModal.value = true
  void refreshGlobalProxyInfo()
}

function openEdit(src: MediaSource) {
  form.value = {
    ...src,
    localPaths: [...(src.localPaths || [])],
    scrapeEnabled: src.scrapeEnabled ?? true,
    scrapeLanguage: src.scrapeLanguage ?? '',
    scrapeThreads: src.scrapeThreads ?? 0,
    scrapeDelayMs: src.scrapeDelayMs ?? 0,
    scrapeSkipExisting: src.scrapeSkipExisting ?? true,
    scrapeWriteNfo: Boolean(src.scrapeWriteNfo),
    scrapeDownloadImages: Boolean(src.scrapeDownloadImages),
    scrapeMaxBackdrops: src.scrapeMaxBackdrops ?? 0,
  }
  activeTypeGroup.value = getTypeMeta(src.type).group
  authMode.value = src.apiKey && !src.username ? 'apikey' : 'password'
  initProxyModeFromForm(src.proxyUrl)
  showAdvanced.value = Boolean(src.proxyUrl || src.skipTlsVerify)
  showModal.value = true
  void refreshGlobalProxyInfo()
}

function selectSourceType(type: string) {
  form.value.type = type
  if (type === 'openlist') {
    form.value.username = ''
  }
  // 新建 WebDAV / OpenList 源时默认启用温和流控（2 线程 + 500ms），降低网盘风控风险
  if (!form.value.id && (type === 'webdav' || type === 'openlist') && !form.value.scrapeThreads && !form.value.scrapeDelayMs) {
    form.value.scrapeThreads = 2
    form.value.scrapeDelayMs = 500
  }
}

onKeyStroke('Escape', () => {
  if (showModal.value) showModal.value = false
})

async function addLocalDir() {
  try {
    const dir = await App.pickLocalDirectory()
    if (!dir) return
    if (!form.value.localPaths.includes(dir)) {
      form.value.localPaths.push(dir)
    }
    if (!form.value.name) {
      const segs = dir.split(/[/\\]/).filter(Boolean)
      form.value.name = segs[segs.length - 1] || '本地媒体库'
    }
  } catch (err: any) {
    message.error(err?.message || '选择目录失败')
  }
}

function removeLocalDir(idx: number) {
  form.value.localPaths.splice(idx, 1)
}

// WebDAV 远程目录浏览器弹窗状态
const showRemoteBrowser = ref(false)
const remoteBrowserPath = ref('/')
const remoteBrowserLoading = ref(false)
const remoteBrowserEntries = ref<RemoteDirEntry[]>([])
const remoteBrowserError = ref('')
const manualRemoteDir = ref('')

async function openRemoteDirBrowser(startPath = '/') {
  if (!form.value.url.trim()) {
    message.warning('请先填写服务器地址')
    return
  }
  showRemoteBrowser.value = true
  await loadRemoteDir(startPath)
}

async function loadRemoteDir(targetPath: string) {
  remoteBrowserLoading.value = true
  remoteBrowserError.value = ''
  const clean = targetPath.startsWith('/') ? targetPath : `/${targetPath}`
  remoteBrowserPath.value = clean
  try {
    const list = await App.browseRemoteDirs(form.value, clean)
    remoteBrowserEntries.value = list || []
  } catch (err: any) {
    remoteBrowserEntries.value = []
    remoteBrowserError.value = err?.message || '读取远程目录失败'
  } finally {
    remoteBrowserLoading.value = false
  }
}

function goRemoteParentDir() {
  const cur = remoteBrowserPath.value
  if (cur === '/' || !cur) return
  const parts = cur.split('/').filter(Boolean)
  parts.pop()
  void loadRemoteDir(parts.length ? `/${parts.join('/')}` : '/')
}

function addRemoteDirPath(dirPath: string) {
  const clean = dirPath.trim() ? (dirPath.trim().startsWith('/') ? dirPath.trim() : `/${dirPath.trim()}`) : '/'
  if (!form.value.localPaths.includes(clean)) {
    form.value.localPaths.push(clean)
  }
  message.success(`已添加远程目录：${clean}`)
}

function handleAddManualRemoteDir() {
  const raw = manualRemoteDir.value.trim()
  if (!raw) return
  addRemoteDirPath(raw)
  manualRemoteDir.value = ''
}

function stopPlexPinPoll() {
  if (plexPinTimer) {
    clearInterval(plexPinTimer)
    plexPinTimer = null
  }
  plexPinPolling.value = false
  plexPinCode.value = ''
}

async function handleStartPlexPin() {
  stopPlexPinPoll()
  plexPinPolling.value = true
  try {
    const info = await App.plexRequestPIN()
    plexPinCode.value = info.code
    message.info(`已在浏览器打开 Plex 授权页（PIN：${info.code}），完成后将自动填入 Token`)
    let attempts = 0
    plexPinTimer = setInterval(async () => {
      attempts++
      if (attempts > 45 || !showModal.value) {
        stopPlexPinPoll()
        return
      }
      try {
        const token = await App.plexPollPIN(info.id, info.code)
        if (token) {
          form.value.token = token
          stopPlexPinPoll()
          message.success('已成功获取 Plex Token')
        }
      } catch {
        // 忽略单次轮询网络抖动
      }
    }, 2500)
  } catch (err: any) {
    stopPlexPinPoll()
    message.error(err?.message || '发起 Plex PIN 授权失败')
  }
}

async function handleTestConnection() {
  testing.value = true
  try {
    const tested = await App.testSourceConnection(form.value)
    form.value = { ...form.value, token: tested.token, userId: tested.userId, online: tested.online }
    message.success('连接测试成功，认证有效')
  } catch (err: any) {
    message.error(err?.message || '连接测试失败')
  } finally {
    testing.value = false
  }
}

async function handleSave() {
  const isCreate = !form.value.id
  saving.value = true
  try {
    const saved = await App.saveSource(form.value)
    showModal.value = false
    message.success(`已保存播放源「${saved.name}」`)
    emit('updated')
    if (
      isCreate &&
      isIndexedSourceType(saved.type) &&
      saved.scrapeEnabled !== false &&
      (saved.localPaths?.length ?? 0) > 0
    ) {
      dialog.info({
        title: '立即开始扫描与刮削？',
        content: `播放源「${saved.name}」已添加并开启自动刮削，是否立即扫描目录并拉取 TMDB 元数据？`,
        positiveText: '立即开始',
        negativeText: '稍后再说',
        onPositiveClick: () => {
          void triggerScan(saved.id)
        },
      })
    }
  } catch (err: any) {
    message.error(err?.message || '保存播放源失败')
  } finally {
    saving.value = false
  }
}

function confirmDelete(src: MediaSource) {
  dialog.warning({
    title: '删除播放源',
    content: `确定删除播放源「${src.name}」？本地刮削索引与登录凭据将被一并移除。`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => handleDelete(src.id),
  })
}

async function handleDelete(id: string) {
  try {
    await App.deleteSource(id)
    message.success('已删除播放源')
    emit('updated')
  } catch (err: any) {
    message.error(err?.message || '删除失败')
  }
}

function applyScanProgress(prog: ScanProgress, notifyOnFinish: boolean) {
  if (!prog?.sourceId) return
  const wasRunning = Boolean(scanMap[prog.sourceId]?.running)
  scanMap[prog.sourceId] = prog
  if (notifyOnFinish && wasRunning && !prog.running) {
    if (prog.lastError) {
      message.error(prog.lastError)
    } else if (prog.message) {
      message.success(prog.message)
    }
    emit('updated')
  }
}

async function syncActiveScans() {
  try {
    const list = await App.listScanProgresses()
    if (!Array.isArray(list)) return
    for (const prog of list) {
      if (prog?.sourceId) {
        scanMap[prog.sourceId] = prog
      }
    }
  } catch {
    // 忽略非桌面环境或暂不可用时的初始化错误
  }
}

async function triggerScan(sourceId: string) {
  try {
    await App.scanLocalSource(sourceId)
    message.info('已开始扫描媒体库目录')
    // 立即拉取一次当前状态，避免事件到达前按钮短暂可重复点击
    const prog = await App.getScanProgress(sourceId).catch(() => null)
    if (prog?.sourceId) {
      scanMap[sourceId] = prog
    }
  } catch (err: any) {
    message.error(err?.message || '启动扫描失败')
  }
}

onMounted(() => {
  void syncActiveScans()
  stopScanProgressListener = events.scanProgress.on((prog) => {
    applyScanProgress(prog, true)
  })
})

onBeforeUnmount(() => {
  if (stopScanProgressListener) {
    stopScanProgressListener()
    stopScanProgressListener = null
  }
})

defineExpose({ openCreate })
</script>

<template>
  <div class="sources-page">
    <div class="sources-container">
      <div class="page-header">
        <div>
          <div class="header-title-row">
            <h2>播放源管理</h2>
            <span v-if="sources.length > 0" class="header-count">{{ sources.length }} 个已配置</span>
          </div>
          <p>统一管理 Emby / Jellyfin / Plex / ANI-RSS 远端服务与本地刮削目录</p>
        </div>
        <NButton type="primary" round @click="openCreate">
          <template #icon>
            <NIcon><AddOutline /></NIcon>
          </template>
          添加播放源
        </NButton>
      </div>

      <!-- 空状态引导卡片 -->
      <div v-if="sources.length === 0" class="empty-sources-card">
        <div class="empty-icon-ring">
          <NIcon :size="28"><ServerOutline /></NIcon>
        </div>
        <h3>还没有配置播放源</h3>
        <p>连接你的 Emby / Jellyfin / Plex / ANI-RSS 服务，或添加本地已刮削的番剧与电影目录，即可开始观影。</p>
        <div class="empty-badges">
          <span
            v-for="t in sourceTypeCards"
            :key="t.value"
            class="empty-type-pill"
          >
            <span class="mini-dot" :style="{ background: t.color }" />
            {{ t.label }}
          </span>
        </div>
        <NButton type="primary" size="large" round @click="openCreate">
          <template #icon>
            <NIcon><AddOutline /></NIcon>
          </template>
          添加第一个播放源
        </NButton>
      </div>

      <!-- 播放源卡片列表 -->
      <div v-else class="source-cards">
        <article
          v-for="src in sources"
          :key="src.id"
          class="source-card"
          :style="{ '--type-color': getTypeMeta(src.type).color }"
        >
          <div class="card-head">
            <div class="card-identity" @click="emit('open-source', src.id)">
              <div class="card-avatar-wrap">
                <img
                  v-if="src.avatarUrl && !failedAvatars[src.id]"
                  :src="src.avatarUrl"
                  :alt="src.name"
                  class="card-avatar-img"
                  @error="failedAvatars[src.id] = true"
                />
                <SourceTypeIcon v-else :type="src.type" :size="44" :radius="13" />
              </div>

              <div class="card-title-meta">
                <div class="card-name" :title="src.name">{{ src.name }}</div>
                <div class="card-sub-meta">
                  <span class="card-type-chip">{{ getTypeMeta(src.type).label }}</span>
                  <span class="card-sub-dot">·</span>
                  <span>{{ src.itemCount }} 部作品</span>
                  <template v-if="isIndexedSourceType(src.type) && src.scrapeThreads">
                    <span class="card-sub-dot">·</span>
                    <span>{{ src.scrapeThreads }} 线程</span>
                  </template>
                  <template v-if="isIndexedSourceType(src.type) && src.scrapeDelayMs">
                    <span class="card-sub-dot">·</span>
                    <span>{{ formatScrapeDelay(src.scrapeDelayMs) }}</span>
                  </template>
                  <template v-if="src.username">
                    <span class="card-sub-dot">·</span>
                    <span class="card-sub-user">{{ src.username }}</span>
                  </template>
                </div>
              </div>
            </div>

            <div class="card-actions">
              <button type="button" class="card-icon-btn" title="编辑播放源" @click="openEdit(src)">
                <NIcon :size="15"><CreateOutline /></NIcon>
              </button>

              <button
                type="button"
                class="card-icon-btn danger"
                title="删除播放源"
                @click="confirmDelete(src)"
              >
                <NIcon :size="15"><TrashOutline /></NIcon>
              </button>
            </div>
          </div>

          <div class="card-paths">
            <template v-if="src.type === 'local'">
              <div v-for="p in src.localPaths" :key="p" class="path-row" :title="p">
                <NIcon :size="14" class="path-icon"><FolderOpenOutline /></NIcon>
                <span class="path-text">{{ p }}</span>
              </div>
            </template>
            <div v-else class="path-row" :title="src.url">
              <NIcon :size="14" class="path-icon"><GlobeOutline /></NIcon>
              <span class="path-text">{{ src.url }}</span>
            </div>
          </div>

          <div v-if="scanMap[src.id]?.message" class="scan-status">
            {{ scanMap[src.id].message }}
          </div>

          <div class="card-foot">
            <span class="card-status-text" :class="{ online: src.online }">
              <span class="status-indicator" />
              <span>{{ src.online ? '连接就绪' : '待连接' }}</span>
            </span>
            <div class="card-foot-actions">
              <button
                v-if="src.type === 'local'"
                type="button"
                class="card-clean-btn"
                :disabled="scanMap[src.id]?.running || src.scanning"
                title="删除该目录下刮削生成的 .nfo 与本地图片（不删视频）"
                @click="openDeleteMetaModal(src)"
              >
                <NIcon :size="13"><TrashOutline /></NIcon>
                <span>清元数据</span>
              </button>

              <button
                v-if="isIndexedSourceType(src.type)"
                type="button"
                class="card-scan-btn"
                :disabled="scanMap[src.id]?.running || src.scanning"
                @click="triggerScan(src.id)"
              >
                <NIcon :size="13" :class="{ 'spin-icon': scanMap[src.id]?.running || src.scanning }">
                  <RefreshOutline />
                </NIcon>
                <span>{{ scanMap[src.id]?.running || src.scanning ? '扫描中' : '扫描' }}</span>
              </button>

              <button type="button" class="card-enter-btn" @click="emit('open-source', src.id)">
                <span>进入媒体库</span>
                <NIcon :size="14" class="enter-arrow"><ArrowForwardOutline /></NIcon>
              </button>
            </div>
          </div>
        </article>
      </div>
    </div>

    <!-- WebDAV 远程目录浏览器弹窗 -->
    <Teleport to="body">
      <div v-if="showRemoteBrowser" class="src-modal-mask" style="z-index: 2100" @mousedown.self="showRemoteBrowser = false">
        <div class="src-modal-panel" style="width: min(500px, 92vw)" role="dialog" aria-modal="true">
          <div class="src-modal-head">
            <div>
              <h3>选择 {{ getTypeMeta(form.type).label }} 远程目录</h3>
              <p>当前路径：{{ remoteBrowserPath }}</p>
            </div>
            <button type="button" class="src-modal-close" aria-label="关闭" @click="showRemoteBrowser = false">
              <NIcon :size="16"><CloseOutline /></NIcon>
            </button>
          </div>

          <div class="src-modal-body" style="gap: 10px">
            <div class="remote-browser-bar">
              <div style="display: flex; align-items: center; gap: 8px">
                <NButton size="small" secondary :disabled="remoteBrowserPath === '/' || remoteBrowserLoading" @click="goRemoteParentDir">
                  返回上级
                </NButton>
                <NButton size="small" secondary :disabled="remoteBrowserLoading" @click="loadRemoteDir(remoteBrowserPath)">
                  <template #icon>
                    <NIcon :size="14" :class="{ 'spin-icon': remoteBrowserLoading }"><RefreshOutline /></NIcon>
                  </template>
                  刷新
                </NButton>
              </div>
              <NButton size="small" type="primary" secondary @click="addRemoteDirPath(remoteBrowserPath)">
                添加当前目录
              </NButton>
            </div>

            <div class="remote-manual-row">
              <NInput
                v-model:value="manualRemoteDir"
                size="small"
                placeholder="或直接输入远程路径，如 /动漫/新番"
                @keyup.enter="handleAddManualRemoteDir"
              />
              <NButton size="small" @click="handleAddManualRemoteDir">添加</NButton>
            </div>

            <div class="remote-dir-list">
              <div v-if="remoteBrowserLoading" class="remote-dir-empty">正在读取远程目录...</div>
              <div v-else-if="remoteBrowserError" class="remote-dir-empty is-err">
                <div>{{ remoteBrowserError }}</div>
                <div style="margin-top: 10px; display: flex; justify-content: center; gap: 8px">
                  <NButton size="tiny" secondary @click="loadRemoteDir(remoteBrowserPath)">重试</NButton>
                  <NButton v-if="remoteBrowserPath !== '/'" size="tiny" secondary @click="loadRemoteDir('/')">返回根目录</NButton>
                </div>
              </div>
              <div v-else-if="remoteBrowserEntries.length === 0" class="remote-dir-empty">该目录下没有子目录</div>
              <div v-for="entry in remoteBrowserEntries" :key="entry.path" class="remote-dir-item">
                <button type="button" class="remote-dir-open" @click="loadRemoteDir(entry.path)">
                  <NIcon :size="15"><FolderOpenOutline /></NIcon>
                  <span class="remote-dir-name">{{ entry.name }}</span>
                </button>
                <NButton
                  size="tiny"
                  secondary
                  :type="form.localPaths.includes(entry.path) ? 'success' : 'default'"
                  @click="addRemoteDirPath(entry.path)"
                >
                  {{ form.localPaths.includes(entry.path) ? '已添加' : '选择' }}
                </NButton>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Teleport>

    <!-- 清除本地元数据确认弹窗 -->
    <DeleteMetadataModal
      v-model:show="delMetaShow"
      :title="`清除本地元数据 · ${delMetaSource?.name || ''}`"
      :submitting="delMetaSubmitting"
      @confirm="handleConfirmDeleteSourceMeta"
    />

    <!-- 无动画毛玻璃播放源配置弹窗 -->
    <Teleport to="body">
      <div v-if="showModal" class="src-modal-mask" @mousedown.self="showModal = false">
        <div class="src-modal-panel" role="dialog" aria-modal="true">
          <div class="src-modal-head">
            <div>
              <h3>{{ form.id ? '编辑播放源' : '添加播放源' }}</h3>
              <p>{{ form.id ? '更新连接信息或本地媒体目录' : '选择播放源类型并填写连接信息' }}</p>
            </div>
            <button type="button" class="src-modal-close" aria-label="关闭" @click="showModal = false">
              <NIcon :size="16"><CloseOutline /></NIcon>
            </button>
          </div>

          <div class="src-modal-body">
            <!-- 1. 播放源类型：编辑态收起为紧凑类型条，新增态按分组 Tab 展示 2×2 -->
            <div v-if="form.id" class="editing-type-banner">
              <SourceTypeIcon :type="form.type" :size="32" :radius="9" />
              <div class="type-meta">
                <span class="type-name">{{ getTypeMeta(form.type).label }}</span>
                <span class="type-desc">{{ getTypeMeta(form.type).desc }}</span>
              </div>
              <span class="editing-type-pill">当前类型</span>
            </div>

            <div v-else class="field-group">
              <div class="type-header-row">
                <label class="field-label" style="margin: 0">播放源类型</label>
                <div class="type-group-tabs" role="tablist">
                  <button
                    v-for="g in sourceTypeGroups"
                    :key="g.id"
                    type="button"
                    role="tab"
                    :aria-selected="activeTypeGroup === g.id"
                    class="type-group-tab"
                    :class="{ active: activeTypeGroup === g.id }"
                    @click="switchTypeGroup(g.id)"
                  >
                    {{ g.label }}
                  </button>
                </div>
              </div>
              <div class="type-card-grid">
                <button
                  v-for="t in visibleTypeCards"
                  :key="t.value"
                  type="button"
                  class="type-card"
                  :class="{ active: form.type === t.value, disabled: t.disabled }"
                  :disabled="t.disabled"
                  @click="selectSourceType(t.value)"
                >
                  <SourceTypeIcon :type="t.value" :size="34" :radius="10" />
                  <div class="type-meta">
                    <span class="type-name">{{ t.label }}</span>
                    <span class="type-desc">{{ t.desc }}</span>
                  </div>
                  <NIcon v-if="form.type === t.value" class="type-check" :size="15">
                    <CheckmarkCircleOutline />
                  </NIcon>
                </button>
              </div>
            </div>

            <!-- 2. 名称与基础信息 -->
            <div class="field-row" :class="{ 'two-col': form.type !== 'local' }">
              <div class="field-group">
                <label class="field-label">显示名称（可选）</label>
                <NInput
                  v-model:value="form.name"
                  placeholder="留空则自动按地址或目录命名"
                />
              </div>

              <div v-if="form.type !== 'local'" class="field-group">
                <label class="field-label">服务器地址</label>
                <NInput
                  v-model:value="form.url"
                  :placeholder="
                    form.type === 'anirss'
                      ? 'http://127.0.0.1:7789'
                      : form.type === 'openlist'
                        ? 'http://192.168.1.2:5244'
                        : form.type === 'webdav'
                          ? 'https://nas.example.com:5006/dav'
                        : form.type === 'smb'
                          ? 'smb://192.168.1.2:445'
                          : form.type === 'nfs'
                            ? '192.168.1.2:/volume1/video'
                            : 'http://192.168.1.2:8096'
                  "
                >
                  <template #prefix>
                    <NIcon :size="14" style="opacity: 0.55"><GlobeOutline /></NIcon>
                  </template>
                </NInput>
              </div>
            </div>

            <!-- 3A. 本地目录选择 -->
            <template v-if="form.type === 'local'">
              <div class="field-group">
                <label class="field-label">刮削媒体目录</label>
                <div class="dir-picker-box">
                  <div v-for="(dir, idx) in form.localPaths" :key="dir" class="picked-dir">
                    <span class="picked-dir-path" :title="dir">{{ dir }}</span>
                    <button type="button" class="picked-dir-del" @click="removeLocalDir(idx)">
                      <NIcon :size="14"><CloseOutline /></NIcon>
                    </button>
                  </div>
                  <button type="button" class="dir-add-btn" @click="addLocalDir">
                    <NIcon :size="16"><FolderOpenOutline /></NIcon>
                    <span>选择本地刮削目录（含 tvshow.nfo / movie.nfo）</span>
                  </button>
                </div>
              </div>
            </template>

            <!-- 3B. OpenList / WebDAV / SMB / NFS 远程文件系统配置 -->
            <template v-else-if="isRemoteFSType(form.type)">
              <div v-if="form.type === 'openlist'" class="field-row two-col">
                <div class="field-group">
                  <label class="field-label">OpenList Token</label>
                  <NInput
                    v-model:value="form.apiKey"
                    type="password"
                    show-password-on="click"
                    placeholder="后台设置中的静态令牌（必填）"
                  />
                </div>
                <div class="field-group">
                  <label class="field-label">目录访问密码（可选）</label>
                  <NInput
                    v-model:value="form.password"
                    type="password"
                    show-password-on="click"
                    placeholder="仅加密挂载目录需要"
                  />
                </div>
              </div>

              <div v-else-if="form.type !== 'nfs'" class="field-row two-col">
                <div class="field-group">
                  <label class="field-label">
                    {{ form.type === 'smb' ? '用户名（可选，支持 DOMAIN\\user）' : '用户名（可选）' }}
                  </label>
                  <NInput v-model:value="form.username" placeholder="匿名 / Guest 访问可留空" />
                </div>
                <div class="field-group">
                  <label class="field-label">密码（可选）</label>
                  <NInput
                    v-model:value="form.password"
                    type="password"
                    show-password-on="click"
                    :placeholder="form.type === 'smb' ? 'SMB 登录密码' : 'WebDAV 密码 / 应用令牌'"
                  />
                </div>
              </div>

              <div class="field-group">
                <label class="field-label">
                  {{
                    form.type === 'smb'
                      ? 'SMB 共享与子目录（默认列出全部共享）'
                      : form.type === 'openlist'
                        ? '远程媒体目录'
                        : '远程媒体目录（默认 / 根目录）'
                  }}
                </label>
                <div class="dir-picker-box">
                  <div v-for="(dir, idx) in form.localPaths" :key="dir" class="picked-dir">
                    <span class="picked-dir-path" :title="dir">{{ dir }}</span>
                    <button type="button" class="picked-dir-del" @click="removeLocalDir(idx)">
                      <NIcon :size="14"><CloseOutline /></NIcon>
                    </button>
                  </div>
                  <div class="remote-dir-actions">
                    <button type="button" class="dir-add-btn" @click="openRemoteDirBrowser('/')">
                      <NIcon :size="16"><FolderOpenOutline /></NIcon>
                      <span>浏览并选择 {{ getTypeMeta(form.type).label }} 远程目录</span>
                    </button>
                  </div>
                </div>
              </div>
            </template>

            <!-- 3C. Plex Token 认证（支持一键网页 PIN 授权） -->
            <div v-else-if="form.type === 'plex'" class="field-group">
              <div class="auth-head">
                <label class="field-label" style="margin: 0">Plex Token（X-Plex-Token）</label>
                <NButton size="tiny" secondary :loading="plexPinPolling" @click="handleStartPlexPin">
                  {{ plexPinCode ? `等待授权 · ${plexPinCode}` : '网页 PIN 授权获取' }}
                </NButton>
              </div>
              <NInput
                v-model:value="form.token"
                type="password"
                show-password-on="click"
                placeholder="手动输入或点击右上角通过网页 PIN 自动获取"
                style="margin-top: 8px"
              />
            </div>

            <!-- 3D. ANI-RSS 仅支持 API Key 认证 -->
            <div v-else-if="form.type === 'anirss'" class="field-group">
              <label class="field-label">ANI-RSS API Key</label>
              <NInput
                v-model:value="form.apiKey"
                type="password"
                show-password-on="click"
                placeholder="在 ANI-RSS「设置 → 登录设置」中生成的 API Key"
              />
            </div>

            <!-- 3E. Emby / Jellyfin 认证方式切换 -->
            <div v-else class="field-group">
              <div class="auth-head">
                <label class="field-label" style="margin: 0">认证方式</label>
                <div class="auth-segment">
                  <button
                    type="button"
                    class="auth-seg-btn"
                    :class="{ active: authMode === 'password' }"
                    @click="authMode = 'password'"
                  >
                    <NIcon :size="13"><PersonOutline /></NIcon>
                    账号密码
                  </button>
                  <button
                    type="button"
                    class="auth-seg-btn"
                    :class="{ active: authMode === 'apikey' }"
                    @click="authMode = 'apikey'"
                  >
                    <NIcon :size="13"><KeyOutline /></NIcon>
                    API Key
                  </button>
                </div>
              </div>

              <div v-if="authMode === 'password'" class="field-row two-col" style="margin-top: 8px">
                <NInput v-model:value="form.username" placeholder="用户名" />
                <NInput
                  v-model:value="form.password"
                  type="password"
                  show-password-on="click"
                  placeholder="密码"
                />
              </div>

              <div v-else style="margin-top: 8px">
                <NInput
                  v-model:value="form.apiKey"
                  type="password"
                  show-password-on="click"
                  placeholder="输入 Emby / Jellyfin 控制台生成的 API Key"
                />
              </div>
            </div>

            <!-- 4. 统一高级网络选项（Emby / Jellyfin / Plex / ANI-RSS / WebDAV 共享） -->
            <!-- 3F. 播放源独立刮削与元数据策略（本地目录 / OpenList / WebDAV / SMB / NFS 共用） -->
            <div v-if="isIndexedSourceType(form.type)" class="scrape-policy-box">
              <div class="scrape-switch-row">
                <div class="scrape-switch-text">
                  <div class="scrape-policy-title">启用 TMDB 自动刮削</div>
                  <div class="scrape-switch-sub">扫描此播放源时自动通过 TMDB 识别无 .nfo 的电影与剧集；关闭后仅读取已有 .nfo 与文件名</div>
                </div>
                <NSwitch v-model:value="form.scrapeEnabled" size="small" />
              </div>

              <template v-if="form.scrapeEnabled">
              <div class="field-row two-col">
                <div class="field-group">
                  <label class="field-label">刮削语言</label>
                  <NSelect
                    v-model:value="form.scrapeLanguage"
                    :options="sourceScrapeLangOptions"
                    placeholder="跟随全局设置"
                  />
                </div>
                <div class="field-group">
                  <label class="field-label">最多刮削背景图数量</label>
                  <NSelect
                    v-model:value="form.scrapeMaxBackdrops"
                    :options="localScrapeMaxBackdropOptions"
                    placeholder="3 张（默认）"
                  />
                </div>
              </div>

              <div class="field-row two-col">
                <div class="field-group">
                  <label class="field-label">刮削并发线程数</label>
                  <NSelect
                    v-model:value="form.scrapeThreads"
                    :options="localScrapeThreadOptions"
                    placeholder="4 线程（默认）"
                  />
                </div>
                <div class="field-group">
                  <label class="field-label">请求间隔（流控）</label>
                  <NSelect
                    v-model:value="form.scrapeDelayMs"
                    :options="localScrapeDelayOptions"
                    placeholder="不限速（默认）"
                  />
                </div>
              </div>

              <div class="scrape-switch-list">
                <div class="scrape-switch-row">
                  <div class="scrape-switch-text">
                    <div class="scrape-switch-title">跳过已有元数据（增量扫描）</div>
                    <div class="scrape-switch-sub">已有 .nfo、文件指纹未变化或已手动锁定的条目不重复请求 TMDB</div>
                  </div>
                  <NSwitch v-model:value="form.scrapeSkipExisting" size="small" />
                </div>

                <template v-if="form.type === 'local'">
                  <div class="scrape-switch-row">
                    <div class="scrape-switch-text">
                      <div class="scrape-switch-title">刮削后写入本地 .nfo</div>
                      <div class="scrape-switch-sub">默认仅存应用本地索引不改动原目录；开启后会同时写入 movie.nfo / tvshow.nfo</div>
                    </div>
                    <NSwitch v-model:value="form.scrapeWriteNfo" size="small" />
                  </div>

                  <div v-if="form.scrapeWriteNfo" class="scrape-switch-row">
                    <div class="scrape-switch-text">
                      <div class="scrape-switch-title">预先下载图像</div>
                      <div class="scrape-switch-sub">将海报（poster）、剧照（fanart*）与分集封面下载到作品目录</div>
                    </div>
                    <NSwitch v-model:value="form.scrapeDownloadImages" size="small" />
                  </div>
                </template>
              </div>
              </template>

              <div class="local-policy-hint" style="margin-top: 0">
                <template v-if="form.type === 'local'">
                  可针对网盘/NAS 挂载目录单独调低并发线程并拉大请求间隔，避免触发 TMDB 限流或网盘风控。
                </template>
                <template v-else-if="form.type === 'nfs'">
                  基于纯 Go NFSv3 挂载，请确保 NAS/服务端已开启 NFSv3 与非特权端口（insecure）；默认仅缓存元数据于本机。
                </template>
                <template v-else-if="form.type === 'smb'">
                  支持 SMB2 / SMB3 与断线自动重连；默认仅缓存元数据与图片于本机，不修改远端共享目录。
                </template>
                <template v-else-if="form.type === 'openlist'">
                  基于 OpenList / AList 原生 API，支持真实 302 网盘直链播放与自动分页；默认仅缓存元数据于本机，保护网盘免触发风控。
                </template>
                <template v-else>
                  WebDAV 源默认将元数据与图片缓存于本机，不修改远端目录；115/网盘建议调低线程并设置 500ms~2s 流控。
                </template>
              </div>
            </div>

            <div v-if="supportsHTTPAdvancedOptions(form.type)" class="advanced-box">
              <button
                type="button"
                class="advanced-toggle"
                :class="{ open: showAdvanced }"
                @click="showAdvanced = !showAdvanced"
              >
                <span>高级网络选项（代理策略 / 自签名证书）</span>
                <NIcon :size="14" class="adv-arrow"><ChevronDownOutline /></NIcon>
              </button>

              <div v-if="showAdvanced" class="advanced-body">
                <div class="field-group">
                  <div class="auth-head">
                    <label class="field-label" style="margin: 0">网络代理策略</label>
                    <div class="auth-segment">
                      <button
                        type="button"
                        class="auth-seg-btn"
                        :class="{ active: proxyMode === 'global' }"
                        @click="setProxyMode('global')"
                      >
                        跟随全局
                      </button>
                      <button
                        type="button"
                        class="auth-seg-btn"
                        :class="{ active: proxyMode === 'direct' }"
                        @click="setProxyMode('direct')"
                      >
                        强制直连
                      </button>
                      <button
                        type="button"
                        class="auth-seg-btn"
                        :class="{ active: proxyMode === 'custom' }"
                        @click="setProxyMode('custom')"
                      >
                        自定义
                      </button>
                    </div>
                  </div>

                  <div v-if="proxyMode === 'global'" class="proxy-policy-note">
                    <template v-if="globalProxyInfo.enabled">
                      当前已在「设置 → 网络与系统」开启全局代理（{{ globalProxyInfo.url }}），局域网与 NoProxy 地址将自动直连。
                    </template>
                    <template v-else>
                      当前全局代理未开启，将直接连接；若后续在「设置 → 网络与系统」开启全局代理，此源会自动跟随生效。
                    </template>
                  </div>

                  <div v-else-if="proxyMode === 'direct'" class="proxy-policy-note">
                    忽略程序全局代理与系统代理，此播放源的接口与视频流均强制直连（适合公网自建 NAS/DDNS）。
                  </div>

                  <template v-else>
                    <NInput
                      v-model:value="customProxyUrl"
                      placeholder="http://127.0.0.1:7890 或 socks5://127.0.0.1:7891"
                      style="margin-top: 6px"
                    />
                    <div class="proxy-policy-note">
                      独立代理优先级高于全局代理，同时作用于该播放源的接口请求与视频播放流。
                    </div>
                  </template>
                </div>

                <div class="tls-row">
                  <div>
                    <div class="tls-title">允许自签名 HTTPS 证书</div>
                    <div class="tls-desc">内网自签或未受信任证书时开启</div>
                  </div>
                  <NSwitch v-model:value="form.skipTlsVerify" />
                </div>
              </div>
            </div>
          </div>

          <div class="src-modal-foot">
            <NButton secondary round :loading="testing" @click="handleTestConnection">
              <template #icon>
                <NIcon><WifiOutline /></NIcon>
              </template>
              测试连接
            </NButton>
            <div class="foot-right">
              <NButton quaternary round @click="showModal = false">取消</NButton>
              <NButton type="primary" round :loading="saving" @click="handleSave">
                {{ form.id ? '保存修改' : '添加播放源' }}
              </NButton>
            </div>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.sources-page {
  height: 100%;
  overflow-y: auto;
  overscroll-behavior-y: none;
  padding: 78px 36px 56px;
}

.sources-container {
  max-width: 960px;
  margin: 0 auto;
}

.page-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 24px;
}

.header-title-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.page-header h2 {
  margin: 0;
  font-size: 22px;
  font-weight: 700;
  color: var(--ink-primary);
}

.header-count {
  padding: 2px 9px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 12px;
  font-weight: 600;
}

.page-header p {
  margin: 5px 0 0;
  font-size: 13px;
  color: var(--ink-muted);
}

.empty-sources-card {
  margin-top: 28px;
  padding: 48px 28px;
  border-radius: 20px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(20px);
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
}

.empty-icon-ring {
  width: 60px;
  height: 60px;
  border-radius: 18px;
  background: var(--accent-soft);
  color: var(--accent);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 16px;
}

.empty-sources-card h3 {
  margin: 0;
  font-size: 18px;
  font-weight: 700;
  color: var(--ink-primary);
}

.empty-sources-card p {
  margin: 8px 0 18px;
  max-width: 440px;
  font-size: 13px;
  line-height: 1.65;
  color: var(--ink-muted);
}

.empty-badges {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-bottom: 22px;
}

.empty-type-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 12px;
  border-radius: 999px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  font-size: 12px;
  font-weight: 500;
  color: var(--ink-secondary);
}

.mini-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
}

.source-cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(420px, 1fr));
  gap: 16px;
}

.source-card {
  position: relative;
  overflow: hidden;
  padding: 18px 20px 15px;
  border-radius: 18px;
  background:
    radial-gradient(240px 120px at 0% 0%, color-mix(in srgb, var(--type-color, var(--accent)) 9%, transparent), transparent 72%),
    var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(20px);
  display: flex;
  flex-direction: column;
  gap: 14px;
  transition: border-color 0.2s ease, transform 0.2s ease, box-shadow 0.2s ease;
}

.source-card:hover {
  border-color: color-mix(in srgb, var(--type-color, var(--accent)) 36%, var(--border-strong));
  transform: translateY(-2px);
  box-shadow: 0 16px 36px rgba(0, 0, 0, 0.18);
}

.card-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.card-identity {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 13px;
  cursor: pointer;
}

.card-avatar-wrap {
  position: relative;
  width: 44px;
  height: 44px;
  flex-shrink: 0;
}

.card-avatar-img,
.card-avatar-badge {
  width: 44px;
  height: 44px;
  border-radius: 13px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  object-fit: cover;
}

.card-avatar-badge {
  font-size: 15px;
  font-weight: 800;
  color: var(--type-color);
  background: linear-gradient(
    145deg,
    color-mix(in srgb, var(--type-color) 24%, transparent),
    color-mix(in srgb, var(--type-color) 10%, transparent)
  );
  border: 1px solid color-mix(in srgb, var(--type-color) 30%, transparent);
}

.card-title-meta {
  flex: 1;
  min-width: 0;
}

.card-name {
  font-size: 16px;
  font-weight: 700;
  line-height: 1.3;
  letter-spacing: -0.01em;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.card-sub-meta {
  margin-top: 5px;
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--ink-muted);
  min-width: 0;
}

.card-type-chip {
  padding: 1px 7px;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.45;
  color: var(--type-color);
  background: color-mix(in srgb, var(--type-color) 13%, transparent);
  border: 1px solid color-mix(in srgb, var(--type-color) 22%, transparent);
  flex-shrink: 0;
}

.card-sub-dot {
  opacity: 0.45;
}

.card-sub-user {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.card-actions {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.card-icon-btn {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}

.card-icon-btn:hover {
  background: var(--bg-nav-hover);
  border-color: var(--border-subtle);
  color: var(--ink-primary);
}

.card-icon-btn.danger:hover {
  background: rgba(239, 68, 68, 0.12);
  border-color: rgba(239, 68, 68, 0.24);
  color: #ef4444;
}

.card-paths {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.path-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  border-radius: 10px;
  background: color-mix(in srgb, var(--bg-nav-hover) 82%, transparent);
  border: 1px solid color-mix(in srgb, var(--border-subtle) 75%, transparent);
  font-size: 12px;
  color: var(--ink-secondary);
}

.path-icon {
  color: var(--type-color, var(--ink-muted));
  opacity: 0.78;
  flex-shrink: 0;
}

.path-text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
}

.scan-status {
  padding: 6px 10px;
  border-radius: 8px;
  background: var(--accent-soft);
  font-size: 12px;
  color: var(--accent);
}

.card-foot {
  padding-top: 12px;
  border-top: 1px solid color-mix(in srgb, var(--border-subtle) 80%, transparent);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.card-status-text {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12px;
  color: var(--ink-muted);
}

.status-indicator {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--status-offline);
}

.card-status-text.online .status-indicator {
  background: #22c55e;
  box-shadow: 0 0 6px rgba(34, 197, 94, 0.6);
}

.card-foot-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.card-clean-btn {
  height: 30px;
  padding: 0 11px;
  border-radius: 9px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--ink-muted);
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: border-color 0.16s ease, background 0.16s ease, color 0.16s ease;
}

.card-clean-btn:hover:not(:disabled) {
  border-color: rgba(239, 68, 68, 0.28);
  background: rgba(239, 68, 68, 0.1);
  color: #f87171;
}

.card-clean-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.card-scan-btn {
  height: 30px;
  padding: 0 12px;
  border-radius: 9px;
  border: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-nav-hover) 90%, transparent);
  color: var(--ink-secondary);
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: border-color 0.16s ease, background 0.16s ease, color 0.16s ease;
}

.card-scan-btn:hover:not(:disabled) {
  border-color: var(--border-strong);
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.card-scan-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.card-enter-btn {
  height: 30px;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 0 12px;
  border-radius: 9px;
  border: 1px solid color-mix(in srgb, var(--accent) 26%, transparent);
  background: color-mix(in srgb, var(--accent) 12%, transparent);
  color: var(--accent);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: background 0.16s ease, border-color 0.16s ease, transform 0.16s ease;
}

.card-enter-btn:hover {
  background: color-mix(in srgb, var(--accent) 20%, transparent);
  border-color: color-mix(in srgb, var(--accent) 42%, transparent);
}

.enter-arrow {
  transition: transform 0.16s ease;
}

.card-enter-btn:hover .enter-arrow {
  transform: translateX(2px);
}

.spin-icon {
  animation: src-spin 0.85s linear infinite;
}

@keyframes src-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.dir-picker-box {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.picked-dir {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 10px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  font-size: 12.5px;
}

.picked-dir-path {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--ink-primary);
}

.picked-dir-del {
  width: 22px;
  height: 22px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.picked-dir-del:hover {
  background: rgba(239, 68, 68, 0.14);
  color: #ef4444;
}

.dir-add-btn {
  width: 100%;
  height: 40px;
  border-radius: 10px;
  border: 1px dashed var(--border-strong);
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12.5px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  cursor: pointer;
}

.dir-add-btn:hover {
  border-color: var(--accent-border);
  color: var(--accent);
  background: var(--accent-soft);
}

.local-policy-hint {
  margin-top: -6px;
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--ink-muted);
}

.scrape-policy-box {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 14px;
  border-radius: 14px;
  background: var(--surface-subtle, rgba(255, 255, 255, 0.025));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.scrape-policy-title {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
  letter-spacing: 0.2px;
}

.scrape-switch-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding-top: 6px;
  border-top: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.06));
}

.scrape-switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
}

.scrape-switch-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.scrape-switch-title {
  font-size: 13px;
  font-weight: 500;
  color: var(--ink-primary);
}

.scrape-switch-sub {
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--ink-muted);
}

.proxy-policy-note {
  margin-top: 6px;
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--ink-muted);
}

.remote-dir-actions {
  display: flex;
  gap: 8px;
}

.remote-browser-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.remote-manual-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.remote-dir-list {
  max-height: 300px;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.remote-dir-empty {
  padding: 28px 12px;
  text-align: center;
  font-size: 12.5px;
  color: var(--ink-muted);
}

.remote-dir-empty.is-err {
  color: #f87171;
}

.remote-dir-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 6px 10px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.remote-dir-open {
  flex: 1;
  min-width: 0;
  border: none;
  background: transparent;
  color: var(--ink-primary);
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}

.remote-dir-open:hover {
  color: var(--accent);
}

.remote-dir-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 自定义无动画毛玻璃弹窗 */
.src-modal-mask {
  position: fixed;
  inset: 0;
  z-index: 2000;
  background: rgba(8, 11, 18, 0.56);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.src-modal-panel {
  width: min(540px, 94vw);
  max-height: 88vh;
  display: flex;
  flex-direction: column;
  border-radius: 18px;
  background: color-mix(in srgb, var(--bg-surface-strong) 92%, transparent);
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  border: 1px solid var(--border-strong);
  box-shadow: 0 24px 60px rgba(0, 0, 0, 0.36);
  overflow: hidden;
}

.src-modal-head {
  flex-shrink: 0;
  padding: 18px 22px 14px;
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  border-bottom: 1px solid var(--border-subtle);
}

.src-modal-head h3 {
  margin: 0;
  font-size: 16.5px;
  font-weight: 700;
  color: var(--ink-primary);
}

.src-modal-head p {
  margin: 3px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
}

.src-modal-close {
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
}

.src-modal-close:hover {
  background: var(--border-subtle);
  color: var(--ink-primary);
}

.src-modal-body {
  flex: 1 1 auto;
  min-height: 0;
  padding: 18px 22px 20px;
  overflow-y: auto;
  overscroll-behavior: contain;
  display: flex;
  flex-direction: column;
  gap: 15px;
}

/* 防止弹性列布局在弹窗高度受限时把内部表单项压扁而不是触发滚动 */
.src-modal-body > * {
  flex-shrink: 0;
}

.field-group {
  display: flex;
  flex-direction: column;
  gap: 7px;
}

.field-label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-secondary);
}

.field-row {
  display: grid;
  grid-template-columns: 1fr;
  gap: 12px;
}

.field-row.two-col {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.type-header-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.type-group-tabs {
  display: inline-flex;
  align-items: center;
  padding: 3px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  gap: 2px;
}

.type-group-tab {
  height: 26px;
  padding: 0 11px;
  border-radius: 7px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease;
}

.type-group-tab:hover {
  color: var(--ink-primary);
}

.type-group-tab.active {
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 600;
}

.editing-type-banner {
  display: flex;
  align-items: center;
  gap: 11px;
  padding: 10px 12px;
  border-radius: 12px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.editing-type-pill {
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  color: var(--ink-muted);
  background: color-mix(in srgb, var(--border-subtle) 65%, transparent);
  flex-shrink: 0;
}

.type-card-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.type-card {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--ink-primary);
  text-align: left;
  cursor: pointer;
}

.type-card:hover:not(:disabled) {
  border-color: var(--border-strong);
}

.type-card.active {
  border-color: var(--accent-border);
  background: var(--accent-soft);
}

.type-card.disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.type-badge {
  width: 32px;
  height: 32px;
  border-radius: 9px;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 12px;
  font-weight: 800;
  color: #fff;
  background: var(--type-color);
}

.type-meta {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
}

.type-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
}

.type-desc {
  margin-top: 1px;
  font-size: 11px;
  color: var(--ink-muted);
}

.type-check {
  color: var(--accent);
  flex-shrink: 0;
}

.auth-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.auth-segment {
  display: inline-flex;
  padding: 2px;
  border-radius: 999px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.auth-seg-btn {
  height: 26px;
  padding: 0 10px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
}

.auth-seg-btn.active {
  background: var(--bg-surface-strong);
  color: var(--ink-primary);
  font-weight: 600;
}

.advanced-box {
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  overflow: hidden;
}

.advanced-toggle {
  width: 100%;
  padding: 10px 13px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12.5px;
  font-weight: 500;
  display: flex;
  align-items: center;
  justify-content: space-between;
  cursor: pointer;
}

.advanced-toggle:hover {
  color: var(--ink-primary);
}

.advanced-toggle.open .adv-arrow {
  transform: rotate(180deg);
}

.advanced-body {
  padding: 4px 13px 13px;
  display: flex;
  flex-direction: column;
  gap: 12px;
  border-top: 1px solid var(--border-subtle);
}

.tls-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.tls-title {
  font-size: 12.5px;
  font-weight: 500;
  color: var(--ink-primary);
}

.tls-desc {
  margin-top: 2px;
  font-size: 11px;
  color: var(--ink-muted);
}

.src-modal-foot {
  flex-shrink: 0;
  padding: 14px 22px 16px;
  border-top: 1px solid var(--border-subtle);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.foot-right {
  display: flex;
  align-items: center;
  gap: 8px;
}
</style>
