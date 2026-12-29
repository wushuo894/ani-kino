package app

import (
	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/model"
)

// browseUpdatedEvent 返回同一查询已就绪的快照，最终结果仍由原请求返回。
var browseUpdatedEvent = mygo.NewEvent[model.BrowseUpdate]("browse-updated")

// publishBrowseUpdate 向当前主窗口发送一批浏览结果。
func (a *App) publishBrowseUpdate(update model.BrowseUpdate) {
	a.winMu.RLock()
	window := a.mainWin
	a.winMu.RUnlock()
	if window != nil {
		_ = browseUpdatedEvent.Emit(window, update)
	}
}

// collectBrowseSources 让查询并发执行，按完成顺序更新快照，结果仍按播放源原顺序排列。
func collectBrowseSources[T any](sources []model.MediaSource, load func(model.MediaSource) T, publish func([]T)) []T {
	type sourceResult struct {
		index int
		value T
	}
	completed := make(chan sourceResult, len(sources))
	for i, src := range sources {
		go func() { completed <- sourceResult{i, load(src)} }()
	}
	results := make([]T, len(sources))
	for completedCount := range sources {
		result := <-completed
		results[result.index] = result.value
		if publish != nil && completedCount+1 < len(sources) {
			publish(results)
		}
	}
	return results
}

// visibleBrowseSources 快照提交前重读来源，避免显示已隐藏或已删除来源的结果。
func (a *App) visibleBrowseSources() (map[string]bool, error) {
	sources, err := a.store.ListSources()
	if err != nil {
		return nil, err
	}
	visible := make(map[string]bool, len(sources))
	for _, src := range sources {
		visible[src.ID] = a.isSourceVisible(src)
	}
	return visible, nil
}
