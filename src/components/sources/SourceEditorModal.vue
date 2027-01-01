<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { onKeyStroke, useIntervalFn } from '@vueuse/core'
import { NButton, NIcon, NInput, NSelect, NSwitch, useMessage } from 'naive-ui'
import {
  ArrowDownOutline,
  ArrowUpOutline,
  CheckmarkCircleOutline,
  ChevronDownOutline,
  CloseOutline,
  FolderOpenOutline,
  GlobeOutline,
  KeyOutline,
  PersonOutline,
  SettingsOutline,
  SparklesOutline,
  WifiOutline,
} from '@vicons/ionicons5'
import {
  App,
  type MediaSource,
  type NativeServer,
  type PlexServerResource,
  type PluginParamField,
  type PluginScraperMeta,
  type PluginSourceMeta,
} from '../../mygo'
import { defaultPlexServer } from '../../utils/plexServers'
import RemoteDirBrowserModal from './RemoteDirBrowserModal.vue'
import SourceLinesEditor from './SourceLinesEditor.vue'
import SourceTypeIcon from '../common/SourceTypeIcon.vue'
import PluginConfigModal from '../plugins/PluginConfigModal.vue'
import {
  BUILTIN_SOURCE_TYPE_CARDS as sourceTypeCards,
  isIndexedSourceType,
  displaySourceType,
  nativeFeatureLabels,
  isRemoteFSType,
  type SourceTypeGroup,
} from '../../utils/sourceTypes'

export interface SourcePrefill {
  id?: string
  type?: string
  name?: string
  url?: string
  username?: string
  password?: string
  apiKey?: string
  token?: string
}

const props = defineProps<{
  show: boolean
  editingSource: MediaSource | null
  prefill?: SourcePrefill | null
  defaultSortOrder: number
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  saved: [source: MediaSource, isCreate: boolean]
}>()

const message = useMessage()
const isEditing = computed(() => Boolean(props.editingSource))


const sourceTypeGroups: { id: SourceTypeGroup; label: string }[] = [
  { id: 'server', label: '媒体服务器' },
  { id: 'storage', label: '网络与本地存储' },
  { id: 'plugin', label: '插件' },
]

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

const localScrapeDelayOptions = [
  { label: '不限速（默认）', value: 0 },
  { label: '200 ms（~5 次/秒）', value: 200 },
  { label: '500 ms（~2 次/秒）', value: 500 },
  { label: '1 秒', value: 1000 },
  { label: '2 秒', value: 2000 },
  { label: '3 秒', value: 3000 },
  { label: '5 秒', value: 5000 },
]

const TMDB_LANG_LABELS: Record<string, string> = {
  'zh-CN': '简体中文 (zh-CN)',
  'zh-TW': '繁體中文 (zh-TW)',
  'ja-JP': '日本語 (ja-JP)',
  'en-US': 'English (en-US)',
}

const saving = ref(false)
const testing = ref(false)
const authMode = ref<'password' | 'apikey'>('password')
const showAdvanced = ref(false)
const globalTMDBLanguage = ref('zh-CN')
const plexPinCode = ref('')
const plexPinPolling = ref(false)
const plexPinInfo = ref<{ id: number; code: string } | null>(null)
const plexServers = ref<PlexServerResource[]>([])
const selectingPlexServer = ref(false)
const plexBusy = computed(() => plexPinPolling.value || selectingPlexServer.value)
let plexPinAttempts = 0
let plexRequest = 0
let plexPollInFlight = false

const activeTypeGroup = ref<SourceTypeGroup>('server')
const showRemoteBrowser = ref(false)

const pluginSources = ref<PluginSourceMeta[]>([])

const allTypeCards = computed(() => {
  const dynamicCards = pluginSources.value.map((p) => ({
    value: p.sourceType,
    label: p.name,
    badge: p.name.slice(0, 2).toUpperCase(),
    color: '#6366f1',
    desc: `插件 v${p.version}`,
    group: 'plugin' as SourceTypeGroup,
    iconDataUrl: p.iconDataUrl || '',
    isPlugin: true,
    disabled: false,
  }))
  return [...sourceTypeCards, ...dynamicCards]
})

const visibleTypeCards = computed(() => allTypeCards.value.filter((t) => t.group === activeTypeGroup.value))

const activePluginMeta = computed<PluginSourceMeta | null>(
  () => pluginSources.value.find((p) => p.sourceType === form.value.type) ?? null,
)

const activePluginExtraFields = computed<PluginParamField[]>(() => {
  if (!activePluginMeta.value?.fields) return []
  return activePluginMeta.value.fields.filter((f) => f.key !== 'url')
})

const activePluginUrlPlaceholder = computed(() => {
  const urlField = activePluginMeta.value?.fields?.find((f) => f.key === 'url')
  return urlField?.placeholder || 'http://192.168.1.10:5666'
})

function getPluginFieldValue(key: string): string {
  if (key === 'username') return form.value.username || ''
  if (key === 'password') return form.value.password || ''
  if (key === 'apiKey') return form.value.apiKey || ''
  if (key === 'token') return form.value.token || ''
  return form.value.extra?.[key] ?? ''
}

function setPluginFieldValue(key: string, val: string) {
  if (key === 'username') {
    form.value.username = val
    return
  }
  if (key === 'password') {
    form.value.password = val
    return
  }
  if (key === 'apiKey') {
    form.value.apiKey = val
    return
  }
  if (key === 'token') {
    form.value.token = val
    return
  }
  form.value.extra = { ...(form.value.extra || {}), [key]: val }
}

