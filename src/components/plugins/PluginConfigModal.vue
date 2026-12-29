<script setup lang="ts">
import { ref, watch } from 'vue'
import { onKeyStroke } from '@vueuse/core'
import { NButton, NIcon, NInput, NSelect, NSwitch, useMessage } from 'naive-ui'
import { CloseOutline, SparklesOutline } from '@vicons/ionicons5'
import { App, type PluginParamField } from '../../mygo'

const props = defineProps<{
  show: boolean
  pluginId: string
  pluginName: string
  iconDataUrl?: string
  fields: PluginParamField[]
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  saved: []
}>()

const message = useMessage()
const values = ref<Record<string, string>>({})
const loading = ref(false)
const saving = ref(false)

onKeyStroke('Escape', (e) => {
  if (props.show && !saving.value) {
    e.preventDefault()
    emit('update:show', false)
  }
})

watch(
  () => [props.show, props.pluginId] as const,
  async ([vis, pid]) => {
    if (!vis || !pid) return
    values.value = {}
    loading.value = true
    try {
      const cfg = await App.getPluginConfig(pid)
      values.value = { ...(cfg || {}) }
    } catch (err: any) {
      message.error(err?.message || '读取插件配置失败')
    } finally {
      loading.value = false
    }
  },
)

function cleanLabel(label: string): string {
  return (label || '').replace(/（可选）|\(可选\)/g, '').trim()
}

function closeModal() {
  if (saving.value) return
  emit('update:show', false)
}

