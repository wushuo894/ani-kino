<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { NButton, NInput, NInputNumber, NSelect, NSpace, NSwitch, useMessage } from 'naive-ui'
import { App, type AISubtitleCapability, type AppSettings } from '../../mygo'

const props = defineProps<{
  settings: AppSettings
  isAvPlayer?: boolean
}>()

const message = useMessage()

interface LangPreset {
  id: string
  label: string
  codes: string
  match: string[]
}

const subLangPresets: LangPreset[] = [
  { id: 'chs', label: '简中', codes: 'chs,sc,zh-hans,zho,chi,zh', match: ['chs', 'sc', 'zh-hans', 'zho', 'chi', 'zh'] },
  { id: 'cht', label: '繁中', codes: 'cht,tc,zh-hant,zho,chi,zh', match: ['cht', 'tc', 'zh-hant'] },
  { id: 'ja', label: '日语', codes: 'jpn,ja,jp', match: ['jpn', 'ja', 'jp'] },
  { id: 'en', label: '英语', codes: 'eng,en', match: ['eng', 'en'] },
  { id: 'off', label: '关闭', codes: '', match: [] },
]

const subOverrideOptions = [
  { id: 'no', label: '保留特效' },
  { id: 'yes', label: '温和覆盖' },
  { id: 'force', label: '强制统一' },
]

const activeSubLang = computed(() => {
  const first = (props.settings?.preferSubtitleLang || '')
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean)[0]
  if (!first) return 'off'
  for (const p of subLangPresets) {
    if (p.match.includes(first)) return p.id
  }
  return subLangPresets[0].id
})

function selectSubLang(preset: LangPreset) {
  props.settings.preferSubtitleLang = preset.codes
}

const aiSubCap = ref<AISubtitleCapability | null>(null)
const testingAISub = ref(false)
const fetchingAIModels = ref(false)
const aiSubModelList = ref<string[]>([])

const aiSubModelOptions = computed(() => {
  const list = [...aiSubModelList.value]
  const cur = (props.settings.aiSubModel || '').trim()
  if (cur && !list.includes(cur)) {
    list.unshift(cur)
  }
  return list.map((m) => ({ label: m, value: m }))
})

const aiSubTargetLangOptions = [
  { label: '简体中文', value: '简体中文' },
  { label: '繁體中文', value: '繁體中文' },
  { label: 'English', value: 'English' },
  { label: '日本語', value: '日本語' },
]

