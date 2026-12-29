<script setup lang="ts">
import { NIcon, useMessage } from 'naive-ui'
import { CloseOutline, SparklesOutline } from '@vicons/ionicons5'
import { App as Backend } from '../../mygo'

defineProps<{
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
</script>

<template>
  <Teleport to="body">
    <Transition name="donate-fade" :duration="180">
      <div v-if="show" class="donate-layer">
        <div class="donate-backdrop" />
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
              AniKino 是一款免费开源的个人维护项目。<br />
              如果它让你的观影体验更舒心，<br />
              欢迎通过爱发电请作者喝杯咖啡，支持持续更新。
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
.donate-layer {
  position: fixed;
  inset: 0;
  z-index: 2600;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.donate-backdrop {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance='dark'] .donate-backdrop {
  background: rgba(6, 10, 18, 0.56);
}

.donate-modal {
  position: relative;
  z-index: 1;
  width: 100%;
  max-width: 404px;
  padding: 28px 26px 22px;
  border-radius: 20px;
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle);
  box-shadow: 0 24px 60px rgba(15, 23, 42, 0.16);
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 20px;
}

:root[data-appearance='dark'] .donate-modal {
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
}

.donate-close-btn {
  position: absolute;
  top: 14px;
  right: 14px;
  width: 28px;
  height: 28px;
  border-radius: 999px;
  border: none;
  background: var(--bg-nav-hover);
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease;
}

.donate-close-btn:hover {
  background: var(--border-subtle);
  color: var(--ink-primary);
}

.donate-hero {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
}

.donate-logo-glow {
  width: 64px;
  height: 64px;
  border-radius: 18px;
  background: linear-gradient(180deg, #6366f1 0%, #4338ca 100%);
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 10px 26px rgba(79, 70, 229, 0.34);
  margin-bottom: 2px;
}

.donate-logo {
  width: 50px;
  height: 50px;
  display: block;
}

.donate-milestone-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 12px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
  color: var(--accent);
  background: var(--accent-soft);
  border: 1px solid var(--accent-border);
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
  color: var(--ink-secondary);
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
  padding: 4px 10px;
  border-radius: 8px;
  font-size: 12.5px;
  color: var(--ink-muted);
  cursor: pointer;
  transition: color 0.15s ease, background 0.15s ease;
}

.donate-text-btn:hover {
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
}

.donate-fade-enter-active .donate-backdrop,
.donate-fade-leave-active .donate-backdrop {
  transition: opacity 0.18s ease;
}

.donate-fade-enter-active .donate-modal,
.donate-fade-leave-active .donate-modal {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.donate-fade-enter-from .donate-backdrop,
.donate-fade-leave-to .donate-backdrop {
  opacity: 0;
}

.donate-fade-enter-from .donate-modal,
.donate-fade-leave-to .donate-modal {
  opacity: 0;
  transform: scale(0.95) translateY(8px);
}
</style>
