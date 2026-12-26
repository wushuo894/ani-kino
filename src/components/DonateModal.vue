<script setup lang="ts">
import { onKeyStroke } from '@vueuse/core'
import { NIcon, useMessage } from 'naive-ui'
import { CloseOutline, SparklesOutline } from '@vicons/ionicons5'
import { App as Backend } from '../mygo'

const props = defineProps<{
  show: boolean
  watchedEpisodes: number
}>()

const emit = defineEmits<{
  'update:show': [val: boolean]
}>()

const message = useMessage()

function closeWithAction(action: 'support' | 'later') {
  emit('update:show', false)
  void Backend.recordDonatePromptAction(action).catch(() => {})
}

function handleSupport() {
  void Backend.openExternalURL('https://ifdian.net/a/wushuo894')
  closeWithAction('support')
  message.success('感谢你的支持，祝追番愉快！')
}

function handleLater() {
  closeWithAction('later')
}

onKeyStroke('Escape', () => {
  if (props.show) {
    handleLater()
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="donate-fade">
      <div v-if="show" class="donate-backdrop" @click.self="handleLater">
        <div class="donate-modal" role="dialog" aria-modal="true" aria-labelledby="donate-modal-title">
          <button
            type="button"
            class="donate-close-btn"
            title="下次再说"
            @click="handleLater"
          >
            <NIcon :size="16"><CloseOutline /></NIcon>
          </button>

          <div class="donate-hero">
            <div class="donate-logo-glow">
              <img src="/favicon.svg" alt="AniKino" class="donate-logo" draggable="false" />
            </div>

            <div v-if="watchedEpisodes > 0" class="donate-milestone-pill">
              <NIcon :size="13"><SparklesOutline /></NIcon>
              <span>已陪伴你看完 {{ watchedEpisodes }} 集</span>
            </div>

            <h3 id="donate-modal-title" class="donate-title">感谢陪伴 AniKino</h3>
            <p class="donate-desc">
              AniKino 是一款免费开源的个人维护项目。如果它为你的追番与观影体验带来了便利，欢迎通过爱发电请作者喝杯咖啡，支持后续持续更新。
            </p>
          </div>

          <div class="donate-actions">
            <button
              type="button"
              class="donate-afdian-btn"
              title="前往爱发电支持"
              @click="handleSupport"
            >
              <img src="/support_aifadian.svg" alt="在爱发电支持我" draggable="false" />
            </button>

            <div class="donate-sub-actions">
              <button type="button" class="donate-text-btn" @click="handleLater">
                下次再说
              </button>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.donate-backdrop {
  position: fixed;
  inset: 0;
  z-index: 2600;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  background: rgba(6, 8, 16, 0.56);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

.donate-modal {
  position: relative;
  width: 100%;
  max-width: 404px;
  padding: 28px 26px 22px;
  border-radius: 22px;
  background: var(--modal-surface, rgba(22, 24, 34, 0.88));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.12));
  box-shadow:
    0 24px 64px rgba(0, 0, 0, 0.48),
    inset 0 1px 0 rgba(255, 255, 255, 0.08);
  backdrop-filter: blur(28px) saturate(160%);
  -webkit-backdrop-filter: blur(28px) saturate(160%);
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 20px;
}

.donate-close-btn {
  position: absolute;
  top: 14px;
  right: 14px;
  width: 28px;
  height: 28px;
  border-radius: 999px;
  border: none;
  background: rgba(255, 255, 255, 0.06);
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease;
}

.donate-close-btn:hover {
  background: rgba(255, 255, 255, 0.14);
  color: var(--ink-primary);
}

.donate-hero {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
}

.donate-logo-glow {
  width: 60px;
  height: 60px;
  border-radius: 18px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: radial-gradient(circle at 30% 25%, rgba(129, 140, 248, 0.28), rgba(99, 102, 241, 0.08));
  box-shadow: 0 10px 26px rgba(99, 102, 241, 0.22);
  margin-bottom: 2px;
}

.donate-logo {
  width: 44px;
  height: 44px;
  border-radius: 12px;
  display: block;
}

.donate-milestone-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 11px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 500;
  color: var(--accent-soft, #a5b4fc);
  background: rgba(129, 140, 248, 0.14);
  border: 1px solid rgba(129, 140, 248, 0.24);
}

.donate-title {
  margin: 2px 0 0;
  font-size: 19px;
  font-weight: 700;
  color: var(--ink-primary);
  letter-spacing: -0.01em;
}

.donate-desc {
  margin: 0;
  font-size: 13px;
  line-height: 1.65;
  color: var(--ink-muted);
  max-width: 336px;
}

.donate-actions {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 14px;
}

.donate-afdian-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0;
  border: none;
  border-radius: 12px;
  background: transparent;
  cursor: pointer;
  overflow: hidden;
  box-shadow: 0 8px 24px rgba(148, 108, 230, 0.28);
  transition: transform 0.16s ease, box-shadow 0.16s ease, filter 0.16s ease;
}

.donate-afdian-btn:hover {
  transform: translateY(-1.5px);
  box-shadow: 0 12px 30px rgba(148, 108, 230, 0.4);
  filter: brightness(1.04);
}

.donate-afdian-btn:active {
  transform: translateY(0);
}

.donate-afdian-btn img {
  display: block;
  height: 44px;
  width: auto;
}

.donate-sub-actions {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.donate-text-btn {
  border: none;
  background: transparent;
  padding: 4px 6px;
  border-radius: 8px;
  font-size: 12.5px;
  color: var(--ink-secondary, rgba(255, 255, 255, 0.72));
  cursor: pointer;
  transition: color 0.15s ease, background 0.15s ease;
}

.donate-text-btn:hover {
  color: var(--ink-primary);
  background: rgba(255, 255, 255, 0.06);
}

.donate-fade-enter-active,
.donate-fade-leave-active {
  transition: opacity 0.2s ease;
}

.donate-fade-enter-active .donate-modal,
.donate-fade-leave-active .donate-modal {
  transition: transform 0.22s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.2s ease;
}

.donate-fade-enter-from,
.donate-fade-leave-to {
  opacity: 0;
}

.donate-fade-enter-from .donate-modal,
.donate-fade-leave-to .donate-modal {
  opacity: 0;
  transform: scale(0.95) translateY(8px);
}
</style>
