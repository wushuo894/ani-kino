<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { NButton, NIcon, NInput, NModal } from 'naive-ui'
import { LockClosedOutline, LockOpenOutline, ShieldCheckmarkOutline } from '@vicons/ionicons5'
import { App, type PrivacyStatus } from '../../mygo'

const props = defineProps<{
  show: boolean
  lockEnabled: boolean
  hiddenCount: number
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  unlocked: [status: PrivacyStatus]
}>()

const pin = ref('')
const submitting = ref(false)
const errMsg = ref('')
const inputRef = ref<InstanceType<typeof NInput> | null>(null)

watch(
  () => props.show,
  async (vis) => {
    if (!vis) return
    pin.value = ''
    errMsg.value = ''
    await nextTick()
    inputRef.value?.focus()
  },
)

async function handleUnlock() {
  if (submitting.value) return
  if (props.lockEnabled && !pin.value.trim()) {
    errMsg.value = '请输入隐私锁密码'
    return
  }
  submitting.value = true
  errMsg.value = ''
  try {
    const status = await App.unlockPrivacy(pin.value.trim())
    emit('unlocked', status)
    emit('update:show', false)
  } catch (err: any) {
    errMsg.value = err?.message || '密码错误，请重试'
    pin.value = ''
    await nextTick()
    inputRef.value?.focus()
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :bordered="false"
    :mask-closable="true"
    style="width: 380px; max-width: 92vw"
    @update:show="emit('update:show', $event)"
  >
    <template #header>
      <div class="privacy-modal-title">
        <NIcon :size="18" class="privacy-modal-icon">
          <LockClosedOutline v-if="lockEnabled" />
          <ShieldCheckmarkOutline v-else />
        </NIcon>
        <span>{{ lockEnabled ? '解锁隐私播放源' : '显示已隐藏播放源' }}</span>
      </div>
    </template>

    <div class="privacy-modal-body">
      <p class="privacy-modal-desc">
        <template v-if="lockEnabled">
          请输入隐私锁密码以在本次会话中显示已隐藏的播放源（共 {{ hiddenCount }} 个）。重启应用后将自动重新锁定。
        </template>
        <template v-else>
          当前尚未设置隐私锁密码，确认后将在本次会话中显示已隐藏的播放源（共 {{ hiddenCount }} 个）。可在「设置 → 通用」中设置 PIN 码加强保护。
        </template>
      </p>

      <div v-if="lockEnabled" class="privacy-pin-wrap">
        <NInput
          ref="inputRef"
          v-model:value="pin"
          type="password"
          show-password-on="click"
          placeholder="输入 4~16 位隐私锁密码"
          maxlength="16"
          @keydown.enter="handleUnlock"
        />
        <p v-if="errMsg" class="privacy-err">{{ errMsg }}</p>
      </div>
    </div>

    <template #footer>
      <div class="privacy-modal-footer">
        <NButton @click="emit('update:show', false)">取消</NButton>
        <NButton type="primary" :loading="submitting" @click="handleUnlock">
          <template #icon>
            <NIcon><LockOpenOutline /></NIcon>
          </template>
          {{ lockEnabled ? '解锁显示' : '临时显示' }}
        </NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.privacy-modal-title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 15px;
  font-weight: 600;
}

.privacy-modal-icon {
  color: var(--ak-accent);
}

.privacy-modal-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.privacy-modal-desc {
  margin: 0;
  font-size: 13px;
  line-height: 1.6;
  color: var(--ak-text-secondary);
}

.privacy-pin-wrap {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.privacy-err {
  margin: 0;
  font-size: 12px;
  color: #f87171;
}

.privacy-modal-footer {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}
</style>
