<script setup lang="ts">
import { computed, ref } from 'vue'
import { NSlider, NSwitch } from 'naive-ui'
import type { PlayerPlaybackState, VideoQualityOptions } from '../../mygo'
import { hdrModeOptions, resolveHDRMode } from '../../utils/playbackHDR'

const props = defineProps<{
  state: PlayerPlaybackState
  showPlaybackSpeed: boolean
  systemPlayback?: boolean
}>()

const emit = defineEmits<{
  'apply-patch': [patch: Partial<VideoQualityOptions>, toast?: string]
  'toggle-playback-speed': [val: boolean]
}>()

// 顶部分段：将画质增强、色彩微调、解码与显示拆开，避免单列过长
const activeTab = ref<'enhance' | 'color' | 'display'>('enhance')
const avActiveTab = ref<'display' | 'color'>('display')

const anime4kOptions = [
  { id: 'off', label: '关闭' },
  { id: 'fast', label: '轻量' },
  { id: 'hq', label: '高清' },
]

const hwdecOptions = [
  { id: 'auto-safe', label: '自动安全' },
  { id: 'auto-copy', label: '显存拷贝' },
  { id: 'no', label: '软解' },
]

const aspectOptions = [
  { id: 'auto', label: '原比例' },
  { id: 'fill', label: '裁剪铺满' },
  { id: 'stretch', label: '拉伸' },
]

const rotateOptions = [
  { deg: 0, label: '0°' },
  { deg: 90, label: '90°' },
  { deg: 180, label: '180°' },
  { deg: 270, label: '270°' },
]

const currentRotate = computed(() => {
  const r = Number(props.state.videoRotate || 0)
  return [90, 180, 270].includes(r) ? r : 0
})
const hdrMode = computed(() => resolveHDRMode(props.state.hdrMode, props.state.hdrToneMapping))

const hasColorAdjusted = computed(
  () =>
    Boolean(
      props.state.videoBrightness ||
        props.state.videoContrast ||
        props.state.videoSaturation ||
        props.state.videoGamma,
    ),
)

function formatSigned(val: number): string {
  return val > 0 ? `+${val}` : String(val)
}
</script>

