<script setup lang="ts">
import { computed, ref } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NButton, NInput, NInputNumber, NSelect, NSwitch, useMessage } from 'naive-ui'
import { confirmAction } from '../../composables/useConfirmDialog'
import { playerShortcutCode, reservedShortcut } from '../../composables/player/usePlayerShortcuts'
import { App, type AppSettings } from '../../mygo'

const props = defineProps<{
  settings: AppSettings
  defaultKeybindings: Record<string, string>
  isAvPlayer?: boolean
}>()

const message = useMessage()

interface LangPreset {
  id: string
  label: string
  codes: string
  match: string[]
}

const defaultSpeedOptions = [0.5, 0.75, 1, 1.25, 1.5, 2, 2.5, 3, 4].map((sp) => ({
  label: sp === 1 ? '1x（正常）' : `${sp}x`,
  value: sp,
}))
const seekStepOptions = [3, 5, 10, 15, 30]
const holdSpeedOptions = [1.5, 2, 2.5, 3, 4, 6, 8].map((sp) => ({
  label: `${sp}x`,
  value: sp,
}))

const audioLangPresets: LangPreset[] = [
  { id: 'ja', label: '日语', codes: 'jpn,ja,jp', match: ['jpn', 'ja', 'jp'] },
  { id: 'zh', label: '国语', codes: 'zho,chi,zh,cmn', match: ['zho', 'chi', 'zh', 'cmn'] },
  { id: 'en', label: '英语', codes: 'eng,en', match: ['eng', 'en'] },
  { id: 'auto', label: '默认', codes: '', match: [] },
]

const screenshotFormatOptions = [
  { id: 'png', label: 'PNG' },
  { id: 'webp', label: 'WebP' },
  { id: 'jpg', label: 'JPG' },
]

const avSurroundOptions = [
  { id: 'spatial', label: '空间音频 5.1' },
  { id: 'lossless', label: '多声道无损' },
  { id: 'stereo', label: '立体声 2.0' },
]

// 原画优先仍允许失败后自动尝试较低码率。
const embyBitrateOptions = [
  { value: 0, label: '原画优先' },
  ...[2, 4, 6, 8, 12, 20, 40].map(value => ({ value, label: `${value} Mbps` })),
]

const avFlacOptions = [
  { id: 'alac', label: 'ALAC 无损' },
  { id: 'aac', label: 'AAC 轻量' },
]

const activeAudioLang = computed(() => {
  const first = (props.settings?.preferAudioLang || '')
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean)[0]
  if (!first) return 'auto'
  for (const p of audioLangPresets) {
    if (p.match.includes(first)) return p.id
  }
  return audioLangPresets[0].id
})

function selectAudioLang(preset: LangPreset) {
  props.settings.preferAudioLang = preset.codes
}

async function pickScreenshotDir() {
  const picked = await App.pickScreenshotDirectory()
  if (picked) {
    props.settings.screenshotDir = picked
  }
}

const recordingKeyAction = ref('')
const allKeybindingItems = [
  { action: 'togglePause', label: '播放 / 暂停' },
  { action: 'seekBack', label: '快退' },
  { action: 'seekForward', label: '快进（长按倍速）' },
  { action: 'volumeUp', label: '增大音量' },
  { action: 'volumeDown', label: '减小音量' },
  { action: 'toggleMute', label: '静音切换' },
  { action: 'toggleFull', label: '全屏切换' },
  { action: 'screenshot', label: '一键截图' },
  { action: 'toggleDanmaku', label: '弹幕开关' },
  { action: 'prevEpisode', label: '上一集' },
  { action: 'nextEpisode', label: '下一集' },
  { action: 'frameBack', label: '逐帧后退' },
  { action: 'frameForward', label: '逐帧前进' },
  { action: 'abLoop', label: 'A-B 区间循环' },
  { action: 'toggleMini', label: '迷你置顶浮窗' },
  { action: 'subDelayMinus', label: '字幕延迟 -0.1s' },
  { action: 'subDelayPlus', label: '字幕延迟 +0.1s' },
  { action: 'audioDelayMinus', label: '音频延迟 -50ms', mpvOnly: true },
  { action: 'audioDelayPlus', label: '音频延迟 +50ms', mpvOnly: true },
]

