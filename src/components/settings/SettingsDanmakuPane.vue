<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NIcon, NInput, NInputNumber, NSpace, NSwitch, useMessage } from 'naive-ui'
import { confirmAction } from '../../composables/useConfirmDialog'
import { AddOutline, ArrowDownOutline, ArrowUpOutline, TrashOutline } from '@vicons/ionicons5'
import { App, type AppSettings, type DanmakuAPISource, type MediaShelf, type MediaSource } from '../../mygo'
import { danmakuRendererOptions } from '../../utils/danmakuRenderer'

const props = defineProps<{
  settings: AppSettings
  shelves?: MediaShelf[]
  sources?: MediaSource[]
  loadingShelves?: boolean
}>()

const sourceMap = computed(() => {
  const m = new Map<string, MediaSource>()
  for (const s of props.sources || []) {
    m.set(s.id, s)
  }
  return m
})

const shelfEntries = computed(() => {
  const seen = new Set<string>()
  const out: { key: string; title: string; sourceName: string }[] = []
  for (const sh of props.shelves || []) {
    const src = sourceMap.value.get(sh.sourceId)
    const isAniRSS = (sh.sourceType || src?.type || '').toLowerCase() === 'anirss'
    // ANI-RSS 的「最近下载 / 追番中 / 全部订阅」为同一源下的虚拟视图，合并为单个源级开关避免冲突
    const key = isAniRSS ? `${sh.sourceId}:all` : `${sh.sourceId}:${sh.id}`
    if (seen.has(key)) continue
    seen.add(key)
    out.push({
      key,
      title: isAniRSS ? src?.name || 'ANI-RSS' : sh.title || sh.id,
      sourceName: isAniRSS ? 'ANI-RSS 全部订阅' : src?.name || '',
    })
  }
  return out
})

function isShelfDanmakuEnabled(key: string): boolean {
  const disabled = props.settings.danmakuDisabledShelves || []
  return !disabled.includes(key)
}

function setShelfDanmakuEnabled(key: string, enabled: boolean) {
  const cur = Array.isArray(props.settings.danmakuDisabledShelves)
    ? [...props.settings.danmakuDisabledShelves]
    : []
  const idx = cur.indexOf(key)
  if (enabled) {
    if (idx >= 0) cur.splice(idx, 1)
  } else if (idx < 0) {
    cur.push(key)
  }
  props.settings.danmakuDisabledShelves = cur
}

const message = useMessage()

const danmakuAreaOptions = [
  { id: 25, label: '1/4 屏' },
  { id: 50, label: '半屏' },
  { id: 75, label: '3/4 屏' },
  { id: 100, label: '全屏' },
]

const testingDanmakuId = ref('')
const testingBangumi = ref(false)
const bangumiUserLabel = ref('')

