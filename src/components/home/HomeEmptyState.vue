<script setup lang="ts">
import { NButton, NIcon } from 'naive-ui'
import { AddOutline, RefreshOutline } from '@vicons/ionicons5'

defineProps<{
  mode: 'home' | 'library' | 'favorites'
  hasSources?: boolean
  loadError?: string
  keyword: string
  selectedGenre?: string | null
  selectedYear?: number | string | null
  actorFilter?: string
}>()

const emit = defineEmits<{
  refresh: []
  'add-source': []
}>()
</script>

<template>
  <section class="empty-stage">
    <div class="empty-card">
      <div class="empty-kicker">
        {{ hasSources && loadError && mode !== 'favorites' ? 'CONNECTION ISSUE' : 'ANIKINO CINEMA' }}
      </div>
      <h2>
        {{
          mode === 'favorites'
            ? '还没有收藏的作品'
            : keyword || selectedGenre || selectedYear || actorFilter
              ? '未找到匹配的作品'
              : hasSources && loadError
                ? '无法连接播放源'
                : hasSources
                  ? '当前播放源暂无作品'
                  : '开启你的沉浸式影院'
        }}
      </h2>
      <p>
        {{
          mode === 'favorites'
            ? '在任意作品详情页点击收藏按钮，即可将喜爱的番剧与电影加入此处。'
            : keyword || selectedGenre || selectedYear || actorFilter
              ? '没有符合当前搜索或筛选条件的作品，试试清除筛选条件。'
              : hasSources && loadError
                ? '连接远端播放源失败，请检查网络连接、服务器状态或代理配置后重试。'
                : hasSources
                  ? '当前播放源尚未返回任何作品，可尝试重新加载或在播放源管理中检查目录与刮削状态。'
                  : '添加本地刮削目录（支持 tvshow.nfo / movie.nfo 与外挂字幕）或接入 Emby / Jellyfin / Plex 播放源，立即构建剧场海报墙。'
        }}
      </p>
      <div v-if="hasSources && loadError && mode !== 'favorites' && !keyword && !actorFilter" class="empty-error-detail">
        {{ loadError }}
      </div>
      <div v-if="mode !== 'favorites' && !keyword && !actorFilter" class="empty-actions">
        <NButton v-if="hasSources" type="primary" size="large" round @click="emit('refresh')">
          <template #icon>
            <NIcon><RefreshOutline /></NIcon>
          </template>
          重新加载
        </NButton>
        <NButton
          :type="hasSources ? 'default' : 'primary'"
          :secondary="hasSources"
          size="large"
          round
          @click="emit('add-source')"
        >
          <template #icon>
            <NIcon><AddOutline /></NIcon>
          </template>
          {{ hasSources ? '管理播放源' : '添加播放源' }}
        </NButton>
      </div>
    </div>
  </section>
</template>

<style scoped>
.empty-stage {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 36px;
}

.empty-card {
  max-width: 480px;
  text-align: center;
  padding: 40px 34px;
  border-radius: 22px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(22px);
  -webkit-backdrop-filter: blur(22px);
  box-shadow: 0 18px 42px rgba(15, 23, 42, 0.08);
}

:root[data-appearance="dark"] .empty-card {
  box-shadow: 0 22px 48px rgba(0, 0, 0, 0.34);
}

.empty-kicker {
  font-size: 11px;
  letter-spacing: 0.24em;
  color: var(--accent);
  font-weight: 700;
  margin-bottom: 10px;
}

.empty-card h2 {
  margin: 0 0 12px;
  font-size: 22px;
  font-weight: 700;
}

.empty-card p {
  margin: 0 0 24px;
  font-size: 13.5px;
  line-height: 1.7;
  color: var(--ink-secondary);
}

.empty-error-detail {
  margin: -10px 0 22px;
  padding: 10px 14px;
  border-radius: 12px;
  background: rgba(239, 68, 68, 0.1);
  border: 1px solid rgba(239, 68, 68, 0.24);
  color: var(--ink-secondary);
  font-size: 12px;
  line-height: 1.55;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  word-break: break-word;
  text-align: left;
}

.empty-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 10px;
}
</style>