const keybindingItems = computed(() =>
  props.isAvPlayer ? allKeybindingItems.filter((item) => !item.mpvOnly) : allKeybindingItems,
)

// 各段分别格式化，组合键中的 KeyK、Digit1 也使用键帽文字。
function formatKeyCode(code: string): string {
  if (code.includes('+')) return code.split('+').map(formatKeyCode).join(' + ')
  if (!code) return '未设置'
  return code
    .replace(/^Key/, '')
    .replace(/^Digit/, '')
    .replace('ArrowLeft', '←')
    .replace('ArrowRight', '→')
    .replace('ArrowUp', '↑')
    .replace('ArrowDown', '↓')
    .replace('BracketLeft', '[')
    .replace('BracketRight', ']')
    .replace('Comma', ',')
    .replace('Period', '.')
    .replace('Minus', '-')
    .replace('Equal', '=')
}

// 默认值也参与冲突检测，避免未显式保存的快捷键被覆盖。
function binding(action: string): string {
  return props.settings.keybindings?.[action] || props.defaultKeybindings[action] || ''
}

// 旧配置可能已有重复键，直接在相应动作旁提示用户修改。
function conflicts(action: string, code: string) {
  return allKeybindingItems.filter(item => item.action !== action && binding(item.action) === code)
}

// 离开录入状态后不再拦截其他页面操作。
function stopRecordKey() {
  recordingKeyAction.value = ''
}

// 再次点击同一动作可取消录入。
function startRecordKey(action: string) {
  recordingKeyAction.value = recordingKeyAction.value === action ? '' : action
}

// 只在主键按下后提交，交换快捷键必须由用户明确确认。
async function recordShortcut(e: KeyboardEvent) {
  const action = recordingKeyAction.value
  if (!action) return
  e.preventDefault()
  e.stopImmediatePropagation()
  if (e.key === 'Escape') return stopRecordKey()
  if (e.repeat || e.isComposing) return
  const code = playerShortcutCode(e)
  if (!code) return
  const reserved = reservedShortcut(code)
  if (reserved) {
    message.warning(formatKeyCode(code) + ' 已用于' + reserved + '，请按其他键')
    return
  }
  const old = binding(action)
  const owners = conflicts(action, code)
  if (owners.length > 1 || (owners.length && (conflicts(action, old).length || reservedShortcut(old) || /^(Control|Shift|Alt|Meta)(Left|Right)$/.test(old)))) {
    message.warning('快捷键已被「' + owners.map(item => item.label).join('、') + '」使用，请按其他键')
    return
  }
  stopRecordKey()
  const next = { ...props.defaultKeybindings, ...props.settings.keybindings }
  if (owners.length) {
    const owner = owners[0]
    const confirmed = await confirmAction({
      title: '快捷键已被占用',
      content: formatKeyCode(code) + ' 已用于「' + owner.label + '」。交换后，「' + owner.label + '」将使用 ' + formatKeyCode(old) + '。',
      confirmText: '交换快捷键',
      tone: 'warning',
    })
    if (!confirmed) return
    next[owner.action] = old
  }
  next[action] = code
  props.settings.keybindings = next
}

useEventListener(window, 'keydown', recordShortcut, true)
useEventListener(window, 'blur', stopRecordKey)

// 恢复默认值时同时取消尚未完成的录入。
function resetKeybindings() {
  stopRecordKey()
  props.settings.keybindings = { ...props.defaultKeybindings }
  message.info('已恢复默认快捷键，点击保存生效')
}
</script>

