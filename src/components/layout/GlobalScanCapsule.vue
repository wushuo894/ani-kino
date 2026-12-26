<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { NIcon, NPopover } from 'naive-ui'
import {
  AlertCircleOutline,
  CheckmarkCircleOutline,
  StopCircleOutline,
} from '@vicons/ionicons5'
import type { ScanProgress } from '../../mygo'
import SourceTypeIcon from '../common/SourceTypeIcon.vue'

const props = defineProps<{
  tasks: ScanProgress[]
  isDark: boolean
}>()

const emit = defineEmits<{
  cancel: [sourceId: string]
  clearFinished: []
}>()

const popoverOpen = ref(false)
const recentlyDoneVisible = ref(false)
let doneHideTimer: ReturnType<typeof setTimeout> | null = null

const runningTasks = computed(() => props.tasks.filter((t) => t.running))
const errorTasks = computed(() => props.tasks.filter((t) => !t.running && t.stage === 'error'))
const finishedTasks = computed(() => props.tasks.filter((t) => !t.running))

const hasRunning = computed(() => runningTasks.value.length > 0)
const hasError = computed(() => errorTasks.value.length > 0)

watch(
  () => [runningTasks.value.length, finishedTasks.value.length, props.tasks.map((t) => `${t.sourceId}:${t.stage}:${t.updatedAt}`).join('|')],
  ([runCount], [prevRunCount]) => {
    if (doneHideTimer) {
      clearTimeout(doneHideTimer)
      doneHideTimer = null
    }
    if ((runCount as number) > 0) {
      recentlyDoneVisible.value = false
      return
    }
    if ((prevRunCount as number) > 0 && finishedTasks.value.length > 0) {
      recentlyDoneVisible.value = true
      doneHideTimer = setTimeout(() => {
        if (!popoverOpen.value) {
          recentlyDoneVisible.value = false
        }
      }, 4500)
    }
  },
)

watch(popoverOpen, (open) => {
  if (!open && !hasRunning.value && !hasError.value && recentlyDoneVisible.value) {
    if (doneHideTimer) clearTimeout(doneHideTimer)
    doneHideTimer = setTimeout(() => {
      recentlyDoneVisible.value = false
    }, 1800)
  }
})

onBeforeUnmount(() => {
  if (doneHideTimer) clearTimeout(doneHideTimer)
})

const shouldShowCapsule = computed(
  () => hasRunning.value || hasError.value || recentlyDoneVisible.value || (popoverOpen.value && props.tasks.length > 0),
)

// 计算顶栏环形进度：多任务取平均，单任务取精确值，无总数时返回 -1（旋转不定态）
const aggregatePercent = computed(() => {
  if (!hasRunning.value) return hasError.value ? -1 : 100
  const withPct = runningTasks.value.filter((t) => t.percent >= 0)
  if (withPct.length === 0) return -1
  const sum = withPct.reduce((acc, t) => acc + t.percent, 0)
  return Math.round(sum / withPct.length)
})

const RING_CIRCUMFERENCE = 2 * Math.PI * 6.5
const ringDashOffset = computed(() => {
  const p = aggregatePercent.value
  if (p < 0) return RING_CIRCUMFERENCE * 0.72
  return RING_CIRCUMFERENCE * (1 - Math.min(100, Math.max(0, p)) / 100)
})

const capsuleLabel = computed(() => {
  if (hasRunning.value) {
    if (runningTasks.value.length > 1) {
      return aggregatePercent.value >= 0
        ? `${runningTasks.value.length} 项刮削 · ${aggregatePercent.value}%`
        : `${runningTasks.value.length} 项扫描中`
    }
    const cur = runningTasks.value[0]
    if (cur.stage === 'saving') return '写入索引...'
    if (cur.total > 0) return `刮削 ${cur.done}/${cur.total}`
    return cur.items > 0 ? `扫描 ${cur.items} 部` : '扫描中...'
  }
  if (hasError.value) return '刮削异常'
  return '刮削完成'
})

function stageLabel(t: ScanProgress): string {
  switch (t.stage) {
    case 'scanning':
      return '扫描目录'
    case 'scraping':
      return 'TMDB 刮削'
    case 'saving':
      return '写入索引'
    case 'done':
      return '已完成'
    case 'canceled':
      return '已停止'
    case 'error':
      return '失败'
    default:
      return t.running ? '进行中' : '已完成'
  }
}

function handleClearFinished() {
  emit('clearFinished')
  if (!hasRunning.value) {
    recentlyDoneVisible.value = false
    popoverOpen.value = false
  }
}
</script>

