<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NButton, NIcon, NInput, NSelect, NSwitch, useMessage } from 'naive-ui'
import { confirmAction } from '../../composables/useConfirmDialog'
import {
  CheckmarkCircleOutline,
  CloseOutline,
  CloudDownloadOutline,
  CloudUploadOutline,
  LockClosedOutline,
  LockOpenOutline,
  RefreshOutline,
  TimeOutline,
} from '@vicons/ionicons5'
import {
  App as Backend,
  type ICloudDriveStatus,
  type WebDAVRemoteInfo,
  type WebDAVSnapshotItem,
  type WebDAVSyncConfig,
} from '../../mygo'

const props = defineProps<{
  show: boolean
}>()

const emit = defineEmits<{
  'update:show': [val: boolean]
  synced: []
}>()

const message = useMessage()

const loading = ref(false)
const saving = ref(false)
const testing = ref(false)
const pushing = ref(false)
const pulling = ref(false)
const loadingSnapshots = ref(false)
const restoringName = ref('')
const showSnapshots = ref(false)
const dirty = ref(false)

const form = ref<WebDAVSyncConfig>({
  provider: 'webdav',
  url: '',
  username: '',
  password: '',
  remoteDir: '/AniKino',
  icloudSubDir: 'AniKino',
  skipTlsVerify: false,
  encryptionPassword: '',
  autoSyncEnabled: false,
  pullIntervalMinutes: 5,
  allowBackgroundSync: true,
  maxSnapshots: 5,
  lastSyncAt: 0,
  lastSyncAction: '',
  lastSyncSummary: '',
  lastSyncError: '',
  lastRemoteUpdatedAt: 0,
  lastSnapshotAt: 0,
})

const pullIntervals = [
  { label: '仅在打开或返回应用时', value: 0 },
  { label: '每 1 分钟', value: 1 },
  { label: '每 5 分钟', value: 5 },
  { label: '每 15 分钟', value: 15 },
  { label: '每 30 分钟', value: 30 },
]

const icloudStatus = ref<ICloudDriveStatus | null>(null)
const remoteInfo = ref<WebDAVRemoteInfo | null>(null)
const snapshots = ref<WebDAVSnapshotItem[]>([])

const busy = computed(
  () => saving.value || testing.value || pushing.value || pulling.value || !!restoringName.value,
)

const isICloud = computed(() => form.value.provider === 'icloud')
const isConfigured = computed(() =>
  isICloud.value ? !!icloudStatus.value?.available : form.value.url.trim().length > 0,
)

function formatTime(ms: number): string {
  if (!ms || ms <= 0) return '从未'
  const d = new Date(ms)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

function actionLabel(act: string): string {
  if (act === 'push') return '上传'
  if (act === 'pull') return '拉取'
  if (act === 'restore') return '快照恢复'
  if (act === 'auto-push') return '自动上传'
  if (act === 'auto-pull') return '自动拉取'
  return '同步'
}

async function loadConfig() {
  loading.value = true
  try {
    const [cfg, icStatus] = await Promise.all([
      Backend.getWebDAVSyncConfig(),
      Backend.getICloudDriveStatus().catch(() => null),
    ])
    icloudStatus.value = icStatus
    if (cfg) {
      form.value = {
        ...form.value,
        ...cfg,
        provider: cfg.provider === 'icloud' ? 'icloud' : 'webdav',
        remoteDir: cfg.remoteDir || '/AniKino',
        icloudSubDir: cfg.icloudSubDir || 'AniKino',
        maxSnapshots: cfg.maxSnapshots > 0 ? cfg.maxSnapshots : 5,
      }
      dirty.value = false
    }
  } catch (err: any) {
    message.error(err?.message || '读取云同步配置失败')
  } finally {
    loading.value = false
  }
}

function selectProvider(p: 'webdav' | 'icloud') {
  if (busy.value || form.value.provider === p) return
  form.value.provider = p
  remoteInfo.value = null
  showSnapshots.value = false
  snapshots.value = []
}

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      remoteInfo.value = null
      showSnapshots.value = false
      snapshots.value = []
      void loadConfig()
    }
  },
)