<template>
  <div class="quality-popover">
    <template v-if="systemPlayback">
      <div class="qp-tabs" role="tablist">
        <button
          type="button"
          role="tab"
          class="qp-tab-btn"
          :class="{ active: avActiveTab === 'display' }"
          @click="avActiveTab = 'display'"
        >
          <span>画质显示</span>
        </button>
        <button
          type="button"
          role="tab"
          class="qp-tab-btn"
          :class="{ active: avActiveTab === 'color' }"
          @click="avActiveTab = 'color'"
        >
          <span>画面色彩</span>
          <span v-if="hasColorAdjusted" class="qp-tab-dot" />
        </button>
      </div>

      <template v-if="avActiveTab === 'display'">
        <div class="qp-feature-card" :class="{ active: Boolean(state.avMetalFXUpscale) }">
          <div class="qp-feature-text">
            <span class="qp-feature-title">MetalFX 超分</span>
            <span class="qp-feature-sub">硬件提升低分辨率画面清晰度</span>
          </div>
          <NSwitch
            size="small"
            :value="Boolean(state.avMetalFXUpscale)"
            @update:value="(v: boolean) => emit('apply-patch', { avMetalFXUpscale: v }, v ? '已开启 MetalFX 超分' : '已关闭 MetalFX 超分')"
          />
        </div>

        <div class="qp-row col">
          <span class="qp-label">画面填充</span>
          <div class="qp-segment">
            <button
              v-for="opt in aspectOptions"
              :key="opt.id"
              type="button"
              class="qp-seg-btn"
              :class="{ active: (state.aspectMode || 'auto') === opt.id }"
              @click="emit('apply-patch', { aspectMode: opt.id }, `画面填充：${opt.label}`)"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>

        <div class="qp-row col">
          <span class="qp-label">画面旋转</span>
          <div class="qp-segment">
            <button
              v-for="opt in rotateOptions"
              :key="opt.deg"
              type="button"
              class="qp-seg-btn"
              :class="{ active: currentRotate === opt.deg }"
              @click="emit('apply-patch', { videoRotate: opt.deg }, opt.deg ? `画面旋转：${opt.label}` : '已恢复正常方向')"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>

        <div class="qp-row">
          <span class="qp-label">水平镜像</span>
          <NSwitch
            size="small"
            :value="Boolean(state.videoMirror)"
            @update:value="(v: boolean) => emit('apply-patch', { videoMirror: v }, v ? '已开启水平镜像' : '已关闭水平镜像')"
          />
        </div>

        <div class="qp-divider" />

        <div class="qp-row">
          <span class="qp-label">常驻加载速度</span>
          <NSwitch
            size="small"
            :value="showPlaybackSpeed"
            @update:value="(v: boolean) => emit('toggle-playback-speed', v)"
          />
        </div>
      </template>

      <template v-else>
        <div class="qp-slider-row">
          <div class="qp-slider-head">
            <span class="qp-label">亮度</span>
            <span class="qp-val">{{ formatSigned(state.videoBrightness) }}</span>
          </div>
          <NSlider
            :value="state.videoBrightness"
            :min="-50"
            :max="50"
            :step="1"
            :tooltip="false"
            @update:value="(v: number) => emit('apply-patch', { videoBrightness: v })"
          />
        </div>

        <div class="qp-slider-row">
          <div class="qp-slider-head">
            <span class="qp-label">对比度</span>
            <span class="qp-val">{{ formatSigned(state.videoContrast) }}</span>
          </div>
          <NSlider
            :value="state.videoContrast"
            :min="-50"
            :max="50"
            :step="1"
            :tooltip="false"
            @update:value="(v: number) => emit('apply-patch', { videoContrast: v })"
          />
        </div>

        <div class="qp-slider-row">
          <div class="qp-slider-head">
            <span class="qp-label">饱和度</span>
            <span class="qp-val">{{ formatSigned(state.videoSaturation) }}</span>
          </div>
          <NSlider
            :value="state.videoSaturation"
            :min="-50"
            :max="50"
            :step="1"
            :tooltip="false"
            @update:value="(v: number) => emit('apply-patch', { videoSaturation: v })"
          />
        </div>

        <div class="qp-slider-row">
          <div class="qp-slider-head">
            <span class="qp-label">伽马</span>
            <span class="qp-val">{{ formatSigned(state.videoGamma) }}</span>
          </div>
          <NSlider
            :value="state.videoGamma"
            :min="-50"
            :max="50"
            :step="1"
            :tooltip="false"
            @update:value="(v: number) => emit('apply-patch', { videoGamma: v })"
          />
        </div>

        <button
          v-if="hasColorAdjusted"
          type="button"
          class="qp-reset-btn"
          @click="
            emit(
              'apply-patch',
              { videoBrightness: 0, videoContrast: 0, videoSaturation: 0, videoGamma: 0 },
              '已重置色彩',
            )
          "
        >
          重置色彩
        </button>
      </template>
    </template>

    <template v-else>
    <div class="qp-tabs" role="tablist">
      <button
        type="button"
        role="tab"
        class="qp-tab-btn"
        :class="{ active: activeTab === 'enhance' }"
        @click="activeTab = 'enhance'"
      >
        <span>画质增强</span>
      </button>
      <button
        type="button"
        role="tab"
        class="qp-tab-btn"
        :class="{ active: activeTab === 'color' }"
        @click="activeTab = 'color'"
      >
        <span>画面色彩</span>
        <span v-if="hasColorAdjusted" class="qp-tab-dot" />
      </button>
      <button
        type="button"
        role="tab"
        class="qp-tab-btn"
        :class="{ active: activeTab === 'display' }"
        @click="activeTab = 'display'"
      >
        <span>解码显示</span>
      </button>
    </div>

    <!-- 标签一：画质增强（超分与渲染滤镜） -->
    <template v-if="activeTab === 'enhance'">
      <div class="qp-row col">
        <span class="qp-label">Anime4K 超分</span>
        <div class="qp-segment">
          <button
            v-for="opt in anime4kOptions"
            :key="opt.id"
            type="button"
            class="qp-seg-btn"
            :class="{ active: (state.anime4kMode || 'off') === opt.id }"
            @click="emit('apply-patch', { anime4kMode: opt.id }, `Anime4K 超分：${opt.label}`)"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="qp-divider" />

      <div class="qp-row">
        <span class="qp-label">去色带（Deband）</span>
        <NSwitch
          size="small"
          :value="state.deband"
          @update:value="(v: boolean) => emit('apply-patch', { deband: v }, v ? '已开启去色带' : '已关闭去色带')"
        />
      </div>

      <div class="qp-row col">
        <span class="qp-label">HDR 输出</span>
        <div class="qp-segment" role="group" aria-label="HDR 输出">
          <button
            v-for="option in hdrModeOptions"
            :key="option.id"
            type="button"
            class="qp-seg-btn"
            :class="{ active: hdrMode === option.id }"
            :aria-pressed="hdrMode === option.id"
            :title="option.description"
            @click="emit('apply-patch', { hdrMode: option.id }, `HDR 输出 · ${option.label}`)"
          >
            {{ option.label }}
          </button>
        </div>
      </div>

      <div class="qp-row">
        <span class="qp-label">高质量缩放</span>
        <NSwitch
          size="small"
          :value="state.highQualityScale"
          @update:value="(v: boolean) => emit('apply-patch', { highQualityScale: v }, v ? '已开启高质量缩放' : '已关闭高质量缩放')"
        />
      </div>

      <div class="qp-row">
        <span class="qp-label">补帧平滑</span>
        <NSwitch
          size="small"
          :value="state.interpolation"
          @update:value="(v: boolean) => emit('apply-patch', { interpolation: v }, v ? '已开启补帧平滑' : '已关闭补帧平滑')"
        />
      </div>

      <div class="qp-row">
        <span class="qp-label">ICC 自动校色</span>
        <NSwitch
          size="small"
          :value="state.iccProfileAuto"
          @update:value="(v: boolean) => emit('apply-patch', { iccProfileAuto: v }, v ? '已开启 ICC 校色' : '已关闭 ICC 校色')"
        />
      </div>
    </template>

    <!-- 标签二：画面色彩微调 -->
    <template v-else-if="activeTab === 'color'">
      <div class="qp-slider-row">
        <div class="qp-slider-head">
          <span class="qp-label">亮度</span>
          <button
            type="button"
            class="qp-val-btn"
            title="点击归零"
            @click="emit('apply-patch', { videoBrightness: 0 })"
          >
            {{ formatSigned(state.videoBrightness) }}
          </button>
        </div>
        <NSlider
          :value="state.videoBrightness"
          :min="-50"
          :max="50"
          :step="1"
          :tooltip="false"
          @update:value="(v: number) => emit('apply-patch', { videoBrightness: v })"
        />
      </div>

      <div class="qp-slider-row">
        <div class="qp-slider-head">
          <span class="qp-label">对比度</span>
          <button
            type="button"
            class="qp-val-btn"
            title="点击归零"
            @click="emit('apply-patch', { videoContrast: 0 })"
          >
            {{ formatSigned(state.videoContrast) }}
          </button>
        </div>
        <NSlider
          :value="state.videoContrast"
          :min="-50"
          :max="50"
          :step="1"
          :tooltip="false"
          @update:value="(v: number) => emit('apply-patch', { videoContrast: v })"
        />
      </div>

      <div class="qp-slider-row">
        <div class="qp-slider-head">
          <span class="qp-label">饱和度</span>
          <button
            type="button"
            class="qp-val-btn"
            title="点击归零"
            @click="emit('apply-patch', { videoSaturation: 0 })"
          >
            {{ formatSigned(state.videoSaturation) }}
          </button>
        </div>
        <NSlider
          :value="state.videoSaturation"
          :min="-50"
          :max="50"
          :step="1"
          :tooltip="false"
          @update:value="(v: number) => emit('apply-patch', { videoSaturation: v })"
        />
      </div>

      <div class="qp-slider-row">
        <div class="qp-slider-head">
          <span class="qp-label">伽马</span>
          <button
            type="button"
            class="qp-val-btn"
            title="点击归零"
            @click="emit('apply-patch', { videoGamma: 0 })"
          >
            {{ formatSigned(state.videoGamma) }}
          </button>
        </div>
        <NSlider
          :value="state.videoGamma"
          :min="-50"
          :max="50"
          :step="1"
          :tooltip="false"
          @update:value="(v: number) => emit('apply-patch', { videoGamma: v })"
        />
      </div>

      <button
        type="button"
        class="qp-reset-full-btn"
        :disabled="!hasColorAdjusted"
        @click="emit('apply-patch', { videoBrightness: 0, videoContrast: 0, videoSaturation: 0, videoGamma: 0 }, '已重置画面色彩')"
      >
        重置全部色彩参数
      </button>
    </template>

    <!-- 标签三：硬件解码与画面显示 -->
    <template v-else>
      <div class="qp-row col">
        <span class="qp-label">硬件解码</span>
        <div class="qp-segment">
          <button
            v-for="opt in hwdecOptions"
            :key="opt.id"
            type="button"
            class="qp-seg-btn"
            :class="{ active: (state.hwdecMode || 'auto-safe') === opt.id }"
            @click="emit('apply-patch', { hwdecMode: opt.id }, `硬件解码：${opt.label}`)"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="qp-row col">
        <span class="qp-label">画面填充</span>
        <div class="qp-segment">
          <button
            v-for="opt in aspectOptions"
            :key="opt.id"
            type="button"
            class="qp-seg-btn"
            :class="{ active: (state.aspectMode || 'auto') === opt.id }"
            @click="emit('apply-patch', { aspectMode: opt.id }, `画面填充：${opt.label}`)"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="qp-row col">
        <span class="qp-label">画面旋转</span>
        <div class="qp-segment">
          <button
            v-for="opt in rotateOptions"
            :key="opt.deg"
            type="button"
            class="qp-seg-btn"
            :class="{ active: currentRotate === opt.deg }"
            @click="emit('apply-patch', { videoRotate: opt.deg }, opt.deg ? `画面旋转：${opt.label}` : '已恢复正常方向')"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="qp-row">
        <span class="qp-label">水平镜像</span>
        <NSwitch
          size="small"
          :value="Boolean(state.videoMirror)"
          @update:value="(v: boolean) => emit('apply-patch', { videoMirror: v }, v ? '已开启水平镜像' : '已关闭水平镜像')"
        />
      </div>

      <div class="qp-divider" />

      <div class="qp-row">
        <span class="qp-label">常驻加载速度</span>
        <NSwitch
          size="small"
          :value="showPlaybackSpeed"
          @update:value="(v: boolean) => emit('toggle-playback-speed', v)"
        />
      </div>
    </template>
    </template>
  </div>
