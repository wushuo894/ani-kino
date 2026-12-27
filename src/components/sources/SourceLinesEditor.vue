<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { NDropdown, NIcon, NSwitch, useMessage } from 'naive-ui'
import {
  AddOutline,
  CheckmarkCircle,
  CheckmarkOutline,
  CreateOutline,
  EllipsisHorizontal,
  FlashOutline,
  GitBranchOutline,
  GlobeOutline,
  RadioButtonOffOutline,
  ShieldCheckmarkOutline,
  SpeedometerOutline,
} from '@vicons/ionicons5'
import { App, type MediaSource, type SourceLine, type SourceLineProbeResult } from '../../mygo'

const props = defineProps<{
  source: MediaSource
}>()

const emit = defineEmits<{
  'update:lines': [lines: SourceLine[]]
  'update:activeLineId': [id: string]
  'update:url': [url: string]
  'update:autoFailover': [val: boolean]
}>()

const message = useMessage()
const probing = ref(false)
const probeMap = ref<Record<string, SourceLineProbeResult>>({})
// 当前展开编辑态的线路 ID（空表示全部处于清爽预览态）
const editingLineId = ref<string>('')

const lines = computed(() => props.source.lines || [])

function isDirectLine(line: SourceLine): boolean {
  return (line.proxyUrl || '').trim().toLowerCase() === 'direct'
}

function normalizeLineURL(raw?: string): string {
  const address = (raw || '').trim().replace(/\/+$/, '')
  // 协议和主机忽略大小写，反代路径按原样比较。
  return address.replace(/^https?:\/\/[^/]+/i, (origin) => origin.toLowerCase())
}

// 标记重复的线路 URL（忽略末尾斜杠以及协议和主机大小写），保存时后端也会自动去重
const duplicateLineIds = computed(() => {
  const seen = new Set<string>()
  const dups = new Set<string>()
  for (const l of lines.value) {
    const key = normalizeLineURL(l.url)
    if (!key) continue
    if (seen.has(key)) {
      dups.add(l.id)
    } else {
      seen.add(key)
    }
  }
  return dups
})

function makeLineId(): string {
  return `line-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`
}

async function focusLineUrlInput(id: string) {
  await nextTick()
  const el = document.querySelector<HTMLInputElement>(`[data-line-url-id="${id}"]`)
  el?.focus()
}

function addLine() {
  const cur = [...lines.value]
  if (cur.length === 0) {
    const firstId = makeLineId()
    const secondId = makeLineId()
    const mainUrl = (props.source.url || '').trim()
    const next: SourceLine[] = [
      { id: firstId, name: '默认线路', url: mainUrl },
      { id: secondId, name: '备用线路', url: '' },
    ]
    emit('update:lines', next)
    emit('update:activeLineId', firstId)
    emit('update:autoFailover', true)
    // 首次启用多线路时自动展开第二条备用线路，方便直接填写地址
    editingLineId.value = secondId
    void focusLineUrlInput(secondId)
    return
  }
  const newId = makeLineId()
  const next: SourceLine[] = [
    ...cur,
    { id: newId, name: `线路 ${cur.length + 1}`, url: '' },
  ]
  emit('update:lines', next)
  editingLineId.value = newId
  void focusLineUrlInput(newId)
}

function updateLine(index: number, patch: Partial<SourceLine>) {
  const next = lines.value.map((l, idx) => (idx === index ? { ...l, ...patch } : l))
  emit('update:lines', next)
  const updated = next[index]
  if (updated && updated.id === props.source.activeLineId && patch.url !== undefined) {
    emit('update:url', patch.url)
  }
}

function selectActive(line: SourceLine) {
  emit('update:activeLineId', line.id)
  if (line.url.trim()) {
    emit('update:url', line.url.trim())
  }
}

function handleRowClick(line: SourceLine) {
  // 空地址线路直接展开编辑，已有地址则设为当前激活线路
  if (!line.url.trim()) {
    editingLineId.value = line.id
    void focusLineUrlInput(line.id)
    return
  }
  selectActive(line)
}

function toggleEdit(line: SourceLine) {
  if (editingLineId.value === line.id) {
    editingLineId.value = ''
    return
  }
  editingLineId.value = line.id
  void focusLineUrlInput(line.id)
}