watch(
  () => [
    form.value.provider,
    form.value.url,
    form.value.username,
    form.value.password,
    form.value.remoteDir,
    form.value.icloudSubDir,
    form.value.skipTlsVerify,
    form.value.encryptionPassword,
    form.value.autoSyncEnabled,
    form.value.pullIntervalMinutes,
    form.value.allowBackgroundSync,
  ],
  () => {
    if (!loading.value) {
      dirty.value = true
    }
  },
)

async function handleClose() {
  if (busy.value) return
  // 保存失败时留在弹窗，保留用户修改。
  if (dirty.value && !await persistConfigSilent()) return
  emit('update:show', false)
}

async function persistConfigSilent(): Promise<boolean> {
  try {
    await Backend.saveWebDAVSyncConfig({ ...form.value })
    dirty.value = false
    return true
  } catch (err: any) {
    message.error(err?.message || '保存 WebDAV 配置失败')
    return false
  }
}

async function handleSave() {
  if (busy.value) return
  saving.value = true
  try {
    await Backend.saveWebDAVSyncConfig({ ...form.value })
    dirty.value = false
    message.success('云同步配置已保存')
    emit('update:show', false)
  } catch (err: any) {
    message.error(err?.message || '保存配置失败')
  } finally {
    saving.value = false
  }
}

async function handleTest() {
  if (busy.value) return
  if (!isConfigured.value) {
    message.warning(isICloud.value ? (icloudStatus.value?.reason || '未检测到可用的 iCloud Drive') : '请先填写 WebDAV 服务地址')
    return
  }
  testing.value = true
  try {
    await persistConfigSilent()
    const info = await Backend.testWebDAVSync({ ...form.value })
    remoteInfo.value = info
    if (info.warningMessage) {
      message.warning(`连接成功（${info.latencyMs}ms），但存在提示：${info.warningMessage}`)
    } else if (info.hasRemoteFile) {
      message.success(`连接与读写正常（${info.latencyMs}ms），已发现远端同步数据`)
    } else {
      message.success(`连接与读写权限正常（${info.latencyMs}ms），远端暂无同步文件`)
    }
  } catch (err: any) {
    remoteInfo.value = null
    message.error(err?.message || 'WebDAV 连接测试失败')
  } finally {
    testing.value = false
  }
}

// 普通上传先合并，只有单独确认的覆盖操作可以跳过云端内容。
async function handlePush(force = false) {
  if (busy.value) return
  if (!isConfigured.value) {
    message.warning(isICloud.value ? (icloudStatus.value?.reason || '未检测到可用的 iCloud Drive') : '请先填写 WebDAV 服务地址')
    return
  }
  pushing.value = true
  try {
    if (force && !(await confirmAction({
      title: '用本机数据覆盖云端？',
      content: '将先归档云端文件，再用本机数据替换它。其他设备尚未合并的改动可能丢失。若旧文件已加密，恢复快照时仍需原密码。',
      confirmText: '确认覆盖',
      tone: 'danger',
    }))) return
    const ok = await persistConfigSilent()
    if (!ok) return
    const res = force ? await Backend.forcePushWebDAVSync() : await Backend.pushWebDAVSync()
    if (res.warnings && res.warnings.length > 0) {
      message.warning(`${res.summary}（${res.warnings.join('；')}）`, { duration: 7000 })
    } else {
      message.success(res.summary)
    }
    await loadConfig()
    if (showSnapshots.value) {
      void loadSnapshots()
    }
  } catch (err: any) {
    message.error(err?.message || '上传同步失败')
  } finally {
    pushing.value = false
  }
}

async function handlePull() {
  if (busy.value) return
  if (!isConfigured.value) {
    message.warning(isICloud.value ? (icloudStatus.value?.reason || '未检测到可用的 iCloud Drive') : '请先填写 WebDAV 服务地址')
    return
  }
  const ok = await confirmAction({
    title: '确认从云端拉取同步？',
    content:
      '拉取会将云端非本地播放源、通用设置与收藏合并到本机，观看历史与已看标记保留较新的记录。本地目录源、播放器快捷键、硬件和窗口设置会保留本机配置。',
    tone: 'warning',
    confirmText: '开始拉取',
  })
  if (!ok) return
  pulling.value = true
  try {
    const saved = await persistConfigSilent()
    if (!saved) return
    const res = await Backend.pullWebDAVSync()
    if (res.warnings && res.warnings.length > 0) {
      message.warning(`${res.summary}（${res.warnings.join('；')}）`, { duration: 7000 })
    } else {
      message.success(res.summary)
    }
    await loadConfig()
    emit('synced')
  } catch (err: any) {
    message.error(err?.message || '拉取同步失败')
  } finally {
    pulling.value = false
  }
}

