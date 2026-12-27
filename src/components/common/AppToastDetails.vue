<script setup lang="ts">
import { onMounted, ref, shallowRef } from 'vue'
import { useEventListener, useMutationObserver } from '@vueuse/core'
import { NButton, NModal, NSpace } from 'naive-ui'
import { useCopy } from '../../composables/useCopy'

const stack = shallowRef<HTMLElement | null>(null)
const fullText = ref('')
const copyStatus = ref('')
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
        copyStatus.value = ''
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
  copyStatus.value = await copyText(fullText.value) ? '已复制' : '复制失败'
}

onMounted(findMessageStack)
useMutationObserver(document.body, findMessageStack, { childList: true })
useMutationObserver(stack, syncDetailsButtons, { childList: true, subtree: true, characterData: true })
useEventListener(window, 'resize', syncDetailsButtons)
</script>

<template>
  <NModal
    :show="Boolean(fullText)"
    preset="card"
    title="消息全文"
    :z-index="6100"
    class="toast-details-modal"
    @update:show="show => { if (!show) fullText = '' }"
  >
    <p class="toast-details-text selectable-text" tabindex="0">{{ fullText }}</p>
    <template #footer>
      <NSpace justify="end" align="center">
        <span v-if="copyStatus" class="toast-copy-status" role="status">{{ copyStatus }}</span>
        <NButton size="small" @click="copyFullText">复制全文</NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.toast-details-modal {
  width: min(580px, calc(100vw - 32px));
}

.toast-details-text {
  max-height: 55vh;
  margin: 0;
  overflow: auto;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

.toast-copy-status {
  color: var(--ink-secondary);
  font-size: 13px;
}
</style>
