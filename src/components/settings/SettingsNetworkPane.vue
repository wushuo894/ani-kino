<script setup lang="ts">
import { ref } from 'vue'
import { NButton, NInput, NInputNumber, NSelect, NSpace, NSwitch, useMessage } from 'naive-ui'
import { App, type AppSettings } from '../../mygo'

const props = defineProps<{
  settings: AppSettings
}>()

const message = useMessage()
const testingProxy = ref(false)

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

    <div class="sub-heading">网络代理</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">全局代理</div>
          <div class="row-sub">默认作用于所有网络请求，单个播放源可单独覆盖或设为直连</div>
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
            测试
          </NButton>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">播放器走代理</div>
          <div class="row-sub">将视频流一并经代理转发，局域网地址默认直连</div>
        </div>
        <NSwitch v-model:value="settings.proxyForMpv" :disabled="!settings.proxyEnabled" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">直连名单</div>
          <div class="row-sub">逗号分隔，已内置常见局域网段自动直连</div>
        </div>
        <div class="row-control wide">
          <NInput
            v-model:value="settings.proxyNoProxy"
            size="small"
            placeholder=".local, my-nas.org, 100.64.0.0/10"
          />
        </div>
      </div>
    </div>

    <div class="sub-heading">缓冲与加速</div>
    <div class="group-box">
      <div class="setting-row">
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

      <div class="setting-row">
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