</template>

<style scoped>
.quality-popover {
  width: min(304px, calc(100vw - 36px));
  max-height: min(440px, calc(100vh - 130px));
  padding: 12px;
  box-sizing: border-box;
  border-radius: 12px;
  background: rgba(15, 23, 42, 0.94);
  border: 1px solid rgba(255, 255, 255, 0.12);
  backdrop-filter: blur(16px);
  box-shadow: 0 12px 32px rgba(0, 0, 0, 0.45);
  color: #f8fafc;
  display: flex;
  flex-direction: column;
  gap: 10px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.quality-popover > * {
  flex-shrink: 0;
}

.qp-tabs {
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 3px;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.06);
  border: 1px solid rgba(255, 255, 255, 0.06);
}

.qp-tab-btn {
  flex: 1;
  min-width: 0;
  height: 29px;
  border: none;
  border-radius: 7px;
  background: transparent;
  color: #cbd5e1;
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease, box-shadow 0.16s ease;
}

.qp-tab-btn:hover:not(.active) {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.qp-tab-btn.active {
  background: var(--accent, #4f46e5);
  color: #ffffff;
  font-weight: 600;
  box-shadow: 0 2px 10px color-mix(in srgb, var(--accent, #4f46e5) 40%, transparent);
}

.qp-feature-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 9px 11px;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.05);
  border: 1px solid rgba(255, 255, 255, 0.08);
  transition: border-color 0.18s ease, background-color 0.18s ease;
}

.qp-feature-card.active {
  background: color-mix(in srgb, var(--accent, #4f46e5) 16%, rgba(255, 255, 255, 0.04));
  border-color: color-mix(in srgb, var(--accent, #4f46e5) 48%, transparent);
}

.qp-feature-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.qp-feature-title {
  font-size: 12.5px;
  font-weight: 600;
  color: #f8fafc;
  line-height: 1.3;
}

.qp-feature-sub {
  font-size: 11px;
  color: rgba(203, 213, 225, 0.72);
  line-height: 1.3;
}

.qp-tab-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: #a5b4fc;
}

.qp-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.qp-row.col {
  flex-direction: column;
  align-items: stretch;
  gap: 6px;
}

.qp-label {
  font-size: 12px;
  color: #e2e8f0;
}

.qp-segment {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 4px;
  padding: 3px;
  border-radius: 8px;
  background: rgba(255, 255, 255, 0.06);
}

.qp-seg-btn {
  height: 26px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: #cbd5e1;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.qp-seg-btn:hover:not(.active) {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.qp-seg-btn.active {
  background: #4f46e5;
  color: #ffffff;
  font-weight: 600;
}

.qp-divider {
  height: 1px;
  background: rgba(255, 255, 255, 0.08);
}

.qp-slider-row {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.qp-slider-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.qp-val-btn {
  border: none;
  background: transparent;
  padding: 0 2px;
  color: #a5b4fc;
  font-size: 11.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  cursor: pointer;
}

.qp-val-btn:hover {
  color: #ffffff;
  text-decoration: underline;
}

.qp-reset-full-btn {
  width: 100%;
  height: 28px;
  margin-top: 2px;
  border-radius: 8px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.05);
  color: #e2e8f0;
  font-size: 11.5px;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}

.qp-reset-full-btn:hover:not(:disabled) {
  background: rgba(79, 70, 229, 0.28);
  border-color: rgba(129, 140, 248, 0.5);
  color: #ffffff;
}

.qp-reset-full-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
</style>
