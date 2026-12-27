<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NIcon, NInput, NSwitch, NSelect, useMessage } from 'naive-ui'
import {
  AddOutline,
  ArrowDownOutline,
  ArrowUpOutline,
  CheckmarkCircle,
  RadioButtonOffOutline,
  SpeedometerOutline,
  TrashOutline,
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
  { label: '跟随默认', value: '' },
  { label: '强制直连', value: 'direct' },
]

function lineProxyMode(line: SourceLine): string {
  return (line.proxyUrl || '').trim().toLowerCase() === 'direct' ? 'direct' : ''
}

function normalizeLineURL(raw?: string): string {
  return (raw || '').trim().replace(/\/+$/, '').toLowerCase()
}

// 标记重复的线路 URL（忽略末尾斜杠与大小写），保存时后端也会自动去重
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
      <div class="lines-head-left">
        <span class="lines-title">多线路管理（可选）</span>
        <span class="lines-desc">为同一服务器配置内网/公网/反代线路，支持一键切换与播放中无缝热切</span>
      </div>
      <div class="lines-head-actions">
        <NButton
          v-if="lines.length > 0"
          size="tiny"
          secondary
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
          @click="selectActive(line)"
        >
          <NIcon :size="16">
            <CheckmarkCircle v-if="line.id === source.activeLineId" />
            <RadioButtonOffOutline v-else />
          </NIcon>
        </button>

        <NInput
          class="line-name-input"
          size="small"
          :value="line.name"
          placeholder="线路名"
          @update:value="(v: string) => updateLine(idx, { name: v })"
        />

        <NInput
          class="line-url-input"
          size="small"
          :status="duplicateLineIds.has(line.id) ? 'warning' : undefined"
          :value="line.url"
          placeholder="https://line.example.com:8096"
          @update:value="(v: string) => updateLine(idx, { url: v })"
        />

        <NSelect
          class="line-proxy-select"
          size="small"
          :value="lineProxyMode(line)"
          :options="proxyModeOptions"
          :consistent-menu-width="false"
          @update:value="(v: string) => updateLine(idx, { proxyUrl: v })"
        />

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
          {{ probeMap[line.id].ok ? `${probeMap[line.id].latencyMs}ms` : '不可达' }}
        </span>

        <div class="line-ops">
          <button
            type="button"
            class="line-op-btn"
            title="上移"
            :disabled="idx === 0"
            @click="moveLine(idx, -1)"
          >
            <NIcon :size="13"><ArrowUpOutline /></NIcon>
          </button>
          <button
            type="button"
            class="line-op-btn"
            title="下移"
            :disabled="idx === lines.length - 1"
            @click="moveLine(idx, 1)"
          >
            <NIcon :size="13"><ArrowDownOutline /></NIcon>
          </button>
          <button
            type="button"
            class="line-op-btn danger"
            title="移除线路"
            @click="removeLine(idx)"
          >
            <NIcon :size="13"><TrashOutline /></NIcon>
          </button>
        </div>
      </div>
    </div>
    <div v-if="lines.length > 1" class="lines-failover-row">
      <div class="lines-failover-text">
        <span class="lines-failover-label">线路故障自动回退</span>
        <span class="lines-failover-desc">当前线路连接失败或超时时，自动测速切至最快可用备用线路</span>
      </div>
      <NSwitch
        size="small"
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
  gap: 8px;
  padding: 10px 12px;
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-surface) 70%, transparent);
}

.lines-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.lines-head-left {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.lines-title {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
}

.lines-desc {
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
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.line-row {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 5px 6px;
  border-radius: 9px;
  border: 1px solid transparent;
  background: var(--bg-nav-hover);
}

.line-row.active {
  border-color: color-mix(in srgb, var(--accent) 45%, transparent);
  background: color-mix(in srgb, var(--accent) 8%, var(--bg-nav-hover));
}

.line-radio-btn {
  width: 24px;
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

.line-name-input {
  width: 106px;
  flex-shrink: 0;
}

.line-url-input {
  flex: 1;
  min-width: 0;
}

.line-proxy-select {
  width: 92px;
  flex-shrink: 0;
}

.line-ping {
  min-width: 44px;
  text-align: right;
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  flex-shrink: 0;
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

.line-ops {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
}

.line-op-btn {
  width: 22px;
  height: 22px;
  border-radius: 6px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.line-op-btn:hover:not(:disabled) {
  background: var(--bg-surface);
  color: var(--ink-primary);
}

.line-op-btn.danger:hover:not(:disabled) {
  color: #f87171;
}

.line-op-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.lines-failover-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding-top: 8px;
  margin-top: 2px;
  border-top: 1px dashed var(--border-subtle);
}

.lines-failover-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.lines-failover-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-primary);
}

.lines-failover-desc {
  font-size: 11px;
  color: var(--ink-muted);
}
</style>
