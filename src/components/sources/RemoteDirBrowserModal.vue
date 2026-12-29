<script setup lang="ts">
import { ref, watch } from 'vue'
import { NButton, NIcon, NInput, useMessage } from 'naive-ui'
import { CloseOutline, FolderOpenOutline, RefreshOutline } from '@vicons/ionicons5'
import { App, type MediaSource, type RemoteDirEntry } from '../../mygo'

const props = withDefaults(
  defineProps<{
    show: boolean
    source: MediaSource
    typeLabel: string
    selectedPaths: string[]
    startPath?: string
  }>(),
  {
    startPath: '/',
  },
)

const emit = defineEmits<{
  'update:show': [value: boolean]
  'add-path': [path: string]
}>()

const message = useMessage()

const remoteBrowserPath = ref('/')
const remoteBrowserLoading = ref(false)
const remoteBrowserEntries = ref<RemoteDirEntry[]>([])
const remoteBrowserError = ref('')
const manualRemoteDir = ref('')

watch(
  () => props.show,
  (vis) => {
    if (!vis) return
    manualRemoteDir.value = ''
    void loadRemoteDir(props.startPath || '/')
  },
)

async function loadRemoteDir(targetPath: string) {
  remoteBrowserLoading.value = true
  remoteBrowserError.value = ''
  const clean = targetPath.startsWith('/') ? targetPath : `/${targetPath}`
  remoteBrowserPath.value = clean
  try {
    const list = await App.browseRemoteDirs(props.source, clean)
    remoteBrowserEntries.value = list || []
  } catch (err: any) {
    remoteBrowserEntries.value = []
    remoteBrowserError.value = err?.message || '读取远程目录失败'
  } finally {
    remoteBrowserLoading.value = false
  }
}

function goRemoteParentDir() {
  const cur = remoteBrowserPath.value
  if (cur === '/' || !cur) return
  const parts = cur.split('/').filter(Boolean)
  parts.pop()
  void loadRemoteDir(parts.length ? `/${parts.join('/')}` : '/')
}

function addRemoteDirPath(dirPath: string) {
  const clean = dirPath.trim() ? (dirPath.trim().startsWith('/') ? dirPath.trim() : `/${dirPath.trim()}`) : '/'
  emit('add-path', clean)
  message.success(`已添加远程目录：${clean}`)
}

function handleAddManualRemoteDir() {
  const raw = manualRemoteDir.value.trim()
  if (!raw) return
  addRemoteDirPath(raw)
  manualRemoteDir.value = ''
}
</script>

