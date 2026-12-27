<script setup lang="ts">
import { ref, watch } from 'vue'
import { NButton, NInput, NModal, NSelect, NSwitch, useMessage } from 'naive-ui'
import { App, type PluginParamField } from '../../mygo'

const props = defineProps<{
  show: boolean
  pluginId: string
  pluginName: string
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
  <NModal
    :show="show"
    preset="card"
    :title="pluginName ? `${pluginName} · 参数配置` : '插件参数配置'"
    style="width: 460px; max-width: 92vw"
    :bordered="false"
    @update:show="(v) => emit('update:show', v)"
  >
    <div class="plugin-cfg-form">
      <div v-for="field in fields" :key="field.key" class="plugin-cfg-field">
        <div class="plugin-cfg-label">
          <span>{{ field.label }}</span>
          <span v-if="field.required" class="plugin-cfg-req">*</span>
        </div>
        <NSwitch
          v-if="field.type === 'switch'"
          :value="values[field.key] === 'true'"
          :disabled="loading"
          size="small"
          @update:value="(v) => (values[field.key] = v ? 'true' : 'false')"
        />
        <NSelect
          v-else-if="field.type === 'select'"
          v-model:value="values[field.key]"
          :disabled="loading"
          size="small"
          :options="(field.options || []).map((o) => ({ label: o, value: o }))"
          :placeholder="field.placeholder || `选择 ${field.label}`"
        />
        <NInput
          v-else
          v-model:value="values[field.key]"
          :disabled="loading"
          size="small"
          :type="field.type === 'password' ? 'password' : 'text'"
          show-password-on="click"
          :placeholder="field.placeholder || field.default || ''"
        />
        <div v-if="field.description" class="plugin-cfg-desc">{{ field.description }}</div>
      </div>
    </div>
    <template #footer>
      <div class="plugin-cfg-footer">
        <NButton size="small" quaternary @click="emit('update:show', false)">取消</NButton>
        <NButton size="small" type="primary" :loading="saving" :disabled="loading" @click="handleSave">
          保存配置
        </NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.plugin-cfg-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.plugin-cfg-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.plugin-cfg-label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
  display: flex;
  align-items: center;
  gap: 4px;
}

.plugin-cfg-req {
  color: #ef4444;
}

.plugin-cfg-desc {
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--ink-muted);
}

.plugin-cfg-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
