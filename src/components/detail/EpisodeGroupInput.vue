<script setup lang="ts">
import { computed } from 'vue'

defineProps<{ allowJson: boolean; disabled: boolean }>()
const selection = defineModel<string>({ required: true })

// 目录选项与 ID、链接互斥。仅传递固定标记，路径由后端根据当前剧集确定。
const fileOption = 'file:episodegroup.json'
const useFile = computed(() => selection.value === fileOption)
</script>

<template>
  <div class="eg-custom-row">
    <input
      v-model="selection"
      v-if="!useFile"
      class="eg-input"
      aria-label="剧集组 ID 或链接"
      :placeholder="allowJson ? 'TMDB 剧集组 ID、链接或 GitHub JSON 链接' : 'TMDB 剧集组 ID 或链接'"
      :disabled="disabled"
      :spellcheck="false"
    />
    <span v-else class="eg-file">使用剧集目录中的 episodegroup.json</span>
    <button
      v-if="selection.trim()"
      type="button"
      class="eg-clear-btn"
      :disabled="disabled"
      @click="selection = ''"
    >清空</button>
    <button
      v-if="allowJson && !useFile"
      type="button"
      class="eg-clear-btn"
      title="使用剧集目录中的 episodegroup.json"
      :disabled="disabled"
      @click="selection = fileOption"
    >使用目录文件</button>
  </div>
</template>

<style scoped>
.eg-custom-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.eg-input {
  flex: 1;
  min-width: 0;
  height: 34px;
  padding: 0 11px;
  border-radius: 9px;
  border: 1px solid var(--border-strong);
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  font-size: 13px;
  outline: none;
}

.eg-input:focus {
  border-color: var(--accent);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--accent, #6366f1) 18%, transparent);
}

.eg-clear-btn {
  flex-shrink: 0;
  padding: 0 12px;
  height: 34px;
  border-radius: 9px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  font-size: 12.5px;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease;
}

.eg-clear-btn:hover:not(:disabled) {
  border-color: var(--border-strong);
  color: var(--ink-primary);
}

.eg-file {
  flex: 1;
  font-size: 13px;
  color: var(--accent);
  overflow-wrap: anywhere;
}
</style>