<template>
  <section class="setting-pane">
    <div class="pane-head">
      <h2>播放与操控</h2>
      <p>配置音频、倍速、音轨偏好、跳过片头片尾、截图与快捷键</p>
    </div>

    <div class="sub-heading">音频、倍速与操控</div>
    <div class="group-box">
      <div v-if="isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">多声道音频输出</div>
          <div class="row-sub">无损模式将 TrueHD 和 DTS 音轨转为最多 8 声道的 ALAC，Atmos 和 DTS:X 对象音频不随转换保留</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="多声道音频输出">
          <button
            v-for="opt in avSurroundOptions"
            :key="opt.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.avSurroundMode || 'spatial') === opt.id }"
            @click="settings.avSurroundMode = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div v-if="isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">FLAC 无损音轨</div>
          <div class="row-sub">ALAC 保留无损原声；AAC 轻量模式占用更少缓存空间</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="FLAC 音轨策略">
          <button
            v-for="opt in avFlacOptions"
            :key="opt.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.avFlacMode || 'alac') === opt.id }"
            @click="settings.avFlacMode = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div v-if="!isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">多声道混音标准化</div>
          <div class="row-sub">5.1 / 7.1 声道下混为立体声时平衡人声音量</div>
        </div>
        <NSwitch v-model:value="settings.audioNormalize" />
      </div>

      <div v-if="!isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">音频源码直通</div>
          <div class="row-sub">将 AC3 / EAC3 / TrueHD / DTS 原始音轨直接透传至功放</div>
        </div>
        <NSwitch v-model:value="settings.audioPassthrough" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">倍速音调校正</div>
          <div class="row-sub">加速或减速播放时保持人声原始音调不变声</div>
        </div>
        <NSwitch v-model:value="settings.audioPitchCorrection" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">记住音量与静音</div>
          <div class="row-sub">下次开播自动沿用上次退出时的音量状态</div>
        </div>
        <NSwitch v-model:value="settings.rememberVolume" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">默认播放倍速</div>
          <div class="row-sub">每次开始播放新剧集时的初始速度</div>
        </div>
        <NSelect
          :value="settings.defaultSpeed || 1"
          size="small"
          :options="defaultSpeedOptions"
          aria-label="默认播放倍速"
          style="width: 132px; flex-shrink: 0"
          @update:value="(v: number) => (settings.defaultSpeed = v)"
        />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">快进 / 快退步长</div>
          <div class="row-sub">按左右方向键单次跳转的秒数</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="快进快退步长">
          <button
            v-for="sec in seekStepOptions"
            :key="sec"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.seekStepSec || 5) === sec }"
            @click="settings.seekStepSec = sec"
          >
            {{ sec }}s
          </button>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">长按 → 临时倍速</div>
          <div class="row-sub">播放中按住右方向键触发临时快进，松开自动恢复</div>
        </div>
        <NSelect
          :value="settings.holdSpeed || 2"
          size="small"
          :options="holdSpeedOptions"
          aria-label="长按临时倍速"
          style="width: 132px; flex-shrink: 0"
          @update:value="(v: number) => (settings.holdSpeed = v)"
        />
      </div>

      <div v-if="!isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">最大音量上限（%）</div>
          <div class="row-sub">允许软件增益超过 100% 应对低音量片源</div>
        </div>
        <NInputNumber v-model:value="settings.maxVolume" size="small" :min="100" :max="200" :step="10" style="width: 118px" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">常驻显示实时网速</div>
          <div class="row-sub">缓冲阶段始终显示；开启后正常播放时也会在右上角显示网速</div>
        </div>
        <NSwitch v-model:value="settings.showPlaybackSpeed" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">进度条缩略图预览</div>
          <div class="row-sub">悬停或拖拽进度条时显示对应时间点的画面缩略图</div>
        </div>
        <NSwitch v-model:value="settings.showSeekPreview" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">显示章节标记与入口</div>
          <div class="row-sub">在进度条上显示章节分隔点与 OP/ED 区间，并显示底部章节列表按钮</div>
        </div>
        <NSwitch v-model:value="settings.showPlayerChapters" />
      </div>
    </div>

    <div class="sub-heading">网络播放</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">Emby 播放码率上限</div>
          <div class="row-sub">片源码率超过上限时请求服务器转码。原画优先会在播放失败时尝试降码率</div>
        </div>
        <NSelect
          v-model:value="settings.embyMaxBitrateMbps"
          :options="embyBitrateOptions"
          style="width: 148px"
          aria-label="Emby 播放码率上限"
        />
      </div>
    </div>

    <div class="sub-heading">番剧偏好与音轨</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">播完自动连播</div>
          <div class="row-sub">自动衔接下一集，季末自动顺延至下一季</div>
        </div>
        <NSwitch v-model:value="settings.autoPlayNext" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">识别章节片头片尾</div>
          <div class="row-sub">自动识别视频内置的 OP / ED 章节标记</div>
        </div>
        <NSwitch v-model:value="settings.skipIntroEnabled" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">首选音轨语言</div>
          <div class="row-sub">开播时自动优先匹配对应语种音轨</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="首选音轨语言">
          <button
            v-for="p in audioLangPresets"
            :key="p.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: activeAudioLang === p.id }"
            @click="selectAudioLang(p)"
          >
            {{ p.label }}
          </button>
        </div>
      </div>
    </div>

    <div class="sub-heading">片头 / 片尾自动跳过</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">自动跳过片头（OP）</div>
          <div class="row-sub">检测到服务端 Marker 或章节片头时自动秒跳，无需手动点击</div>
        </div>
        <NSwitch v-model:value="settings.autoSkipIntro" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">自动跳过片尾（ED）</div>
          <div class="row-sub">检测到片尾时自动跳至片尾结束 / 衔接下一集</div>
        </div>
        <NSwitch v-model:value="settings.autoSkipCredits" />
      </div>
    </div>

    <div class="sub-heading">一键截图（播放中按 s 键）</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">截图保存目录</div>
          <div class="row-sub">留空则默认保存到系统桌面</div>
        </div>
        <div class="row-control wide">
          <NInput v-model:value="settings.screenshotDir" size="small" placeholder="默认桌面" />
          <NButton size="small" secondary @click="pickScreenshotDir">浏览</NButton>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">截图格式</div>
          <div class="row-sub">PNG 无损最清晰，WebP / JPG 体积更小</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="截图格式">
          <button
            v-for="opt in screenshotFormatOptions"
            :key="opt.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.screenshotFormat || 'png') === opt.id }"
            @click="settings.screenshotFormat = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">截图包含字幕与弹幕</div>
          <div class="row-sub">关闭则只截取纯净视频画面（适合截壁纸）</div>
        </div>
        <NSwitch v-model:value="settings.screenshotIncludeSub" />
      </div>
    </div>

    <div class="sub-heading" style="display: flex; justify-content: space-between; align-items: center">
      <span>播放页快捷键（支持 Ctrl / Alt / Shift / Meta 组合，Esc 取消）</span>
      <NButton size="tiny" secondary @click="resetKeybindings">恢复默认</NButton>
    </div>
    <div class="group-box">
      <div v-for="kb in keybindingItems" :key="kb.action" class="setting-row compact">
        <span class="row-title">
          {{ kb.label }}
          <small v-if="conflicts(kb.action, binding(kb.action)).length" class="key-conflict">快捷键重复，请重新设置</small>
          <small v-else-if="reservedShortcut(binding(kb.action))" class="key-conflict">与内置快捷键冲突</small>
          <small v-else-if="/^(Control|Shift|Alt|Meta)(Left|Right)$/.test(binding(kb.action))" class="key-conflict">请设置组合键</small>
        </span>
        <button
          type="button"
          class="keycap-btn"
          :class="{ recording: recordingKeyAction === kb.action }"
          @click="startRecordKey(kb.action)"
          @blur="stopRecordKey"
        >
          {{
            recordingKeyAction === kb.action
              ? '请按键...'
              : formatKeyCode(binding(kb.action))
          }}
        </button>
      </div>
    </div>
  </section>
</template>

<style scoped src="./pane-common.css"></style>
<style scoped>
.key-conflict {
  color: #e58b39;
  margin-left: 8px;
}

.keycap-btn {
  min-width: 78px;
  padding: 4px 12px;
  border-radius: 7px;
  border: 1px solid var(--border-strong);
  background: var(--bg-surface);
  color: var(--ink-primary);
  font-size: 12px;
  font-weight: 600;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  cursor: pointer;
}

.keycap-btn:hover {
  border-color: var(--accent);
  color: var(--accent);
}

.keycap-btn.recording {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent);
}
</style>