async function handleSave() {
  if (!props.pluginId || saving.value) return
  saving.value = true
  try {
    await App.savePluginConfig(props.pluginId, values.value)
    message.success('配置已保存')
    emit('saved')
    emit('update:show', false)
  } catch (err: any) {
    message.error(err?.message || '保存插件配置失败')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <Teleport to="body">
    <Transition name="pcfg-fade" :duration="180">
      <div v-if="show" class="pcfg-layer">
        <div class="pcfg-backdrop" @mousedown="closeModal" />
        <div class="pcfg-card" role="dialog" aria-modal="true" :aria-label="pluginName || '插件参数配置'">
          <!-- 头部：图标 + 标题 + 副标题 + 关闭按钮 -->
          <div class="pcfg-head">
            <div class="pcfg-head-left">
              <div class="pcfg-icon" :class="{ 'has-img': Boolean(iconDataUrl) }">
                <img v-if="iconDataUrl" :src="iconDataUrl" :alt="pluginName" />
                <NIcon v-else :size="18"><SparklesOutline /></NIcon>
              </div>
              <div class="pcfg-head-text">
                <h3 class="pcfg-title">{{ pluginName || '插件参数配置' }}</h3>
                <p class="pcfg-sub">配置插件运行参数，保存后立即生效</p>
              </div>
            </div>
            <button type="button" class="pcfg-close" :disabled="saving" aria-label="关闭" @click="closeModal">
              <NIcon :size="17"><CloseOutline /></NIcon>
            </button>
          </div>

          <!-- 表单主体 -->
          <div class="pcfg-body">
            <template v-for="field in fields" :key="field.key">
              <!-- 开关项：左右排布卡片行 -->
              <div v-if="field.type === 'switch'" class="pcfg-switch-card">
                <div class="pcfg-switch-text">
                  <div class="pcfg-label">{{ cleanLabel(field.label) }}</div>
                  <div v-if="field.description" class="pcfg-desc">{{ field.description }}</div>
                </div>
                <NSwitch
                  :value="values[field.key] === 'true'"
                  :disabled="loading"
                  size="small"
                  @update:value="(v) => (values[field.key] = v ? 'true' : 'false')"
                />
              </div>

              <!-- 输入 / 下拉项 -->
              <div v-else class="pcfg-field">
                <div class="pcfg-label-row">
                  <span class="pcfg-label">{{ cleanLabel(field.label) }}</span>
                  <span v-if="field.required" class="pcfg-badge req">必填</span>
                  <span v-else class="pcfg-badge opt">可选</span>
                </div>
                <NSelect
                  v-if="field.type === 'select'"
                  v-model:value="values[field.key]"
                  :disabled="loading"
                  size="medium"
                  :options="(field.options || []).map((o) => ({ label: o, value: o }))"
                  :placeholder="field.placeholder || `选择 ${cleanLabel(field.label)}`"
                />
                <NInput
                  v-else
                  v-model:value="values[field.key]"
                  :disabled="loading"
                  size="medium"
                  :type="field.type === 'password' ? 'password' : 'text'"
                  show-password-on="click"
                  :placeholder="field.placeholder || field.default || ''"
                />
                <div v-if="field.description" class="pcfg-desc">{{ field.description }}</div>
              </div>
            </template>
          </div>

          <!-- 底部操作栏 -->
          <div class="pcfg-foot">
            <span class="pcfg-foot-hint">仅保存在本机并自动保留于插件更新</span>
            <div class="pcfg-foot-ops">
              <NButton size="small" quaternary round :disabled="saving" @click="closeModal">取消</NButton>
              <NButton size="small" type="primary" round :loading="saving" :disabled="loading" @click="handleSave">
                保存配置
              </NButton>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.pcfg-layer {
  position: fixed;
  inset: 0;
  z-index: 2400;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.pcfg-backdrop {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .pcfg-backdrop {
  background: rgba(6, 10, 18, 0.56);
}

.pcfg-card {
  position: relative;
  z-index: 1;
  width: 472px;
  max-width: 94vw;
  max-height: 86vh;
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  box-shadow: 0 24px 64px rgba(15, 23, 42, 0.16);
  overflow: hidden;
}

:root[data-appearance="dark"] .pcfg-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
}

.pcfg-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 18px 20px 16px;
  border-bottom: 1px solid var(--border-subtle);
}

.pcfg-head-left {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}

.pcfg-icon {
  width: 38px;
  height: 38px;
  border-radius: 11px;
  background: color-mix(in srgb, var(--accent) 16%, transparent);
  color: var(--accent);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  flex-shrink: 0;
}

.pcfg-icon.has-img {
  background: transparent;
}

.pcfg-icon img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.pcfg-head-text {
  min-width: 0;
}

.pcfg-title {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
  color: var(--ink-primary);
  line-height: 1.3;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.pcfg-sub {
  margin: 3px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
  line-height: 1.35;
}

.pcfg-close {
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
  transition: background 0.16s ease, color 0.16s ease;
}

.pcfg-close:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.pcfg-body {
  padding: 18px 20px;
  display: flex;
  flex-direction: column;
  gap: 16px;
  overflow-y: auto;
}

.pcfg-field {
  display: flex;
  flex-direction: column;
  gap: 7px;
}

.pcfg-label-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.pcfg-label {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
  line-height: 1.35;
}

.pcfg-badge {
  font-size: 10.5px;
  font-weight: 600;
  padding: 1px 7px;
  border-radius: 999px;
  line-height: 1.5;
}

.pcfg-badge.opt {
  background: var(--bg-surface-strong);
  color: var(--ink-muted);
}

.pcfg-badge.req {
  background: rgba(239, 68, 68, 0.14);
  color: #ef4444;
}

.pcfg-desc {
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--ink-muted);
}

.pcfg-switch-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  padding: 12px 14px;
  border-radius: 12px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.pcfg-switch-text {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
  flex: 1;
}

.pcfg-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 20px;
  border-top: 1px solid var(--border-subtle);
  background: var(--bg-surface);
}

.pcfg-foot-hint {
  font-size: 11.5px;
  color: var(--ink-muted);
}

.pcfg-foot-ops {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.pcfg-fade-enter-active .pcfg-backdrop,
.pcfg-fade-leave-active .pcfg-backdrop {
  transition: opacity 0.18s ease;
}

.pcfg-fade-enter-active .pcfg-card,
.pcfg-fade-leave-active .pcfg-card {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.pcfg-fade-enter-from .pcfg-backdrop,
.pcfg-fade-leave-to .pcfg-backdrop {
  opacity: 0;
}

.pcfg-fade-enter-from .pcfg-card,
.pcfg-fade-leave-to .pcfg-card {
  transform: scale(0.96) translateY(6px);
  opacity: 0;
}
</style>
