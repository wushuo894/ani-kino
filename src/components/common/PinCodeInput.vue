<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'

const props = withDefaults(
  defineProps<{
    modelValue: string
    length?: number
    disabled?: boolean
    shake?: boolean
  }>(),
  {
    length: 4,
    disabled: false,
    shake: false,
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
  complete: [value: string]
}>()

const inputRef = ref<HTMLInputElement | null>(null)
const focused = ref(false)

const digits = computed(() => {
  const clean = (props.modelValue || '').replace(/\D/g, '').slice(0, props.length)
  return Array.from({ length: props.length }, (_, i) => clean[i] || '')
})

const activeIndex = computed(() => {
  const len = (props.modelValue || '').replace(/\D/g, '').length
  return Math.min(len, props.length - 1)
})

function focus() {
  nextTick(() => {
    inputRef.value?.focus()
  })
}

function handleInput(e: Event) {
  const target = e.target as HTMLInputElement
  const clean = target.value.replace(/\D/g, '').slice(0, props.length)
  if (target.value !== clean) {
    target.value = clean
  }
  emit('update:modelValue', clean)
  if (clean.length === props.length) {
    emit('complete', clean)
  }
}

function handlePaste(e: ClipboardEvent) {
  const raw = e.clipboardData?.getData('text') || ''
  const clean = raw.replace(/\D/g, '').slice(0, props.length)
  if (!clean) return
  e.preventDefault()
  emit('update:modelValue', clean)
  if (clean.length === props.length) {
    emit('complete', clean)
  }
}

defineExpose({ focus })
</script>

<template>
  <div
    class="pin-box-wrap"
    :class="{ 'is-shaking': shake, 'is-disabled': disabled }"
    @click="focus"
  >
    <input
      ref="inputRef"
      :value="modelValue"
      type="password"
      inputmode="numeric"
      autocomplete="one-time-code"
      :maxlength="length"
      :disabled="disabled"
      class="pin-hidden-input"
      @input="handleInput"
      @paste="handlePaste"
      @focus="focused = true"
      @blur="focused = false"
    />

    <div class="pin-slots" :style="{ '--pin-len': length }">
      <div
        v-for="(ch, idx) in digits"
        :key="idx"
        class="pin-slot"
        :class="{
          filled: Boolean(ch),
          active: focused && !disabled && idx === activeIndex && !ch,
          'active-last': focused && !disabled && idx === length - 1 && Boolean(ch),
        }"
      >
        <span v-if="ch" class="pin-dot" />
        <span v-else-if="focused && !disabled && idx === activeIndex" class="pin-caret" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.pin-box-wrap {
  position: relative;
  display: flex;
  justify-content: center;
  cursor: text;
  user-select: none;
  -webkit-user-select: none;
}

.pin-box-wrap.is-disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.pin-hidden-input {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  opacity: 0;
  border: none;
  outline: none;
  caret-color: transparent;
  cursor: text;
}

.pin-slots {
  display: grid;
  grid-template-columns: repeat(var(--pin-len, 4), 52px);
  gap: 12px;
}

.pin-slot {
  position: relative;
  height: 58px;
  border-radius: 14px;
  background: rgba(15, 23, 42, 0.04);
  border: 1.5px solid var(--border-strong, rgba(15, 23, 42, 0.14));
  display: flex;
  align-items: center;
  justify-content: center;
  transition: border-color 0.16s ease, background-color 0.16s ease, box-shadow 0.16s ease, transform 0.14s ease;
}

:global(:root[data-appearance="dark"]) .pin-slot {
  background: rgba(148, 163, 184, 0.1);
  border-color: rgba(148, 163, 184, 0.16);
}

.pin-slot.filled {
  background: var(--accent-soft, rgba(79, 70, 229, 0.1));
  border-color: var(--accent-border, rgba(79, 70, 229, 0.42));
}

.pin-slot.active,
.pin-slot.active-last {
  border-color: var(--accent, #4f46e5);
  background: var(--accent-soft, rgba(79, 70, 229, 0.14));
  box-shadow: 0 0 0 3px var(--accent-soft, rgba(79, 70, 229, 0.16));
  transform: translateY(-1px);
}

.pin-dot {
  width: 11px;
  height: 11px;
  border-radius: 999px;
  background: var(--ink-primary, #141923);
  box-shadow: 0 0 8px rgba(79, 70, 229, 0.28);
  animation: pin-pop 0.14s cubic-bezier(0.22, 1, 0.36, 1);
}

:global(:root[data-appearance="dark"]) .pin-dot {
  box-shadow: 0 0 10px rgba(129, 140, 248, 0.55);
}

@keyframes pin-pop {
  from { transform: scale(0.4); opacity: 0; }
  to { transform: scale(1); opacity: 1; }
}

.pin-caret {
  width: 2px;
  height: 20px;
  border-radius: 999px;
  background: var(--accent, #818cf8);
  animation: pin-blink 1s step-end infinite;
}

@keyframes pin-blink {
  0%, 100% { opacity: 1; }
  50% { opacity: 0; }
}

.pin-box-wrap.is-shaking {
  animation: pin-shake 0.36s ease;
}

@keyframes pin-shake {
  0%, 100% { transform: translateX(0); }
  20% { transform: translateX(-7px); }
  40% { transform: translateX(7px); }
  60% { transform: translateX(-5px); }
  80% { transform: translateX(5px); }
}

@media (max-width: 440px) {
  .pin-slots {
    grid-template-columns: repeat(var(--pin-len, 4), 46px);
    gap: 9px;
  }
  .pin-slot {
    height: 52px;
    border-radius: 12px;
  }
}
</style>
