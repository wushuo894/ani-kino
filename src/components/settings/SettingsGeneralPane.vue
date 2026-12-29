<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { NButton, NCheckbox, NIcon, NSelect, NSpace, NSwitch, useMessage } from 'naive-ui'
import {
  CloudUploadOutline,
  CopyOutline,
  FolderOpenOutline,
  LockClosedOutline,
  LockOpenOutline,
} from '@vicons/ionicons5'
import { useCopy } from '../../composables/useCopy'
import {
  App,
  type AppSettings,
  type FileAssociationStatus,
  type MediaSource,
  type PrivacyStatus,
  type URLSchemeStatus,
} from '../../mygo'

const props = defineProps<{
  settings: AppSettings
  sources: MediaSource[]
  privacyStatus?: PrivacyStatus
}>()

const emit = defineEmits<{
  'open-pin-modal': [mode: 'set' | 'change' | 'remove']
  'open-webdav-modal': []
  'lock-privacy': []
  'request-unlock': []
  'export-backup': []
  'import-backup': []
  'export-diagnostics': []
}>()

const message = useMessage()
const { copyText } = useCopy()

const sourceTypeLabels: Record<string, string> = {
  emby: 'Emby',
  jellyfin: 'Jellyfin',
  plex: 'Plex',
  anirss: 'ANI-RSS',
  local: '本地目录',
}

const defaultHomeSourceOptions = computed(() => [
  { label: '全部播放源（聚合首页）', value: '' },
  ...props.sources.map((s) => ({
    label: `${s.name} · ${sourceTypeLabels[s.type] || s.type}`,
    value: s.id,
  })),
])

const startTabOptions = [
  { label: '首页（推荐）', value: 'home' },
  { label: '媒体库', value: 'library' },
  { label: '观看历史', value: 'history' },
  { label: '我的收藏', value: 'favorites' },
]

const cleaningOrphanDB = ref(false)
const urlSchemeStatus = ref<URLSchemeStatus>({ scheme: 'anikino', registered: false })
const registeringScheme = ref(false)
const fileAssocStatus = ref<FileAssociationStatus | null>(null)
const selectedAssocGroups = ref<string[]>(['video', 'plugin'])
const applyingFileAssoc = ref(false)

const allSelectedAssocMatched = computed(() => {
  const st = fileAssocStatus.value
  if (!st || !st.supported || !st.available) return false
  const selected = new Set(selectedAssocGroups.value)
  const targetGroups = st.groups.filter((g) => selected.has(g.id))
  return targetGroups.length > 0 && targetGroups.every((g) => g.totalCount > 0 && g.matchedCount >= g.totalCount)
})

function toggleAssocGroup(groupId: string, checked: boolean) {
  const next = new Set(selectedAssocGroups.value)
  if (checked) next.add(groupId)
  else next.delete(groupId)
  selectedAssocGroups.value = Array.from(next)
}

async function refreshFileAssocStatus(initSelection = false) {
  try {
    const st = await App.getFileAssociationStatus()
    fileAssocStatus.value = st
    if (initSelection && st.groups?.length) {
      selectedAssocGroups.value = st.groups
        .filter((g) => g.defaultChecked || (g.totalCount > 0 && g.matchedCount >= g.totalCount))
        .map((g) => g.id)
    }
  } catch {
    // 忽略
  }
}

async function handleApplyFileAssoc() {
  const st = fileAssocStatus.value
  if (!st || applyingFileAssoc.value) return
  if (st.supported && selectedAssocGroups.value.length === 0) {
    message.warning('请至少勾选一个需要设为默认的文件格式分组')
    return
  }
  applyingFileAssoc.value = true
  try {
    const res = await App.applyFileAssociations(selectedAssocGroups.value)
    if (st.openSettingsUrl) {
      message.info('已打开 Windows「默认应用」设置，请在列表中选择 AniKino')
      return
    }
    await refreshFileAssocStatus(false)
    if (res.failed > 0 && res.succeeded > 0) {
      message.warning(`已设为默认 ${res.succeeded} 项，${res.failed} 项未生效（${(res.failedExt || []).join('、')}）`)
    } else if (res.succeeded > 0) {
      message.success(`已将 ${res.succeeded} 种文件格式设为默认由 AniKino 打开`)
    } else {
      message.info('未变更任何文件格式关联')
    }
  } catch (err: any) {
    message.error(err?.message || '设置默认打开方式失败')
  } finally {
    applyingFileAssoc.value = false
  }
}