const aiSubPresets = [
  { label: 'OpenAI', baseUrl: 'https://api.openai.com/v1', model: 'gpt-4o-mini' },
  { label: 'DeepSeek', baseUrl: 'https://api.deepseek.com/v1', model: 'deepseek-chat' },
  { label: '通义千问', baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1', model: 'qwen-plus' },
  { label: 'Gemini', baseUrl: 'https://generativelanguage.googleapis.com/v1beta/openai', model: 'gemini-2.5-flash' },
  { label: 'Ollama', baseUrl: 'http://127.0.0.1:11434/v1', model: 'qwen2.5:7b' },
]

function applyAISubPreset(p: { baseUrl: string; model: string }) {
  props.settings.aiSubProvider = 'openai'
  props.settings.aiSubBaseUrl = p.baseUrl
  props.settings.aiSubModel = p.model
}

async function handleFetchAIModels() {
  const base = (props.settings.aiSubBaseUrl || '').trim()
  if (!base) {
    message.warning('请先填写 API 地址或中转站域名')
    return
  }
  fetchingAIModels.value = true
  try {
    const models = (await App.listAISubtitleModels(base, props.settings.aiSubApiKey || '')) || []
    aiSubModelList.value = models
    if (models.length === 0) {
      message.warning('未从该接口拉取到模型，请直接手动输入模型名')
    } else {
      if (!props.settings.aiSubModel) {
        props.settings.aiSubModel = models[0]
      }
      message.success(`已获取 ${models.length} 个可用模型`)
    }
  } catch (err: any) {
    message.error(err?.message || '获取模型列表失败')
  } finally {
    fetchingAIModels.value = false
  }
}

async function handleTestAISubtitle() {
  testingAISub.value = true
  try {
    const sample = await App.testAISubtitleConfig(
      props.settings.aiSubProvider || 'openai',
      props.settings.aiSubBaseUrl || '',
      props.settings.aiSubApiKey || '',
      props.settings.aiSubModel || '',
      props.settings.aiSubTargetLang || '简体中文',
    )
    message.success(`测试成功：${sample}`, { duration: 4000 })
  } catch (err: any) {
    message.error(err?.message || 'AI 字幕测试失败')
  } finally {
    testingAISub.value = false
  }
}

onMounted(async () => {
  try {
    aiSubCap.value = await App.checkAISubtitleCapability()
  } catch {
    aiSubCap.value = null
  }
})
</script>

<template>
  <section class="setting-pane">
    <div class="pane-head">
      <h2>字幕与 AI</h2>
      <p>配置首选字幕、样式外观与 AI 字幕双语翻译</p>
    </div>

    <div class="sub-heading">字幕外观与匹配</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">首选字幕语言</div>
          <div class="row-sub">自动匹配内封与外挂字幕轨道，繁简均自动兼容</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="首选字幕语言">
          <button
            v-for="p in subLangPresets"
            :key="p.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: activeSubLang === p.id }"
            @click="selectSubLang(p)"
          >
            {{ p.label }}
          </button>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">字幕缩放与垂直位置</div>
          <div class="row-sub">调整字幕大小倍率（0.5 ~ 2.0）与距顶部百分比（100 为底部，双内核通用）</div>
        </div>
        <NSpace size="small">
          <NInputNumber v-model:value="settings.subScale" size="small" :min="0.5" :max="2.0" :step="0.1" style="width: 96px" />
          <NInputNumber v-model:value="settings.subPos" size="small" :min="0" :max="100" :step="5" style="width: 96px" />
        </NSpace>
      </div>

      <div v-if="!isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">ASS 字幕样式覆盖</div>
          <div class="row-sub">保留特效适合番剧特效字幕；强制统一可解决异常字号或遮挡画面</div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="ASS 字幕样式覆盖">
          <button
            v-for="opt in subOverrideOptions"
            :key="opt.id"
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.subAssOverride || 'no') === opt.id }"
            @click="settings.subAssOverride = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div v-if="!isAvPlayer" class="setting-row">
        <div class="row-text">
          <div class="row-title">字幕优先置于黑边</div>
          <div class="row-sub">宽屏存在上下黑边时将字幕移入黑边，不遮挡画面</div>
        </div>
        <NSwitch v-model:value="settings.subUseMargins" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">字幕自动避让控制栏</div>
          <div class="row-sub">底部播放控制栏显示时自动上移字幕，避免进度条与按钮遮挡字幕</div>
        </div>
        <NSwitch v-model:value="settings.subAvoidControls" />
      </div>
    </div>

    <div class="sub-heading">AI 字幕翻译</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">翻译引擎</div>
          <div class="row-sub">
            {{
              settings.aiSubProvider === 'apple_translate'
                ? aiSubCap?.appleTranslateHint || '系统自带离线翻译，免 Key 且不限地区'
                : settings.aiSubProvider === 'apple'
                  ? aiSubCap?.appleReason || '系统端侧大模型离线翻译，免 Key'
                  : '支持官方 API、自定义中转站与本机 Ollama'
            }}
          </div>
        </div>
        <div class="lang-segment" role="radiogroup" aria-label="AI 字幕翻译引擎">
          <button
            type="button"
            class="lang-seg-btn"
            :class="{ active: (settings.aiSubProvider || 'openai') === 'openai' }"
            @click="settings.aiSubProvider = 'openai'"
          >
            OpenAI 兼容
          </button>
          <button
            v-if="aiSubCap?.appleSupported"
            type="button"
            class="lang-seg-btn"
            :class="{ active: settings.aiSubProvider === 'apple_translate' }"
            @click="settings.aiSubProvider = 'apple_translate'"
          >
            Apple 离线翻译
          </button>
          <button
            v-if="aiSubCap?.appleSupported"
            type="button"
            class="lang-seg-btn"
            :class="{ active: settings.aiSubProvider === 'apple' }"
            @click="settings.aiSubProvider = 'apple'"
          >
            Apple 端侧模型
          </button>
        </div>
      </div>

      <template v-if="(settings.aiSubProvider || 'openai') === 'openai'">
        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">服务预设</div>
            <div class="row-sub">一键填入常用服务地址与默认模型</div>
          </div>
          <div class="lang-segment">
            <button
              v-for="p in aiSubPresets"
              :key="p.label"
              type="button"
              class="lang-seg-btn"
              :class="{ active: settings.aiSubBaseUrl === p.baseUrl }"
              @click="applyAISubPreset(p)"
            >
              {{ p.label }}
            </button>
          </div>
        </div>

        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">接口地址</div>
            <div class="row-sub">支持官方接口、自定义中转站或本机地址，仅填域名会自动补全 /v1</div>
          </div>
          <div class="row-control wide">
            <NInput
              v-model:value="settings.aiSubBaseUrl"
              size="small"
              placeholder="https://api.openai.com/v1 或中转站域名"
            />
          </div>
        </div>

        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">API Key</div>
            <div class="row-sub">云端与中转站必填，本机服务可留空</div>
          </div>
          <div class="row-control wide">
            <NInput
              v-model:value="settings.aiSubApiKey"
              type="password"
              show-password-on="click"
              size="small"
              placeholder="sk-..."
            />
          </div>
        </div>

        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">翻译模型</div>
            <div class="row-sub">手动输入或点击右侧拉取可用模型</div>
          </div>
          <div class="row-control wide">
            <NSelect
              v-if="aiSubModelList.length > 0"
              v-model:value="settings.aiSubModel"
              size="small"
              filterable
              tag
              :options="aiSubModelOptions"
              placeholder="选择或输入模型名"
            />
            <NInput
              v-else
              v-model:value="settings.aiSubModel"
              size="small"
              placeholder="gpt-4o-mini / deepseek-chat"
            />
            <NButton size="small" secondary :loading="fetchingAIModels" @click="handleFetchAIModels">
              拉取模型
            </NButton>
          </div>
        </div>
      </template>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">目标语言</div>
          <div class="row-sub">播放器内一键 AI 翻译的输出语言</div>
        </div>
        <div class="row-control" style="width: 170px">
          <NSelect
            v-model:value="settings.aiSubTargetLang"
            size="small"
            :options="aiSubTargetLangOptions"
          />
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">双语对照</div>
          <div class="row-sub">译文在上、原文在下，保留原时间轴与定位</div>
        </div>
        <NSwitch v-model:value="settings.aiSubBilingual" />
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">连通测试</div>
          <div class="row-sub">试译一句台词，确认当前引擎可用</div>
        </div>
        <NButton size="small" secondary :loading="testingAISub" @click="handleTestAISubtitle">
          测试翻译
        </NButton>
      </div>
    </div>
  </section>
</template>

<style scoped src="./pane-common.css"></style>
