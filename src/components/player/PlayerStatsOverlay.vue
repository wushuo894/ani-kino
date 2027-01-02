<script setup lang="ts">
import { computed, ref } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import { formatSpeed } from '../../utils/downloadDisplay'
import { formatRenderOutput, formatVideoRangeLabel, type RenderOutputInfo } from '../../utils/mediaTrackFormat'
import { App as Backend, type AVPlayerPlaybackMetrics } from '../../mygo'

const props = defineProps<RenderOutputInfo & {
  systemPlayback?: boolean
  engineLabel?: string
  videoWidth: number
  videoHeight: number
  videoCodec: string
  hwdecCurrent: string
  fps: number
  colorInfo: string
  sourceColorInfo?: string
  audioInfo: string
  videoBitrate: number
  audioBitrate: number
  avPlayerMetrics?: AVPlayerPlaybackMetrics
  cacheDurationSec: number
  cacheSpeedBytes: number
  avSyncSec: number
  qualitySummary: string
  subDelay: number
  offlineLocal?: boolean
}>()

const cpuPercent = ref<number>(-1)
const gpuPercent = ref<number>(-1)
let pollingUsage = false

async function pollUsage() {
  if (pollingUsage) return
  pollingUsage = true
  try {
    const u = await Backend.getSystemUsage()
    if (u) {
      cpuPercent.value = typeof u.cpuPercent === 'number' ? u.cpuPercent : -1
      gpuPercent.value = typeof u.gpuPercent === 'number' ? u.gpuPercent : -1
    }
  } catch {
    // 忽略采样异常
  } finally {
    pollingUsage = false
  }
}

useIntervalFn(() => {
  void pollUsage()
}, 2000, { immediateCallback: true })

function formatBitrate(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '-'
  const kbps = bps / 1000
  if (kbps < 1000) return `${Math.round(kbps)} kbps`
  return `${(kbps / 1000).toFixed(1)} Mbps`
}

function formatPct(val: number): string {
  if (!Number.isFinite(val) || val < 0) return '-'
  return `${Math.round(val)}%`
}

const decodeModeInfo = computed(() => {
  const raw = (props.hwdecCurrent || '').trim().toLowerCase()
  if (!raw || raw === 'no' || raw === 'none') {
    return { label: '软件解码', isHW: false }
  }
  const map: Record<string, string> = {
    videotoolbox: 'VideoToolbox',
    'videotoolbox-copy': 'VideoToolbox (拷贝)',
    d3d11va: 'D3D11VA',
    'd3d11va-copy': 'D3D11VA (拷贝)',
    dxva2: 'DXVA2',
    'dxva2-copy': 'DXVA2 (拷贝)',
    nvdec: 'NVDEC',
    'nvdec-copy': 'NVDEC (拷贝)',
    cuda: 'CUDA',
    'cuda-copy': 'CUDA (拷贝)',
    vaapi: 'VAAPI',
    'vaapi-copy': 'VAAPI (拷贝)',
    vdpau: 'VDPAU',
    vulkan: 'Vulkan',
    'vulkan-copy': 'Vulkan (拷贝)',
  }
  return { label: `硬解 · ${map[raw] || props.hwdecCurrent}`, isHW: true }
})

// mpv 的编码配置缺失时可能返回 hevc ((null))，只省略末尾的占位值。
const videoCodecLabel = computed(() =>
  (props.videoCodec ?? '').trim().replace(/(?:\s*\(\s*(?:\(\s*null\s*\)|null)\s*\)|^null)$/i, '') || '-',
)

// 播放器的渲染目标与显示器最终呈现的范围可能不同。
const displayOutputLabel = computed(() => formatRenderOutput(props))

const bitrateSummary = computed(() => {
  const total = (props.videoBitrate || 0) + (props.audioBitrate || 0)
  return formatBitrate(total > 0 ? total : props.videoBitrate)
})

