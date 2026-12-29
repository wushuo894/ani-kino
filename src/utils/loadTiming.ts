import { nextTick } from 'vue'
import { App } from '../mygo'

type BrowsePage = 'home' | 'history' | 'favorites' | 'search' | 'shelf' | 'detail'

// 单次记录首批数据到账与 DOM 更新耗时。页面切换后丢弃对应样本。
export function trackFirstBatch(page: BrowsePage, isVisible: () => boolean) {
  const started = performance.now()
  let recorded = false
  return () => {
    if (recorded || !isVisible()) return
    recorded = true
    const dataMs = Math.round(performance.now() - started)
    void nextTick(() => {
      if (isVisible()) void App.recordLoadTiming(page, dataMs, Math.round(performance.now() - started), '').catch(() => {})
    })
  }
}
