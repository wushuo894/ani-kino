<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { NButton, NIcon, NInput, NSwitch, useMessage } from 'naive-ui'
import {
  CloudDownloadOutline,
  CubeOutline,
  FolderOpenOutline,
  OpenOutline,
  RefreshOutline,
  SearchOutline,
  TrashOutline,
} from '@vicons/ionicons5'
import { confirmAction } from '../../composables/useConfirmDialog'
import {
  App,
  type AppSettings,
  type InstalledPlugin,
  type PluginStoreCatalog,
  type PluginStoreEntry,
} from '../../mygo'

const props = defineProps<{
  settings: AppSettings
}>()

const emit = defineEmits<{
  'plugins-changed': []
}>()

const message = useMessage()

type PluginTab = 'installed' | 'store'
const activeTab = ref<PluginTab>('installed')

const installed = ref<InstalledPlugin[]>([])
const loadingInstalled = ref(false)

const catalog = ref<PluginStoreCatalog | null>(null)
const loadingStore = ref(false)
const storeError = ref('')
const selectedTag = ref('')
const keyword = ref('')
const busyPluginId = ref('')
const importingPkg = ref(false)

const PLUGIN_TYPE_LABELS: Record<string, string> = {
  source: '媒体源',
  danmaku: '弹幕',
  scraper: '刮削',
  shader: '着色器',
  theme: '主题',
}

function pluginTypeLabel(t: string): string {
  return PLUGIN_TYPE_LABELS[t?.toLowerCase()] || t || '扩展'
}

const filteredStorePlugins = computed<PluginStoreEntry[]>(() => {
  const list = catalog.value?.plugins ?? []
  const kw = keyword.value.trim().toLowerCase()
  return list.filter((p) => {
    if (selectedTag.value && !(p.tags || []).includes(selectedTag.value)) {
      return false
    }
    if (!kw) return true
    return (
      p.name.toLowerCase().includes(kw) ||
      p.id.toLowerCase().includes(kw) ||
      (p.description || '').toLowerCase().includes(kw) ||
      (p.author || '').toLowerCase().includes(kw)
    )
  })
})

const updatableCount = computed(() => (catalog.value?.plugins ?? []).filter((p) => p.hasUpdate).length)

async function loadInstalled() {
  loadingInstalled.value = true
  try {
    installed.value = (await App.listInstalledPlugins()) || []
  } catch (err: any) {
    message.error(err?.message || '读取已安装插件失败')
  } finally {
    loadingInstalled.value = false
  }
}

async function loadStore(silent = false) {
  loadingStore.value = true
  storeError.value = ''
  try {
    catalog.value = await App.fetchPluginStore(props.settings.pluginSourceUrl || '')
  } catch (err: any) {
    const msg = err?.message || '拉取插件商店索引失败'
    storeError.value = msg
    if (!silent) message.error(msg)
  } finally {
    loadingStore.value = false
  }
}

function switchTab(tab: PluginTab) {
  activeTab.value = tab
  if (tab === 'store' && !catalog.value && !loadingStore.value) {
    void loadStore()
  }
}

async function handleToggleEnabled(item: InstalledPlugin, enabled: boolean) {
  busyPluginId.value = item.manifest.id
  try {
    const updated = await App.setPluginEnabled(item.manifest.id, enabled)
    const idx = installed.value.findIndex((p) => p.manifest.id === item.manifest.id)
    if (idx >= 0) installed.value[idx] = updated
    emit('plugins-changed')
    message.success(enabled ? `已启用「${item.manifest.name}」` : `已停用「${item.manifest.name}」`)
  } catch (err: any) {
    message.error(err?.message || '切换插件状态失败')
    await loadInstalled()
  } finally {
    busyPluginId.value = ''
  }
}

async function handleReload(item: InstalledPlugin) {
  busyPluginId.value = item.manifest.id
  try {
    const updated = await App.reloadPlugin(item.manifest.id)
    const idx = installed.value.findIndex((p) => p.manifest.id === item.manifest.id)
    if (idx >= 0) installed.value[idx] = updated
    emit('plugins-changed')
    if (updated.error) {
      message.warning(`重载完成，但存在异常：${updated.error}`)
    } else {
      message.success(`已重载「${item.manifest.name}」`)
    }
  } catch (err: any) {
    message.error(err?.message || '重载插件失败')
  } finally {
    busyPluginId.value = ''
  }
}