function moveLine(index: number, delta: number) {
  const target = index + delta
  if (target < 0 || target >= lines.value.length) return
  const next = [...lines.value]
  const [moved] = next.splice(index, 1)
  next.splice(target, 0, moved)
  emit('update:lines', next)
}

function removeLine(index: number) {
  const removed = lines.value[index]
  const next = lines.value.filter((_, idx) => idx !== index)
  if (removed && editingLineId.value === removed.id) {
    editingLineId.value = ''
  }
  if (next.length <= 1) {
    // 只剩 1 条或 0 条线路时自动退回单线路模式
    if (next.length === 1 && next[0].url.trim()) {
      emit('update:url', next[0].url.trim())
    }
    emit('update:lines', [])
    emit('update:activeLineId', '')
    probeMap.value = {}
    return
  }
  emit('update:lines', next)
  if (!next.some((l) => l.id === props.source.activeLineId)) {
    emit('update:activeLineId', next[0].id)
    if (next[0].url.trim()) {
      emit('update:url', next[0].url.trim())
    }
  }
}

async function handleProbeAll() {
  if (probing.value || lines.value.length === 0) return
  probing.value = true
  try {
    const res = (await App.testSourceLines(props.source)) || []
    const nextMap: Record<string, SourceLineProbeResult> = {}
    for (const r of res) {
      nextMap[r.lineId] = r
    }
    probeMap.value = nextMap
  } catch (err: any) {
    message.error(err?.message || '测速失败')
  } finally {
    probing.value = false
  }
}

// 根据线路位置禁用无法执行的排序操作。
function lineMenuOptions(index: number) {
  return [
    { label: '编辑线路', key: 'edit' },
    { label: '上移', key: 'up', disabled: index === 0 },
    { label: '下移', key: 'down', disabled: index === lines.value.length - 1 },
    { label: '移除线路', key: 'remove' },
  ]
}

function handleLineMenuSelect(index: number, key: string) {
  const target = lines.value[index]
  if (key === 'edit' && target) toggleEdit(target)
  if (key === 'up') moveLine(index, -1)
  if (key === 'down') moveLine(index, 1)
  if (key === 'remove') removeLine(index)
}

function latencyClass(r?: SourceLineProbeResult): string {
  if (!r) return ''
  if (!r.ok) return 'is-err'
  if (r.latencyMs <= 120) return 'is-fast'
  if (r.latencyMs <= 350) return 'is-mid'
  return 'is-slow'
}
</script>

