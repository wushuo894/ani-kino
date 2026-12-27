<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NDropdown, NIcon, NSwitch, useMessage } from 'naive-ui'
import {
  AddOutline,
  CheckmarkCircle,
  ChevronDownOutline,
  EllipsisHorizontal,
  RadioButtonOffOutline,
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

const lines = computed(() => props.source.lines || [])

// 线路独立网络策略：跟随播放源默认 / 强制直连（内网线路绕过全局代理）
const proxyModeOptions = [
  { label: '跟随默认代理', key: 'default' },
  { label: '强制直连', key: 'direct' },
]

// 菜单使用明确的选项键，跟随默认代理时仍保存为空值。
function lineProxyMode(line: SourceLine): string {
  return (line.proxyUrl || '').trim().toLowerCase() === 'direct' ? 'direct' : 'default'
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
    return
  }
  const next: SourceLine[] = [
    ...cur,
    { id: makeLineId(), name: `线路 ${cur.length + 1}`, url: '' },
  ]
  emit('update:lines', next)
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

function moveLine(index: number, delta: number) {
  const target = index + delta
  if (target < 0 || target >= lines.value.length) return
  const next = [...lines.value]
  const [moved] = next.splice(index, 1)
  next.splice(target, 0, moved)
  emit('update:lines', next)
}

function removeLine(index: number) {
  const next = lines.value.filter((_, idx) => idx !== index)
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
    { label: '上移', key: 'up', disabled: index === 0 },
    { label: '下移', key: 'down', disabled: index === lines.value.length - 1 },
    { label: '移除线路', key: 'remove' },
  ]
}

