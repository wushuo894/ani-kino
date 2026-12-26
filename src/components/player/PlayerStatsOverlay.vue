<script setup lang="ts">
defineProps<{
  videoWidth: number
  videoHeight: number
  videoCodec: string
  hwdecCurrent: string
  fps: number
  qualitySummary: string
  subDelay: number
}>()
</script>

<template>
  <aside class="stats-card">
    <div class="stats-title">AniKino 实时渲染统计</div>
    <div class="stats-row"><span>分辨率</span><span>{{ videoWidth || '-' }} × {{ videoHeight || '-' }}</span></div>
    <div class="stats-row"><span>视频编码</span><span>{{ videoCodec || '-' }}</span></div>
    <div class="stats-row"><span>硬件解码</span><span>{{ hwdecCurrent || 'auto-safe' }}</span></div>
    <div class="stats-row"><span>帧率</span><span>{{ fps ? fps.toFixed(2) + ' fps' : '-' }}</span></div>
    <div class="stats-row"><span>画质模式</span><span>{{ qualitySummary }}</span></div>
    <div class="stats-row"><span>字幕延迟</span><span>{{ subDelay.toFixed(1) }}s</span></div>
  </aside>
</template>

<style scoped>
.stats-card {
  position: absolute;
  top: 76px;
  left: 24px;
  z-index: 12;
  width: 240px;
  padding: 12px 14px;
  border-radius: 14px;
  background: rgba(12, 16, 24, 0.78);
  backdrop-filter: blur(20px);
  border: 1px solid rgba(255, 255, 255, 0.14);
  color: #e2e8f0;
  font-size: 12px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.stats-title {
  font-weight: 700;
  color: #ffffff;
  margin-bottom: 2px;
}

.stats-row {
  display: flex;
  justify-content: space-between;
  gap: 10px;
  color: rgba(226, 232, 240, 0.82);
}
</style>
