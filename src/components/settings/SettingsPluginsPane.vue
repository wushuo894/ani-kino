<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { NButton, NIcon, NInput, NModal, NSelect, NSwitch, NTooltip, useMessage } from 'naive-ui'
import {
  ArrowUpOutline,
  CheckmarkCircleOutline,
  CloudDownloadOutline,
  ColorPaletteOutline,
  CubeOutline,
  FolderOpenOutline,
  OpenOutline,
  RefreshOutline,
  SearchOutline,
  ServerOutline,
  SettingsOutline,
  SparklesOutline,
  TrashOutline,
  WarningOutline,
} from '@vicons/ionicons5'
import { confirmAction } from '../../composables/useConfirmDialog'
import { refreshPluginIcons } from '../../composables/usePluginIcons'
import { applyActivePluginTheme } from '../../composables/usePluginTheme'
import {
  App,
  type InstalledPlugin,
  type PluginStoreCatalog,
  type PluginStoreEntry,
} from '../../mygo'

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
const brokenStoreIcons = ref<Record<string, boolean>>({})

const configModalOpen = ref(false)
const configPlugin = ref<InstalledPlugin | null>(null)
const configValues = ref<Record<string, string>>({})
const configSaving = ref(false)

function hasStandaloneConfig(item: InstalledPlugin): boolean {
  const t = (item.manifest.type || '').toLowerCase()
  return t !== 'source' && (item.manifest.params?.fields?.length || 0) > 0
}

async function openPluginConfig(item: InstalledPlugin) {
  configPlugin.value = item
  configValues.value = {}
  configModalOpen.value = true
  try {
    const cfg = await App.getPluginConfig(item.manifest.id)
    configValues.value = { ...(cfg || {}) }
  } catch (err: any) {
    message.error(err?.message || '读取插件配置失败')
  }
}

async function savePluginConfig() {
  if (!configPlugin.value) return
  configSaving.value = true
  try {
    await App.savePluginConfig(configPlugin.value.manifest.id, configValues.value)
    message.success('插件配置已保存')
    configModalOpen.value = false
  } catch (err: any) {
    message.error(err?.message || '保存插件配置失败')
  } finally {
    configSaving.value = false
  }
}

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

/**
 * 为未提供图标的插件按类型分配通用兜底色标（不硬编码具体插件 ID）。
 */
function pluginAccentClass(type: string): string {
  switch ((type || '').toLowerCase()) {
    case 'source':
      return 'accent-source'
    case 'danmaku':
      return 'accent-danmaku'
    case 'scraper':
      return 'accent-scraper'
    case 'theme':
    case 'shader':
      return 'accent-theme'
    default:
      return 'accent-source'
  }
}

function pluginFallbackIcon(type: string) {
  switch ((type || '').toLowerCase()) {
    case 'source':
      return ServerOutline
    case 'scraper':
      return SparklesOutline
    case 'theme':
    case 'shader':
      return ColorPaletteOutline
    default:
      return CubeOutline
  }
}

const filteredStorePlugins = computed<PluginStoreEntry[]>(() => {
  const list = catalog.value?.plugins ?? []
  const kw = keyword.value.trim().toLowerCase()
  return list
    .filter((p) => {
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
    .sort((a, b) => Number(Boolean(b.hasUpdate)) - Number(Boolean(a.hasUpdate)))
})

const updatableCount = computed(() => (catalog.value?.plugins ?? []).filter((p) => p.hasUpdate).length)

const enabledCount = computed(() => installed.value.filter((p) => p.enabled && p.loaded).length)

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
    catalog.value = await App.fetchPluginStore()
  } catch (err: any) {
    const msg = err?.message || '拉取插件商店列表失败'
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
    await App.setPluginEnabled(item.manifest.id, enabled)
    await loadInstalled()
    emit('plugins-changed')
    void refreshPluginIcons()
    void applyActivePluginTheme()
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
    void refreshPluginIcons()
    void applyActivePluginTheme()
    if (updated.error) {
      message.warning(`重新加载失败：${updated.error}`)
    } else {
      message.success(`已重新加载「${item.manifest.name}」`)
    }
  } catch (err: any) {
    message.error(err?.message || '重载插件失败')
  } finally {
    busyPluginId.value = ''
  }
}