<template>
  <!-- 未启用多线路：紧凑单行入口条，与弹窗内“高级网络选项”视觉一致 -->
  <div v-if="lines.length === 0" class="lines-empty-bar">
    <div class="lines-empty-left">
      <div class="lines-empty-icon">
        <NIcon :size="15"><GitBranchOutline /></NIcon>
      </div>
      <div class="lines-empty-text">
        <span class="lines-empty-title">多线路管理</span>
        <span class="lines-empty-desc">配置内网 / 公网 / 反代线路，支持测速与播放中热切</span>
      </div>
    </div>
    <button type="button" class="lines-action-pill is-primary" @click="addLine">
      <NIcon :size="13"><AddOutline /></NIcon>
      <span>启用</span>
    </button>
  </div>

  <!-- 已启用多线路：无外框套娃，标题行 + 统一分组面板 -->
  <div v-else class="lines-section">
    <div class="lines-section-head">
      <div class="lines-title-wrap">
        <span class="lines-title">服务器线路</span>
        <span class="lines-count">{{ lines.length }} 条</span>
      </div>
      <div class="lines-head-actions">
        <button
          type="button"
          class="lines-action-pill"
          :disabled="probing"
          @click="handleProbeAll"
        >
          <NIcon :size="13" :class="{ 'spin-icon': probing }"><SpeedometerOutline /></NIcon>
          <span>{{ probing ? '测速中' : '测速' }}</span>
        </button>
        <button type="button" class="lines-action-pill is-primary" @click="addLine">
          <NIcon :size="13"><AddOutline /></NIcon>
          <span>添加</span>
        </button>
      </div>
    </div>

    <div class="lines-sheet">
      <div
        v-for="(line, idx) in lines"
        :key="line.id"
        class="line-item"
        :class="{
          active: line.id === source.activeLineId,
          editing: editingLineId === line.id,
        }"
      >
        <!-- 清爽预览态：点整行切换激活线路，双击或点右侧编辑按钮展开编辑 -->
        <div
          v-if="editingLineId !== line.id"
          class="line-preview"
          @click="handleRowClick(line)"
          @dblclick.stop="toggleEdit(line)"
        >
          <span
            class="line-status-icon"
            :class="{ active: line.id === source.activeLineId }"
            :title="line.id === source.activeLineId ? '当前激活线路' : '点击设为当前线路'"
          >
            <NIcon :size="17">
              <CheckmarkCircle v-if="line.id === source.activeLineId" />
              <RadioButtonOffOutline v-else />
            </NIcon>
          </span>

          <div class="line-preview-body">
            <div class="line-preview-title-row">
              <span class="line-name-text">{{ line.name.trim() || `线路 ${idx + 1}` }}</span>
              <span v-if="line.id === source.activeLineId" class="line-badge is-active">使用中</span>
              <span v-if="isDirectLine(line)" class="line-badge is-direct">
                <NIcon :size="10"><FlashOutline /></NIcon>
                直连
              </span>
              <span
                v-if="duplicateLineIds.has(line.id)"
                class="line-badge is-warn"
                title="与上方线路地址重复，保存时将自动去重"
              >
                重复
              </span>
            </div>
            <div class="line-url-text" :class="{ empty: !line.url.trim() }">
              {{ line.url.trim() || '点击填写服务器地址…' }}
            </div>
          </div>

          <div class="line-preview-right" @click.stop>
            <span
              v-if="probeMap[line.id]"
              class="line-ping"
              :class="latencyClass(probeMap[line.id])"
              :title="probeMap[line.id].error || `${probeMap[line.id].latencyMs} ms`"
            >
              <i class="ping-dot" />
              {{ probeMap[line.id].ok ? `${probeMap[line.id].latencyMs} ms` : '不可达' }}
            </span>

            <button
              type="button"
              class="line-icon-btn"
              title="编辑线路"
              aria-label="编辑线路"
              @click="toggleEdit(line)"
            >
              <NIcon :size="14"><CreateOutline /></NIcon>
            </button>

            <NDropdown
              trigger="click"
              placement="bottom-end"
              :options="lineMenuOptions(idx)"
              @select="(key: string) => handleLineMenuSelect(idx, key)"
            >
              <button
                type="button"
                class="line-icon-btn"
                title="更多操作"
                aria-label="更多操作"
                aria-haspopup="menu"
              >
                <NIcon :size="15"><EllipsisHorizontal /></NIcon>
              </button>
            </NDropdown>
          </div>
        </div>

        <!-- 专注编辑态：干净舒展，使用分段胶囊切代理策略，无拥挤感 -->
        <div v-else class="line-editor">
          <div class="line-editor-grid">
            <label class="line-field">
              <span class="line-field-label">名称</span>
              <input
                class="line-field-input"
                :value="line.name"
                placeholder="如：内网直连 / 公网反代"
                aria-label="线路名称"
                @input="updateLine(idx, { name: ($event.target as HTMLInputElement).value })"
                @keydown.enter.prevent="editingLineId = ''"
              >
            </label>
            <label class="line-field line-field-url">
              <span class="line-field-label">服务器地址</span>
              <input
                class="line-field-input is-mono"
                :class="{ 'is-duplicate': duplicateLineIds.has(line.id) }"
                :data-line-url-id="line.id"
                :value="line.url"
                placeholder="https://line.example.com:8096"
                aria-label="线路地址"
                inputmode="url"
                spellcheck="false"
                @input="updateLine(idx, { url: ($event.target as HTMLInputElement).value })"
                @keydown.enter.prevent="editingLineId = ''"
              >
            </label>
          </div>

          <div class="line-editor-foot">
            <div class="proxy-segment" role="radiogroup" aria-label="线路代理策略">
              <button
                type="button"
                class="proxy-seg-btn"
                :class="{ active: !isDirectLine(line) }"
                @click="updateLine(idx, { proxyUrl: '' })"
              >
                <NIcon :size="12"><GlobeOutline /></NIcon>
                <span>跟随默认代理</span>
              </button>
              <button
                type="button"
                class="proxy-seg-btn is-direct"
                :class="{ active: isDirectLine(line) }"
                @click="updateLine(idx, { proxyUrl: 'direct' })"
              >
                <NIcon :size="12"><FlashOutline /></NIcon>
                <span>强制直连</span>
              </button>
            </div>

            <div class="line-editor-actions">
              <button
                v-if="line.id !== source.activeLineId && line.url.trim()"
                type="button"
                class="line-done-btn is-ghost"
                @click="selectActive(line)"
              >
                设为当前
              </button>
              <button
                type="button"
                class="line-done-btn"
                @click="editingLineId = ''"
              >
                <NIcon :size="13"><CheckmarkOutline /></NIcon>
                <span>完成</span>
              </button>
            </div>
          </div>
        </div>
      </div>

      <!-- 底部一体式自动回退栏 -->
      <div v-if="lines.length > 1" class="lines-sheet-foot">
        <div class="lines-failover-info">
          <NIcon :size="14" class="lines-failover-icon"><ShieldCheckmarkOutline /></NIcon>
          <span class="lines-failover-label">故障时自动切到最快可用备用线路</span>
        </div>
        <NSwitch
          size="small"
          aria-label="故障时自动切到最快可用备用线路"
          :value="Boolean(source.autoFailover)"
          @update:value="(v: boolean) => emit('update:autoFailover', v)"
        />
      </div>
    </div>
  </div>