async function refreshPluginSources() {
  try {
    pluginSources.value = (await App.listPluginSources()) || []
    if (isEditing.value) {
      activeTypeGroup.value = getTypeMeta(form.value.type).group
    }
  } catch {
    pluginSources.value = []
  }
}

const sourceScrapeLangOptions = computed(() => [
  { label: `跟随全局（${TMDB_LANG_LABELS[globalTMDBLanguage.value] || globalTMDBLanguage.value}）`, value: '' },
  { label: '简体中文 (zh-CN)', value: 'zh-CN' },
  { label: '繁體中文 (zh-TW)', value: 'zh-TW' },
  { label: '日本語 (ja-JP)', value: 'ja-JP' },
  { label: 'English (en-US)', value: 'en-US' },
])

function getTypeMeta(type: string) {
  return allTypeCards.value.find((t) => t.value === type) ?? sourceTypeCards[sourceTypeCards.length - 1]
}

function supportsMultiLine(type: string): boolean {
  return (
    type === 'emby' ||
    type === 'jellyfin' ||
    type === 'plex' ||
    type === 'webdav' ||
    type === 'openlist' ||
    type === 'anirss'
  )
}

const hasMultiLines = computed(
  () => supportsMultiLine(form.value.type) && (form.value.lines?.length ?? 0) > 0,
)

function supportsHTTPAdvancedOptions(type: string): boolean {
  return (
    type === 'emby' ||
    type === 'jellyfin' ||
    type === 'plex' ||
    type === 'anirss' ||
    type === 'webdav' ||
    type === 'openlist' ||
    pluginSources.value.some((p) => p.sourceType === type)
  )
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
    localPathTypes: {},
    scrapeEnabled: true,
    scrapeProviders: [],
    scrapeLanguage: '',
    scrapeThreads: 0,
    scrapeDelayMs: 0,
    scrapeSkipExisting: true,
    scrapeWriteNfo: false,
    scrapeDownloadImages: false,
    scrapeMaxBackdrops: 0,
    extra: {},
    sortOrder: props.defaultSortOrder,
    online: true,
    scanning: false,
    itemCount: 0,
    createdAt: 0,
    updatedAt: 0,
  }
}

const form = ref<MediaSource>(emptyForm())
const selectedType = computed(() => displaySourceType(form.value))
const nearby = ref<NativeServer[]>([])
const discovering = ref(false)
let discoveryRevision = 0

// 仅在用户选择局域网发现时广播，关闭弹窗或更换类型后忽略迟到的结果。
async function discoverNative() {
  const revision = ++discoveryRevision
  discovering.value = true
  nearby.value = []
  try {
    const servers = await App.discoverAniKinoServers()
    if (revision !== discoveryRevision) return
    nearby.value = servers ?? []
    if (!nearby.value.length) message.info('未发现服务器，请确认已开启局域网发现，或手动输入地址')
  } catch {
    if (revision === discoveryRevision) message.warning('无法发现局域网服务器，可手动输入地址')
  } finally {
    if (revision === discoveryRevision) discovering.value = false
  }
}

// 新发现的地址未验证，不将之前填写的登录凭据带到新地址。
function chooseNative(server: NativeServer) {
  form.value = { ...form.value, name: server.name, url: server.address, username: '', password: '',
    apiKey: '', token: '', userId: '', extra: { aniKinoNative: 'true' } }
  nearby.value = []
}

const allScraperProviders = ref<PluginScraperMeta[]>([])
const scraperConfigOpen = ref(false)
const scraperConfigTarget = ref<PluginScraperMeta | null>(null)

function openScraperConfig(prov: PluginScraperMeta) {
  scraperConfigTarget.value = prov
  scraperConfigOpen.value = true
}

function ensureDefaultScrapeProviders() {
  if ((form.value.scrapeProviders?.length || 0) > 0 || allScraperProviders.value.length === 0) {
    return
  }
  const ready = allScraperProviders.value.filter((p) => p.configured).map((p) => p.id)
  form.value.scrapeProviders =
    ready.length > 0 ? ready : allScraperProviders.value.map((p) => p.id)
}

async function refreshScraperProviders() {
  try {
    allScraperProviders.value = (await App.listScraperProviders()) || []
    ensureDefaultScrapeProviders()
  } catch {
    allScraperProviders.value = []
  }
}

const orderedCustomScrapers = computed(() => {
  const selectedIds = form.value.scrapeProviders || []
  const byId = new Map(allScraperProviders.value.map((p) => [p.id, p]))
  const enabled: PluginScraperMeta[] = []
  const seen = new Set<string>()
  for (const id of selectedIds) {
    const meta = byId.get(id)
    if (meta && !seen.has(id)) {
      seen.add(id)
      enabled.push(meta)
    }
  }
  const disabled = allScraperProviders.value.filter((p) => !seen.has(p.id))
  return { enabled, disabled }
})

function toggleCustomScraper(id: string, checked: boolean) {
  const cur = [...(form.value.scrapeProviders || [])]
  if (checked) {
    if (!cur.includes(id)) cur.push(id)
  } else {
    const idx = cur.indexOf(id)
    if (idx >= 0) cur.splice(idx, 1)
  }
  form.value.scrapeProviders = cur
}

function moveCustomScraper(id: string, delta: -1 | 1) {
  const cur = [...(form.value.scrapeProviders || [])]
  const idx = cur.indexOf(id)
  const nextIdx = idx + delta
  if (idx < 0 || nextIdx < 0 || nextIdx >= cur.length) return
  const [picked] = cur.splice(idx, 1)
  cur.splice(nextIdx, 0, picked)
  form.value.scrapeProviders = cur
}

