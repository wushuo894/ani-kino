<script setup lang="ts">
import { ref, watch } from 'vue'
import { NButton, NIcon, NInput, NInputNumber, NSelect, NSwitch, useMessage } from 'naive-ui'
import AppPopover from '../common/AppPopover.vue'
import { FolderOpenOutline } from '@vicons/ionicons5'
import { App, type AppSettings } from '../../mygo'

const props = defineProps<{
  settings: AppSettings
}>()

const message = useMessage()

const defaultDownloadDir = ref('')
const moviePathPreview = ref('')
const seriesPathPreview = ref('')

const movieTemplateTokens: { token: string; label: string }[] = [
  { token: '${initial}', label: '首字母' },
  { token: '${source}', label: '播放源' },
  { token: '${title}', label: '作品名' },
  { token: '${originalTitle}', label: '原名' },
  { token: '${year}', label: '年份' },
  { token: '${resolution}', label: '分辨率' },
  { token: '${videoRange}', label: 'HDR/DV' },
  { token: '${filename}', label: '原文件名' },
  { token: '${ext}', label: '扩展名' },
]

const seriesTemplateTokens: { token: string; label: string }[] = [
  { token: '${initial}', label: '首字母' },
  { token: '${source}', label: '播放源' },
  { token: '${title}', label: '作品名' },
  { token: '${originalTitle}', label: '原名' },
  { token: '${year}', label: '年份' },
  { token: '${season}', label: '季号' },
  { token: '${season00}', label: '两位季号' },
  { token: '${episode}', label: '集号' },
  { token: '${episode00}', label: '两位集号' },
  { token: '${episodeTitle}', label: '单集标题' },
  { token: '${resolution}', label: '分辨率' },
  { token: '${videoRange}', label: 'HDR/DV' },
  { token: '${filename}', label: '原文件名' },
  { token: '${ext}', label: '扩展名' },
]

async function refreshDownloadPreviews() {
  try {
    if (!defaultDownloadDir.value) {
      defaultDownloadDir.value = await App.getDefaultDownloadDir()
    }
    const [mPrev, sPrev] = await Promise.all([
      App.previewDownloadPath(props.settings.downloadDir || '', props.settings.downloadMovieTemplate || '', true),
      App.previewDownloadPath(props.settings.downloadDir || '', props.settings.downloadSeriesTemplate || '', false),
    ])
    moviePathPreview.value = mPrev
    seriesPathPreview.value = sPrev
  } catch {
    // 忽略预览失败
  }
}

watch(
  () => [props.settings.downloadDir, props.settings.downloadMovieTemplate, props.settings.downloadSeriesTemplate],
  () => {
    void refreshDownloadPreviews()
  },
  { immediate: true },
)

async function pickDownloadDir() {
  try {
    const picked = await App.pickDownloadDirectory()
    if (picked) {
      props.settings.downloadDir = picked
    }
  } catch (err: any) {
    message.error(err?.message || '选择下载目录失败')
  }
}

function appendTemplateToken(kind: 'movie' | 'series', token: string) {
  if (kind === 'movie') {
    props.settings.downloadMovieTemplate = (props.settings.downloadMovieTemplate || '') + token
  } else {
    props.settings.downloadSeriesTemplate = (props.settings.downloadSeriesTemplate || '') + token
  }
}

function resetDownloadTemplates() {
  props.settings.downloadMovieTemplate = '${initial}/${title} (${year})/${filename}'
  props.settings.downloadSeriesTemplate = '${initial}/${title} (${year})/Season ${season00}/${filename}'
}
</script>