async function handleUninstall(item: InstalledPlugin) {
  const ok = await confirmAction({
    title: `卸载「${item.manifest.name}」`,
    content: '卸载后，依赖该插件的播放源将暂时无法使用。',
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
    void refreshPluginIcons()
    void applyActivePluginTheme()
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
    void refreshPluginIcons()
    void applyActivePluginTheme()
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
    const res = await App.installPluginFromStore(entry.id)
    await loadInstalled()
    await loadStore(true)
    emit('plugins-changed')
    void refreshPluginIcons()
    void applyActivePluginTheme()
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
    <header class="pane-head pane-head-flex">
      <div>
        <h2>插件与商店</h2>
        <p>安装扩展插件，接入更多媒体库与实用能力</p>
      </div>
      <div class="head-actions">
        <NButton size="small" secondary :loading="importingPkg" @click="handleImportPackage">
          <template #icon><NIcon><CloudDownloadOutline /></NIcon></template>
          导入本地插件
        </NButton>
        <NTooltip trigger="hover">
          <template #trigger>
            <NButton size="small" quaternary circle @click="handleOpenPluginsDir">
              <template #icon><NIcon><FolderOpenOutline /></NIcon></template>
            </NButton>
          </template>
          打开插件文件夹
        </NTooltip>
      </div>
    </header>

    <!-- 顶部分段栏 -->
    <div class="plugin-nav-bar">
      <div class="seg-tabs">
        <button
          type="button"
          class="seg-tab"
          :class="{ active: activeTab === 'installed' }"
          @click="switchTab('installed')"
        >
          <span>已安装</span>
          <span class="seg-count">{{ installed.length }}</span>
        </button>
        <button
          type="button"
          class="seg-tab"
          :class="{ active: activeTab === 'store' }"
          @click="switchTab('store')"
        >
          <span>插件商店</span>
          <span v-if="updatableCount > 0" class="seg-badge-update">{{ updatableCount }}</span>
        </button>
      </div>

      <div v-if="activeTab === 'installed'" class="nav-summary">
        <span class="summary-dot" :class="{ on: enabledCount > 0 }" />
        <span>{{ enabledCount }} 个运行中</span>
      </div>

      <div v-else class="store-bar-ops">
        <NTooltip trigger="hover">
          <template #trigger>
            <NButton size="small" quaternary circle :loading="loadingStore" @click="loadStore(false)">
              <template #icon><NIcon><RefreshOutline /></NIcon></template>
            </NButton>
          </template>
          刷新列表
        </NTooltip>
      </div>
    </div>

    <!-- 一、已安装插件 -->
    <template v-if="activeTab === 'installed'">
      <div v-if="installed.length === 0 && !loadingInstalled" class="empty-panel">
        <div class="empty-badge">
          <NIcon :size="28"><CubeOutline /></NIcon>
        </div>
        <div class="empty-title">暂无已安装插件</div>
        <div class="empty-sub">前往商店获取飞牛、极空间等媒体源，或导入本地插件包</div>
        <div class="empty-actions">
          <NButton size="small" type="primary" @click="switchTab('store')">前往插件商店</NButton>
          <NButton size="small" secondary @click="handleImportPackage">导入本地插件</NButton>
        </div>
      </div>

      <div v-else class="plugin-grid">
        <article
          v-for="item in installed"
          :key="item.manifest.id"
          class="plugin-card"
          :class="{ disabled: !item.enabled, 'has-error': Boolean(item.error) }"
        >
          <div class="card-top">
            <div class="card-icon" :class="item.iconDataUrl ? 'has-img' : pluginAccentClass(item.manifest.type)">
              <img v-if="item.iconDataUrl" :src="item.iconDataUrl" :alt="item.manifest.name" />
              <NIcon v-else :size="21">
                <component :is="pluginFallbackIcon(item.manifest.type)" />
              </NIcon>
            </div>

            <div class="card-title-col">
              <div class="card-name-row">
                <span class="card-name" :title="item.manifest.name">{{ item.manifest.name }}</span>
                <span class="ver-pill">v{{ item.manifest.version }}</span>
              </div>
              <div class="card-meta-row">
                <span class="status-pill" :class="item.error ? 'err' : item.enabled && item.loaded ? 'ok' : 'off'">
                  <span class="status-dot" />
                  {{ item.error ? '加载异常' : item.enabled && item.loaded ? '运行中' : '已停用' }}
                </span>
                <span class="meta-sep">·</span>
                <span class="type-text">{{ pluginTypeLabel(item.manifest.type) }}</span>
                <template v-if="item.manifest.author">
                  <span class="meta-sep">·</span>
                  <span class="author-text">{{ item.manifest.author }}</span>
                </template>
              </div>
            </div>

            <NSwitch
              :value="item.enabled"
              :loading="busyPluginId === item.manifest.id"
              size="small"
              @update:value="(v) => handleToggleEnabled(item, v)"
            />
          </div>

          <p class="card-desc" :title="item.manifest.description || ''">
            {{ item.manifest.description || '暂无简介' }}
          </p>

          <div v-if="item.error" class="card-error-banner">
            <NIcon :size="14"><WarningOutline /></NIcon>
            <span>{{ item.error }}</span>
          </div>

          <div class="card-bottom">
            <div class="chip-row">
              <span v-for="t in (item.manifest.tags || []).slice(0, 3)" :key="t" class="tag-chip">{{ t }}</span>
            </div>
            <div class="icon-ops">
              <NTooltip v-if="hasStandaloneConfig(item)" trigger="hover">
                <template #trigger>
                  <button type="button" class="op-icon-btn" @click="openPluginConfig(item)">
                    <NIcon :size="15"><SettingsOutline /></NIcon>
                  </button>
                </template>
                插件参数配置
              </NTooltip>
              <NTooltip v-if="item.manifest.homepage" trigger="hover">
                <template #trigger>
                  <button type="button" class="op-icon-btn" @click="handleOpenHomepage(item.manifest.homepage)">
                    <NIcon :size="15"><OpenOutline /></NIcon>
                  </button>
                </template>
                项目主页
              </NTooltip>
              <NTooltip trigger="hover">
                <template #trigger>
                  <button
                    type="button"
                    class="op-icon-btn"
                    :disabled="busyPluginId === item.manifest.id"
                    @click="handleReload(item)"
                  >
                    <NIcon :size="15"><RefreshOutline /></NIcon>
                  </button>
                </template>
                重新加载
              </NTooltip>
              <NTooltip trigger="hover">
                <template #trigger>
                  <button
                    type="button"
                    class="op-icon-btn danger"
                    :disabled="busyPluginId === item.manifest.id"
                    @click="handleUninstall(item)"
                  >
                    <NIcon :size="15"><TrashOutline /></NIcon>
                  </button>
                </template>
                卸载
              </NTooltip>
            </div>
          </div>
        </article>
      </div>
    </template>

    <!-- 二、插件商店 -->
    <template v-else>
      <!-- 筛选与搜索条 -->
      <div class="store-controls">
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
          placeholder="搜索插件"
          class="store-search"
        >
          <template #prefix><NIcon :size="14"><SearchOutline /></NIcon></template>
        </NInput>
      </div>

      <!-- 骨架屏加载态 -->
      <div v-if="loadingStore && !catalog" class="plugin-grid">
        <div v-for="n in 4" :key="n" class="plugin-card skeleton-card">
          <div class="card-top">
            <div class="sk-box sk-icon" />
            <div class="card-title-col">
              <div class="sk-box sk-title" />
              <div class="sk-box sk-sub" />
            </div>
          </div>
          <div class="sk-box sk-line" />
          <div class="sk-box sk-line short" />
          <div class="card-bottom">
            <div class="sk-box sk-chip" />
            <div class="sk-box sk-btn" />
          </div>
        </div>
      </div>

      <!-- 错误态 -->
      <div v-else-if="storeError" class="empty-panel">
        <div class="empty-badge warn">
          <NIcon :size="26"><WarningOutline /></NIcon>
        </div>
        <div class="empty-title">无法连接插件商店</div>
        <div class="empty-sub">{{ storeError }}</div>
        <div class="empty-actions">
          <NButton size="small" type="primary" @click="loadStore(false)">重试</NButton>
        </div>
      </div>

      <!-- 空搜索结果 -->
      <div v-else-if="filteredStorePlugins.length === 0" class="empty-panel">
        <div class="empty-badge">
          <NIcon :size="26"><SearchOutline /></NIcon>
        </div>
        <div class="empty-title">未找到相关插件</div>
        <div class="empty-sub">换个关键词或切换分类试试</div>
      </div>

      <!-- 商店卡片网格 -->
      <div v-else class="plugin-grid">
        <article
          v-for="entry in filteredStorePlugins"
          :key="entry.id"
          class="plugin-card store-card"
          :class="{ 'has-update': entry.hasUpdate }"
        >
          <div class="card-top">
            <div
              class="card-icon"
              :class="entry.icon && !brokenStoreIcons[entry.id] ? 'has-img' : pluginAccentClass(entry.type)"
            >
              <img
                v-if="entry.icon && !brokenStoreIcons[entry.id]"
                :src="entry.icon"
                :alt="entry.name"
                @error="brokenStoreIcons[entry.id] = true"
              />
              <NIcon v-else :size="21">
                <component :is="pluginFallbackIcon(entry.type)" />
              </NIcon>
            </div>

            <div class="card-title-col">
              <div class="card-name-row">
                <span class="card-name" :title="entry.name">{{ entry.name }}</span>
                <span class="ver-pill">v{{ entry.version }}</span>
              </div>
              <div class="card-meta-row">
                <span class="type-text">{{ pluginTypeLabel(entry.type) }}</span>
                <span class="meta-sep">·</span>
                <span class="author-text">{{ entry.author }}</span>
                <span class="meta-sep">·</span>
                <span class="minver-text">v{{ entry.minVersion }}+</span>
              </div>
            </div>

            <span v-if="entry.hasUpdate" class="update-ver-pill" :title="`当前已安装 v${entry.installedVersion}`">
              有新版本
            </span>
            <span v-else-if="entry.installed" class="installed-mark" title="已安装最新版本">
              <NIcon :size="15"><CheckmarkCircleOutline /></NIcon>
            </span>
          </div>

          <p class="card-desc" :title="entry.description">
            {{ entry.description }}
          </p>

          <div class="card-bottom">
            <div class="chip-row">
              <span v-for="t in (entry.tags || []).slice(0, 3)" :key="t" class="tag-chip">{{ t }}</span>
            </div>

            <div class="store-ops">
              <NTooltip v-if="entry.homepage" trigger="hover">
                <template #trigger>
                  <button type="button" class="op-icon-btn" @click="handleOpenHomepage(entry.homepage)">
                    <NIcon :size="15"><OpenOutline /></NIcon>
                  </button>
                </template>
                项目主页
              </NTooltip>

              <NButton v-if="!entry.compatible" size="tiny" disabled>
                需升级应用
              </NButton>
              <NButton
                v-else-if="entry.hasUpdate"
                size="tiny"
                class="btn-update-plugin"
                :loading="busyPluginId === entry.id"
                @click="handleInstallFromStore(entry)"
              >
                <template #icon><NIcon :size="13"><ArrowUpOutline /></NIcon></template>
                更新
              </NButton>
              <NButton
                v-else-if="entry.installed"
                size="tiny"
                secondary
                :loading="busyPluginId === entry.id"
                @click="handleInstallFromStore(entry)"
              >
                重新安装
              </NButton>
              <NButton
                v-else
                size="tiny"
                type="primary"
                :loading="busyPluginId === entry.id"
                @click="handleInstallFromStore(entry)"
              >
                安装
              </NButton>
            </div>
          </div>
        </article>
      </div>
    </template>

    <!-- 独立插件参数配置弹窗（如刮削插件 Token / 反代地址等） -->
    <NModal
      v-model:show="configModalOpen"
      preset="card"
      :title="configPlugin ? `${configPlugin.manifest.name} · 参数配置` : '插件参数配置'"
      style="width: 460px; max-width: 92vw"
      :bordered="false"
    >
      <div v-if="configPlugin" class="plugin-cfg-form">
        <div v-for="field in configPlugin.manifest.params?.fields || []" :key="field.key" class="plugin-cfg-field">
          <div class="plugin-cfg-label">
            <span>{{ field.label }}</span>
            <span v-if="field.required" class="plugin-cfg-req">*</span>
          </div>
          <NSwitch
            v-if="field.type === 'switch'"
            :value="configValues[field.key] === 'true'"
            size="small"
            @update:value="(v) => (configValues[field.key] = v ? 'true' : 'false')"
          />
          <NSelect
            v-else-if="field.type === 'select'"
            v-model:value="configValues[field.key]"
            size="small"
            :options="(field.options || []).map((o) => ({ label: o, value: o }))"
            :placeholder="field.placeholder || `选择 ${field.label}`"
          />
          <NInput
            v-else
            v-model:value="configValues[field.key]"
            size="small"
            :type="field.type === 'password' ? 'password' : 'text'"
            show-password-on="click"
            :placeholder="field.placeholder || field.default || ''"
          />
          <div v-if="field.description" class="plugin-cfg-desc">{{ field.description }}</div>
        </div>
      </div>
      <template #footer>
        <div class="plugin-cfg-footer">
          <NButton size="small" quaternary @click="configModalOpen = false">取消</NButton>
          <NButton size="small" type="primary" :loading="configSaving" @click="savePluginConfig">保存配置</NButton>
        </div>
      </template>
    </NModal>
  </section>
</template>

<style scoped src="./pane-common.css"></style>

<style scoped>
.pane-head-flex {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.head-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

/* 顶部分段栏 */
.plugin-nav-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.seg-tabs {
  display: inline-flex;
  align-items: center;
  padding: 3px;
  border-radius: 12px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  gap: 2px;
}

.seg-tab {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 13px;
  font-weight: 500;
  padding: 6px 14px;
  border-radius: 9px;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.seg-tab:hover {
  color: var(--ink-primary);
}

.seg-tab.active {
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 600;
}

.seg-count {
  font-size: 11px;
  padding: 0 6px;
  height: 18px;
  line-height: 18px;
  border-radius: 999px;
  background: rgba(128, 128, 128, 0.14);
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

.seg-tab.active .seg-count {
  background: rgba(99, 102, 241, 0.18);
  color: var(--accent);
}

.seg-badge-update {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 17px;
  height: 17px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--accent);
  color: #fff;
  font-size: 10.5px;
  font-weight: 600;
}

.nav-summary {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--ink-muted);
}

.summary-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--ink-muted);
  opacity: 0.45;
}

.summary-dot.on {
  background: #22c55e;
  opacity: 1;
}

.store-bar-ops {
  display: flex;
  align-items: center;
  gap: 4px;
}

/* 商店筛选与搜索 */
.store-controls {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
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
  padding: 4px 12px;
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
  border-color: var(--accent);
  color: var(--accent);
  font-weight: 600;
}

.store-search {
  width: 210px;
}

/* 双列插件卡片网格 */
.plugin-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
  gap: 12px;
}

.plugin-card {
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
  padding: 15px 16px;
  display: flex;
  flex-direction: column;
  gap: 11px;
  transition: border-color 0.18s ease, transform 0.18s ease, opacity 0.18s ease;
}

.plugin-card:hover {
  border-color: var(--border-strong);
  transform: translateY(-1px);
}

.plugin-card.disabled {
  opacity: 0.72;
}

.plugin-card.has-error {
  border-color: rgba(239, 68, 68, 0.35);
}

.plugin-card.has-update {
  border-color: rgba(245, 158, 11, 0.38);
}

.update-ver-pill {
  font-size: 11px;
  font-weight: 600;
  color: #d97706;
  background: rgba(245, 158, 11, 0.14);
  border: 1px solid rgba(245, 158, 11, 0.28);
  padding: 1px 7px;
  border-radius: 999px;
  flex-shrink: 0;
}

:global(:root[data-appearance="dark"]) .update-ver-pill {
  color: #fbbf24;
  background: rgba(245, 158, 11, 0.16);
  border-color: rgba(251, 191, 36, 0.32);
}

.btn-update-plugin {
  --n-color: linear-gradient(135deg, #f59e0b, #d97706) !important;
  --n-color-hover: linear-gradient(135deg, #fbbf24, #f59e0b) !important;
  --n-color-pressed: linear-gradient(135deg, #d97706, #b45309) !important;
  --n-color-focus: linear-gradient(135deg, #fbbf24, #f59e0b) !important;
  --n-text-color: #ffffff !important;
  --n-text-color-hover: #ffffff !important;
  --n-text-color-pressed: #ffffff !important;
  --n-text-color-focus: #ffffff !important;
  --n-border: none !important;
  --n-border-hover: none !important;
  --n-border-pressed: none !important;
  --n-border-focus: none !important;
  background: linear-gradient(135deg, #f59e0b, #d97706) !important;
  color: #ffffff !important;
  font-weight: 600;
}

.btn-update-plugin:hover {
  background: linear-gradient(135deg, #fbbf24, #f59e0b) !important;
}

.card-top {
  display: flex;
  align-items: center;
  gap: 12px;
}

.card-icon {
  width: 42px;
  height: 42px;
  border-radius: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  color: #fff;
  overflow: hidden;
}

.card-icon.has-img {
  background: transparent;
}

.card-icon img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  border-radius: 12px;
  display: block;
}

.card-icon.accent-source {
  background: linear-gradient(135deg, #6366f1, #4f46e5);
}

.card-icon.accent-danmaku {
  background: linear-gradient(135deg, #ec4899, #db2777);
}

.card-icon.accent-scraper {
  background: linear-gradient(135deg, #a855f7, #7c3aed);
}

.card-icon.accent-theme {
  background: linear-gradient(135deg, #f59e0b, #d97706);
}

.card-title-col {
  flex: 1;
  min-width: 0;
}

.card-name-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.card-name {
  font-size: 14px;
  font-weight: 600;
  color: var(--ink-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ver-pill {
  font-size: 11px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  color: var(--ink-muted);
  background: rgba(128, 128, 128, 0.12);
  padding: 1px 6px;
  border-radius: 6px;
  flex-shrink: 0;
}

.card-meta-row {
  margin-top: 3px;
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 11.5px;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.meta-sep {
  opacity: 0.45;
}

.status-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-weight: 500;
}

.status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
}

.status-pill.ok {
  color: #16a34a;
}

:global(:root[data-appearance="dark"]) .status-pill.ok {
  color: #4ade80;
}

.status-pill.ok .status-dot {
  background: #22c55e;
}

.status-pill.off {
  color: var(--ink-muted);
}

.status-pill.off .status-dot {
  background: var(--ink-muted);
  opacity: 0.5;
}

.status-pill.err {
  color: #ef4444;
}

.status-pill.err .status-dot {
  background: #ef4444;
}

.installed-mark {
  color: #22c55e;
  display: inline-flex;
  align-items: center;
  flex-shrink: 0;
}

.card-desc {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--ink-secondary);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  min-height: 38px;
}

.card-error-banner {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: 11.5px;
  line-height: 1.45;
  color: #ef4444;
  background: rgba(239, 68, 68, 0.08);
  border: 1px solid rgba(239, 68, 68, 0.22);
  border-radius: 9px;
  padding: 6px 9px;
}

.card-bottom {
  margin-top: auto;
  padding-top: 8px;
  border-top: 1px solid var(--border-subtle);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.chip-row {
  display: flex;
  align-items: center;
  gap: 5px;
  flex-wrap: wrap;
  min-width: 0;
}

.tag-chip {
  font-size: 11px;
  color: var(--ink-muted);
  background: rgba(128, 128, 128, 0.1);
  border-radius: 6px;
  padding: 2px 7px;
}

.icon-ops,
.store-ops {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.op-icon-btn {
  width: 26px;
  height: 26px;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.op-icon-btn:hover {
  background: rgba(128, 128, 128, 0.12);
  color: var(--ink-primary);
}

.op-icon-btn.danger:hover {
  background: rgba(239, 68, 68, 0.12);
  color: #ef4444;
}

.op-icon-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

/* 空状态 / 错误状态 */
.empty-panel {
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
  padding: 40px 24px;
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 8px;
}

.empty-badge {
  width: 54px;
  height: 54px;
  border-radius: 16px;
  background: var(--accent-soft);
  color: var(--accent);
  display: flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 4px;
}

.empty-badge.warn {
  background: rgba(245, 158, 11, 0.14);
  color: #f59e0b;
}

.empty-title {
  font-size: 14.5px;
  font-weight: 600;
  color: var(--ink-primary);
}

.empty-sub {
  font-size: 12.5px;
  color: var(--ink-muted);
  max-width: 400px;
  line-height: 1.5;
}

.empty-actions {
  margin-top: 10px;
  display: flex;
  align-items: center;
  gap: 8px;
}

/* 骨架屏 */
.skeleton-card {
  pointer-events: none;
}

.sk-box {
  border-radius: 8px;
  background: rgba(128, 128, 128, 0.14);
  animation: sk-pulse 1.4s ease-in-out infinite;
}

.sk-icon {
  width: 42px;
  height: 42px;
  border-radius: 12px;
  flex-shrink: 0;
}

.sk-title {
  height: 14px;
  width: 55%;
}

.sk-sub {
  height: 11px;
  width: 72%;
  margin-top: 7px;
}

.sk-line {
  height: 12px;
  width: 100%;
}

.sk-line.short {
  width: 68%;
}

.sk-chip {
  height: 20px;
  width: 64px;
}

.sk-btn {
  height: 22px;
  width: 56px;
}

@keyframes sk-pulse {
  0%, 100% {
    opacity: 0.45;
  }
  50% {
    opacity: 0.85;
  }
}

.plugin-cfg-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.plugin-cfg-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.plugin-cfg-label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
  display: flex;
  align-items: center;
  gap: 4px;
}

.plugin-cfg-req {
  color: #ef4444;
}

.plugin-cfg-desc {
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--ink-muted);
}

.plugin-cfg-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