function openSnapshotsModal() {
  if (!isConfigured.value) {
    message.warning(isICloud.value ? (icloudStatus.value?.reason || '未检测到可用的 iCloud Drive') : '请先填写 WebDAV 服务地址')
    return
  }
  showSnapshots.value = true
  void loadSnapshots()
}

function closeSnapshotsModal() {
  if (restoringName.value) return
  showSnapshots.value = false
}

async function loadSnapshots() {
  if (!isConfigured.value) {
    message.warning(isICloud.value ? (icloudStatus.value?.reason || '未检测到可用的 iCloud Drive') : '请先填写 WebDAV 服务地址')
    return
  }
  loadingSnapshots.value = true
  try {
    const ok = await persistConfigSilent()
    if (!ok) return
    snapshots.value = (await Backend.listWebDAVSnapshots()) || []
  } catch (err: any) {
    message.error(err?.message || '获取远端快照列表失败')
  } finally {
    loadingSnapshots.value = false
  }
}

async function handleRestoreSnapshot(item: WebDAVSnapshotItem) {
  if (busy.value) return
  const ok = await confirmAction({
    title: '恢复历史快照',
    content: `确定从快照「${item.name}」恢复数据到本机吗？本地目录源、播放器快捷键、硬件和窗口设置会保留本机配置。开启自动同步后，恢复的播放源也会同步到其他设备。`,
    tone: 'warning',
    confirmText: '确认恢复',
  })
  if (!ok) return
  restoringName.value = item.name
  try {
    const saved = await persistConfigSilent()
    if (!saved) return
    const res = await Backend.restoreWebDAVSnapshot(item.name)
    message.success(res.summary)
    showSnapshots.value = false
    await loadConfig()
    emit('synced')
  } catch (err: any) {
    message.error(err?.message || '恢复快照失败')
  } finally {
    restoringName.value = ''
  }
}
</script>