<template>
  <section class="setting-pane">
    <div class="pane-head">
      <h2>媒体下载</h2>
      <p>配置本地保存目录、命名规则与下载行为</p>
    </div>

    <div class="sub-heading-row">
      <div class="sub-heading">保存位置与命名</div>
      <NButton size="tiny" quaternary @click="resetDownloadTemplates">恢复默认模板</NButton>
    </div>
    <div class="group-box">
      <div class="setting-row setting-row-stack">
        <div class="row-text">
          <div class="row-title">下载目录</div>
          <div class="row-sub">
            留空默认保存至 {{ defaultDownloadDir || '~/Downloads/AniKino' }}
          </div>
        </div>
        <div class="dl-tmpl-input-row">
          <NInput
            v-model:value="settings.downloadDir"
            size="small"
            clearable
            :placeholder="defaultDownloadDir || '~/Downloads/AniKino'"
          />
          <NButton size="small" secondary @click="pickDownloadDir">
            <template #icon><NIcon><FolderOpenOutline /></NIcon></template>
            选择
          </NButton>
        </div>
      </div>

      <div class="setting-row setting-row-stack">
        <div class="row-text">
          <div class="row-title">电影命名模板</div>
          <div class="row-sub">支持 ${} 变量，无年份时自动省略空括号</div>
        </div>
        <div class="dl-tmpl-editor">
          <div class="dl-tmpl-input-row">
            <NInput
              v-model:value="settings.downloadMovieTemplate"
              size="small"
              placeholder="${initial}/${title} (${year})/${filename}"
            />
            <AppPopover trigger="click" placement="bottom-end" :show-arrow="false">
              <template #trigger>
                <NButton size="small" secondary>插入变量</NButton>
              </template>
              <div class="dl-token-popover">
                <div class="dl-token-pop-title">点击追加占位符</div>
                <div class="dl-token-grid">
                  <button
                    v-for="tk in movieTemplateTokens"
                    :key="'m:' + tk.token"
                    type="button"
                    class="dl-token-chip"
                    @click="appendTemplateToken('movie', tk.token)"
                  >
                    <span class="dl-tk-code">{{ tk.token }}</span>
                    <span class="dl-tk-desc">{{ tk.label }}</span>
                  </button>
                </div>
              </div>
            </AppPopover>
          </div>
          <div v-if="moviePathPreview" class="dl-preview-line" :title="moviePathPreview">
            示例：{{ moviePathPreview }}
          </div>
        </div>
      </div>

      <div class="setting-row setting-row-stack">
        <div class="row-text">
          <div class="row-title">剧集命名模板</div>
          <div class="row-sub">支持首字母、季集补零与画质规格等变量</div>
        </div>
        <div class="dl-tmpl-editor">
          <div class="dl-tmpl-input-row">
            <NInput
              v-model:value="settings.downloadSeriesTemplate"
              size="small"
              placeholder="${initial}/${title} (${year})/Season ${season00}/${filename}"
            />
            <AppPopover trigger="click" placement="bottom-end" :show-arrow="false">
              <template #trigger>
                <NButton size="small" secondary>插入变量</NButton>
              </template>
              <div class="dl-token-popover">
                <div class="dl-token-pop-title">点击追加占位符</div>
                <div class="dl-token-grid">
                  <button
                    v-for="tk in seriesTemplateTokens"
                    :key="'s:' + tk.token"
                    type="button"
                    class="dl-token-chip"
                    @click="appendTemplateToken('series', tk.token)"
                  >
                    <span class="dl-tk-code">{{ tk.token }}</span>
                    <span class="dl-tk-desc">{{ tk.label }}</span>
                  </button>
                </div>
              </div>
            </AppPopover>
          </div>
          <div v-if="seriesPathPreview" class="dl-preview-line" :title="seriesPathPreview">
            示例：{{ seriesPathPreview }}
          </div>
        </div>
      </div>
    </div>

    <div class="sub-heading">队列与文件</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">同时下载任务数</div>
          <div class="row-sub">并发下载上限（1~5）</div>
        </div>
        <NInputNumber
          v-model:value="settings.downloadMaxConcurrent"
          size="small"
          :min="1"
          :max="5"
          style="width: 110px"
        />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">下载限速（MB/s）</div>
          <div class="row-sub">设为 0 不限速</div>
        </div>
        <NInputNumber
          v-model:value="settings.downloadSpeedLimitMb"
          size="small"
          :min="0"
          :max="500"
          style="width: 110px"
        />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">断流自动重试次数</div>
          <div class="row-sub">网络波动时自动续传的次数，设为 0 不重试</div>
        </div>
        <NInputNumber
          v-model:value="settings.downloadMaxRetries"
          size="small"
          :min="0"
          :max="5"
          style="width: 110px"
        />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">已有同名文件</div>
          <div class="row-sub">自动：文件名与大小均一致则跳过，否则覆盖</div>
        </div>
        <NSelect
          v-model:value="settings.downloadConflictPolicy"
          size="small"
          style="width: 140px"
          :options="[
            { label: '自动', value: 'auto' },
            { label: '跳过', value: 'skip' },
            { label: '覆盖', value: 'overwrite' },
          ]"
        />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">同时下载外挂字幕</div>
          <div class="row-sub">将匹配的外挂字幕按视频同名保存到同目录</div>
        </div>
        <NSwitch v-model:value="settings.downloadWithSubtitles" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">删除文件时清理空目录</div>
          <div class="row-sub">向上清理残留的空文件夹，保留下载根目录</div>
        </div>
        <NSwitch v-model:value="settings.downloadCleanEmptyDirs" />
      </div>
    </div>

    <div class="sub-heading">行为与通知</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">播放时暂停下载</div>
          <div class="row-sub">开始播放后暂停队列，退出播放自动恢复</div>
        </div>
        <NSwitch v-model:value="settings.downloadPauseOnPlay" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">启动时自动续传</div>
          <div class="row-sub">重新打开应用后自动继续未完成的下载</div>
        </div>
        <NSwitch v-model:value="settings.downloadAutoResume" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">下载时阻止休眠</div>
          <div class="row-sub">有进行中的下载任务时保持电脑唤醒</div>
        </div>
        <NSwitch v-model:value="settings.downloadPreventSleep" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">完成通知</div>
          <div class="row-sub">整部完成：剧集全部下完提醒一次，电影下完立即提醒</div>
        </div>
        <NSelect
          v-model:value="settings.downloadNotifyMode"
          size="small"
          style="width: 140px"
          :options="[
            { label: '整部完成', value: 'batch' },
            { label: '每集完成', value: 'each' },
            { label: '关闭', value: 'off' },
          ]"
        />
      </div>
    </div>
  </section>
</template>

<style scoped src="./pane-common.css"></style>
<style scoped>
.sub-heading-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.sub-heading-row .sub-heading {
  margin-bottom: 0;
}

.setting-row-stack {
  flex-direction: column;
  align-items: stretch !important;
  gap: 10px !important;
}

.dl-tmpl-editor {
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: 100%;
}

.dl-tmpl-input-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.dl-token-popover {
  width: 340px;
  max-width: 82vw;
  padding: 4px 2px;
}

.dl-token-pop-title {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--ink-muted);
  margin-bottom: 8px;
}

.dl-token-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
}

.dl-token-chip {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 5px 8px;
  border-radius: 7px;
  border: none;
  background: rgba(148, 163, 184, 0.1);
  color: var(--ink-primary);
  font-size: 11px;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.dl-token-chip:hover {
  color: var(--accent, #818cf8);
  background: rgba(99, 102, 241, 0.16);
}

.dl-tk-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-weight: 600;
}

.dl-tk-desc {
  font-size: 10.5px;
  color: var(--ink-muted);
  flex-shrink: 0;
}

.dl-preview-line {
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--ink-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  white-space: normal;
  word-break: break-all;
  padding: 5px 9px;
  border-radius: 7px;
  background: var(--bg-nav-hover);
}
</style>