async function handleUninstall(item: InstalledPlugin) {
  const ok = await confirmAction({
    title: '卸载插件',
    content: `确定卸载「${item.manifest.name}」？卸载后依赖该插件的播放源将暂时不可用。`,
    tone: 'danger',
    confirmText: '卸载',
  })
  if (!ok) return
  busyPluginId.value = item.manifest.id
  try {
    await App.uninstallPlugin(item.manifest.id)
    await loadInstalled()
    if (catalog.value) await loadStore(true)
    emit('plugins-changed')
    message.success(`已卸载「${item.manifest.name}」`)
  } catch (err: any) {
    message.error(err?.message || '卸载插件失败')
  } finally {
    busyPluginId.value = ''
  }
}

async function handleImportPackage() {
  importingPkg.value = true
  try {
    const res = await App.installPluginPackage()
    if (!res?.manifest?.id) return
    await loadInstalled()
    if (catalog.value) await loadStore(true)
    emit('plugins-changed')
    message.success(`已安装「${res.manifest.name}」v${res.manifest.version}`)
  } catch (err: any) {
    if (err?.message) message.error(err.message)
  } finally {
    importingPkg.value = false
  }
}

async function handleInstallFromStore(entry: PluginStoreEntry) {
  busyPluginId.value = entry.id
  try {
    const res = await App.installPluginFromStore(props.settings.pluginSourceUrl || '', entry.id)
    await loadInstalled()
    await loadStore(true)
    emit('plugins-changed')
    message.success(
      entry.hasUpdate
        ? `已更新「${res.manifest.name}」至 v${res.manifest.version}`
        : `已安装「${res.manifest.name}」v${res.manifest.version}`,
    )
  } catch (err: any) {
    message.error(err?.message || '安装插件失败')
  } finally {
    busyPluginId.value = ''
  }
}

async function handleOpenPluginsDir() {
  try {
    await App.openPluginsDirectory()
  } catch (err: any) {
    message.error(err?.message || '打开插件目录失败')
  }
}

function handleOpenHomepage(url?: string) {
  if (!url) return
  void App.openExternalURL(url)
}

onMounted(() => {
  void loadInstalled()
})
</script>