<template>
  <Teleport to="body">
    <Transition name="wd-modal-fade" :duration="180">
      <div v-if="show" class="wd-layer">
        <div class="wd-backdrop" @click="handleClose" />
        <div class="wd-modal" role="dialog" aria-modal="true" aria-labelledby="wd-sync-title">
          <div class="wd-header">
            <div>
              <h3 id="wd-sync-title" class="wd-title">云同步</h3>
              <p class="wd-sub">
                同步非本地播放源、通用设置、收藏、观看历史与已看标记。本地目录源、播放器快捷键、硬件和窗口设置仅保存在本机。
              </p>
            </div>
            <button type="button" class="wd-close-btn" :disabled="busy" @click="handleClose">
              <NIcon :size="16"><CloseOutline /></NIcon>
            </button>
          </div>

          <div class="wd-body">
            <div class="wd-provider-tabs">
              <button
                type="button"
                class="wd-provider-tab"
                :class="{ active: !isICloud }"
                :disabled="busy"
                @click="selectProvider('webdav')"
              >
                WebDAV
              </button>
              <button
                type="button"
                class="wd-provider-tab"
                :class="{ active: isICloud }"
                :disabled="busy"
                @click="selectProvider('icloud')"
              >
                iCloud Drive
              </button>
            </div>

            <div v-if="!isICloud" class="wd-grid">
              <div class="wd-field wd-span-2">
                <label class="wd-label">WebDAV 地址</label>
                <NInput
                  v-model:value="form.url"
                  size="small"
                  placeholder="例如 https://dav.jianguoyun.com/dav 或自建 NAS 地址"
                  :disabled="loading"
                />
              </div>

              <div class="wd-field">
                <label class="wd-label">用户名</label>
                <NInput
                  v-model:value="form.username"
                  size="small"
                  placeholder="WebDAV 账号（可选）"
                  :disabled="loading"
                />
              </div>

              <div class="wd-field">
                <label class="wd-label">密码 / 应用专用密码</label>
                <NInput
                  v-model:value="form.password"
                  size="small"
                  type="password"
                  show-password-on="click"
                  placeholder="WebDAV 密码（本地加密保存）"
                  :disabled="loading"
                />
              </div>

              <div class="wd-field">
                <label class="wd-label">远端同步目录</label>
                <NInput
                  v-model:value="form.remoteDir"
                  size="small"
                  placeholder="/AniKino"
                  :disabled="loading"
                />
              </div>

              <div class="wd-field">
                <label class="wd-label">
                  同步加密密码（可选）
                  <span class="wd-label-tip">
                    <NIcon :size="12">
                      <LockClosedOutline v-if="form.encryptionPassword" />
                      <LockOpenOutline v-else />
                    </NIcon>
                    {{ form.encryptionPassword ? 'AES-256-GCM 加密' : '留空则明文' }}
                  </span>
                </label>
                <NInput
                  v-model:value="form.encryptionPassword"
                  size="small"
                  type="password"
                  show-password-on="click"
                  placeholder="留空不加密；多端同步需填写一致密码"
                  :disabled="loading"
                />
              </div>
            </div>

            <template v-else>
              <div class="wd-icloud-banner" :class="{ ok: !!icloudStatus?.available }">
                <div class="wd-icloud-head">
                  <span class="wd-icloud-dot" :class="{ ok: !!icloudStatus?.available }" />
                  <span>{{ icloudStatus?.available ? '已检测到本机 iCloud Drive' : '未检测到可用的 iCloud Drive' }}</span>
                </div>
                <div class="wd-icloud-path">
                  {{
                    icloudStatus?.available
                      ? `同步路径：iCloud Drive / ${form.icloudSubDir || 'AniKino'}（由系统 iCloud 后台自动多端同步，无需登录账号）`
                      : icloudStatus?.reason || '请先在系统设置中开启 iCloud 云盘'
                  }}
                </div>
              </div>

              <div class="wd-grid">
                <div class="wd-field">
                  <label class="wd-label">iCloud 子目录名</label>
                  <NInput
                    v-model:value="form.icloudSubDir"
                    size="small"
                    placeholder="AniKino"
                    :disabled="loading || !icloudStatus?.available"
                  />
                </div>

                <div class="wd-field">
                  <label class="wd-label">
                    同步加密密码（可选）
                    <span class="wd-label-tip">
                      <NIcon :size="12">
                        <LockClosedOutline v-if="form.encryptionPassword" />
                        <LockOpenOutline v-else />
                      </NIcon>
                      {{ form.encryptionPassword ? 'AES-256-GCM 加密' : '留空则明文' }}
                    </span>
                  </label>
                  <NInput
                    v-model:value="form.encryptionPassword"
                    size="small"
                    type="password"
                    show-password-on="click"
                    placeholder="留空不加密；多端同步需填写一致密码"
                    :disabled="loading || !icloudStatus?.available"
                  />
                </div>
              </div>
            </template>

            <div class="wd-switch-row">
              <div>
                <div class="wd-switch-title">启用自动同步</div>
                <div class="wd-switch-sub">启动时检查云端更新。本机有待同步的改动时，在最后一次改动 60 秒后上传。</div>
              </div>
              <NSwitch
                v-model:value="form.autoSyncEnabled"
                size="small"
                :disabled="loading || !isConfigured"
              />
            </div>

            <template v-if="form.autoSyncEnabled">
              <div class="wd-switch-row">
                <div>
                  <div class="wd-switch-title">自动拉取频率</div>
                  <div class="wd-switch-sub">播放、扫描或刮削结束后补做已到期的检查。</div>
                </div>
                <NSelect
                  v-model:value="form.pullIntervalMinutes"
                  :options="pullIntervals"
                  :disabled="loading || !isConfigured"
                  aria-label="自动拉取频率"
                  size="small"
                  style="width: 185px; flex-shrink: 0"
                />
              </div>

              <div class="wd-switch-row">
                <div>
                  <div class="wd-switch-title">允许后台同步</div>
                  <div class="wd-switch-sub">窗口最小化或切到其他应用后，仍按设定频率检查云端更新，并上传待同步的改动。</div>
                </div>
                <NSwitch
                  v-model:value="form.allowBackgroundSync"
                  aria-label="允许后台同步"
                  size="small"
                  :disabled="loading || !isConfigured"
                />
              </div>
            </template>

            <div v-if="!isICloud" class="wd-switch-row">
              <div>
                <div class="wd-switch-title">跳过 TLS 证书校验</div>
                <div class="wd-switch-sub">连接自建 NAS 自签 HTTPS 证书时开启，自动遵循程序全局代理</div>
              </div>
              <NSwitch v-model:value="form.skipTlsVerify" size="small" :disabled="loading" />
            </div>

            <div v-if="remoteInfo" class="wd-status-card ok">
              <div class="wd-status-head">
                <NIcon :size="15"><CheckmarkCircleOutline /></NIcon>
                <span>连接正常（{{ remoteInfo.latencyMs }}ms）</span>
                <span v-if="remoteInfo.hasRemoteFile" class="wd-pill">
                  {{ remoteInfo.encrypted ? '已加密' : '明文' }} · {{ formatBytes(remoteInfo.remoteSize) }}
                </span>
                <span v-else class="wd-pill">远端尚无同步文件</span>
              </div>
              <div v-if="remoteInfo.hasRemoteFile" class="wd-status-meta">
                <span>来源：{{ remoteInfo.deviceName || '未知设备' }}</span>
                <span>更新：{{ formatTime(remoteInfo.updatedAt) }}</span>
                <span>
                  内容：{{ remoteInfo.stats.sources }} 源 / {{ remoteInfo.stats.watchHistory }} 历史 /
                  {{ remoteInfo.stats.favorites }} 收藏 / {{ remoteInfo.stats.playedItems }} 已看
                </span>
              </div>
            </div>

            <div v-else-if="form.lastSyncError || form.lastSyncAt > 0" class="wd-status-card" :class="{ warn: !!form.lastSyncError }">
              <div v-if="form.lastSyncAt > 0" class="wd-status-head">
                <NIcon :size="14"><TimeOutline /></NIcon>
                <span>上次{{ actionLabel(form.lastSyncAction) }}：{{ formatTime(form.lastSyncAt) }}</span>
              </div>
              <div v-if="form.lastSyncSummary" class="wd-status-meta">
                <span>{{ form.lastSyncSummary }}</span>
              </div>
              <div v-if="form.lastSyncError" class="wd-status-error">
                最近一次自动同步失败：{{ form.lastSyncError }}
              </div>
            </div>

            <div class="wd-sync-actions">
              <NButton
                size="small"
                secondary
                block
                :loading="pulling"
                :disabled="busy && !pulling"
                @click="handlePull"
              >
                <template #icon><NIcon><CloudDownloadOutline /></NIcon></template>
                从云端拉取
              </NButton>
              <NButton
                size="small"
                type="primary"
                block
                :loading="pushing"
                :disabled="busy && !pushing"
                @click="handlePush()"
              >
                <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
                合并并上传
              </NButton>
            </div>

            <div class="wd-force-upload">
              <NButton text size="tiny" type="error" :disabled="busy" @click="handlePush(true)">
                用本机数据覆盖云端…
              </NButton>
            </div>

            <div class="wd-snapshots">
              <div class="wd-snapshots-head">
                <div class="wd-snapshots-title">
                  <span>远端历史快照</span>
                  <span class="wd-snapshots-hint">上传覆盖前自动归档，最多保留 {{ form.maxSnapshots }} 份</span>
                </div>
                <NButton
                  size="tiny"
                  secondary
                  :disabled="!isConfigured || busy"
                  @click="openSnapshotsModal"
                >
                  查看快照
                </NButton>
              </div>
            </div>
          </div>

          <div class="wd-footer">
            <NButton size="small" secondary :loading="testing" :disabled="busy && !testing" @click="handleTest">
              测试连接
            </NButton>
            <NButton size="small" type="primary" :loading="saving" :disabled="busy && !saving" @click="handleSave">
              保存配置
            </NButton>
          </div>
        </div>
      </div>
    </Transition>

    <Transition name="wd-modal-fade" :duration="180">
      <div v-if="show && showSnapshots" class="wd-snap-layer">
        <div class="wd-snap-backdrop" @click="closeSnapshotsModal" />
        <div class="wd-snap-modal" role="dialog" aria-modal="true" aria-labelledby="wd-snap-title">
          <div class="wd-header">
            <div>
              <h3 id="wd-snap-title" class="wd-title">远端历史快照</h3>
              <p class="wd-sub">
                上传覆盖前自动归档到 snapshots 目录，最多保留 {{ form.maxSnapshots }} 份，可随时回滚恢复
              </p>
            </div>
            <button type="button" class="wd-close-btn" :disabled="!!restoringName" @click="closeSnapshotsModal">
              <NIcon :size="16"><CloseOutline /></NIcon>
            </button>
          </div>

          <div class="wd-snap-body">
            <div v-if="loadingSnapshots && snapshots.length === 0" class="wd-snapshots-empty">
              正在读取远端快照列表…
            </div>
            <div v-else-if="snapshots.length === 0" class="wd-snapshots-empty">
              远端 snapshots 目录暂无历史快照
            </div>
            <div v-else class="wd-snap-modal-list">
              <div v-for="snap in snapshots" :key="snap.name" class="wd-snap-item">
                <div class="wd-snap-info">
                  <div class="wd-snap-name">{{ snap.name }}</div>
                  <div class="wd-snap-meta">
                    {{ formatBytes(snap.size) }}
                    <template v-if="snap.modifiedAt > 0"> · {{ formatTime(snap.modifiedAt) }}</template>
                  </div>
                </div>
                <NButton
                  size="small"
                  secondary
                  :loading="restoringName === snap.name"
                  :disabled="busy && restoringName !== snap.name"
                  @click="handleRestoreSnapshot(snap)"
                >
                  恢复
                </NButton>
              </div>
            </div>
          </div>

          <div class="wd-footer">
            <NButton size="small" secondary :loading="loadingSnapshots" :disabled="!!restoringName" @click="loadSnapshots">
              <template #icon><NIcon><RefreshOutline /></NIcon></template>
              刷新列表
            </NButton>
            <NButton size="small" type="primary" :disabled="!!restoringName" @click="closeSnapshotsModal">
              完成
            </NButton>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.wd-layer {
  position: fixed;
  inset: 0;
  z-index: 1200;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.wd-backdrop {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .wd-backdrop {
  background: rgba(6, 10, 18, 0.56);
}

.wd-modal {
  position: relative;
  z-index: 1;
  width: min(600px, 100%);
  max-height: calc(100vh - 48px);
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  box-shadow: 0 24px 64px rgba(15, 23, 42, 0.16);
  overflow: hidden;
}

:root[data-appearance="dark"] .wd-modal {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
}

.wd-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  padding: 20px 22px 14px;
  border-bottom: 1px solid var(--border-subtle);
}

.wd-title {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
}

.wd-sub {
  margin: 4px 0 0;
  font-size: 12px;
  line-height: 1.5;
  color: var(--ink-secondary);
}

.wd-close-btn {
  flex-shrink: 0;
  width: 30px;
  height: 30px;
  border: none;
  border-radius: 999px;
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.18s ease, color 0.18s ease;
}

.wd-close-btn:hover:not(:disabled) {
  background: color-mix(in srgb, var(--ink-primary) 10%, transparent);
  color: var(--ink-primary);
}

.wd-body {
  padding: 16px 22px;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.wd-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.wd-provider-tabs {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
  padding: 4px;
  border-radius: 12px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.wd-provider-tab {
  border: none;
  border-radius: 8px;
  padding: 7px 12px;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-secondary);
  background: transparent;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease;
}

.wd-provider-tab:hover:not(:disabled):not(.active) {
  color: var(--ink-primary);
  background: color-mix(in srgb, var(--ink-primary) 10%, transparent);
}

.wd-provider-tab.active {
  color: #ffffff;
  background: var(--accent);
}

.wd-icloud-banner {
  padding: 11px 13px;
  border-radius: 12px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.wd-icloud-banner.ok {
  border-color: color-mix(in srgb, #22c55e 36%, var(--border-subtle));
}

.wd-icloud-head {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
}

.wd-icloud-dot {
  width: 8px;
  height: 8px;
  border-radius: 999px;
  background: #f59e0b;
  flex-shrink: 0;
}

.wd-icloud-dot.ok {
  background: #22c55e;
}

.wd-icloud-path {
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--ink-secondary);
  word-break: break-all;
}

.wd-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.wd-span-2 {
  grid-column: span 2;
}

.wd-label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-secondary);
}

.wd-label-tip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11px;
  font-weight: 500;
  color: var(--ink-muted);
}

