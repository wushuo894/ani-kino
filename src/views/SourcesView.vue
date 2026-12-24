<script setup lang="ts">
import { onBeforeUnmount, reactive, ref } from 'vue'
import {
  NButton,
  NCard,
  NForm,
  NFormItem,
  NIcon,
  NInput,
  NModal,
  NPopconfirm,
  NSelect,
  NSpace,
  NSwitch,
  NTag,
  useMessage,
} from 'naive-ui'
import {
  AddOutline,
  CreateOutline,
  FolderOpenOutline,
  RefreshOutline,
  TrashOutline,
} from '@vicons/ionicons5'
import { App, type MediaSource, type ScanProgress } from '../mygo'

const props = defineProps<{
  sources: MediaSource[]
}>()

const emit = defineEmits<{
  updated: []
  'open-source': [sourceId: string]
}>()

const message = useMessage()
const showModal = ref(false)
const saving = ref(false)
const testing = ref(false)
const scanMap = reactive<Record<string, ScanProgress>>({})
let pollTimer: ReturnType<typeof setInterval> | null = null

const sourceTypeOptions = [
  { label: '本地媒体目录', value: 'local' },
  { label: 'Emby', value: 'emby' },
  { label: 'Jellyfin', value: 'jellyfin' },
  { label: 'Plex（Phase 4 接入）', value: 'plex' },
]

function emptyForm(): MediaSource {
  return {
    id: '',
    name: '',
    type: 'local',
    url: '',
    username: '',
    password: '',
    apiKey: '',
    token: '',
    userId: '',
    skipTlsVerify: false,
    proxyUrl: '',
    localPaths: [],
    sortOrder: props.sources.length,
    online: true,
    scanning: false,
    itemCount: 0,
    createdAt: 0,
    updatedAt: 0,
  }
}

const form = ref<MediaSource>(emptyForm())

function openCreate() {
  form.value = emptyForm()
  showModal.value = true
}

function openEdit(src: MediaSource) {
  form.value = { ...src, localPaths: [...(src.localPaths || [])] }
  showModal.value = true
}

async function addLocalDir() {
  try {
    const dir = await App.pickLocalDirectory()
    if (!dir) return
    if (!form.value.localPaths.includes(dir)) {
      form.value.localPaths.push(dir)
    }
    if (!form.value.name) {
      const segs = dir.split(/[/\\]/).filter(Boolean)
      form.value.name = segs[segs.length - 1] || '本地媒体库'
    }
  } catch (err: any) {
    message.error(err?.message || '选择目录失败')
  }
}

function removeLocalDir(idx: number) {
  form.value.localPaths.splice(idx, 1)
}

async function handleTestConnection() {
  testing.value = true
  try {
    const tested = await App.testSourceConnection(form.value)
    form.value = { ...form.value, token: tested.token, userId: tested.userId, online: tested.online }
    message.success('连接测试成功，认证有效')
  } catch (err: any) {
    message.error(err?.message || '连接测试失败')
  } finally {
    testing.value = false
  }
}

async function handleSave() {
  saving.value = true
  try {
    const saved = await App.saveSource(form.value)
    showModal.value = false
    message.success(`已保存播放源「${saved.name}」`)
    emit('updated')
    if (saved.type === 'local' && saved.itemCount === 0) {
      await triggerScan(saved.id)
    }
  } catch (err: any) {
    message.error(err?.message || '保存播放源失败')
  } finally {
    saving.value = false
  }
}

async function handleDelete(id: string) {
  try {
    await App.deleteSource(id)
    message.success('已删除播放源')
    emit('updated')
  } catch (err: any) {
    message.error(err?.message || '删除失败')
  }
}

async function triggerScan(sourceId: string) {
  try {
    await App.scanLocalSource(sourceId)
    message.info('已开始扫描本地刮削目录')
    startPoll(sourceId)
  } catch (err: any) {
    message.error(err?.message || '启动扫描失败')
  }
}

function startPoll(sourceId: string) {
  if (pollTimer) clearInterval(pollTimer)
  pollTimer = setInterval(async () => {
    const prog = await App.getScanProgress(sourceId)
    scanMap[sourceId] = prog
    if (!prog.running) {
      if (pollTimer) {
        clearInterval(pollTimer)
        pollTimer = null
      }
      if (prog.lastError) {
        message.error(prog.lastError)
      } else if (prog.message) {
        message.success(prog.message)
      }
      emit('updated')
    }
  }, 600)
}

onBeforeUnmount(() => {
  if (pollTimer) clearInterval(pollTimer)
})

defineExpose({ openCreate })
</script>