// 复用原有排序与移除逻辑，保留激活线路的同步行为。
function handleLineMenuSelect(index: number, key: string) {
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
  <div class="lines-box">
    <div class="lines-head">
      <span class="lines-title">多线路管理</span>
      <div class="lines-head-actions">
        <NButton
          v-if="lines.length > 0"
          size="tiny"
          quaternary
          :loading="probing"
          @click="handleProbeAll"
        >
          <template #icon><NIcon><SpeedometerOutline /></NIcon></template>
          全部测速
        </NButton>
        <NButton size="tiny" secondary @click="addLine">
          <template #icon><NIcon><AddOutline /></NIcon></template>
          {{ lines.length > 0 ? '添加线路' : '配置多线路' }}
        </NButton>
      </div>
      <span v-if="lines.length === 0" class="lines-desc">为同一服务器添加内网、公网或反代地址</span>
    </div>

    <div v-if="lines.length > 0" class="lines-list">
      <div
        v-for="(line, idx) in lines"
        :key="line.id"
        class="line-row"
        :class="{ active: line.id === source.activeLineId }"
      >
        <button
          type="button"
          class="line-radio-btn"
          :class="{ active: line.id === source.activeLineId }"
          :title="line.id === source.activeLineId ? '当前激活线路' : '设为当前线路'"
          :aria-pressed="line.id === source.activeLineId"
          @click="selectActive(line)"
        >
          <NIcon :size="16">
            <CheckmarkCircle v-if="line.id === source.activeLineId" />
            <RadioButtonOffOutline v-else />
          </NIcon>
        </button>

        <input
          class="line-input line-name-input"
          :value="line.name"
          placeholder="线路名"
          aria-label="线路名称"
          @input="updateLine(idx, { name: ($event.target as HTMLInputElement).value })"
        >

        <!-- 名称和地址可直接编辑，只有悬停或聚焦时显示输入框。 -->
        <input
          class="line-input line-url-input"
          :value="line.url"
          :class="{ 'is-duplicate': duplicateLineIds.has(line.id) }"
          placeholder="https://line.example.com:8096"
          aria-label="线路地址"
          inputmode="url"
          spellcheck="false"
          @input="updateLine(idx, { url: ($event.target as HTMLInputElement).value })"
        >

        <span
          v-if="duplicateLineIds.has(line.id)"
          class="line-ping is-mid"
          title="与上方线路地址重复，保存时将自动去重"
        >
          重复
        </span>
        <span
          v-else-if="probeMap[line.id]"
          class="line-ping"
          :class="latencyClass(probeMap[line.id])"
          :title="probeMap[line.id].error || `${probeMap[line.id].latencyMs} ms`"
        >
          {{ probeMap[line.id].ok ? `${probeMap[line.id].latencyMs} ms` : '不可达' }}
        </span>

        <NDropdown
          trigger="click"
          placement="bottom-end"
          :value="lineProxyMode(line)"
          :options="proxyModeOptions"
          @select="(key: string) => updateLine(idx, { proxyUrl: key === 'direct' ? 'direct' : '' })"
        >
          <button type="button" class="line-button line-proxy-btn" aria-haspopup="menu">
            {{ lineProxyMode(line) === 'direct' ? '强制直连' : '默认代理' }}
            <NIcon :size="11"><ChevronDownOutline /></NIcon>
          </button>
        </NDropdown>

        <NDropdown
          trigger="click"
          placement="bottom-end"
          :options="lineMenuOptions(idx)"
          @select="(key: string) => handleLineMenuSelect(idx, key)"
        >
          <button
            type="button"
            class="line-button line-menu-btn"
            title="线路操作"
            aria-label="线路操作"
            aria-haspopup="menu"
          >
            <NIcon :size="16"><EllipsisHorizontal /></NIcon>
          </button>
        </NDropdown>

      </div>
    </div>
    <div v-if="lines.length > 1" class="lines-failover-row">
      <span class="lines-failover-label">故障时自动切到最快可用备用线路</span>
      <NSwitch
        size="small"
        aria-label="故障时自动切到最快可用备用线路"
        :value="Boolean(source.autoFailover)"
        @update:value="(v: boolean) => emit('update:autoFailover', v)"
      />
    </div>
  </div>
</template>

<style scoped>
.lines-box {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 10px 12px 8px;
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
}

.lines-head {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 4px 8px;
}

.lines-title {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
}

.lines-desc {
  grid-column: 1 / -1;
  font-size: 11px;
  color: var(--ink-muted);
}

.lines-head-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.lines-list {
  border-top: 1px solid var(--border-subtle);
}

.line-row {
  display: grid;
  grid-template-columns: 22px minmax(0, 1fr) auto auto 24px;
  align-items: center;
  gap: 0 4px;
  padding: 5px 0;
  border-bottom: 1px solid var(--border-subtle);
}

.line-row.active .line-name-input {
  color: var(--accent);
}

.line-radio-btn {
  grid-area: 1 / 1;
  width: 22px;
  height: 24px;
  padding: 0;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
}

.line-radio-btn.active {
  color: var(--accent);
}

.line-input {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
  height: 24px;
  padding: 0 4px;
  border: 1px solid transparent;
  border-radius: 5px;
  background: transparent;
  color: var(--ink-primary);
  font: inherit;
}

.line-input::placeholder {
  color: var(--ink-muted);
}

.line-input:hover {
  background: var(--bg-nav-hover);
}

.line-input:focus {
  background: var(--bg-nav-hover);
  outline: 1px solid var(--accent);
  outline-offset: -1px;
}

.line-name-input {
  grid-area: 1 / 2;
  font-size: 13px;
  font-weight: 600;
}

.line-url-input {
  grid-area: 2 / 2 / 3 / -1;
  font-size: 12px;
  color: var(--ink-secondary);
}

.line-url-input.is-duplicate {
  color: #eab308;
}

.line-ping {
  grid-area: 1 / 3;
  text-align: right;
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.line-ping.is-fast {
  color: #22b784;
}

.line-ping.is-mid {
  color: #eab308;
}

.line-ping.is-slow,
.line-ping.is-err {
  color: #f87171;
}

.line-button {
  min-height: 24px;
  border-radius: 6px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.line-proxy-btn {
  grid-area: 1 / 4;
  gap: 4px;
  padding: 0 4px;
  font-size: 11px;
  white-space: nowrap;
}

.line-menu-btn {
  grid-area: 1 / 5;
  width: 24px;
  padding: 0;
}

.line-button:hover,
.line-button:focus-visible {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.lines-failover-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding-top: 2px;
}

.lines-failover-label {
  font-size: 12px;
  color: var(--ink-secondary);
}

.lines-failover-row :deep(.n-switch) {
  flex-shrink: 0;
}
</style>