function addDanmakuSource() {
  if (!Array.isArray(props.settings.danmakuApiSources)) {
    props.settings.danmakuApiSources = []
  }
  const idx = props.settings.danmakuApiSources.length + 1
  props.settings.danmakuApiSources.push({
    id: `dm-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
    name: `弹幕源 ${idx}`,
    url: '',
    apiKey: '',
    enabled: true,
  })
}

function moveDanmakuSource(index: number, delta: number) {
  const list = props.settings.danmakuApiSources
  if (!list) return
  const target = index + delta
  if (target < 0 || target >= list.length) return
  const [item] = list.splice(index, 1)
  list.splice(target, 0, item)
}

async function confirmRemoveDanmakuSource(index: number) {
  const src = props.settings.danmakuApiSources?.[index]
  if (!src) return
  const ok = await confirmAction({
    title: '删除弹幕源',
    content: `确定删除在线弹幕源「${src.name || src.url || '未命名'}」？`,
    tone: 'danger',
    confirmText: '删除',
  })
  if (ok) {
    props.settings.danmakuApiSources?.splice(index, 1)
  }
}

async function handleTestDanmakuSource(src: DanmakuAPISource) {
  if (!src.url?.trim()) {
    message.warning('请先填写弹幕 API 地址')
    return
  }
  testingDanmakuId.value = src.id
  try {
    await App.testDanmakuAPI(src.url.trim(), src.apiKey || '')
    message.success(`「${src.name || '弹幕源'}」连接正常`)
  } catch (err) {
    message.error(String(err))
  } finally {
    if (testingDanmakuId.value === src.id) {
      testingDanmakuId.value = ''
    }
  }
}

async function handleTestBangumi() {
  if (!props.settings.bangumiToken?.trim()) {
    message.warning('请先输入 Bangumi Personal Access Token')
    return
  }
  testingBangumi.value = true
  try {
    const user = await App.testBangumiToken(props.settings.bangumiToken)
    bangumiUserLabel.value = user ? `${user.nickname || user.username} (@${user.username})` : ''
    message.success(`Bangumi 连接成功：${bangumiUserLabel.value}`)
  } catch (err: any) {
    bangumiUserLabel.value = ''
    message.error(err?.message || 'Bangumi Token 验证失败')
  } finally {
    testingBangumi.value = false
  }
}
</script>

<template>
  <section class="setting-pane">
    <div class="pane-head">
      <h2>弹幕与追番</h2>
      <p>配置本地与在线弹幕外观、多弹幕源匹配及 Bangumi 自动点格子同步</p>
    </div>

    <div class="sub-heading">弹幕与在线弹幕 API</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">启用弹幕叠加</div>
          <div class="row-sub">弹幕按屏幕刷新节奏独立绘制，播放中可随时开关</div>
        </div>
        <NSwitch v-model:value="settings.danmakuEnabled" />
      </div>

      <template v-if="settings.danmakuEnabled">
        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">弹幕渲染器</div>
            <div class="row-sub">自动模式优先使用 WebGL 2，不可用时切换到 Canvas 2D。仅对本机生效。</div>
          </div>
          <div class="lang-segment" role="group" aria-label="弹幕渲染器">
            <button
              v-for="opt in danmakuRendererOptions"
              :key="opt.id"
              type="button"
              class="lang-seg-btn"
              :aria-pressed="settings.danmakuRenderer === opt.id"
              :class="{ active: settings.danmakuRenderer === opt.id }"
              @click="settings.danmakuRenderer = opt.id"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>

        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">进度条弹幕热力图</div>
            <div class="row-sub">在进度条上方展示全片弹幕密度曲线，快速定位高能片段</div>
          </div>
          <NSwitch v-model:value="settings.danmakuHeatmap" />
        </div>

        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">在线弹幕源</div>
            <div class="row-sub">无本地 .xml 弹幕时自动通过弹弹Play 兼容接口匹配在线弹幕</div>
          </div>
          <NSwitch v-model:value="settings.danmakuApiEnabled" />
        </div>

        <template v-if="settings.danmakuApiEnabled">
          <div class="setting-row">
            <div class="row-text">
              <div class="row-title">请求超时</div>
              <div class="row-sub">在线弹幕匹配与拉取的单次超时时间</div>
            </div>
            <div class="slider-ctl">
              <NInputNumber
                v-model:value="settings.danmakuApiTimeoutSec"
                size="small"
                :min="3"
                :max="60"
                :step="1"
                style="width: 112px"
              >
                <template #suffix>秒</template>
              </NInputNumber>
            </div>
          </div>

          <div class="dm-sources-section">
            <div class="dm-sources-head">
              <span class="dm-sources-tip">按列表顺序依次匹配，首个命中即加载（兼容弹弹Play v2 / 自建 danmaku-api）</span>
              <NButton size="small" secondary @click="addDanmakuSource">
                <template #icon>
                  <NIcon><AddOutline /></NIcon>
                </template>
                添加弹幕源
              </NButton>
            </div>

            <div v-if="!settings.danmakuApiSources?.length" class="dm-empty">
              尚未添加在线弹幕源，点击右上角「添加弹幕源」配置多个接口地址。
            </div>

            <div v-else class="dm-source-list">
              <div
                v-for="(src, idx) in settings.danmakuApiSources"
                :key="src.id"
                class="dm-source-card"
                :class="{ disabled: !src.enabled }"
              >
                <div class="dm-card-top">
                  <div class="dm-card-left">
                    <NSwitch v-model:value="src.enabled" size="small" />
                    <NInput
                      v-model:value="src.name"
                      size="small"
                      placeholder="源名称"
                      style="width: 140px"
                    />
                  </div>
                  <div class="dm-card-actions">
                    <NButton
                      size="tiny"
                      secondary
                      :loading="testingDanmakuId === src.id"
                      @click="handleTestDanmakuSource(src)"
                    >
                      测试
                    </NButton>
                    <button
                      type="button"
                      class="dm-icon-btn"
                      title="上移优先级"
                      :disabled="idx === 0"
                      @click="moveDanmakuSource(idx, -1)"
                    >
                      <NIcon :size="13"><ArrowUpOutline /></NIcon>
                    </button>
                    <button
                      type="button"
                      class="dm-icon-btn"
                      title="下移优先级"
                      :disabled="idx === settings.danmakuApiSources.length - 1"
                      @click="moveDanmakuSource(idx, 1)"
                    >
                      <NIcon :size="13"><ArrowDownOutline /></NIcon>
                    </button>
                    <button
                      type="button"
                      class="dm-icon-btn danger"
                      title="删除此弹幕源"
                      @click="confirmRemoveDanmakuSource(idx)"
                    >
                      <NIcon :size="13"><TrashOutline /></NIcon>
                    </button>
                  </div>
                </div>

                <div class="dm-card-fields">
                  <NInput
                    v-model:value="src.url"
                    size="small"
                    placeholder="API 地址，如 https://danmaku.example.com"
                  />
                  <NInput
                    v-model:value="src.apiKey"
                    type="password"
                    show-password-on="click"
                    size="small"
                    placeholder="API 密钥 / Token（可选）"
                    style="width: 210px; flex-shrink: 0"
                  />
                </div>
              </div>
            </div>
          </div>
        </template>

        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">弹幕不透明度（%）</div>
            <div class="row-sub">范围 20% ~ 100%，控制弹幕透光率（默认 80%）</div>
          </div>
          <NInputNumber v-model:value="settings.danmakuOpacity" size="small" :min="20" :max="100" :step="5" style="width: 110px" />
        </div>

        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">弹幕字号（px）</div>
            <div class="row-sub">范围 18 ~ 60，以 1080P 画面为基准缩放（默认 38）</div>
          </div>
          <NInputNumber v-model:value="settings.danmakuFontSize" size="small" :min="18" :max="60" :step="2" style="width: 110px" />
        </div>

        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">弹幕显示区域</div>
            <div class="row-sub">限制弹幕占用屏幕高度，推荐「半屏」避免遮挡底部字幕</div>
          </div>
          <div class="lang-segment" role="radiogroup" aria-label="弹幕显示区域">
            <button
              v-for="opt in danmakuAreaOptions"
              :key="opt.id"
              type="button"
              class="lang-seg-btn"
              :class="{ active: (settings.danmakuAreaPct || 50) === opt.id }"
              @click="settings.danmakuAreaPct = opt.id"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>

        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">弹幕滚动速度（倍率）</div>
            <div class="row-sub">范围 0.5x ~ 2.0x，默认 1.0x</div>
          </div>
          <NInputNumber v-model:value="settings.danmakuSpeed" size="small" :min="0.5" :max="2.0" :step="0.1" style="width: 110px" />
        </div>

        <div class="setting-row">
          <div class="row-text">
            <div class="row-title">分类屏蔽弹幕</div>
            <div class="row-sub">独立隐藏顶部、底部或滚动弹幕</div>
          </div>
          <NSpace size="medium" align="center">
            <label class="dm-check-label">
              <NSwitch v-model:value="settings.danmakuBlockTop" size="small" />
              <span>屏蔽顶部</span>
            </label>
            <label class="dm-check-label">
              <NSwitch v-model:value="settings.danmakuBlockBottom" size="small" />
              <span>屏蔽底部</span>
            </label>
            <label class="dm-check-label">
              <NSwitch v-model:value="settings.danmakuBlockScroll" size="small" />
              <span>屏蔽滚动</span>
            </label>
          </NSpace>
        </div>

        <div class="dm-shelf-section">
          <div class="row-text">
            <div class="row-title">按媒体库启用自动弹幕</div>
            <div class="row-sub">关闭的媒体库开播时不会自动匹配或加载弹幕（播放器内仍可手动搜索）</div>
          </div>

          <div v-if="loadingShelves && shelfEntries.length === 0" class="dm-empty">
            正在加载媒体库列表...
          </div>
          <div v-else-if="shelfEntries.length === 0" class="dm-empty">
            暂无可配置的媒体库，添加播放源后即可在此按库独立开关弹幕。
          </div>
          <div v-else class="dm-shelf-grid">
            <div v-for="entry in shelfEntries" :key="entry.key" class="dm-shelf-chip">
              <div class="dm-shelf-info">
                <span class="dm-shelf-title" :title="entry.title">{{ entry.title }}</span>
                <span v-if="entry.sourceName" class="dm-shelf-src" :title="entry.sourceName">{{ entry.sourceName }}</span>
              </div>
              <NSwitch
                size="small"
                :value="isShelfDanmakuEnabled(entry.key)"
                @update:value="(v: boolean) => setShelfDanmakuEnabled(entry.key, v)"
              />
            </div>
          </div>
        </div>

        <div class="setting-row" style="align-items: flex-start">
          <div class="row-text">
            <div class="row-title">弹幕屏蔽词 / 正则过滤</div>
            <div class="row-sub">每行一个屏蔽词；用 /pattern/ 包裹可启用正则表达式匹配</div>
          </div>
          <div class="row-control wide">
            <NInput
              v-model:value="settings.danmakuBlockKeywords"
              type="textarea"
              :autosize="{ minRows: 2, maxRows: 4 }"
              size="small"
              placeholder="例如：剧透&#10;/^打卡|第一$/"
            />
          </div>
        </div>
      </template>
    </div>

    <div class="sub-heading">Bangumi 追番同步</div>
    <div class="group-box">
      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">
            Bangumi Personal Access Token
            <span v-if="bangumiUserLabel" class="bgm-user-pill">{{ bangumiUserLabel }}</span>
          </div>
          <div class="row-sub">在 next.bgm.tv/demo/access-token 生成，自动与 Bangumi 刮削插件共享，无需重复填写</div>
        </div>
        <div class="row-control wide">
          <NInput
            v-model:value="settings.bangumiToken"
            type="password"
            show-password-on="click"
            size="small"
            placeholder="粘贴 Bangumi Access Token"
          />
          <NButton size="small" secondary :loading="testingBangumi" @click="handleTestBangumi">
            测试
          </NButton>
        </div>
      </div>

      <div class="setting-row">
        <div class="row-text">
          <div class="row-title">播完自动同步 Bangumi 进度</div>
          <div class="row-sub">单集自然播完或播放进度达到 85% 时自动在 Bangumi 标记该集为「看过」</div>
        </div>
        <NSwitch v-model:value="settings.bangumiAutoSync" />
      </div>
    </div>
  </section>
</template>

<style scoped>
@import './pane-common.css';

.bgm-user-pill {
  margin-left: 8px;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--accent);
  background: var(--accent-soft);
  border: 1px solid var(--accent-border);
}

.dm-sources-section {
  padding: 14px 18px;
  border-bottom: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.dm-sources-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.dm-sources-tip {
  font-size: 12px;
  color: var(--ink-muted);
}

.dm-empty {
  padding: 16px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px dashed var(--border-subtle);
  text-align: center;
  font-size: 12.5px;
  color: var(--ink-muted);
}

.dm-source-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.dm-source-card {
  padding: 12px 14px;
  border-radius: 11px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.dm-source-card.disabled {
  opacity: 0.62;
}

.dm-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.dm-card-left {
  display: flex;
  align-items: center;
  gap: 10px;
}

.dm-card-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.dm-icon-btn {
  width: 26px;
  height: 26px;
  border-radius: 7px;
  border: 1px solid var(--border-subtle);
  background: transparent;
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.dm-icon-btn:hover:not(:disabled) {
  color: var(--ink-primary);
  background: rgba(128, 128, 148, 0.14);
}

.dm-icon-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.dm-icon-btn.danger:hover:not(:disabled) {
  color: #f87171;
  border-color: rgba(239, 68, 68, 0.35);
  background: rgba(239, 68, 68, 0.1);
}

.dm-card-fields {
  display: flex;
  align-items: center;
  gap: 8px;
}

.dm-check-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  color: var(--ink-secondary);
  cursor: pointer;
}

.dm-shelf-section {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 14px 18px 16px;
  border-bottom: 1px solid var(--border-subtle);
}

.dm-shelf-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(210px, 1fr));
  gap: 8px;
}

.dm-shelf-chip {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 9px 12px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
}

.dm-shelf-info {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.dm-shelf-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dm-shelf-src {
  font-size: 11px;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
