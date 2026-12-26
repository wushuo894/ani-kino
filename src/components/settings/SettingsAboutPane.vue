<script setup lang="ts">
import { NButton, NIcon, NSpace, useMessage } from 'naive-ui'
import { CopyOutline } from '@vicons/ionicons5'
import { useCopy } from '../../composables/useCopy'
import { App, type PlayerRuntimeStatus } from '../../mygo'

const props = defineProps<{
  appVersion: string
  status: PlayerRuntimeStatus | null
}>()

const emit = defineEmits<{
  'check-updates': []
  'export-diagnostics': []
}>()

const message = useMessage()
const { copyText } = useCopy()

async function handleCopyAppInfo() {
  const lines = [
    `AniKino v${props.appVersion}`,
    `播放内核：${props.status?.libmpvReady ? props.status.libmpvVersion || 'libmpv 已就绪' : '未下载'}`,
    `超分着色器：${props.status?.shadersReady ? `${props.status.shaderCount} 个 GLSL` : '未安装'}`,
    `字幕字体：${props.status?.fontReady ? '思源黑体已就绪' : '未下载'}`,
  ]
  const ok = await copyText(lines.join('\n'))
  if (ok) message.success('已复制版本与环境信息')
  else message.error('复制失败')
}
</script>

<template>
  <section class="setting-pane">
    <div class="about-hero">
      <div class="about-app-icon">
        <img src="/favicon.svg" alt="AniKino" draggable="false" />
      </div>
      <div class="about-title-row">
        <h2>AniKino</h2>
        <span class="about-version-pill">v{{ appVersion }}</span>
      </div>
      <p class="about-tagline">多源影院级桌面媒体库与播放器</p>
    </div>

    <div class="afdian-card">
      <div class="afdian-copy">
        <div class="afdian-title">支持 AniKino 持续维护</div>
        <div class="afdian-desc">
          如果 AniKino 为你的追番与观影体验带来了便利，欢迎通过爱发电请作者喝杯咖啡。
        </div>
      </div>
      <button
        type="button"
        class="afdian-cta"
        title="前往爱发电支持"
        @click="App.openExternalURL('https://ifdian.net/a/wushuo894')"
      >
        <img src="/support_aifadian.svg" alt="在爱发电支持我" draggable="false" />
      </button>
    </div>

    <div class="sub-heading">运行环境</div>
    <div class="group-box">
      <div class="setting-row compact">
        <span class="row-title">项目地址</span>
        <button
          type="button"
          class="about-link-btn"
          @click="App.openExternalURL('https://github.com/wushuo894/ani-kino')"
        >
          https://github.com/wushuo894/ani-kino
        </button>
      </div>
      <div class="setting-row compact">
        <span class="row-title">应用版本</span>
        <span class="about-val">v{{ appVersion }}</span>
      </div>
      <div class="setting-row compact">
        <span class="row-title">内置播放内核</span>
        <span class="about-val">
          {{ status?.libmpvReady ? status.libmpvVersion || 'libmpv 已就绪' : '未下载' }}
        </span>
      </div>
      <div class="setting-row compact">
        <span class="row-title">超分着色器</span>
        <span class="about-val">
          {{ status?.shadersReady ? `Anime4K · ${status.shaderCount} 个 GLSL` : '未安装' }}
        </span>
      </div>
      <div class="setting-row compact">
        <span class="row-title">支持播放源</span>
        <span class="about-val">Emby · Jellyfin · Plex · 本地刮削目录</span>
      </div>
    </div>

    <div class="sub-heading">更新与诊断</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">检查新版本</div>
          <div class="row-sub">通过 MyGo 自动更新检查最新发行版本</div>
        </div>
        <NButton size="small" secondary @click="emit('check-updates')">检查更新</NButton>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">核心开源技术</div>
          <div class="row-sub">libmpv · Anime4K · MyGo · Vue 3 · Naive UI</div>
        </div>
        <NSpace size="small">
          <NButton size="small" secondary @click="handleCopyAppInfo">
            <template #icon>
              <NIcon><CopyOutline /></NIcon>
            </template>
            复制环境信息
          </NButton>
          <NButton size="small" secondary @click="emit('export-diagnostics')">导出诊断包</NButton>
        </NSpace>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">本地配置与日志目录</div>
          <div class="row-sub">快速定位应用数据、凭据与运行日志</div>
        </div>
        <NSpace size="small">
          <NButton size="small" secondary @click="App.openDataDirectory()">数据目录</NButton>
          <NButton size="small" secondary @click="App.openLogDirectory()">日志目录</NButton>
        </NSpace>
      </div>
    </div>
  </section>
</template>

<style scoped>
@import './pane-common.css';

.about-hero {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 28px 20px 24px;
  margin-bottom: 18px;
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.about-app-icon {
  width: 76px;
  height: 76px;
  border-radius: 20px;
  background: linear-gradient(180deg, #6366f1 0%, #4338ca 100%);
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 10px 26px rgba(79, 70, 229, 0.32);
  margin-bottom: 14px;
}

.about-app-icon img {
  width: 60px;
  height: 60px;
  display: block;
}

.about-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.about-title-row h2 {
  margin: 0;
  font-size: 20px;
  font-weight: 700;
  color: var(--ink-primary);
}

.about-version-pill {
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--accent);
  background: var(--accent-soft);
  border: 1px solid var(--accent-border);
}

.about-tagline {
  margin: 6px 0 0;
  font-size: 13px;
  color: var(--ink-muted);
}

.about-val {
  font-size: 12.5px;
  color: var(--ink-secondary);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.about-link-btn {
  border: none;
  background: transparent;
  padding: 0;
  font-size: 12.5px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: var(--accent);
  cursor: pointer;
}

.about-link-btn:hover {
  text-decoration: underline;
}

.afdian-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
  padding: 16px 20px;
  margin-bottom: 18px;
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.afdian-copy {
  min-width: 0;
  flex: 1;
}

.afdian-title {
  font-size: 14.5px;
  font-weight: 700;
  color: var(--ink-primary);
}

.afdian-desc {
  margin-top: 4px;
  font-size: 12.5px;
  color: var(--ink-muted);
  line-height: 1.55;
}

.afdian-cta {
  border: none;
  background: transparent;
  padding: 0;
  flex-shrink: 0;
  cursor: pointer;
  border-radius: 10px;
  overflow: hidden;
  transition: transform 0.16s ease, opacity 0.16s ease;
}

.afdian-cta:hover {
  transform: translateY(-1px);
  opacity: 0.92;
}

.afdian-cta img {
  display: block;
  height: 44px;
  width: auto;
}
</style>