// 读取全局 TMDB 语言作为播放源的默认刮削语言。
async function refreshGlobalTMDBLanguage() {
  const cfg = await App.getSettings().catch(() => undefined)
  globalTMDBLanguage.value = (cfg?.tmdbLanguage || 'zh-CN').trim() || 'zh-CN'
}

function switchTypeGroup(group: SourceTypeGroup) {
  activeTypeGroup.value = group
  const curMeta = getTypeMeta(form.value.type)
  if (curMeta.group !== group) {
    const first = allTypeCards.value.find((t) => t.group === group && !t.disabled)
    if (first) selectSourceType(first.value)
  }
}

function selectSourceType(type: string) {
  if (form.value.type === 'plex' && type !== 'plex') {
    resetPlexAuthorization()
    form.value.plexAvatarUrl = ''
  }
  // 用单独的入口表达原生偏好，复用现有连接表单和协议适配器。
  discoveryRevision++
  discovering.value = false
  nearby.value = []
  const extra = { ...form.value.extra }
  for (const key of ['aniKinoNative', 'aniKinoVersion', 'aniKinoFeatures', 'aniKinoServerId']) delete extra[key]
  if (type === 'anikino') extra.aniKinoNative = 'true'
  form.value.extra = extra
  form.value.type = type === 'anikino' ? 'emby' : type
  if (type === 'openlist') {
    form.value.username = ''
  }
  // 新建 WebDAV / OpenList 源时默认启用温和流控（2 线程 + 500ms），降低网盘风控风险
  if (!isEditing.value && (type === 'webdav' || type === 'openlist') && !form.value.scrapeThreads && !form.value.scrapeDelayMs) {
    form.value.scrapeThreads = 2
    form.value.scrapeDelayMs = 500
  }
}