async function handleCleanupOrphanDB() {
  if (cleaningOrphanDB.value) return
  cleaningOrphanDB.value = true
  try {
    const rep = await App.cleanupOrphanDatabase()
    if (!rep || rep.totalRemoved <= 0) {
      message.success(`数据库状态良好，未发现无效记录（耗时 ${rep?.durationMs ?? 0}ms）`)
    } else {
      const parts: string[] = []
      if (rep.watchHistoryRemoved > 0) parts.push(`观看历史 ${rep.watchHistoryRemoved}`)
      if (rep.favoritesRemoved > 0) parts.push(`收藏 ${rep.favoritesRemoved}`)
      if (rep.playedItemsRemoved > 0) parts.push(`已看标记 ${rep.playedItemsRemoved}`)
      if (rep.localItemsRemoved > 0) parts.push(`本地作品 ${rep.localItemsRemoved}`)
      if (rep.localEpisodesRemoved > 0) parts.push(`本地单集 ${rep.localEpisodesRemoved}`)
      const detail = parts.length > 0 ? `（${parts.join('、')}）` : ''
      message.success(`已清理 ${rep.totalRemoved} 条无效记录${detail}，耗时 ${rep.durationMs}ms`)
    }
  } catch (err: any) {
    message.warning(err?.message || '清理无效数据库记录失败')
  } finally {
    cleaningOrphanDB.value = false
  }
}

async function handleRegisterScheme() {
  registeringScheme.value = true
  try {
    await App.registerURLScheme()
    urlSchemeStatus.value = await App.getURLSchemeStatus()
    message.success('已重新注册 anikino:// 协议')
  } catch (err: any) {
    message.error(err?.message || '注册协议失败')
  } finally {
    registeringScheme.value = false
  }
}

async function handleCopySchemeExample() {
  const ok = await copyText('anikino://play?url={url}&title={title}')
  if (ok) message.success('已复制 anikino:// 唤起模板')
  else message.error('复制失败')
}

onMounted(async () => {
  await Promise.all([
    App.getURLSchemeStatus()
      .then((st) => {
        urlSchemeStatus.value = st
      })
      .catch(() => {}),
    refreshFileAssocStatus(true),
  ])
})
</script>