<template>
  <Teleport to="body">
    <Transition name="remote-modal-fade" :duration="180">
      <div v-if="show" class="remote-modal-layer">
        <div class="remote-modal-mask" @mousedown="emit('update:show', false)" />
        <div class="remote-modal-panel" role="dialog" aria-modal="true">
          <div class="remote-modal-head">
            <div>
              <h3>选择 {{ typeLabel }} 远程目录</h3>
              <p>当前路径：{{ remoteBrowserPath }}</p>
            </div>
            <button type="button" class="remote-modal-close" aria-label="关闭" @click="emit('update:show', false)">
              <NIcon :size="16"><CloseOutline /></NIcon>
            </button>
          </div>

          <div class="remote-modal-body">
            <div class="remote-browser-bar">
              <div class="remote-bar-left">
                <NButton
                  size="small"
                  secondary
                  :disabled="remoteBrowserPath === '/' || remoteBrowserLoading"
                  @click="goRemoteParentDir"
                >
                  返回上级
                </NButton>
                <NButton size="small" secondary :disabled="remoteBrowserLoading" @click="loadRemoteDir(remoteBrowserPath)">
                  <template #icon>
                    <NIcon :size="14" :class="{ 'spin-icon': remoteBrowserLoading }"><RefreshOutline /></NIcon>
                  </template>
                  刷新
                </NButton>
              </div>
              <NButton size="small" type="primary" secondary @click="addRemoteDirPath(remoteBrowserPath)">
                添加当前目录
              </NButton>
            </div>

            <div class="remote-manual-row">
              <NInput
                v-model:value="manualRemoteDir"
                size="small"
                placeholder="或直接输入远程路径，如 /动漫/新番"
                @keyup.enter="handleAddManualRemoteDir"
              />
              <NButton size="small" @click="handleAddManualRemoteDir">添加</NButton>
            </div>

            <div class="remote-dir-list">
              <div v-if="remoteBrowserLoading" class="remote-dir-empty">正在读取远程目录...</div>
              <div v-else-if="remoteBrowserError" class="remote-dir-empty is-err">
                <div>{{ remoteBrowserError }}</div>
                <div class="remote-err-actions">
                  <NButton size="tiny" secondary @click="loadRemoteDir(remoteBrowserPath)">重试</NButton>
                  <NButton v-if="remoteBrowserPath !== '/'" size="tiny" secondary @click="loadRemoteDir('/')">
                    返回根目录
                  </NButton>
                </div>
              </div>
              <div v-else-if="remoteBrowserEntries.length === 0" class="remote-dir-empty">该目录下没有子目录</div>
              <div v-for="entry in remoteBrowserEntries" :key="entry.path" class="remote-dir-item">
                <button type="button" class="remote-dir-open" @click="loadRemoteDir(entry.path)">
                  <NIcon :size="15"><FolderOpenOutline /></NIcon>
                  <span class="remote-dir-name">{{ entry.name }}</span>
                </button>
                <NButton
                  size="tiny"
                  secondary
                  :type="selectedPaths.includes(entry.path) ? 'success' : 'default'"
                  @click="addRemoteDirPath(entry.path)"
                >
                  {{ selectedPaths.includes(entry.path) ? '已添加' : '选择' }}
                </NButton>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.remote-modal-layer {
  position: fixed;
  inset: 0;
  z-index: 2100;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.remote-modal-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .remote-modal-mask {
  background: rgba(6, 10, 18, 0.56);
}

.remote-modal-panel {
  position: relative;
  z-index: 1;
  width: min(500px, 92vw);
  max-height: 88vh;
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  background: var(--bg-modal-surface, color-mix(in srgb, var(--bg-surface-strong) 92%, transparent));
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  border: 1px solid var(--border-strong);
  box-shadow: 0 24px 60px rgba(0, 0, 0, 0.36);
  overflow: hidden;
}

.remote-modal-head {
  flex-shrink: 0;
  padding: 18px 22px 14px;
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  border-bottom: 1px solid var(--border-subtle);
}

.remote-modal-head h3 {
  margin: 0;
  font-size: 16.5px;
  font-weight: 700;
  color: var(--ink-primary);
}

.remote-modal-head p {
  margin: 3px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
}

.remote-modal-close {
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: none;
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.remote-modal-close:hover {
  background: var(--border-subtle);
  color: var(--ink-primary);
}

.remote-modal-body {
  flex: 1 1 auto;
  min-height: 0;
  padding: 18px 22px 20px;
  overflow-y: auto;
  overscroll-behavior: contain;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.remote-browser-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.remote-bar-left {
  display: flex;
  align-items: center;
  gap: 8px;
}

.remote-manual-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.remote-dir-list {
  max-height: 300px;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.remote-dir-empty {
  padding: 28px 12px;
  text-align: center;
  font-size: 12.5px;
  color: var(--ink-muted);
}

.remote-dir-empty.is-err {
  color: #f87171;
}

.remote-err-actions {
  margin-top: 10px;
  display: flex;
  justify-content: center;
  gap: 8px;
}

.remote-dir-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 6px 10px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.remote-dir-open {
  flex: 1;
  min-width: 0;
  border: none;
  background: transparent;
  color: var(--ink-primary);
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}

.remote-dir-open:hover {
  color: var(--accent);
}

.remote-dir-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.spin-icon {
  animation: remote-spin 0.85s linear infinite;
}

@keyframes remote-spin {
  to {
    transform: rotate(360deg);
  }
}

.remote-modal-fade-enter-active .remote-modal-mask,
.remote-modal-fade-leave-active .remote-modal-mask {
  transition: opacity 0.18s ease;
}

.remote-modal-fade-enter-active .remote-modal-panel,
.remote-modal-fade-leave-active .remote-modal-panel {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.remote-modal-fade-enter-from .remote-modal-mask,
.remote-modal-fade-leave-to .remote-modal-mask {
  opacity: 0;
}

.remote-modal-fade-enter-from .remote-modal-panel,
.remote-modal-fade-leave-to .remote-modal-panel {
  opacity: 0;
  transform: scale(0.96) translateY(6px);
}
</style>
