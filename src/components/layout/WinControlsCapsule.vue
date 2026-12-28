<script setup lang="ts">
import { windowMaximized as maximized } from '../../composables/useWindowFrame'
import { currentWindow } from 'mygo-runtime'
import { App as Backend } from '../../mygo'

defineProps<{
  dark?: boolean
  playerMode?: boolean
}>()

function handleMinimize() {
  void currentWindow.minimize().catch(() => {})
}

// 主页面与播放页的按钮均由原生窗口事件更新图标与状态。
function handleToggleMaximize() {
  void Backend.windowToggleMaximize().catch(() => {})
}

function handleClose() {
  void currentWindow.close().catch(() => {})
}
</script>

<template>
  <div
    class="win-ctrl-capsule"
    :class="{ 'is-dark': dark || playerMode, 'is-player': playerMode }"
    role="group"
    aria-label="窗口控制"
  >
    <button type="button" class="win-ctrl-btn" title="最小化" @click="handleMinimize">
      <svg viewBox="0 0 12 12" width="11" height="11" fill="none" stroke="currentColor" stroke-width="1.35">
        <line x1="2" y1="6" x2="10" y2="6" stroke-linecap="round" />
      </svg>
    </button>
    <button
      type="button"
      class="win-ctrl-btn"
      :title="maximized ? '向下还原' : '最大化'"
      @click="handleToggleMaximize"
    >
      <svg
        v-if="!maximized"
        viewBox="0 0 12 12"
        width="10.5"
        height="10.5"
        fill="none"
        stroke="currentColor"
        stroke-width="1.25"
      >
        <rect x="2" y="2" width="8" height="8" rx="1.5" />
      </svg>
      <svg
        v-else
        viewBox="0 0 12 12"
        width="10.5"
        height="10.5"
        fill="none"
        stroke="currentColor"
        stroke-width="1.2"
      >
        <rect x="1.8" y="3.4" width="6.6" height="6.6" rx="1.2" />
        <path d="M3.6 3.4V2.4c0-.66.54-1.2 1.2-1.2h4.8c.66 0 1.2.54 1.2 1.2v4.8c0 .66-.54 1.2-1.2 1.2H8.4" />
      </svg>
    </button>
    <button type="button" class="win-ctrl-btn close" title="关闭" @click="handleClose">
      <svg viewBox="0 0 12 12" width="10.5" height="10.5" fill="none" stroke="currentColor" stroke-width="1.4">
        <line x1="2.5" y1="2.5" x2="9.5" y2="9.5" stroke-linecap="round" />
        <line x1="9.5" y1="2.5" x2="2.5" y2="9.5" stroke-linecap="round" />
      </svg>
    </button>
  </div>
</template>

<style scoped>
.win-ctrl-capsule {
  display: inline-flex;
  align-items: center;
  height: 36px;
  padding: 3px;
  gap: 2px;
  border-radius: 999px;
  background: var(--bg-glass-pill, rgba(255, 255, 255, 0.72));
  border: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
  backdrop-filter: blur(22px);
  -webkit-backdrop-filter: blur(22px);
  --app-region: no-drag;
}

.win-ctrl-capsule.is-player {
  background: var(--bg-capsule-player, rgba(20, 26, 38, 0.56));
  border-color: rgba(255, 255, 255, 0.14);
}

.win-ctrl-btn {
  width: 30px;
  height: 28px;
  border: none;
  border-radius: 999px;
  background: transparent;
  color: var(--ink-primary, #141923);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease;
}

.win-ctrl-capsule.is-player .win-ctrl-btn {
  color: rgba(255, 255, 255, 0.9);
}

.win-ctrl-btn:hover {
  background: var(--bg-nav-hover, rgba(15, 23, 42, 0.08));
}

.win-ctrl-capsule.is-dark .win-ctrl-btn:hover,
.win-ctrl-capsule.is-player .win-ctrl-btn:hover {
  background: rgba(255, 255, 255, 0.14);
}

.win-ctrl-btn.close:hover {
  background: rgba(239, 68, 68, 0.88);
  color: #ffffff;
}
</style>