onKeyStroke('Escape', () => {
  if (showRemoteBrowser.value) {
    showRemoteBrowser.value = false
    return
  }
  if (props.show) emit('update:show', false)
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
  const [removed] = form.value.localPaths.splice(idx, 1)
  if (removed && form.value.localPathTypes && removed in form.value.localPathTypes) {
    delete form.value.localPathTypes[removed]
  }
}

const dirTypeOptions: Array<{ value: '' | 'movie' | 'series'; label: string }> = [
  { value: '', label: '自动' },
  { value: 'movie', label: '电影' },
  { value: 'series', label: '剧集' },
]

function getDirMediaType(dir: string): '' | 'movie' | 'series' {
  const raw = form.value.localPathTypes?.[dir]
  return raw === 'movie' || raw === 'series' ? raw : ''
}

function setDirMediaType(dir: string, mt: '' | 'movie' | 'series') {
  const next = { ...(form.value.localPathTypes || {}) }
  if (mt) {
    next[dir] = mt
  } else {
    delete next[dir]
  }
  form.value.localPathTypes = next
}

function openRemoteDirBrowser() {
  if (!form.value.url.trim()) {
    message.warning('请先填写服务器地址')
    return
  }
  showRemoteBrowser.value = true
}

function handleAddRemotePath(clean: string) {
  if (!form.value.localPaths.includes(clean)) {
    form.value.localPaths.push(clean)
  }
}

const { resume: startPlexPinTimer, pause: pausePlexPinTimer } = useIntervalFn(
  async () => {
    const info = plexPinInfo.value
    if (!info || plexPollInFlight) return
    if (++plexPinAttempts > 45) {
      resetPlexAuthorization()
      message.warning('Plex 网页授权或服务器查询超时，请重试')
      return
    }
    const request = plexRequest
    plexPollInFlight = true
    try {
      const result = await App.plexPollPIN(info.id, info.code)
      if (!result || request !== plexRequest) return
      pausePlexPinTimer()
      plexPinInfo.value = null
      plexPinPolling.value = false
      plexPinCode.value = ''
      plexServers.value = result.servers
      if (result.servers.length === 0) {
        message.warning('当前账号没有可连接的 Plex 服务器')
        return
      }
      const serverId = defaultPlexServer(result.servers, form.value.url)
      if (serverId) await handleSelectPlexServer(serverId)
    } catch {
      // 单次请求失败时等待下个轮询，窗口关闭或换源后旧请求结果直接丢弃。
    } finally {
      if (request === plexRequest) plexPollInFlight = false
    }
  },
  2500,
  { immediate: false },
)

// 关闭弹窗或更换类型后使尚未返回的授权、连通性检查失效。
function resetPlexAuthorization() {
  plexRequest++
  pausePlexPinTimer()
  plexPinInfo.value = null
  plexPinAttempts = 0
  plexPinPolling.value = false
  plexPinCode.value = ''
  plexServers.value = []
  plexPollInFlight = false
  selectingPlexServer.value = false
}

// 只在媒体库访问验证成功后，写入服务器凭据和对应账号的头像。
async function handleSelectPlexServer(id: string) {
  const server = plexServers.value.find(item => item.id === id)
  if (!server || selectingPlexServer.value) return
  const request = plexRequest
  selectingPlexServer.value = true
  try {
    const connected = await App.plexConnectServer({ ...form.value }, server)
    if (request !== plexRequest) return
    form.value.url = connected.url
    form.value.token = connected.token || ''
    form.value.userId = connected.userId || ''
    form.value.plexAvatarUrl = connected.plexAvatarUrl || ''
    if (!form.value.name.trim()) form.value.name = connected.name
    plexServers.value = []
    message.success('已验证 Plex 服务器，请确认并保存')
  } catch (err) {
    if (request === plexRequest) {
      message.error(err instanceof Error ? err.message : '无法连接所选 Plex 服务器')
    }
  } finally {
    if (request === plexRequest) selectingPlexServer.value = false
  }
}

// 手动更换令牌时移除之前网页授权账号的头像。
function updatePlexToken(token: string) {
  if (token.trim() !== form.value.token?.trim()) form.value.plexAvatarUrl = ''
  form.value.token = token
}

// 立即监听可能需要停止 Plex 轮询，先初始化定时器再注册。
watch(
  () => [props.show, props.editingSource, props.prefill] as const,
  ([vis]) => {
    if (!vis) {
      discoveryRevision++
      discovering.value = false
      nearby.value = []
      resetPlexAuthorization()
      showRemoteBrowser.value = false
      return
    }
    const src = props.editingSource
    if (src) {
      form.value = {
        ...src,
        localPaths: [...(src.localPaths || [])],
        localPathTypes: { ...(src.localPathTypes || {}) },
        scrapeEnabled: src.scrapeEnabled ?? true,
        scrapeProviders: [...(src.scrapeProviders || [])],
        scrapeLanguage: src.scrapeLanguage ?? '',
        scrapeThreads: src.scrapeThreads ?? 0,
        scrapeDelayMs: src.scrapeDelayMs ?? 0,
        scrapeSkipExisting: src.scrapeSkipExisting ?? true,
        scrapeWriteNfo: Boolean(src.scrapeWriteNfo),
        scrapeDownloadImages: Boolean(src.scrapeDownloadImages),
        scrapeMaxBackdrops: src.scrapeMaxBackdrops ?? 0,
        extra: { ...(src.extra || {}) },
      }
      // 深度链接命中同 ID 已存在播放源时，按显式传入的参数预填更新，保留原有 ID 与类型。
      if (props.prefill) {
        if (props.prefill.name) form.value.name = props.prefill.name
        if (props.prefill.url) form.value.url = props.prefill.url
        if (props.prefill.username) form.value.username = props.prefill.username
        if (props.prefill.password) form.value.password = props.prefill.password
        const { type } = form.value
        const { apiKey = '', token = '' } = props.prefill
        if (type === 'plex') {
          if (token || apiKey) form.value.token = token || apiKey
        } else if (['emby', 'jellyfin', 'anirss', 'openlist'].includes(type)) {
          if (apiKey || token) form.value.apiKey = apiKey || token
        } else {
          if (apiKey) form.value.apiKey = apiKey
          if (token) form.value.token = token
        }
      }
      activeTypeGroup.value = getTypeMeta(src.type).group
      authMode.value = form.value.apiKey && !form.value.username ? 'apikey' : 'password'
      showAdvanced.value = Boolean(src.skipTlsVerify || src.extra?.embyDynamicEndpoint === 'true')
    } else {
      form.value = emptyForm()
      if (props.prefill) {
        if (props.prefill.id) form.value.id = props.prefill.id.trim()
        if (props.prefill.type) selectSourceType(props.prefill.type)
        if (props.prefill.name) form.value.name = props.prefill.name
        if (props.prefill.url) form.value.url = props.prefill.url
        if (props.prefill.username) form.value.username = props.prefill.username
        if (props.prefill.password !== undefined) form.value.password = props.prefill.password

        // 内置播放源各自只有一个密钥输入框，插件仍按声明的字段分别预填。
        const { type } = form.value
        const { apiKey = '', token = '' } = props.prefill
        if (type === 'plex') {
          form.value.token = token || apiKey
        } else if (['emby', 'jellyfin', 'anirss', 'openlist'].includes(type)) {
          form.value.apiKey = apiKey || token
        } else {
          form.value.apiKey = apiKey
          form.value.token = token
        }
      }
      // 普通添加始终从媒体服务器开始，深链接按预填类型选择分组。
      activeTypeGroup.value = props.prefill?.type ? getTypeMeta(props.prefill.type).group : 'server'
      authMode.value = form.value.apiKey ? 'apikey' : 'password'
      showAdvanced.value = false
    }
    void refreshGlobalTMDBLanguage()
    void refreshPluginSources().then(() => {
      if (!props.editingSource && props.prefill?.type) {
        activeTypeGroup.value = getTypeMeta(form.value.type).group
      }
    })
    void refreshScraperProviders()
  },
  { immediate: true },
)

async function handleStartPlexPin() {
  resetPlexAuthorization()
  const request = plexRequest
  plexPinPolling.value = true
  try {
    const info = await App.plexRequestPIN()
    if (request !== plexRequest) return
    plexPinInfo.value = { id: info.id, code: info.code }
    plexPinCode.value = info.code
    plexPinAttempts = 0
    message.info(`已在浏览器打开 Plex 授权页（PIN：${info.code}），完成后请选择要连接的服务器`)
    startPlexPinTimer()
  } catch (err: any) {
    if (request !== plexRequest) return
    resetPlexAuthorization()
    message.error(err?.message || '发起 Plex PIN 授权失败')
  }
}

async function handleTestConnection() {
  testing.value = true
  try {
    const tested = await App.testSourceConnection(form.value)
    form.value = { ...form.value, token: tested.token, userId: tested.userId, online: tested.online }
    // 测试成功后保留已验证的服务器 ID，保存时继续用它核对跳转目标。
    if (form.value.type === 'emby' && tested.extra?.embyDynamicServerId) {
      setPluginFieldValue('embyDynamicServerId', tested.extra.embyDynamicServerId)
    }
    if (tested.type === 'emby') form.value.extra = { ...tested.extra }
    if (selectedType.value === 'anikino' && !tested.extra?.aniKinoServerId) {
      message.info('认证成功，服务器未声明原生能力，将使用 Emby 兼容模式')
    } else {
      message.success('连接测试成功，认证有效')
    }
  } catch (err: any) {
    message.error(err?.message || '连接测试失败')
  } finally {
    testing.value = false
  }
}

async function handleSave() {
  const isCreate = !isEditing.value
  saving.value = true
  try {
    const saved = await App.saveSource(form.value)
    emit('update:show', false)
    message.success(`已保存播放源「${saved.name}」`)
    emit('saved', saved, isCreate)
  } catch (err: any) {
    message.error(err?.message || '保存播放源失败')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <Teleport to="body">
    <Transition name="src-modal-fade" :duration="180">
      <div v-if="show" class="src-modal-layer">
        <div class="src-modal-mask" @mousedown="emit('update:show', false)" />
        <div class="src-modal-panel" role="dialog" aria-modal="true">
          <div class="src-modal-head">
            <div>
              <h3>{{ isEditing ? '编辑播放源' : '添加播放源' }}</h3>
              <p>{{ isEditing ? '更新连接信息或本地媒体目录' : '选择播放源类型并填写连接信息' }}</p>
            </div>
            <button type="button" class="src-modal-close" aria-label="关闭" @click="emit('update:show', false)">
              <NIcon :size="16"><CloseOutline /></NIcon>
            </button>
          </div>

          <div class="src-modal-body">
            <!-- 1. 播放源类型：编辑态收起为紧凑类型条，新增态按分组 Tab 展示 2×2 -->
            <div v-if="isEditing" class="editing-type-banner">
              <SourceTypeIcon :type="selectedType" :size="32" :radius="9" />
              <div class="type-meta">
                <span class="type-name">{{ getTypeMeta(selectedType).label }}</span>
                <span class="type-desc">{{ getTypeMeta(selectedType).desc }}</span>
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
              <div v-if="activeTypeGroup === 'plugin' && visibleTypeCards.length === 0" class="plugin-empty-hint">
                暂无已启用的媒体源插件，请前往「设置 → 插件与商店」安装并启用
              </div>
              <div v-else class="type-card-grid">
                <button
                  v-for="t in visibleTypeCards"
                  :key="t.value"
                  type="button"
                  class="type-card"
                  :data-source="t.value"
                  :class="{ active: selectedType === t.value, disabled: t.disabled }"
                  :disabled="t.disabled"
                  @click="selectSourceType(t.value)"
                >
                  <SourceTypeIcon :type="t.value" :size="34" :radius="10" :icon-url="t.iconDataUrl" />
                  <div class="type-meta">
                    <span class="type-name">{{ t.label }}</span>
                    <span class="type-desc">{{ t.desc }}</span>
                  </div>
                  <NIcon v-if="selectedType === t.value" class="type-check" :size="15">
                    <CheckmarkCircleOutline />
                  </NIcon>
                </button>
              </div>
            </div>

            <!-- 2. 名称与基础信息 -->
            <template v-if="!(activeTypeGroup === 'plugin' && visibleTypeCards.length === 0)">
            <div class="field-row" :class="{ 'two-col': form.type !== 'local' && !hasMultiLines }">
              <div class="field-group">
                <label class="field-label">显示名称（可选）</label>
                <NInput
                  v-model:value="form.name"
                  placeholder="留空则自动按地址或目录命名"
                />
              </div>

              <div v-if="form.type !== 'local' && !hasMultiLines" class="field-group">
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
                              : activePluginMeta
                                ? activePluginUrlPlaceholder
                                : 'http://192.168.1.2:8096'
                  "
                >
                  <template #prefix>
                    <NIcon :size="14" style="opacity: 0.55"><GlobeOutline /></NIcon>
                  </template>
                </NInput>
              </div>
            </div>

            <!-- 只展示认证后协商的特性。发现广播提供的名称和地址仅供填写。 -->
            <div v-if="selectedType === 'anikino'" class="native-server-panel">
              <div v-if="form.extra?.aniKinoServerId" class="native-capabilities">
                <strong>AniKino Server v{{ form.extra.aniKinoVersion }}</strong>
                <span>{{ nativeFeatureLabels(form.extra.aniKinoFeatures).join(' · ') }}</span>
              </div>
              <span v-else>连接测试后将显示服务器版本和可用功能</span>
              <NButton v-if="!isEditing && !hasMultiLines" size="small" secondary :loading="discovering" @click="discoverNative">
                <template #icon><NIcon><WifiOutline /></NIcon></template>
                发现局域网服务器
              </NButton>
              <button v-for="server in nearby" :key="server.address" type="button" class="nearby-server" @click="chooseNative(server)">
                <strong>{{ server.name }} · v{{ server.productVersion }}</strong>
                <span>{{ server.address }}</span>
              </button>
            </div>

            <SourceLinesEditor
              v-if="supportsMultiLine(form.type)"
              :source="form"
              @update:lines="(v) => (form.lines = v)"
              @update:active-line-id="(v) => (form.activeLineId = v)"
              @update:url="(v) => (form.url = v)"
              @update:auto-failover="(v) => (form.autoFailover = v)"
            />

            <!-- 3A. 本地目录选择 -->
            <template v-if="form.type === 'local'">
              <div class="field-group">
                <label class="field-label">刮削媒体目录</label>
                <div class="dir-picker-box">
                  <div v-for="(dir, idx) in form.localPaths" :key="dir" class="picked-dir">
                    <span class="picked-dir-path" :title="dir">{{ dir }}</span>
                    <div class="picked-dir-type-seg" title="指定该目录的媒体类型可提升刮削准确率并跳过无效搜索">
                      <button
                        v-for="opt in dirTypeOptions"
                        :key="opt.value || 'auto'"
                        type="button"
                        class="picked-dir-type-btn"
                        :class="{ active: getDirMediaType(dir) === opt.value }"
                        @click="setDirMediaType(dir, opt.value)"
                      >
                        {{ opt.label }}
                      </button>
                    </div>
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
                    <div class="picked-dir-type-seg" title="指定该目录的媒体类型可提升刮削准确率并跳过无效搜索">
                      <button
                        v-for="opt in dirTypeOptions"
                        :key="opt.value || 'auto'"
                        type="button"
                        class="picked-dir-type-btn"
                        :class="{ active: getDirMediaType(dir) === opt.value }"
                        @click="setDirMediaType(dir, opt.value)"
                      >
                        {{ opt.label }}
                      </button>
                    </div>
                    <button type="button" class="picked-dir-del" @click="removeLocalDir(idx)">
                      <NIcon :size="14"><CloseOutline /></NIcon>
                    </button>
                  </div>
                  <div class="remote-dir-actions">
                    <button type="button" class="dir-add-btn" @click="openRemoteDirBrowser">
                      <NIcon :size="16"><FolderOpenOutline /></NIcon>
                      <span>浏览并选择 {{ getTypeMeta(selectedType).label }} 远程目录</span>
                    </button>
                  </div>
                </div>
              </div>
            </template>

            <!-- 3C. Plex Token 认证（支持一键网页 PIN 授权） -->
            <div v-else-if="form.type === 'plex'" class="field-group">
              <div class="auth-head">
                <label class="field-label" style="margin: 0">Plex Token（X-Plex-Token）</label>
                <NButton size="tiny" secondary :loading="plexPinPolling" :disabled="selectingPlexServer" @click="handleStartPlexPin">
                  {{ plexPinCode ? `等待授权 · ${plexPinCode}` : '网页 PIN 授权获取' }}
                </NButton>
              </div>
              <NInput
                :value="form.token"
                type="password"
                show-password-on="click"
                placeholder="手动输入或点击右上角通过网页 PIN 自动获取"
                style="margin-top: 8px"
                @update:value="updatePlexToken"
              />
              <NSelect
                v-if="plexServers.length > 0"
                :value="null"
                :options="plexServers.map(server => ({ value: server.id, label: `${server.name} · ${server.owned ? '自有' : '共享'}` }))"
                :loading="selectingPlexServer"
                :disabled="selectingPlexServer"
                placeholder="选择要连接的 Plex 服务器"
                aria-label="选择 Plex 服务器"
                style="margin-top: 8px"
                @update:value="handleSelectPlexServer"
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

            <!-- 3D-2. 插件媒体源动态参数表单 -->
            <div v-else-if="activePluginMeta" class="plugin-fields-wrap">
              <div v-for="field in activePluginExtraFields" :key="field.key" class="field-group">
                <label class="field-label">
                  {{ field.label }}<span v-if="!field.required" style="opacity: 0.6">（可选）</span>
                </label>
                <NSelect
                  v-if="field.type === 'select'"
                  :value="getPluginFieldValue(field.key) || field.default || ''"
                  :options="(field.options || []).map((o) => ({ label: o, value: o }))"
                  :placeholder="field.placeholder || `请选择${field.label}`"
                  @update:value="(v) => setPluginFieldValue(field.key, String(v ?? ''))"
                />
                <NSwitch
                  v-else-if="field.type === 'switch'"
                  :value="getPluginFieldValue(field.key) === 'true'"
                  size="small"
                  @update:value="(v) => setPluginFieldValue(field.key, v ? 'true' : 'false')"
                />
                <NInput
                  v-else
                  :value="getPluginFieldValue(field.key)"
                  :type="field.type === 'password' ? 'password' : 'text'"
                  show-password-on="click"
                  :placeholder="field.placeholder || field.description || `请输入${field.label}`"
                  @update:value="(v) => setPluginFieldValue(field.key, v)"
                />
              </div>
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

            <!-- 3F. 播放源独立刮削与元数据策略（本地目录 / OpenList / WebDAV / SMB / NFS 共用） -->
            <div v-if="isIndexedSourceType(form.type)" class="scrape-policy-box">
              <div class="scrape-switch-row">
                <div class="scrape-switch-text">
                  <div class="scrape-policy-title">启用在线自动刮削</div>
                  <div class="scrape-switch-sub">
                    扫描此媒体库时自动通过刮削源识别无 .nfo 的电影与剧集；关闭后仅读取已有 .nfo 与文件名
                  </div>
                </div>
                <NSwitch v-model:value="form.scrapeEnabled" size="small" />
              </div>

              <template v-if="form.scrapeEnabled">
                <div class="src-scraper-box">
                  <div class="src-scraper-head">
                    <div>
                      <div class="scrape-switch-title">刮削源与优先级</div>
                      <div class="scrape-switch-sub">
                        选择此媒体库使用的刮削源，按从上到下的顺序优先匹配并自动回退
                      </div>
                    </div>
                  </div>

                  <div class="src-scraper-list">
                    <div
                      v-for="(prov, idx) in orderedCustomScrapers.enabled"
                      :key="prov.id"
                      class="src-scraper-row"
                    >
                      <span class="src-scraper-rank">{{ idx + 1 }}</span>
                      <div class="src-scraper-icon" :class="{ 'has-img': Boolean(prov.iconDataUrl) }">
                        <img v-if="prov.iconDataUrl" :src="prov.iconDataUrl" :alt="prov.name" />
                        <NIcon v-else :size="14"><SparklesOutline /></NIcon>
                      </div>
                      <div class="src-scraper-info">
                        <span class="src-scraper-name">{{ prov.name }}</span>
                        <span class="src-scraper-state" :class="prov.configured ? 'ok' : 'warn'">
                          {{ prov.configured ? '已就绪' : '未配置 Key' }}
                        </span>
                      </div>
                      <div class="src-scraper-ops">
                        <NButton
                          v-if="!prov.builtin && (prov.fields?.length || 0) > 0"
                          size="tiny"
                          quaternary
                          circle
                          title="配置参数（如 Token）"
                          @click="openScraperConfig(prov)"
                        >
                          <template #icon><NIcon><SettingsOutline /></NIcon></template>
                        </NButton>
                        <NButton
                          size="tiny"
                          quaternary
                          circle
                          :disabled="idx === 0"
                          title="提高优先级"
                          @click="moveCustomScraper(prov.id, -1)"
                        >
                          <template #icon><NIcon><ArrowUpOutline /></NIcon></template>
                        </NButton>
                        <NButton
                          size="tiny"
                          quaternary
                          circle
                          :disabled="idx === orderedCustomScrapers.enabled.length - 1"
                          title="降低优先级"
                          @click="moveCustomScraper(prov.id, 1)"
                        >
                          <template #icon><NIcon><ArrowDownOutline /></NIcon></template>
                        </NButton>
                        <NSwitch
                          :value="true"
                          size="small"
                          @update:value="(v) => toggleCustomScraper(prov.id, v)"
                        />
                      </div>
                    </div>

                    <div
                      v-for="prov in orderedCustomScrapers.disabled"
                      :key="prov.id"
                      class="src-scraper-row is-off"
                    >
                      <span class="src-scraper-rank off">-</span>
                      <div class="src-scraper-icon" :class="{ 'has-img': Boolean(prov.iconDataUrl) }">
                        <img v-if="prov.iconDataUrl" :src="prov.iconDataUrl" :alt="prov.name" />
                        <NIcon v-else :size="14"><SparklesOutline /></NIcon>
                      </div>
                      <div class="src-scraper-info">
                        <span class="src-scraper-name">{{ prov.name }}</span>
                        <span class="src-scraper-state" :class="prov.configured ? 'ok' : 'warn'">
                          {{ prov.configured ? '未启用' : '未配置 Key' }}
                        </span>
                      </div>
                      <div class="src-scraper-ops">
                        <NButton
                          v-if="!prov.builtin && (prov.fields?.length || 0) > 0"
                          size="tiny"
                          quaternary
                          circle
                          title="配置参数（如 Token）"
                          @click="openScraperConfig(prov)"
                        >
                          <template #icon><NIcon><SettingsOutline /></NIcon></template>
                        </NButton>
                        <NSwitch
                          :value="false"
                          size="small"
                          @update:value="(v) => toggleCustomScraper(prov.id, v)"
                        />
                      </div>
                    </div>

                    <div v-if="orderedCustomScrapers.enabled.length === 0" class="src-scraper-warn">
                      请至少开启一个刮削源，否则该媒体库将跳过在线刮削
                    </div>
                  </div>
                </div>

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

            <!-- 4. 统一高级网络选项 -->
            </template>
            <div v-if="!(activeTypeGroup === 'plugin' && visibleTypeCards.length === 0) && supportsHTTPAdvancedOptions(form.type)" class="advanced-box">
              <button
                type="button"
                class="advanced-toggle"
                :class="{ open: showAdvanced }"
                @click="showAdvanced = !showAdvanced"
              >
                <span>高级网络选项</span>
                <NIcon :size="14" class="adv-arrow"><ChevronDownOutline /></NIcon>
              </button>

              <div v-if="showAdvanced" class="advanced-body">
                <div class="tls-row">
                  <div>
                    <div class="tls-title">允许自签名 HTTPS 证书</div>
                    <div class="tls-desc">内网自签或未受信任证书时开启</div>
                  </div>
                  <NSwitch v-model:value="form.skipTlsVerify" />
                </div>
                <div v-if="form.type === 'emby'" class="tls-row">
                  <div>
                    <div class="tls-title">动态地址跳转</div>
                    <div class="tls-desc">保留入口域名。目标失效后重新解析，确认是同一台 Emby 服务器再连接。</div>
                  </div>
                  <NSwitch
                    :value="form.extra?.embyDynamicEndpoint === 'true'"
                    @update:value="value => setPluginFieldValue('embyDynamicEndpoint', String(value))"
                  />
                </div>
                <div v-if="form.type === 'emby' && form.extra?.embyDynamicEndpoint === 'true'" class="tls-row">
                  <div>
                    <div class="tls-title">允许跳转到 HTTP</div>
                    <div class="tls-desc">登录凭据和播放流量会明文传输，仅在信任目标网络时开启。</div>
                  </div>
                  <NSwitch
                    :value="form.extra?.embyDynamicAllowHTTP === 'true'"
                    @update:value="value => setPluginFieldValue('embyDynamicAllowHTTP', String(value))"
                  />
                </div>
              </div>
            </div>
          </div>

          <div class="src-modal-foot">
            <NButton secondary round :loading="testing" :disabled="plexBusy" @click="handleTestConnection">
              <template #icon>
                <NIcon><WifiOutline /></NIcon>
              </template>
              测试连接
            </NButton>
            <div class="foot-right">
              <NButton quaternary round @click="emit('update:show', false)">取消</NButton>
              <NButton type="primary" round :loading="saving" :disabled="plexBusy" @click="handleSave">
                {{ isEditing ? '保存修改' : '添加播放源' }}
              </NButton>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>

  <RemoteDirBrowserModal
    v-model:show="showRemoteBrowser"
    :source="form"
    :type-label="getTypeMeta(selectedType).label"
    :selected-paths="form.localPaths"
    @add-path="handleAddRemotePath"
  />

  <!-- 刮削插件参数配置弹窗（如 Bangumi Token / 自定义 API 地址） -->
  <PluginConfigModal
    v-model:show="scraperConfigOpen"
    :plugin-id="scraperConfigTarget?.id || ''"
    :plugin-name="scraperConfigTarget?.name || ''"
    :icon-data-url="scraperConfigTarget?.iconDataUrl"
    :fields="scraperConfigTarget?.fields || []"
  />
</template>

<style scoped>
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

.picked-dir-type-seg {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  padding: 2px;
  border-radius: 7px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  gap: 2px;
}

.picked-dir-type-btn {
  border: none;
  background: transparent;
  color: var(--ink-muted);
  font-size: 11px;
  line-height: 1;
  padding: 4px 7px;
  border-radius: 5px;
  cursor: pointer;
  transition: background 0.14s ease, color 0.14s ease;
}

.picked-dir-type-btn:hover {
  color: var(--ink-primary);
}

.picked-dir-type-btn.active {
  background: var(--accent-soft);
  color: var(--accent-color);
  font-weight: 600;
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

.remote-dir-actions {
  display: flex;
  gap: 8px;
}

.src-modal-layer {
  position: fixed;
  inset: 0;
  z-index: 2000;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.src-modal-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .src-modal-mask {
  background: rgba(6, 10, 18, 0.56);
}

.src-modal-panel {
  position: relative;
  z-index: 1;
  width: min(540px, 94vw);
  max-height: 88vh;
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  background: var(--bg-modal-surface, color-mix(in srgb, var(--bg-surface-strong) 92%, transparent));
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

/* 原生入口单独一行，下面沿用两列兼容源。 */
.type-card[data-source="anikino"] { grid-column: 1 / -1; }
.native-server-panel {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 12px;
  border-radius: 12px;
  background: var(--accent-soft);
  color: var(--ink-muted);
  font-size: 12px;
}
.native-capabilities, .nearby-server { display: grid; gap: 5px; overflow-wrap: anywhere; }
.native-server-panel strong { color: var(--ink-primary); }
.nearby-server {
  width: 100%;
  border-radius: 9px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: inherit;
  text-align: left;
  cursor: pointer;
  padding: 10px 12px;
}
.nearby-server:hover { border-color: var(--accent-border); }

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
.plugin-empty-hint {
  border-radius: 12px;
  border: 1px dashed var(--border-strong);
  background: var(--bg-surface);
  padding: 20px 16px;
  text-align: center;
  font-size: 12.5px;
  color: var(--ink-muted);
}

.plugin-fields-wrap {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.src-scraper-box {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.src-scraper-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.src-scraper-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.src-scraper-row {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 7px 9px;
  border-radius: 9px;
  background: var(--bg-surface-strong);
  border: 1px solid var(--border-subtle);
}

.src-scraper-row.is-off {
  opacity: 0.62;
  background: transparent;
}

.src-scraper-rank {
  width: 18px;
  height: 18px;
  border-radius: 5px;
  background: color-mix(in srgb, var(--accent) 16%, transparent);
  color: var(--accent);
  font-size: 11px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.src-scraper-rank.off {
  background: var(--bg-surface-strong);
  color: var(--ink-muted);
}

.src-scraper-icon {
  width: 24px;
  height: 24px;
  border-radius: 7px;
  background: color-mix(in srgb, var(--accent) 14%, transparent);
  color: var(--accent);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  flex-shrink: 0;
}

.src-scraper-icon.has-img {
  background: transparent;
}

.src-scraper-icon img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.src-scraper-info {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 7px;
}

.src-scraper-name {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.src-scraper-state {
  font-size: 10.5px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: 999px;
  flex-shrink: 0;
}

.src-scraper-state.ok {
  background: rgba(34, 197, 94, 0.14);
  color: #22c55e;
}

.src-scraper-state.warn {
  background: rgba(245, 158, 11, 0.14);
  color: #f59e0b;
}

.src-scraper-ops {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.src-scraper-warn {
  font-size: 11.5px;
  color: #f59e0b;
  padding: 2px 4px;
}

.src-modal-fade-enter-active .src-modal-mask,
.src-modal-fade-leave-active .src-modal-mask {
  transition: opacity 0.18s ease;
}

.src-modal-fade-enter-active .src-modal-panel,
.src-modal-fade-leave-active .src-modal-panel {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.src-modal-fade-enter-from .src-modal-mask,
.src-modal-fade-leave-to .src-modal-mask {
  opacity: 0;
}

.src-modal-fade-enter-from .src-modal-panel,
.src-modal-fade-leave-to .src-modal-panel {
  opacity: 0;
  transform: scale(0.96) translateY(6px);
}
</style>
