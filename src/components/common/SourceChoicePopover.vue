<script setup lang="ts">
import { ChevronForwardOutline } from '@vicons/ionicons5'
import { NIcon } from 'naive-ui'
import AppPopover from './AppPopover.vue'
import SourceTypeIcon from './SourceTypeIcon.vue'

export interface SourceChoice {
  key: string
  name: string
  sourceType: string
  description: string
  badge?: string
  current?: boolean
}

defineProps<{ options: SourceChoice[] }>()
const show = defineModel<boolean>('show', { required: true })
const emit = defineEmits<{ select: [index: number] }>()

// 关闭浮层后再打开详情或发起续播，避免菜单留在新页面上。
function selectSource(index: number) {
  show.value = false
  emit('select', index)
}
</script>

<template>
  <AppPopover
    v-model:show="show"
    raw
    keyboard-menu
    trigger="click"
    placement="bottom-start"
    :disabled="options.length < 2"
    :show-arrow="false"
  >
    <template #trigger><slot name="trigger" /></template>
    <div class="source-choice-surface rounded-popover">
      <div class="source-choice-list">
        <div v-for="(option, index) in options" :key="option.key" class="source-choice-entry">
          <component
            :is="option.current ? 'div' : 'button'"
            :type="option.current ? undefined : 'button'"
            :aria-current="option.current ? 'true' : undefined"
            class="source-choice-row"
            :class="{ 'is-current': option.current }"
            @click.stop="!option.current && selectSource(index)"
          >
            <SourceTypeIcon :type="option.sourceType" :size="28" :radius="14" />
            <span class="source-choice-copy">
              <strong>{{ option.name }}</strong>
              <small v-if="option.description" :title="option.description">{{ option.description }}</small>
            </span>
            <span v-if="option.badge" class="source-choice-badge">{{ option.badge }}</span>
            <NIcon v-else-if="!$slots.action" :size="14" class="source-choice-arrow" aria-hidden="true"><ChevronForwardOutline /></NIcon>
          </component>
          <!-- 行内操作独立于选源按钮，避免点击删除时误触播放或详情。 -->
          <slot name="action" :index="index" :option="option" />
        </div>
        <slot />
      </div>
    </div>
  </AppPopover>
</template>

<style scoped>
.source-choice-surface {
  --popover-background: var(--bg-floating-popover);
  --popover-border: 1px solid var(--border-strong);
  --popover-backdrop-filter: blur(24px) saturate(145%);
  --popover-radius: 14px;
  position: relative;
  width: min(250px, calc(100vw - 32px));
  box-shadow: 0 12px 30px rgba(0, 0, 0, 0.24);
}

.source-choice-list {
  display: grid;
  gap: 2px;
  max-height: 48vh;
  overflow: auto;
  padding: 6px;
}

.source-choice-entry {
  display: flex;
  align-items: center;
  min-width: 0;
  gap: 2px;
}

.source-choice-row {
  display: flex;
  align-items: center;
  gap: 9px;
  flex: 1;
  min-width: 0;
  min-height: 46px;
  padding: 6px 8px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: var(--ink-primary);
  text-align: start;
}

button.source-choice-row {
  cursor: pointer;
}

button.source-choice-row:hover,
button.source-choice-row:focus-visible,
.source-choice-row.is-current {
  background: var(--bg-nav-hover);
}

.source-choice-copy {
  display: grid;
  flex: 1;
  min-width: 0;
  gap: 2px;
}

.source-choice-copy strong,
.source-choice-copy small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.source-choice-copy strong {
  font-size: 13px;
  font-weight: 600;
}

.source-choice-copy small,
.source-choice-arrow {
  color: var(--ink-secondary);
}

.source-choice-copy small {
  font-size: 11px;
}

.source-choice-badge,
.source-choice-arrow {
  flex: none;
}

.source-choice-badge {
  padding: 2px 6px;
  border-radius: 6px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 10px;
}
</style>