.wd-switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border-radius: 12px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.wd-switch-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
}

.wd-switch-sub {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-secondary);
}

.wd-status-card {
  padding: 11px 13px;
  border-radius: 12px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.wd-status-card.ok {
  border-color: color-mix(in srgb, var(--accent) 36%, var(--border-subtle));
}

.wd-status-card.warn {
  border-color: color-mix(in srgb, #ef4444 45%, var(--border-subtle));
}

.wd-status-error {
  font-size: 11.5px;
  line-height: 1.45;
  color: #ef4444;
}

.wd-status-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
}

.wd-pill {
  padding: 1px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 500;
  background: var(--accent-soft);
  color: var(--accent);
}

.wd-status-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 14px;
  font-size: 11.5px;
  color: var(--ink-secondary);
}

.wd-force-upload {
  display: flex;
  justify-content: flex-end;
  margin-top: 8px;
}

.wd-snapshots {
  border-radius: 12px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  padding: 10px 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.wd-snapshots-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.wd-snapshots-title {
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
}

.wd-snapshots-hint {
  font-size: 11.5px;
  font-weight: 400;
  color: var(--ink-secondary);
}

.wd-snapshots-empty {
  font-size: 12.5px;
  color: var(--ink-muted);
  text-align: center;
  padding: 28px 12px;
}

.wd-snap-layer {
  position: fixed;
  inset: 0;
  z-index: 1250;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.wd-snap-backdrop {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .wd-snap-backdrop {
  background: rgba(6, 10, 18, 0.56);
}

.wd-snap-modal {
  position: relative;
  z-index: 1;
  width: min(480px, 100%);
  max-height: calc(100vh - 80px);
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  box-shadow: 0 24px 60px rgba(15, 23, 42, 0.16);
  overflow: hidden;
}

:root[data-appearance="dark"] .wd-snap-modal {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
}

.wd-snap-body {
  padding: 14px 20px;
  overflow-y: auto;
}

.wd-snap-modal-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.wd-snap-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 7px 10px;
  border-radius: 9px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.wd-snap-info {
  min-width: 0;
}

.wd-snap-name {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.wd-snap-meta {
  font-size: 11px;
  color: var(--ink-muted);
}

.wd-sync-actions {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.wd-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  padding: 14px 22px 18px;
  border-top: 1px solid var(--border-subtle);
}

.wd-modal-fade-enter-active .wd-backdrop,
.wd-modal-fade-leave-active .wd-backdrop,
.wd-modal-fade-enter-active .wd-snap-backdrop,
.wd-modal-fade-leave-active .wd-snap-backdrop {
  transition: opacity 0.18s ease;
}

.wd-modal-fade-enter-active .wd-modal,
.wd-modal-fade-leave-active .wd-modal,
.wd-modal-fade-enter-active .wd-snap-modal,
.wd-modal-fade-leave-active .wd-snap-modal {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.wd-modal-fade-enter-from .wd-backdrop,
.wd-modal-fade-leave-to .wd-backdrop,
.wd-modal-fade-enter-from .wd-snap-backdrop,
.wd-modal-fade-leave-to .wd-snap-backdrop {
  opacity: 0;
}

.wd-modal-fade-enter-from .wd-modal,
.wd-modal-fade-leave-to .wd-modal,
.wd-modal-fade-enter-from .wd-snap-modal,
.wd-modal-fade-leave-to .wd-snap-modal {
  opacity: 0;
  transform: scale(0.96) translateY(6px);
}
</style>