// 首帧耗时来自 AniKino 的完整起播计时。缺少采样时沿用面板的空值。
const firstFrameLabel = computed(() => {
  const ms = props.avPlayerMetrics?.firstFrameMs
  if (ms == null) return '-'
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(2)} s`
})

const cacheSummary = computed(() => {
  const sec = props.cacheDurationSec > 0 ? `+${Math.round(props.cacheDurationSec)}s` : '+0s'
  return `${sec} · ${formatSpeed(props.cacheSpeedBytes)}`
})

const avSyncText = computed(() => {
  const v = Number.isFinite(props.avSyncSec) ? props.avSyncSec : 0
  const sign = v > 0.0005 ? '+' : ''
  return `${sign}${v.toFixed(3)}s`
})
</script>

<template>
  <aside class="stats-card">
    <div class="stats-title">AniKino 实时渲染统计</div>

    <div v-if="engineLabel" class="stats-row">
      <span>播放内核</span>
      <span class="mono">{{ engineLabel }}</span>
    </div>
    <div v-if="offlineLocal" class="stats-row">
      <span>播放来源</span>
      <span class="decode-pill hw">本地离线</span>
    </div>
    <div class="stats-row">
      <span>解码方式</span>
      <span class="decode-pill" :class="decodeModeInfo.isHW ? 'hw' : 'sw'">
        {{ decodeModeInfo.label }}
      </span>
    </div>
    <div class="stats-row">
      <span>CPU / GPU</span>
      <span class="mono">
        <span :class="{ 'usage-warn': cpuPercent >= 80 }">CPU {{ formatPct(cpuPercent) }}</span>
        <span class="usage-sep">·</span>
        <span :class="{ 'usage-warn': gpuPercent >= 80 }">GPU {{ formatPct(gpuPercent) }}</span>
      </span>
    </div>

    <div class="stats-divider" />

    <div class="stats-row">
      <span>分辨率</span>
      <span class="mono">{{ videoWidth || '-' }} × {{ videoHeight || '-' }}</span>
    </div>
    <div class="stats-row">
      <span>帧率</span>
      <span class="mono">{{ fps ? fps.toFixed(2) + ' fps' : '-' }}</span>
    </div>
    <div class="stats-row">
      <span>源片色彩</span>
      <span class="val-wrap">{{ formatVideoRangeLabel(sourceColorInfo) || '未检测到' }}</span>
    </div>
    <div class="stats-row">
      <span title="送入解码器的视频位深、色域和传输曲线">解码色彩</span>
      <span class="val-wrap">{{ colorInfo || '未检测到' }}</span>
    </div>
    <div class="stats-row">
      <span title="播放器报告的渲染输出，系统和显示器仍可能进行色彩转换">渲染输出</span>
      <span class="val-wrap">{{ displayOutputLabel }}</span>
    </div>
    <div class="stats-row">
      <span>视频编码</span>
      <span class="val-wrap">{{ videoCodecLabel }}</span>
    </div>
    <div v-if="!systemPlayback" class="stats-row">
      <span>画质模式</span>
      <span>{{ qualitySummary }}</span>
    </div>

    <div class="stats-divider" />

    <div v-if="audioInfo" class="stats-row">
      <span>音频规格</span>
      <span class="val-ellipsis" :title="audioInfo">{{ audioInfo }}</span>
    </div>
    <div class="stats-row">
      <span>{{ systemPlayback ? '媒体码率' : '实时码率' }}</span>
      <span class="mono">{{ bitrateSummary }}</span>
    </div>
    <template v-if="systemPlayback">
      <div class="stats-row">
        <span title="播放请求到首帧显示">首帧耗时</span>
        <span class="mono">{{ firstFrameLabel }}</span>
      </div>
      <div class="stats-row">
        <span title="AVPlayer 最近一条访问日志的累计值">掉帧 / 卡顿</span>
        <span class="mono">{{ avPlayerMetrics?.droppedFrames ?? '-' }} / {{ avPlayerMetrics?.stalls ?? '-' }}</span>
      </div>
      <div class="stats-row">
        <span>视频 / 音频平均码率</span>
        <span class="mono">{{ formatBitrate(avPlayerMetrics?.averageVideoBitrate ?? 0) }} / {{ formatBitrate(avPlayerMetrics?.averageAudioBitrate ?? 0) }}</span>
      </div>
    </template>
    <div class="stats-row">
      <span>缓冲 / 网速</span>
      <span class="mono">{{ cacheSummary }}</span>
    </div>
    <div v-if="!systemPlayback" class="stats-row">
      <span>音画同步</span>
      <span class="mono" :class="{ 'sync-warn': Math.abs(avSyncSec) > 0.05 }">{{ avSyncText }}</span>
    </div>
    <div class="stats-row">
      <span>字幕延迟</span>
      <span class="mono">{{ subDelay.toFixed(1) }}s</span>
    </div>
  </aside>
</template>

<style scoped>
.stats-card {
  position: absolute;
  top: 76px;
  left: 24px;
  z-index: 12;
  width: 282px;
  padding: 12px 14px;
  border-radius: 14px;
  background: rgba(12, 16, 24, 0.8);
  backdrop-filter: blur(20px);
  border: 1px solid rgba(255, 255, 255, 0.14);
  color: #e2e8f0;
  font-size: 12px;
  display: flex;
  flex-direction: column;
  gap: 5px;
  pointer-events: none;
}

.stats-title {
  font-weight: 700;
  color: #ffffff;
  margin-bottom: 3px;
}

.stats-divider {
  height: 1px;
  margin: 3px 0;
  background: rgba(255, 255, 255, 0.1);
}

.stats-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
  color: rgba(226, 232, 240, 0.82);
}

.stats-row > span:first-child {
  flex-shrink: 0;
  color: rgba(148, 163, 184, 0.9);
}

/* 面板其余部分保留点击穿透，只让带说明的标签接收悬停。 */
.stats-row > span[title] {
  pointer-events: auto;
  cursor: help;
}

.decode-pill {
  padding: 1px 7px;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
}

.decode-pill.hw {
  background: rgba(52, 211, 153, 0.16);
  color: #6ee7b7;
}

.decode-pill.sw {
  background: rgba(148, 163, 184, 0.18);
  color: #cbd5e1;
}

.usage-sep {
  margin: 0 5px;
  color: rgba(148, 163, 184, 0.55);
}

.usage-warn,
.sync-warn {
  color: #fcd34d;
}

.mono {
  font-variant-numeric: tabular-nums;
}

.val-ellipsis {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: right;
}

.val-wrap {
  min-width: 0;
  overflow-wrap: anywhere;
  text-align: right;
}
</style>
