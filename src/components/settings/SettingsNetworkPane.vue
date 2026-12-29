<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NInput, NInputNumber, NSelect, NSpace, NSwitch, useMessage } from 'naive-ui'
import { App, type AppSettings } from '../../mygo'

const props = defineProps<{
  settings: AppSettings
  isAvPlayer?: boolean
}>()

const message = useMessage()
const testingProxy = ref(false)

// 缺省配置保留局域网直连，界面用正向开关表达直连状态。
const bypassLAN = computed({
  get: () => !props.settings.proxyAllowLan,
  set: (enabled: boolean) => { props.settings.proxyAllowLan = !enabled },
})

// 缺省配置让播放器跟随全局代理。
const playerUsesProxy = computed({
  get: () => !props.settings.proxyBypassPlayer,
  set: (enabled: boolean) => { props.settings.proxyBypassPlayer = !enabled },
})

const cacheModeOptions = [
  { id: 'memory', label: '内存缓存' },
  { id: 'disk', label: '磁盘缓存（适合 4K 原盘）' },
]

const cacheReadAheadOptions = [
  { label: '60 秒', value: 60 },
  { label: '2 分钟', value: 120 },
  { label: '5 分钟', value: 300 },
  { label: '10 分钟', value: 600 },
]

const multiThreadConnsOptions = [
  { label: '2 线程', value: 2 },
  { label: '4 线程（推荐）', value: 4 },
  { label: '6 线程', value: 6 },
  { label: '8 线程', value: 8 },
]

const avForwardBufferOptions = [
  { label: '系统自动', value: 0 },
  { label: '15 秒', value: 15 },
  { label: '30 秒', value: 30 },
  { label: '60 秒', value: 60 },
  { label: '120 秒', value: 120 },
]

const avLiveCacheLimitOptions = [
  { id: 512, label: '512 MB' },
  { id: 1536, label: '1.5 GB（推荐）' },
  { id: 3072, label: '3 GB' },
]

// 测试表单中的代理地址，方便保存前确认可用。
async function handleTestProxy() {
  const addr = (props.settings.proxyUrl || '').trim()
  if (!addr) {
    message.warning('请先填写代理服务器地址')
    return
  }
  testingProxy.value = true
  try {
    const ms = await App.testProxy(addr)
    message.success(`代理连通正常（延迟 ${ms} ms）`)
  } catch (err: any) {
    message.error(err?.message || '代理连接失败')
  } finally {
    testingProxy.value = false
  }
}
</script>

<template>
  <section class="setting-pane">
    <div class="pane-head">
      <h2>网络与缓冲</h2>
      <p>配置全局网络代理、播放缓存与多线程流加速</p>
    </div>

    <div class="sub-heading">代理设置</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">全局代理</div>
          <div class="row-sub">开启后，应用联网默认使用代理。</div>
        </div>
        <NSwitch v-model:value="settings.proxyEnabled" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">代理地址</div>
          <div class="row-sub">支持 HTTP、HTTPS 与 SOCKS5 协议</div>
        </div>
        <div class="row-control wide" style="display: flex; gap: 8px; align-items: center">
          <NInput
            v-model:value="settings.proxyUrl"
            size="small"
            placeholder="http://127.0.0.1:7890"
            style="flex: 1"
          />
          <NButton
            size="small"
            secondary
            round
            :loading="testingProxy"
            :disabled="!settings.proxyUrl?.trim()"
            @click="handleTestProxy"
          >
            测试连接
          </NButton>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">播放器使用代理</div>
          <div class="row-sub">开启后，视频流和远端外挂字幕仍遵循直连规则。</div>
        </div>
        <NSwitch v-model:value="playerUsesProxy" :disabled="!settings.proxyEnabled" aria-label="播放器使用代理" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">局域网直连</div>
          <div class="row-sub">开启后，访问局域网时跳过代理。</div>
        </div>
        <NSwitch v-model:value="bypassLAN" aria-label="局域网直连" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">直连名单</div>
          <div class="row-sub">填写需要直连的 IP、CIDR 网段或域名，用逗号或换行分隔。域名也匹配其子域名。</div>
        </div>
        <div class="row-control wide">
          <NInput
            v-model:value="settings.proxyNoProxy"
            size="small"
            type="textarea"
            :autosize="{ minRows: 2, maxRows: 6 }"
            placeholder="203.0.113.8, 100.64.0.0/10, nas.example.com"
          />
        </div>
      </div>
    </div>

    <div class="sub-heading">缓冲与加速</div>
    <div class="group-box">
      <div v-if="isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">前置缓冲时长</div>
          <div class="row-sub">弱网或公网大码率片源可适当调大以减少卡顿</div>
        </div>
        <NSelect
          v-model:value="settings.avForwardBufferSec"
          size="small"
          :options="avForwardBufferOptions"
          style="width: 126px"
        />
      </div>

      <div v-if="isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">MKV 缓存上限</div>
          <div class="row-sub">长播大体积片源时自动回收早期分片，调大可保留更长回退窗口</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="MKV 长播分片缓存上限">
          <button
            v-for="opt in avLiveCacheLimitOptions"
            :key="opt.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.avLiveCacheLimitMb || 1536) === opt.id }"
            @click="settings.avLiveCacheLimitMb = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div v-if="!isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">缓存位置</div>
          <div class="row-sub">内存模式最快；磁盘模式可缓存大体积原盘，退出自动清理</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="播放缓存模式">
          <button
            v-for="opt in cacheModeOptions"
            :key="opt.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.cacheMode || 'memory') === opt.id }"
            @click="settings.cacheMode = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div v-if="!isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">缓冲大小（MB）与预读时长</div>
          <div class="row-sub">自动保留 1/3 用于回退，短距离回看无需重新缓冲</div>
        </div>
        <NSpace size="small" align="center">
          <NInputNumber v-model:value="settings.demuxerCacheMb" size="small" :min="64" :max="4096" :step="64" style="width: 108px" />
          <NSelect
            v-model:value="settings.cacheReadAheadSec"
            size="small"
            :options="cacheReadAheadOptions"
            style="width: 104px"
          />
        </NSpace>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">下一集预热</div>
          <div class="row-sub">提前预热下一集链接与弹幕，切集更流畅</div>
        </div>
        <NSwitch v-model:value="settings.prefetchNextEpisode" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">多线程流加速</div>
          <div class="row-sub">通过并发分片提升公网 Emby 与网盘的单连接速度</div>
        </div>
        <NSpace size="small" align="center">
          <NSelect
            v-if="settings.multiThreadStream"
            v-model:value="settings.multiThreadConns"
            size="small"
            :options="multiThreadConnsOptions"
            style="width: 126px"
          />
          <NSwitch v-model:value="settings.multiThreadStream" />
        </NSpace>
      </div>
    </div>
  </section>
</template>

<style scoped src="./pane-common.css"></style>
