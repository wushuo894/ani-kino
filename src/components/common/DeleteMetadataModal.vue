<script setup lang="ts">
import { ref, watch } from 'vue'
import { NButton, NCheckbox, NModal } from 'naive-ui'

const props = defineProps<{
  show: boolean
  title: string
  subTitle?: string
  submitting?: boolean
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  confirm: [payload: { deleteNfo: boolean; deleteImages: boolean }]
}>()

const deleteNfo = ref(true)
const deleteImages = ref(true)

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      deleteNfo.value = true
      deleteImages.value = true
    }
  },
)

function handleClose() {
  if (props.submitting) return
  emit('update:show', false)
}

function handleConfirm() {
  if (props.submitting || (!deleteNfo.value && !deleteImages.value)) return
  emit('confirm', {
    deleteNfo: deleteNfo.value,
    deleteImages: deleteImages.value,
  })
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="title"
    style="width: 440px; max-width: 92vw; border-radius: 16px"
    :mask-closable="!submitting"
    @update:show="(v) => !submitting && emit('update:show', v)"
  >
    <div class="del-meta-body">
      <div v-if="subTitle" class="del-meta-sub">{{ subTitle }}</div>

      <div class="del-meta-notice">
        仅删除磁盘上的刮削元数据文件，绝不会删除任何视频、外挂字幕或弹幕文件。
      </div>

      <div
        class="del-opt-row"
        role="checkbox"
        :aria-checked="deleteNfo"
        @click="deleteNfo = !deleteNfo"
      >
        <NCheckbox v-model:checked="deleteNfo" @click.stop />
        <div class="del-opt-text">
          <div class="del-opt-title">删除本地 .nfo 文件</div>
          <div class="del-opt-sub">包含 movie.nfo、tvshow.nfo、season.nfo 与单集/同名 .nfo</div>
        </div>
      </div>

      <div
        class="del-opt-row"
        role="checkbox"
        :aria-checked="deleteImages"
        @click="deleteImages = !deleteImages"
      >
        <NCheckbox v-model:checked="deleteImages" @click.stop />
        <div class="del-opt-text">
          <div class="del-opt-title">删除本地刮削图片</div>
          <div class="del-opt-sub">包含 poster、fanart*、clearlogo 与单集 -thumb 封面图</div>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="del-meta-footer">
        <NButton size="small" :disabled="submitting" @click="handleClose">取消</NButton>
        <NButton
          size="small"
          type="error"
          :loading="submitting"
          :disabled="!deleteNfo && !deleteImages"
          @click="handleConfirm"
        >
          确认删除
        </NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.del-meta-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.del-meta-sub {
  font-size: 12.5px;
  color: var(--ink-muted);
  margin-top: -4px;
}

.del-meta-notice {
  padding: 9px 12px;
  border-radius: 10px;
  font-size: 12px;
  line-height: 1.5;
  color: #fbbf24;
  background: rgba(251, 191, 36, 0.1);
  border: 1px solid rgba(251, 191, 36, 0.24);
}

.del-opt-row {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 11px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  cursor: pointer;
  user-select: none;
  transition: border-color 0.16s ease, background 0.16s ease;
}

.del-opt-row:hover {
  border-color: var(--border-strong);
}

.del-opt-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.del-opt-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
}

.del-opt-sub {
  font-size: 11.5px;
  color: var(--ink-muted);
  line-height: 1.45;
}

.del-meta-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