<template>
  <section class="setting-pane">
    <header class="pane-head">
      <h2>插件与商店</h2>
      <p>安装 .akpkg 扩展包以接入飞牛影视等更多媒体源，支持在线更新与热重载</p>
    </header>

    <!-- 顶部分段切换 + 快捷操作 -->
    <div class="plugin-toolbar">
      <div class="lang-segment">
        <button
          type="button"
          class="lang-btn"
          :class="{ active: activeTab === 'installed' }"
          @click="switchTab('installed')"
        >
          已安装 ({{ installed.length }})
        </button>
        <button
          type="button"
          class="lang-btn"
          :class="{ active: activeTab === 'store' }"
          @click="switchTab('store')"
        >
          插件商店
          <span v-if="updatableCount > 0" class="update-dot">{{ updatableCount }}</span>
        </button>
      </div>

      <div class="toolbar-actions">
        <NButton size="small" :loading="importingPkg" @click="handleImportPackage">
          <template #icon><NIcon><CloudDownloadOutline /></NIcon></template>
          导入 .akpkg
        </NButton>
        <NButton size="small" quaternary @click="handleOpenPluginsDir">
          <template #icon><NIcon><FolderOpenOutline /></NIcon></template>
          插件目录
        </NButton>
      </div>
    </div>

    <!-- 一、已安装插件 -->
    <template v-if="activeTab === 'installed'">
      <div v-if="installed.length === 0 && !loadingInstalled" class="group-box empty-box">
        <NIcon :size="30" class="empty-icon"><CubeOutline /></NIcon>
        <div class="empty-title">暂未安装任何插件</div>
        <div class="empty-sub">前往「插件商店」一键安装，或直接导入本地 .akpkg 插件包</div>
        <div class="empty-actions">
          <NButton size="small" type="primary" @click="switchTab('store')">浏览插件商店</NButton>
          <NButton size="small" @click="handleImportPackage">导入 .akpkg</NButton>
        </div>
      </div>

      <div v-else class="plugin-grid">
        <div v-for="item in installed" :key="item.manifest.id" class="plugin-card">
          <div class="plugin-card-head">
            <div class="plugin-icon">
              <img v-if="item.iconDataUrl" :src="item.iconDataUrl" :alt="item.manifest.name" />
              <NIcon v-else :size="20"><CubeOutline /></NIcon>
            </div>
            <div class="plugin-meta">
              <div class="plugin-title-row">
                <span class="plugin-name">{{ item.manifest.name }}</span>
                <span class="plugin-ver">v{{ item.manifest.version }}</span>
                <span class="plugin-badge">{{ pluginTypeLabel(item.manifest.type) }}</span>
              </div>
              <div class="plugin-sub">
                {{ item.manifest.author ? `作者 ${item.manifest.author} · ` : '' }}{{ item.manifest.id }}
              </div>
            </div>
            <NSwitch
              :value="item.enabled"
              :loading="busyPluginId === item.manifest.id"
              size="small"
              @update:value="(v) => handleToggleEnabled(item, v)"
            />
          </div>

          <div v-if="item.manifest.description" class="plugin-desc">
            {{ item.manifest.description }}
          </div>
          <div v-if="item.error" class="plugin-err">
            加载异常：{{ item.error }}
          </div>

          <div class="plugin-card-foot">
            <div class="cap-list">
              <span v-for="t in item.manifest.tags || []" :key="t" class="cap-chip">{{ t }}</span>
            </div>
            <div class="card-ops">
              <NButton
                v-if="item.manifest.homepage"
                size="tiny"
                quaternary
                @click="handleOpenHomepage(item.manifest.homepage)"
              >
                <template #icon><NIcon><OpenOutline /></NIcon></template>
                主页
              </NButton>
              <NButton
                size="tiny"
                quaternary
                :loading="busyPluginId === item.manifest.id"
                @click="handleReload(item)"
              >
                <template #icon><NIcon><RefreshOutline /></NIcon></template>
                重载
              </NButton>
              <NButton
                size="tiny"
                quaternary
                type="error"
                :loading="busyPluginId === item.manifest.id"
                @click="handleUninstall(item)"
              >
                <template #icon><NIcon><TrashOutline /></NIcon></template>
                卸载
              </NButton>
            </div>
          </div>
        </div>
      </div>
    </template>

    <!-- 二、插件商店 -->
    <template v-else>
      <div class="group-box">
        <div class="setting-row compact">
          <div class="row-text">
            <div class="row-title">插件源地址</div>
            <div class="row-sub">指向标准 plugins.json 索引文件，支持自建或第三方源</div>
          </div>
          <div class="row-control source-url-ctrl">
            <NInput
              v-model:value="props.settings.pluginSourceUrl"
              size="small"
              placeholder="https://ani-kino-plugins-sources.wushuo.top/plugins.json"
            />
            <NButton size="small" :loading="loadingStore" @click="loadStore(false)">
              <template #icon><NIcon><RefreshOutline /></NIcon></template>
              刷新
            </NButton>
          </div>
        </div>
      </div>

      <div class="store-filter-bar">
        <div class="tag-pills">
          <button
            type="button"
            class="tag-pill"
            :class="{ active: selectedTag === '' }"
            @click="selectedTag = ''"
          >
            全部
          </button>
          <button
            v-for="tag in catalog?.tags || []"
            :key="tag"
            type="button"
            class="tag-pill"
            :class="{ active: selectedTag === tag }"
            @click="selectedTag = tag"
          >
            {{ tag }}
          </button>
        </div>
        <NInput
          v-model:value="keyword"
          size="small"
          clearable
          placeholder="搜索插件名称或简介"
          class="store-search"
        >
          <template #prefix><NIcon><SearchOutline /></NIcon></template>
        </NInput>
      </div>

      <div v-if="storeError" class="group-box empty-box">
        <div class="empty-title">无法加载插件商店</div>
        <div class="empty-sub">{{ storeError }}</div>
        <NButton size="small" @click="loadStore(false)">重试</NButton>
      </div>

      <div v-else-if="filteredStorePlugins.length === 0 && !loadingStore" class="group-box empty-box">
        <div class="empty-title">没有匹配的插件</div>
        <div class="empty-sub">尝试更换筛选标签或搜索关键词</div>
      </div>

      <div v-else class="plugin-grid">
        <div v-for="entry in filteredStorePlugins" :key="entry.id" class="plugin-card">
          <div class="plugin-card-head">
            <div class="plugin-icon">
              <NIcon :size="20"><CubeOutline /></NIcon>
            </div>
            <div class="plugin-meta">
              <div class="plugin-title-row">
                <span class="plugin-name">{{ entry.name }}</span>
                <span class="plugin-ver">v{{ entry.version }}</span>
                <span class="plugin-badge">{{ pluginTypeLabel(entry.type) }}</span>
              </div>
              <div class="plugin-sub">
                作者 {{ entry.author }} · 最低版本 {{ entry.minVersion }}
              </div>
            </div>
          </div>

          <div class="plugin-desc">{{ entry.description }}</div>

          <div class="plugin-card-foot">
            <div class="cap-list">
              <span v-for="t in entry.tags || []" :key="t" class="cap-chip">{{ t }}</span>
            </div>
            <div class="card-ops">
              <NButton
                v-if="entry.homepage"
                size="tiny"
                quaternary
                @click="handleOpenHomepage(entry.homepage)"
              >
                <template #icon><NIcon><OpenOutline /></NIcon></template>
                仓库
              </NButton>
              <NButton
                v-if="!entry.compatible"
                size="tiny"
                disabled
              >
                需 v{{ entry.minVersion }}+
              </NButton>
              <NButton
                v-else-if="entry.installed && !entry.hasUpdate"
                size="tiny"
                secondary
                :loading="busyPluginId === entry.id"
                @click="handleInstallFromStore(entry)"
              >
                重装
              </NButton>
              <NButton
                v-else
                size="tiny"
                type="primary"
                :loading="busyPluginId === entry.id"
                @click="handleInstallFromStore(entry)"
              >
                {{ entry.hasUpdate ? `更新至 v${entry.version}` : '安装' }}
              </NButton>
            </div>
          </div>
        </div>
      </div>
    </template>
  </section>