<template>
  <Transition name="scan-pill-fade">
    <NPopover
      v-if="shouldShowCapsule"
      v-model:show="popoverOpen"
      raw
      trigger="click"
      placement="bottom-end"
      :show-arrow="false"
      :offset="8"
      :style="{ padding: 0, background: 'transparent', boxShadow: 'none' }"
    >
      <template #trigger>
        <button
          type="button"
          class="scan-capsule"
          :class="{
            'is-dark': isDark,
            'is-running': hasRunning,
            'is-error': !hasRunning && hasError,
            'is-done': !hasRunning && !hasError,
            open: popoverOpen,
          }"
          title="查看扫描与刮削进度"
        >
          <span v-if="hasRunning" class="ring-wrap" :class="{ indeterminate: aggregatePercent < 0 }">
            <svg width="16" height="16" viewBox="0 0 16 16">
              <circle class="ring-track" cx="8" cy="8" r="6.5" fill="none" stroke-width="1.8" />
              <circle
                class="ring-fill"
                cx="8"
                cy="8"
                r="6.5"
                fill="none"
                stroke-width="1.8"
                stroke-linecap="round"
                :stroke-dasharray="RING_CIRCUMFERENCE"
                :stroke-dashoffset="ringDashOffset"
              />
            </svg>
          </span>
          <NIcon v-else-if="hasError" :size="15" class="status-icon err">
            <AlertCircleOutline />
          </NIcon>
          <NIcon v-else :size="15" class="status-icon ok">
            <CheckmarkCircleOutline />
          </NIcon>

          <span class="scan-capsule-text">{{ capsuleLabel }}</span>
        </button>
      </template>

      <div class="scan-popover" :class="isDark ? 'is-dark' : 'is-light'">
        <div class="sp-head">
          <div class="sp-head-left">
            <span class="sp-title">扫描与刮削状态</span>
            <span v-if="hasRunning" class="sp-count-badge">{{ runningTasks.length }} 进行中</span>
          </div>
          <button
            v-if="finishedTasks.length > 0"
            type="button"
            class="sp-clear-btn"
            @click="handleClearFinished"
          >
            清空已完成
          </button>
        </div>

        <div class="sp-list">
          <div v-for="t in tasks" :key="t.sourceId" class="sp-item">
            <div class="sp-item-top">
              <SourceTypeIcon :type="t.sourceType || 'local'" :size="24" :radius="7" />
              <div class="sp-item-meta">
                <div class="sp-item-name" :title="t.sourceName || t.sourceId">
                  {{ t.sourceName || '本地媒体库' }}
                </div>
                <span class="sp-stage" :class="`st-${t.stage || (t.running ? 'scanning' : 'done')}`">
                  {{ stageLabel(t) }}
                </span>
              </div>

              <button
                v-if="t.running"
                type="button"
                class="sp-stop-btn"
                title="停止当前扫描/刮削（已刮削条目仍会保存）"
                @click="emit('cancel', t.sourceId)"
              >
                <NIcon :size="13"><StopCircleOutline /></NIcon>
                <span>停止</span>
              </button>
              <span v-else-if="t.percent >= 0 && t.stage === 'done'" class="sp-pct">100%</span>
            </div>

            <div v-if="t.running" class="sp-bar-track">
              <div
                class="sp-bar-fill"
                :class="{ indeterminate: t.percent < 0 }"
                :style="t.percent >= 0 ? { width: `${Math.max(4, Math.round(t.percent))}%` } : undefined"
              />
            </div>

            <div class="sp-msg" :class="{ 'is-err': t.stage === 'error' }" :title="t.lastError || t.message">
              {{ t.lastError ? `${t.message}：${t.lastError}` : t.message }}
            </div>
          </div>
        </div>
      </div>
    </NPopover>
  </Transition>
</template>

<style scoped>
.scan-capsule {
  height: 36px;
  padding: 0 12px 0 10px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.62);
  background: var(--bg-capsule, rgba(255, 255, 255, 0.56));
  backdrop-filter: blur(22px) saturate(160%);
  -webkit-backdrop-filter: blur(22px) saturate(160%);
  color: #1e293b;
  box-shadow: 0 6px 20px rgba(15, 23, 42, 0.08);
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  pointer-events: auto;
  --app-region: no-drag;
  -webkit-app-region: no-drag;
  transition: background 0.18s ease, border-color 0.18s ease, transform 0.18s ease;
}

.scan-capsule:hover,
.scan-capsule.open {
  background: rgba(255, 255, 255, 0.8);
}

.scan-capsule.is-dark {
  border-color: rgba(255, 255, 255, 0.14);
  background: var(--bg-capsule, rgba(15, 20, 30, 0.44));
  color: #f8fafc;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.22);
}

.scan-capsule.is-dark:hover,
.scan-capsule.is-dark.open {
  background: rgba(15, 20, 30, 0.68);
  border-color: rgba(255, 255, 255, 0.24);
}

.scan-capsule.is-running {
  border-color: color-mix(in srgb, var(--accent) 42%, transparent);
}

.scan-capsule.is-error {
  border-color: rgba(248, 113, 113, 0.45);
}