<template>
  <section class="setting-pane">
    <div class="pane-head">
      <h2>常规与隐私</h2>
      <p>配置启动窗口、系统托盘、隐私锁、数据维护与外部唤起</p>
    </div>

    <div class="sub-heading">隐私锁</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">隐私锁密码</div>
          <div class="row-sub">
            <template v-if="privacyStatus?.lockEnabled">
              已开启 4 位数字密码保护，重启应用后自动重新锁定
            </template>
            <template v-else>
              设置 4 位数字密码后，解锁或取消隐藏播放源时均需验证
            </template>
          </div>
        </div>
        <NSpace :size="8">
          <NButton
            v-if="!privacyStatus?.lockEnabled"
            size="small"
            type="primary"
            secondary
            @click="emit('open-pin-modal', 'set')"
          >
            设置密码
          </NButton>
          <template v-else>
            <NButton size="small" secondary @click="emit('open-pin-modal', 'change')">修改密码</NButton>
            <NButton size="small" quaternary type="error" @click="emit('open-pin-modal', 'remove')">移除密码</NButton>
          </template>
        </NSpace>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">隐藏播放源状态</div>
          <div class="row-sub">
            已隐藏 {{ privacyStatus?.hiddenSourceCount || 0 }} 个播放源 ·
            {{ privacyStatus?.unlocked ? '本次会话已解锁' : '已锁定隐藏' }}
            · 快捷键 ⌘⇧P / Ctrl+Shift+P
          </div>
        </div>
        <NSpace :size="8">
          <NButton
            v-if="privacyStatus?.unlocked"
            size="small"
            type="primary"
            secondary
            @click="emit('lock-privacy')"
          >
            <template #icon>
              <NIcon><LockClosedOutline /></NIcon>
            </template>
            立即锁定
          </NButton>
          <NButton
            v-else
            size="small"
            secondary
            :disabled="(privacyStatus?.hiddenSourceCount || 0) === 0"
            @click="emit('request-unlock')"
          >
            <template #icon>
              <NIcon><LockOpenOutline /></NIcon>
            </template>
            解锁查看
          </NButton>
        </NSpace>
      </div>
    </div>

    <div class="sub-heading">启动与窗口</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">默认首页播放源</div>
          <div class="row-sub">启动应用时默认打开的播放源，删除后自动回退到全部播放源</div>
        </div>
        <div class="row-control" style="min-width: 240px">
          <NSelect
            v-model:value="settings.defaultHomeSourceId"
            size="small"
            :options="defaultHomeSourceOptions"
          />
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">默认启动页面</div>
          <div class="row-sub">打开应用时默认进入的顶栏页面</div>
        </div>
        <div class="row-control" style="min-width: 180px">
          <NSelect
            v-model:value="settings.defaultStartTab"
            size="small"
            :options="startTabOptions"
          />
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">记住窗口大小与位置</div>
          <div class="row-sub">退出时保存窗口尺寸与位置，下次启动自动还原</div>
        </div>
        <NSwitch v-model:value="settings.rememberWindowBounds" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">启用系统托盘</div>
          <div class="row-sub">在系统菜单栏或任务栏显示托盘图标</div>
        </div>
        <NSwitch v-model:value="settings.enableTray" />
      </div>

      <div v-if="settings.enableTray" class="setting-row">
        <div class="row-text">
          <div class="row-title">关闭窗口时最小化到托盘</div>
          <div class="row-sub">点击关闭按钮时隐藏至后台运行，可从托盘菜单彻底退出</div>
        </div>
        <NSwitch v-model:value="settings.closeToTray" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">桌面系统通知</div>
          <div class="row-sub">窗口退至后台时推送下载、刮削与同步异常提醒</div>
        </div>
        <NSwitch v-model:value="settings.enableSystemNotify" />
      </div>
    </div>

    <div class="sub-heading">数据与维护</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">本地数据目录</div>
          <div class="row-sub">存放媒体索引、加密凭据与偏好设置</div>
        </div>
        <NButton size="small" secondary @click="App.openDataDirectory()">
          <template #icon>
            <NIcon><FolderOpenOutline /></NIcon>
          </template>
          打开目录
        </NButton>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">备份与迁移</div>
          <div class="row-sub">导出或导入播放源、画质参数与本地收藏</div>
        </div>
        <NSpace size="small" :wrap="false" style="flex-shrink: 0">
          <NButton size="small" secondary @click="emit('export-backup')">导出配置</NButton>
          <NButton size="small" secondary @click="emit('import-backup')">导入配置</NButton>
        </NSpace>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">云同步</div>
          <div class="row-sub">通过 WebDAV 或 iCloud Drive 同步播放源、设置、收藏与历史</div>
        </div>
        <NButton size="small" secondary @click="emit('open-webdav-modal')">
          <template #icon>
            <NIcon><CloudUploadOutline /></NIcon>
          </template>
          配置与同步
        </NButton>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">清理冗余数据</div>
          <div class="row-sub">清理已删除播放源残留的历史、收藏与索引记录</div>
        </div>
        <NButton
          size="small"
          secondary
          :loading="cleaningOrphanDB"
          @click="handleCleanupOrphanDB"
        >
          立即清理
        </NButton>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">日志与诊断</div>
          <div class="row-sub">查看运行日志或一键打包诊断信息</div>
        </div>
        <NSpace size="small" :wrap="false" style="flex-shrink: 0">
          <NButton size="small" secondary @click="App.openLogDirectory()">
            <template #icon>
              <NIcon><FolderOpenOutline /></NIcon>
            </template>
            打开日志
          </NButton>
          <NButton size="small" secondary @click="emit('export-diagnostics')">导出诊断包</NButton>
        </NSpace>
      </div>
    </div>

    <div class="sub-heading">外部唤起</div>
    <div class="group-box">
      <div class="setting-row scheme-row">
        <div class="scheme-top">
          <div class="row-text">
            <div class="row-title scheme-title-line">
              <span>anikino:// 协议</span>
              <span class="scheme-status-pill" :class="{ ok: urlSchemeStatus.registered }">
                <span class="scheme-status-dot" />
                {{ urlSchemeStatus.registered ? '已注册' : '未注册' }}
              </span>
            </div>
            <div class="row-sub">支持从 ANI-RSS 或浏览器一键唤起播放</div>
          </div>
          <div class="scheme-actions">
            <NButton size="small" secondary round @click="handleCopySchemeExample">
              <template #icon>
                <NIcon><CopyOutline /></NIcon>
              </template>
              复制模板
            </NButton>
            <NButton size="small" secondary round :loading="registeringScheme" @click="handleRegisterScheme">
              重新注册
            </NButton>
          </div>
        </div>

        <div class="scheme-template-bar" title="点击复制唤起模板" @click="handleCopySchemeExample">
          <span class="scheme-template-tag">模板</span>
          <code class="scheme-template-code selectable-text">anikino://play?url={url}&amp;title={title}</code>
          <NIcon :size="14" class="scheme-template-copy"><CopyOutline /></NIcon>
        </div>
      </div>

      <div v-if="fileAssocStatus" class="setting-row scheme-row">
        <div class="scheme-top">
          <div class="row-text">
            <div class="row-title scheme-title-line">
              <span>文件默认打开方式</span>
              <span
                v-if="fileAssocStatus.supported && fileAssocStatus.available"
                class="scheme-status-pill"
                :class="{ ok: allSelectedAssocMatched }"
              >
                <span class="scheme-status-dot" />
                {{ allSelectedAssocMatched ? '已设为默认' : '可一键接管' }}
              </span>
            </div>
            <div class="row-sub">
              <template v-if="fileAssocStatus.openSettingsUrl">
                Windows 需在系统「默认应用」中手动确认，点击右侧按钮直达设置页
              </template>
              <template v-else-if="!fileAssocStatus.available && fileAssocStatus.unavailableHint">
                {{ fileAssocStatus.unavailableHint }}
              </template>
              <template v-else>
                双击本地视频或插件包时自动用 AniKino 打开，蓝光 ISO 默认不勾选避免影响镜像挂载
              </template>
            </div>
          </div>
          <div class="scheme-actions">
            <NButton
              size="small"
              :type="allSelectedAssocMatched ? 'default' : 'primary'"
              secondary
              round
              :loading="applyingFileAssoc"
              :disabled="!fileAssocStatus.available || (fileAssocStatus.supported && selectedAssocGroups.length === 0)"
              @click="handleApplyFileAssoc"
            >
              {{
                fileAssocStatus.openSettingsUrl
                  ? '打开系统默认应用'
                  : allSelectedAssocMatched
                    ? '重新应用'
                    : '一键设为默认'
              }}
            </NButton>
          </div>
        </div>

        <div v-if="fileAssocStatus.supported" class="assoc-group-list">
          <div
            v-for="group in fileAssocStatus.groups"
            :key="group.id"
            class="assoc-group-item"
            :class="{ checked: selectedAssocGroups.includes(group.id), disabled: !fileAssocStatus.available }"
            role="checkbox"
            :aria-checked="selectedAssocGroups.includes(group.id)"
            :aria-disabled="!fileAssocStatus.available"
            @click="fileAssocStatus.available && toggleAssocGroup(group.id, !selectedAssocGroups.includes(group.id))"
          >
            <NCheckbox
              :checked="selectedAssocGroups.includes(group.id)"
              :disabled="!fileAssocStatus.available"
              @click.stop
              @update:checked="(val: boolean) => toggleAssocGroup(group.id, val)"
            />
            <div class="assoc-group-body">
              <div class="assoc-group-head">
                <span class="assoc-group-name">{{ group.name }}</span>
                <span
                  v-if="fileAssocStatus.available"
                  class="assoc-group-count"
                  :class="{ ok: group.totalCount > 0 && group.matchedCount >= group.totalCount }"
                >
                  已默认 {{ group.matchedCount }}/{{ group.totalCount }}
                </span>
              </div>
              <div class="assoc-group-desc">{{ group.description }}</div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped src="./pane-common.css"></style>