</template>

<style scoped>
/* ===== 未启用多线路时的单行入口条 ===== */
.lines-empty-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  transition: border-color 0.16s ease;
}

.lines-empty-bar:hover {
  border-color: var(--border-strong);
}

.lines-empty-left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.lines-empty-icon {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.lines-empty-text {
  display: flex;
  flex-direction: column;
  gap: 1px;
  min-width: 0;
}

.lines-empty-title {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
}

.lines-empty-desc {
  font-size: 11px;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* ===== 已启用多线路：零套娃分区 ===== */
.lines-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.lines-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.lines-title-wrap {
  display: inline-flex;
  align-items: baseline;
  gap: 7px;
}

.lines-title {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-secondary);
}

.lines-count {
  font-size: 11px;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

.lines-head-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.lines-action-pill {
  height: 26px;
  padding: 0 10px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  background: transparent;
  color: var(--ink-secondary);
  font-family: inherit;
  font-size: 11.5px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}

.lines-action-pill:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  border-color: var(--border-strong);
  color: var(--ink-primary);
}

.lines-action-pill.is-primary {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.lines-action-pill.is-primary:hover {
  background: var(--accent-soft);
  border-color: var(--accent-border);
  color: var(--accent);
}

.lines-action-pill:disabled {
  opacity: 0.65;
  cursor: wait;
}

.spin-icon {
  animation: lines-spin 1s linear infinite;
}

@keyframes lines-spin {
  to {
    transform: rotate(360deg);
  }
}

/* ===== 统一分组容器（iOS / macOS Grouped Sheet） ===== */
.lines-sheet {
  border-radius: 13px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  overflow: hidden;
}

.line-item {
  position: relative;
  transition: background-color 0.16s ease;
}

.line-item + .line-item {
  border-top: 1px solid color-mix(in srgb, var(--border-subtle) 85%, transparent);
}

.line-item.active {
  background: linear-gradient(
    90deg,
    color-mix(in srgb, var(--accent) 11%, transparent) 0%,
    color-mix(in srgb, var(--accent) 3%, transparent) 68%,
    transparent 100%
  );
}

.line-item.active::before {
  content: '';
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  width: 3px;
  background: var(--accent);
}

.line-item.editing {
  background: color-mix(in srgb, var(--bg-nav-hover) 58%, var(--bg-surface));
}

/* ===== 清爽预览态 ===== */
.line-preview {
  display: flex;
  align-items: center;
  gap: 11px;
  padding: 11px 12px 11px 14px;
  cursor: pointer;
  transition: background-color 0.14s ease;
}

.line-preview:hover {
  background: color-mix(in srgb, var(--ink-primary) 3.5%, transparent);
}

.line-status-icon {
  color: var(--ink-muted);
  opacity: 0.65;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  transition: color 0.15s ease, opacity 0.15s ease;
}

.line-status-icon.active {
  color: var(--accent);
  opacity: 1;
}

.line-preview:hover .line-status-icon:not(.active) {
  color: var(--ink-secondary);
  opacity: 1;
}

.line-preview-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.line-preview-title-row {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.line-name-text {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.line-badge {
  height: 18px;
  padding: 0 6px;
  border-radius: 999px;
  font-size: 10px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 2px;
  white-space: nowrap;
  flex-shrink: 0;
}

.line-badge.is-active {
  background: var(--accent-soft);
  color: var(--accent);
}

.line-badge.is-direct {
  background: rgba(34, 183, 132, 0.14);
  color: #22b784;
}

.line-badge.is-warn {
  background: rgba(234, 179, 8, 0.15);
  color: #eab308;
}

.line-url-text {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.line-url-text.empty {
  font-family: inherit;
  font-style: italic;
  color: var(--accent);
  opacity: 0.85;
}

.line-preview-right {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.line-ping {
  height: 21px;
  padding: 0 7px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 10.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  margin-right: 2px;
}

.ping-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
}

.line-ping.is-fast {
  background: rgba(34, 183, 132, 0.14);
  color: #22b784;
}

.line-ping.is-mid {
  background: rgba(234, 179, 8, 0.14);
  color: #eab308;
}

.line-ping.is-slow,
.line-ping.is-err {
  background: rgba(248, 113, 113, 0.14);
  color: #f87171;
}

.line-icon-btn {
  width: 26px;
  height: 26px;
  padding: 0;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.line-icon-btn:hover,
.line-icon-btn:focus-visible {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  outline: none;
}

/* ===== 专注编辑态 ===== */
.line-editor {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px 14px;
}

.line-editor-grid {
  display: grid;
  grid-template-columns: 126px minmax(0, 1fr);
  gap: 8px;
}

.line-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.line-field-label {
  font-size: 11px;
  font-weight: 500;
  color: var(--ink-muted);
}

.line-field-input {
  box-sizing: border-box;
  width: 100%;
  height: 32px;
  padding: 0 10px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--ink-primary);
  font-family: inherit;
  font-size: 12.5px;
  outline: none;
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
}

.line-field-input.is-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
}

.line-field-input::placeholder {
  color: var(--ink-muted);
  opacity: 0.65;
}

.line-field-input:hover {
  border-color: var(--border-strong);
}

.line-field-input:focus {
  border-color: var(--accent-border);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--accent) 16%, transparent);
}

.line-field-input.is-duplicate {
  border-color: rgba(234, 179, 8, 0.6);
  color: #eab308;
}

.line-editor-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.proxy-segment {
  display: inline-flex;
  padding: 2px;
  border-radius: 999px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.proxy-seg-btn {
  height: 24px;
  padding: 0 9px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  font-family: inherit;
  font-size: 11px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.proxy-seg-btn.active {
  background: var(--bg-surface-strong);
  color: var(--ink-primary);
  font-weight: 600;
}

.proxy-seg-btn.is-direct.active {
  background: rgba(34, 183, 132, 0.16);
  color: #22b784;
}

.line-editor-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.line-done-btn {
  height: 26px;
  padding: 0 11px;
  border-radius: 999px;
  border: 1px solid var(--accent-border);
  background: var(--accent-soft);
  color: var(--accent);
  font-family: inherit;
  font-size: 11.5px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  transition: background-color 0.14s ease, filter 0.14s ease;
}

.line-done-btn:hover {
  filter: brightness(1.08);
}

.line-done-btn.is-ghost {
  border-color: var(--border-subtle);
  background: transparent;
  color: var(--ink-secondary);
  font-weight: 500;
}

.line-done-btn.is-ghost:hover {
  background: var(--bg-surface);
  color: var(--ink-primary);
  filter: none;
}

/* ===== 底部一体式自动回退栏 ===== */
.lines-sheet-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 9px 14px;
  border-top: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-nav-hover) 45%, transparent);
}

.lines-failover-info {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.lines-failover-icon {
  color: var(--ink-muted);
  flex-shrink: 0;
}

.lines-failover-label {
  font-size: 11.5px;
  color: var(--ink-secondary);
}

.lines-sheet-foot :deep(.n-switch) {
  flex-shrink: 0;
}
</style>