.scan-capsule-text {
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.ring-wrap {
  width: 16px;
  height: 16px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  transform: rotate(-90deg);
}

.ring-wrap.indeterminate {
  animation: scan-ring-spin 1s linear infinite;
}

.ring-track {
  stroke: rgba(148, 163, 184, 0.28);
}

.ring-fill {
  stroke: var(--accent, #818cf8);
  transition: stroke-dashoffset 0.22s ease;
}

.status-icon.ok {
  color: #22c55e;
}

.status-icon.err {
  color: #f87171;
}

@keyframes scan-ring-spin {
  from {
    transform: rotate(-90deg);
  }
  to {
    transform: rotate(270deg);
  }
}

/* 定制毛玻璃任务浮层 */
.scan-popover {
  width: 340px;
  max-width: 90vw;
  border-radius: 16px;
  padding: 12px 14px;
  backdrop-filter: blur(28px) saturate(170%);
  -webkit-backdrop-filter: blur(28px) saturate(170%);
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.scan-popover.is-dark {
  background: var(--bg-floating-popover, rgba(16, 21, 33, 0.88));
  border: 1px solid rgba(255, 255, 255, 0.12);
  box-shadow: 0 20px 50px rgba(0, 0, 0, 0.48);
  color: #f1f5f9;
}

.scan-popover.is-light {
  background: var(--bg-floating-popover, rgba(255, 255, 255, 0.9));
  border: 1px solid rgba(15, 23, 42, 0.1);
  box-shadow: 0 18px 44px rgba(15, 23, 42, 0.16);
  color: #0f172a;
}

.sp-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-bottom: 8px;
  border-bottom: 1px solid color-mix(in srgb, currentColor 10%, transparent);
}

.sp-head-left {
  display: flex;
  align-items: center;
  gap: 7px;
}

.sp-title {
  font-size: 13px;
  font-weight: 700;
}

.sp-count-badge {
  padding: 1px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  color: var(--accent, #818cf8);
  background: color-mix(in srgb, var(--accent, #818cf8) 16%, transparent);
}

.sp-clear-btn {
  border: none;
  background: transparent;
  color: var(--ink-muted, #94a3b8);
  font-size: 11.5px;
  cursor: pointer;
  padding: 2px 6px;
  border-radius: 6px;
}

.sp-clear-btn:hover {
  background: color-mix(in srgb, currentColor 8%, transparent);
  color: inherit;
}

.sp-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-height: 300px;
  overflow-y: auto;
}

.sp-item {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 9px 10px;
  border-radius: 11px;
  background: color-mix(in srgb, currentColor 5%, transparent);
}

.sp-item-top {
  display: flex;
  align-items: center;
  gap: 9px;
}

.sp-item-meta {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 6px;
}

.sp-item-name {
  font-size: 12.5px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sp-stage {
  flex-shrink: 0;
  padding: 1px 6px;
  border-radius: 5px;
  font-size: 10.5px;
  font-weight: 600;
}

.sp-stage.st-scanning,
.sp-stage.st-scraping,
.sp-stage.st-saving {
  color: var(--accent, #818cf8);
  background: color-mix(in srgb, var(--accent, #818cf8) 16%, transparent);
}

.sp-stage.st-done {
  color: #22c55e;
  background: rgba(34, 197, 94, 0.14);
}

.sp-stage.st-canceled {
  color: #fbbf24;
  background: rgba(251, 191, 36, 0.14);
}

.sp-stage.st-error {
  color: #f87171;
  background: rgba(248, 113, 113, 0.15);
}

.sp-stop-btn {
  flex-shrink: 0;
  height: 24px;
  padding: 0 8px;
  border-radius: 7px;
  border: 1px solid rgba(248, 113, 113, 0.35);
  background: rgba(248, 113, 113, 0.12);
  color: #f87171;
  font-size: 11px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
}

.sp-stop-btn:hover {
  background: rgba(248, 113, 113, 0.22);
}

.sp-pct {
  font-size: 11px;
  font-weight: 600;
  color: #22c55e;
  font-variant-numeric: tabular-nums;
}

.sp-bar-track {
  height: 3px;
  border-radius: 999px;
  background: color-mix(in srgb, currentColor 12%, transparent);
  overflow: hidden;
}

.sp-bar-fill {
  height: 100%;
  border-radius: 999px;
  background: linear-gradient(90deg, var(--accent, #818cf8), #38bdf8);
  transition: width 0.22s ease;
}

.sp-bar-fill.indeterminate {
  width: 38%;
  animation: sp-slide 1.25s ease-in-out infinite;
}

@keyframes sp-slide {
  0% {
    transform: translateX(-110%);
  }
  100% {
    transform: translateX(300%);
  }
}

.sp-msg {
  font-size: 11.5px;
  line-height: 1.45;
  opacity: 0.78;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sp-msg.is-err {
  color: #f87171;
  opacity: 1;
}

.scan-pill-fade-enter-active,
.scan-pill-fade-leave-active {
  transition: opacity 0.2s ease, transform 0.2s ease;
}

.scan-pill-fade-enter-from,
.scan-pill-fade-leave-to {
  opacity: 0;
  transform: translateY(-4px) scale(0.96);
}
</style>
