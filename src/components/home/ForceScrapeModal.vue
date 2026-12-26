<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NButton, NCheckbox, NModal } from 'naive-ui'
import type { ForceScrapeOptions } from '../../mygo'

const props = defineProps<{
  show: boolean
  title: string
  submitting: boolean
  showIncludeLocked?: boolean
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  confirm: [options: ForceScrapeOptions]
}>()

const opts = ref<ForceScrapeOptions>({
  overwriteMetadata: true,
  overwriteNfo: false,
  overwriteImages: false,
  includeLocked: false,
})

watch(
  () => props.show,
  (vis) => {
    if (!vis) return
    opts.value = {
      overwriteMetadata: true,
      overwriteNfo: false,
      overwriteImages: false,
      includeLocked: false,
    }
  },
)

const hasSelection = computed(
  () => opts.value.overwriteMetadata || opts.value.overwriteNfo || opts.value.overwriteImages,
)

function handleConfirm() {
  if (!hasSelection.value || props.submitting) return
  emit('confirm', { ...opts.value })
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="title"
    style="width: 440px; max-width: 92vw; border-radius: 16px"
    :mask-closable="!submitting"
    @update:show="(v) => emit('update:show', v)"
  >
    <div class="force-scrape-body">
      <div
        class="force-opt-row"
        role="checkbox"
        :aria-checked="opts.overwriteMetadata"
        @click="opts.overwriteMetadata = !opts.overwriteMetadata"
      >
        <NCheckbox v-model:checked="opts.overwriteMetadata" @click.stop />
        <div class="force-opt-text">
          <div class="force-opt-title">强制重新拉取元数据</div>
          <div class="force-opt-sub">忽略增量跳过与冷却期，从 TMDB 重新更新简介、评分与分集标题</div>
        </div>
      </div>

      <div
        class="force-opt-row"
        role="checkbox"
        :aria-checked="opts.overwriteNfo"
        @click="opts.overwriteNfo = !opts.overwriteNfo"
      >
        <NCheckbox v-model:checked="opts.overwriteNfo" @click.stop />
        <div class="force-opt-text">
          <div class="force-opt-title">强制覆盖本地 .nfo</div>
          <div class="force-opt-sub">重新生成并覆盖作品目录中的 movie.nfo / tvshow.nfo</div>
        </div>
      </div>

      <div
        class="force-opt-row"
        role="checkbox"
        :aria-checked="opts.overwriteImages"
        @click="opts.overwriteImages = !opts.overwriteImages"
      >
        <NCheckbox v-model:checked="opts.overwriteImages" @click.stop />
        <div class="force-opt-text">
          <div class="force-opt-title">强制覆盖图片</div>
          <div class="force-opt-sub">重新下载并覆盖海报（poster）、剧照（fanart）与分集封面</div>
        </div>
      </div>

      <div
        v-if="showIncludeLocked"
        class="force-opt-row force-opt-divider"
        role="checkbox"
        :aria-checked="opts.includeLocked"
        @click="opts.includeLocked = !opts.includeLocked"
      >
        <NCheckbox v-model:checked="opts.includeLocked" @click.stop />
        <div class="force-opt-text">
          <div class="force-opt-title">包含已手动锁定的作品</div>
          <div class="force-opt-sub">默认跳过此前手动指定 TMDB ID 的条目，防止误覆盖</div>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="force-scrape-footer">
        <NButton size="small" :disabled="submitting" @click="emit('update:show', false)">取消</NButton>
        <NButton
          size="small"
          type="primary"
          :loading="submitting"
          :disabled="!hasSelection"
          @click="handleConfirm"
        >
          开始刮削
        </NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.force-scrape-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.force-opt-row {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  cursor: pointer;
}

.force-opt-divider {
  padding-top: 12px;
  border-top: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.force-opt-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.force-opt-title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink-primary);
  line-height: 1.3;
}

.force-opt-sub {
  font-size: 12px;
  color: var(--ink-muted);
  line-height: 1.4;
}

.force-scrape-footer {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}
</style>