<style scoped>
.scheme-row {
  flex-direction: column;
  align-items: stretch;
  gap: 12px;
}

.scheme-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.scheme-title-line {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.scheme-status-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background: rgba(148, 163, 184, 0.14);
  color: var(--ink-secondary);
}

.scheme-status-pill.ok {
  background: var(--accent-soft);
  color: var(--accent);
}

.scheme-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
}

.scheme-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
  white-space: nowrap;
}

.scheme-template-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.scheme-template-bar:hover {
  border-color: var(--accent-border);
}

.scheme-template-tag {
  padding: 1px 7px;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 600;
  background: var(--accent-soft);
  color: var(--accent);
  flex-shrink: 0;
}

.scheme-template-code {
  flex: 1;
  min-width: 0;
  font-size: 12px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: var(--ink-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.scheme-template-copy {
  color: var(--ink-muted);
  flex-shrink: 0;
}

.scheme-template-bar:hover .scheme-template-copy {
  color: var(--accent);
}

.assoc-group-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.assoc-group-item {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.assoc-group-item.checked {
  border-color: var(--accent-border);
}

.assoc-group-item.disabled {
  opacity: 0.65;
  cursor: not-allowed;
}

.assoc-group-body {
  flex: 1;
  min-width: 0;
}

.assoc-group-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.assoc-group-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
}

.assoc-group-count {
  font-size: 11px;
  font-weight: 600;
  color: var(--ink-muted);
  flex-shrink: 0;
}

.assoc-group-count.ok {
  color: var(--accent);
}

.assoc-group-desc {
  margin-top: 2px;
  font-size: 12px;
  color: var(--ink-secondary);
}
</style>
