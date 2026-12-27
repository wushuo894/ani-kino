<script setup lang="ts">
import { computed } from 'vue'
import { App as Backend } from '../../mygo'
import { isReleaseNotesLink, renderReleaseNotes } from '../../utils/releaseNotes'

const props = defineProps<{ source: string }>()
const renderedNotes = computed(() => renderReleaseNotes(props.source))

// 日志链接交给系统处理，保留 AniKino 深链接并避免在应用内导航。
function openNoteLink(event: MouseEvent) {
  const link = event.target instanceof Element ? event.target.closest('a') : null
  if (!link) return
  event.preventDefault()
  const url = link.getAttribute('href') ?? ''
  if (isReleaseNotesLink(url)) void Backend.openExternalURL(url).catch(() => {})
}
</script>

<template>
  <div
    class="release-notes-markdown selectable-text"
    v-html="renderedNotes"
    @click="openNoteLink"
    @auxclick="openNoteLink"
  />
</template>

<style scoped>
.release-notes-markdown {
  max-height: 240px;
  overflow: auto;
  color: var(--ink-secondary);
  font-size: 12.5px;
  line-height: 1.62;
  overflow-wrap: anywhere;
}

.release-notes-markdown :deep(:where(p, ul, ol, blockquote, pre, table)) {
  margin: 0 0 6px;
}

.release-notes-markdown :deep(:last-child) {
  margin-bottom: 0;
}

.release-notes-markdown :deep(:is(h1, h2, h3, h4, h5, h6)) {
  margin: 4px 0;
  color: var(--ink-primary);
  font-size: 13.5px;
}

.release-notes-markdown :deep(:is(ul, ol)) {
  padding-inline-start: 20px;
}

.release-notes-markdown :deep(li::marker),
.release-notes-markdown :deep(a) {
  color: var(--accent);
}

.release-notes-markdown :deep(blockquote) {
  padding: 6px 10px;
  border-inline-start: 3px solid var(--accent-border);
  background: color-mix(in srgb, var(--accent) 7%, transparent);
}

.release-notes-markdown :deep(hr) {
  border: 0;
  border-top: 1px solid var(--border-subtle);
  margin: 6px 0;
}

.release-notes-markdown :deep(strong),
.release-notes-markdown :deep(code) {
  color: var(--ink-primary);
}

.release-notes-markdown :deep(code) {
  padding: 1px 5px;
  border-radius: 5px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  font-size: 11.5px;
}

.release-notes-markdown :deep(pre) {
  padding: 8px;
  overflow: auto;
  border-radius: 6px;
  background: var(--bg-nav-hover);
}

.release-notes-markdown :deep(pre code) {
  padding: 0;
  border: 0;
  background: transparent;
}

.release-notes-markdown :deep(a) {
  text-decoration: underline;
  text-underline-offset: 2px;
}
</style>