<template>
  <div class="sources-page">
    <div class="page-header">
      <div>
        <h2>播放源管理</h2>
        <p>统一管理本地媒体目录与 Emby / Jellyfin / Plex 远端播放源</p>
      </div>
      <NButton type="primary" round @click="openCreate">
        <template #icon>
          <NIcon><AddOutline /></NIcon>
        </template>
        添加播放源
      </NButton>
    </div>

    <div class="source-cards">
      <NCard v-for="src in sources" :key="src.id" class="source-card" :bordered="false">
        <div class="card-top">
          <div class="card-title-row" @click="emit('open-source', src.id)">
            <span class="card-name">{{ src.name }}</span>
            <NTag size="small" :bordered="false" type="info">{{ src.type.toUpperCase() }}</NTag>
            <NTag size="small" :bordered="false">{{ src.itemCount }} 部作品</NTag>
          </div>
          <NSpace size="small">
            <NButton
              v-if="src.type === 'local'"
              size="small"
              secondary
              :loading="scanMap[src.id]?.running || src.scanning"
              @click="triggerScan(src.id)"
            >
              <template #icon>
                <NIcon><RefreshOutline /></NIcon>
              </template>
              扫描
            </NButton>
            <NButton size="small" quaternary @click="openEdit(src)">
              <template #icon>
                <NIcon><CreateOutline /></NIcon>
              </template>
            </NButton>
            <NPopconfirm @positive-click="handleDelete(src.id)">
              <template #trigger>
                <NButton size="small" quaternary type="error">
                  <template #icon>
                    <NIcon><TrashOutline /></NIcon>
                  </template>
                </NButton>
              </template>
              确定删除播放源「{{ src.name }}」及其本地索引？
            </NPopconfirm>
          </NSpace>
        </div>

        <div v-if="src.type === 'local'" class="path-list">
          <div v-for="p in src.localPaths" :key="p" class="path-chip">{{ p }}</div>
        </div>
        <div v-else class="path-chip">{{ src.url }}</div>

        <div v-if="scanMap[src.id]?.message" class="scan-status">
          {{ scanMap[src.id].message }}
        </div>
      </NCard>
    </div>

    <NModal v-model:show="showModal" preset="card" :title="form.id ? '编辑播放源' : '添加播放源'" style="width: 540px">
      <NForm label-placement="top">
        <NFormItem label="播放源类型">
          <NSelect v-model:value="form.type" :options="sourceTypeOptions" />
        </NFormItem>
        <NFormItem label="名称">
          <NInput v-model:value="form.name" placeholder="例如：本地番剧库 / 家用 Emby" />
        </NFormItem>

        <template v-if="form.type === 'local'">
          <NFormItem label="本地刮削目录（仅入库含 tvshow.nfo / movie.nfo 的目录）">
            <div class="dir-picker-box">
              <div v-for="(dir, idx) in form.localPaths" :key="dir" class="picked-dir">
                <span>{{ dir }}</span>
                <NButton size="tiny" quaternary type="error" @click="removeLocalDir(idx)">移除</NButton>
              </div>
              <NButton dashed block @click="addLocalDir">
                <template #icon>
                  <NIcon><FolderOpenOutline /></NIcon>
                </template>
                选择本地目录
              </NButton>
            </div>
          </NFormItem>
        </template>

        <template v-else>
          <NFormItem label="服务器地址">
            <NInput v-model:value="form.url" placeholder="https://emby.example.com:8920" />
          </NFormItem>
          <NFormItem label="用户名（账号登录时填写）">
            <NInput v-model:value="form.username" placeholder="留空则使用下方 API Key 登录" />
          </NFormItem>
          <NFormItem label="密码（账号登录时填写）">
            <NInput v-model:value="form.password" type="password" show-password-on="click" placeholder="与用户名配合使用" />
          </NFormItem>
          <NFormItem label="API Key（可选，优先于账号密码）">
            <NInput v-model:value="form.apiKey" type="password" show-password-on="click" placeholder="Emby / Jellyfin 控制台生成的 API Key" />
          </NFormItem>
          <NFormItem label="HTTP / SOCKS5 代理（可选）">
            <NInput v-model:value="form.proxyUrl" placeholder="http://127.0.0.1:7890" />
          </NFormItem>
          <NFormItem label="允许自签名 HTTPS 证书">
            <NSwitch v-model:value="form.skipTlsVerify" />
          </NFormItem>
        </template>
      </NForm>

      <template #footer>
        <NSpace justify="space-between">
          <NButton secondary :loading="testing" @click="handleTestConnection">测试连接</NButton>
          <NSpace>
            <NButton @click="showModal = false">取消</NButton>
            <NButton type="primary" :loading="saving" @click="handleSave">保存</NButton>
          </NSpace>
        </NSpace>
      </template>
    </NModal>
  </div>
</template>

<style scoped>
.sources-page {
  height: 100%;
  overflow-y: auto;
  padding: 76px 42px 48px;
}

.page-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 24px;
}

.page-header h2 {
  margin: 0 0 6px;
  font-size: 22px;
  font-weight: 700;
}

.page-header p {
  margin: 0;
  font-size: 13px;
  color: var(--ink-muted);
}

.source-cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(380px, 1fr));
  gap: 16px;
}

.source-card {
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
}

.card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.card-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
}

.card-name {
  font-size: 15px;
  font-weight: 700;
}

.path-list {
  margin-top: 12px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.path-chip {
  margin-top: 8px;
  padding: 6px 10px;
  border-radius: 8px;
  background: var(--bg-nav-hover);
  font-size: 12px;
  color: var(--ink-secondary);
  word-break: break-all;
}

.scan-status {
  margin-top: 10px;
  font-size: 12px;
  color: var(--accent);
}

.dir-picker-box {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.picked-dir {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 7px 10px;
  border-radius: 8px;
  background: var(--bg-nav-hover);
  font-size: 12.5px;
}
</style>
