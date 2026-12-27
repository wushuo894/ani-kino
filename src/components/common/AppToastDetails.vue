<script setup lang="ts">
import { onMounted, ref, shallowRef } from 'vue'
import { refAutoReset, useEventListener, useMutationObserver } from '@vueuse/core'
import { NIcon, NModal } from 'naive-ui'
import {
  CheckmarkOutline,
  CloseOutline,
  CopyOutline,
  DocumentTextOutline,
} from '@vicons/ionicons5'
import { useCopy } from '../../composables/useCopy'

const stack = shallowRef<HTMLElement | null>(null)
const fullText = ref('')
const copyState = refAutoReset<'' | 'ok' | 'fail'>('', 1800)
const { copyText } = useCopy()

// 先按没有按钮时的宽度测量，仅当正文确实超过两行才添加入口。
function syncDetailsButtons() {
  for (const message of stack.value?.querySelectorAll('.n-message') ?? []) {
    const content = message.querySelector<HTMLElement>('.n-message__content')
    if (!content) continue
    let button = message.querySelector<HTMLButtonElement>('.app-toast-details-button')
    if (button) button.hidden = true
    if (content.scrollHeight <= content.clientHeight + 1) continue

    if (!button) {
      button = document.createElement('button')
      button.type = 'button'
      button.className = 'app-toast-details-button'
      button.textContent = '查看全文'
      button.setAttribute('aria-haspopup', 'dialog')
      // 保存正文快照，吐司自动消失后弹窗仍可阅读和复制。
      button.onclick = () => {
        fullText.value = content.textContent ?? ''
        copyState.value = ''
      }
      content.after(button)
    }
    button.hidden = false
  }
}

// 消息栈挂载到 body，仅在有消息时存在。单独监听栈内更新和窗口宽度变化。
function findMessageStack() {
  const next = document.body.querySelector<HTMLElement>('.app-toast-stack')
  if (next === stack.value) return
  stack.value = next
  syncDetailsButtons()
}

// 复制弹窗里的原文，沿用应用的桌面剪贴板回退。
async function copyFullText() {
  copyState.value = (await copyText(fullText.value)) ? 'ok' : 'fail'
}

function closeModal() {
  fullText.value = ''
}

onMounted(findMessageStack)
useMutationObserver(document.body, findMessageStack, { childList: true })
useMutationObserver(stack, syncDetailsButtons, { childList: true, subtree: true, characterData: true })
useEventListener(window, 'resize', syncDetailsButtons)
</script>

<template>
  <NModal
    :show="Boolean(fullText)"
    :z-index="6100"
    :mask-closable="true"
    @update:show="(show) => { if (!show) closeModal() }"
  >
    <div class="toast-details-sheet" role="dialog" aria-modal="true" aria-labelledby="toast-details-title">
      <header class="td-head">
        <div class="td-head-main">
          <span class="td-head-icon" aria-hidden="true">
            <NIcon :size="16"><DocumentTextOutline /></NIcon>
          </span>
          <div class="td-head-text">
            <h3 id="toast-details-title">消息全文</h3>
            <p>完整提示内容，可直接划选或一键复制</p>
          </div>
        </div>
        <button type="button" class="td-close-btn" aria-label="关闭" @click="closeModal">
          <NIcon :size="16"><CloseOutline /></NIcon>
        </button>
      </header>

      <div class="td-body">
        <p class="td-text selectable-text" tabindex="0">{{ fullText }}</p>
      </div>

      <footer class="td-foot">
        <span class="td-meta" role="status">
          <template v-if="copyState === 'ok'">已复制到剪贴板</template>
          <template v-else-if="copyState === 'fail'">复制失败，请手动选中复制</template>
          <template v-else>共 {{ fullText.length }} 字</template>
        </span>
        <div class="td-actions">
          <button type="button" class="td-btn ghost" @click="closeModal">关闭</button>
          <button type="button" class="td-btn primary" :class="{ 'is-copied': copyState === 'ok' }" @click="copyFullText">
            <NIcon :size="14">
              <CheckmarkOutline v-if="copyState === 'ok'" />
              <CopyOutline v-else />
            </NIcon>
            <span>{{ copyState === 'ok' ? '已复制' : '复制全文' }}</span>
          </button>
        </div>
      </footer>
    </div>
  </NModal>
</template>

<style scoped>
.toast-details-sheet {
  width: min(540px, calc(100vw - 32px));
  padding: 20px 20px 18px;
  border-radius: 18px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface-strong, var(--bg-surface));
  backdrop-filter: blur(26px) saturate(150%);
  -webkit-backdrop-filter: blur(26px) saturate(150%);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.34);
  color: var(--ink-primary);
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.td-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.td-head-main {
  display: flex;
  align-items: center;
  gap: 11px;
  min-width: 0;
}

.td-head-icon {
  width: 34px;
  height: 34px;
  border-radius: 10px;
  background: var(--accent-soft);
  border: 1px solid var(--accent-border);
  color: var(--accent);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.td-head-text {
  min-width: 0;
}

.td-head-text h3 {
  margin: 0;
  font-size: 15.5px;
  font-weight: 700;
  line-height: 1.25;
  color: var(--ink-primary);
}

.td-head-text p {
  margin: 3px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
}

.td-close-btn {
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: 1px solid transparent;
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.td-close-btn:hover {
  background: color-mix(in srgb, var(--ink-primary) 12%, transparent);
  color: var(--ink-primary);
}

.td-body {
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  padding: 13px 14px;
}

.td-text {
  max-height: 52vh;
  margin: 0;
  overflow: auto;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
  font-size: 13px;
  line-height: 1.68;
  color: var(--ink-primary);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.td-text:focus-visible {
  outline: none;
}

.td-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.td-meta {
  font-size: 12px;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

.td-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.td-btn {
  height: 32px;
  padding: 0 14px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  font-size: 12.5px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  transition: all 0.15s ease;
}

.td-btn.ghost {
  background: transparent;
  color: var(--ink-secondary);
}

.td-btn.ghost:hover {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.td-btn.primary {
  border-color: var(--accent-border);
  background: var(--accent);
  color: #fff;
}

.td-btn.primary:hover {
  filter: brightness(1.06);
}

.td-btn.primary.is-copied {
  border-color: rgba(16, 185, 129, 0.35);
  background: #10b981;
}
</style>
