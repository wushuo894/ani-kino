import { createGlobalState, useStorage } from '@vueuse/core'

// 设置页、首页和搜索结果共用同一个即时生效的本地偏好。
export const useCrossSourceGrouping = createGlobalState(
  () => useStorage('anikino:home:group-across-sources', true),
)