</template>

<style scoped src="./pane-common.css"></style>

<style scoped>
.plugin-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.toolbar-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.update-dot {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 16px;
  height: 16px;
  margin-left: 5px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--accent-primary);
  color: #fff;
  font-size: 10.5px;
  font-weight: 600;
}

.source-url-ctrl {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 360px;
  max-width: 100%;
  flex-shrink: 0;
}

.store-filter-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.tag-pills {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.tag-pill {
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--ink-secondary);
  font-size: 12px;
  padding: 4px 11px;
  border-radius: 999px;
  cursor: pointer;
  transition: all 0.16s ease;
}

.tag-pill:hover {
  color: var(--ink-primary);
  border-color: var(--border-strong);
}

.tag-pill.active {
  background: var(--accent-soft);
  border-color: var(--accent-primary);
  color: var(--accent-primary);
  font-weight: 600;
}

.store-search {
  width: 210px;
}

.empty-box {
  padding: 36px 20px;
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 8px;
}

.empty-icon {
  color: var(--ink-muted);
  opacity: 0.7;
}

.empty-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--ink-primary);
}

.empty-sub {
  font-size: 12.5px;
  color: var(--ink-muted);
  max-width: 420px;
}

.empty-actions {
  margin-top: 8px;
  display: flex;
  gap: 8px;
}

.plugin-grid {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.plugin-card {
  border-radius: 14px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.plugin-card-head {
  display: flex;
  align-items: center;
  gap: 12px;
}

.plugin-icon {
  width: 38px;
  height: 38px;
  border-radius: 10px;
  background: var(--accent-soft);
  color: var(--accent-primary);
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  overflow: hidden;
}

.plugin-icon img {
  width: 24px;
  height: 24px;
  object-fit: contain;
}

.plugin-meta {
  flex: 1;
  min-width: 0;
}

.plugin-title-row {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.plugin-name {
  font-size: 14px;
  font-weight: 600;
  color: var(--ink-primary);
}

.plugin-ver {
  font-size: 11.5px;
  color: var(--ink-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}

.plugin-badge {
  font-size: 11px;
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-weight: 500;
}

.plugin-sub {
  margin-top: 2px;
  font-size: 12px;
  color: var(--ink-muted);
}

.plugin-desc {
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--ink-secondary);
}

.plugin-err {
  font-size: 12px;
  color: #f87171;
  background: rgba(239, 68, 68, 0.08);
  border: 1px solid rgba(239, 68, 68, 0.22);
  border-radius: 8px;
  padding: 6px 10px;
}

.plugin-card-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.cap-list {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.cap-chip {
  font-size: 11px;
  color: var(--ink-muted);
  background: rgba(128, 128, 128, 0.1);
  border-radius: 6px;
  padding: 2px 7px;
}

.card-ops {
  display: flex;
  align-items: center;
  gap: 4px;
}
</style>
