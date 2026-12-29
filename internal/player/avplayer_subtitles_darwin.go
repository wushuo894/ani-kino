//go:build darwin

package player

import (
	"errors"
	"sync"

	"github.com/ebitengine/purego/objc"
	"github.com/wushuo894/ani-kino/internal/model"
)

type avCaptionOption struct {
	native objc.ID
	track  model.PlayerTrack
}

// avCaptionOptions 由 AppKit 主线程读取，系统异步回调通过 mu 交付保留后的轨道组。
type avCaptionOptions struct {
	mu             sync.Mutex
	group          objc.ID
	closed         bool
	listed         bool
	options        []avCaptionOption
	requested      int // -1 为系统默认，0 为关闭字幕。
	preferLanguage string
	startSelection *model.PlaybackTrackSelection
}

// loadSubtitleGroup 异步取得 MP4 或 HLS 的内封字幕组，避免等待清单时阻塞主线程。
func (p *darwinAVPlayer) loadSubtitleGroup() {
	asset := avSend[objc.ID](p.item, "asset")
	block := objc.NewBlock(func(_ objc.Block, group, _ objc.ID) {
		if group == 0 {
			return
		}
		avSend[struct{}](group, "retain")
		// 片源可能在系统返回前已切换，迟到的结果直接释放。
		p.captions.mu.Lock()
		if p.captions.closed {
			p.captions.mu.Unlock()
			avSend[struct{}](group, "release")
			return
		}
		p.captions.group = group
		p.captions.mu.Unlock()
	})
	defer block.Release()
	avSend[struct{}](asset, "loadMediaSelectionGroupForMediaCharacteristic:completionHandler:", avRuntime.legible, block)
}

// subtitleGroup 只在主线程查询；释放同样在主线程执行。
func (p *darwinAVPlayer) subtitleGroup() objc.ID {
	p.captions.mu.Lock()
	defer p.captions.mu.Unlock()
	return p.captions.group
}

// listSubtitleOptions 首次拿到 AVFoundation 的字幕组选项时生成稳定的会话轨道 ID。
func (p *darwinAVPlayer) listSubtitleOptions(group objc.ID) {
	if group == 0 || p.captions.listed {
		return
	}
	p.captions.listed = true
	options := avSend[objc.ID](group, "options")
	var candidates []mpvTrackItem
	bestID, bestScore := 0, 0
	for i, count := uintptr(0), avSend[uintptr](options, "count"); i < count; i++ {
		option := avSend[objc.ID](options, "objectAtIndex:", i)
		if !avSend[bool](option, "isPlayable") {
			continue
		}
		id := len(p.captions.options) + 1
		title := avSend[string](avSend[objc.ID](option, "displayName"), "UTF8String")
		lang := avSend[string](avSend[objc.ID](option, "extendedLanguageTag"), "UTF8String")
		if lang == "" {
			locale := avSend[objc.ID](option, "locale")
			lang = avSend[string](avSend[objc.ID](locale, "languageCode"), "UTF8String")
		}
		track := model.PlayerTrack{ID: id, Type: "sub", Title: title, Lang: lang}
		avSend[struct{}](option, "retain")
		p.captions.options = append(p.captions.options, avCaptionOption{native: option, track: track})
		candidate := mpvTrackItem{ID: id, Type: "sub", Title: title, Lang: lang}
		candidates = append(candidates, candidate)
		if score := scoreSubtitleTrack(candidate, p.captions.preferLanguage); p.captions.preferLanguage != "" && score > bestScore {
			bestID, bestScore = id, score
		}
	}
	if p.captions.requested >= 0 {
		_ = p.applySubtitleOption(group, p.captions.requested)
		return
	}
	if initial := p.captions.startSelection; initial != nil {
		if initial.SubtitlesOff {
			_ = p.applySubtitleOption(group, 0)
			return
		}
		if matched := requestedTrackID(candidates, "sub", initial.Subtitle); matched > 0 {
			bestID = matched
		}
	}
	// 全局关闭时，只有匹配到的手动内封轨可以覆盖这个偏好。
	if p.captions.preferLanguage == "" && bestID == 0 {
		_ = p.applySubtitleOption(group, 0)
		return
	}
	if bestID == 0 && len(p.captions.options) > 0 {
		current := avSend[objc.ID](p.item, "currentMediaSelection")
		if avSend[objc.ID](current, "selectedMediaOptionInMediaSelectionGroup:", group) == 0 {
			bestID = 1
		}
	}
	if bestID > 0 {
		_ = p.applySubtitleOption(group, bestID)
	}
}

// subtitleSnapshot 提供 UI 选轨列表和系统当前选中的字幕。
func (p *darwinAVPlayer) subtitleSnapshot() []model.PlayerTrack {
	group := p.subtitleGroup()
	if group == 0 {
		return nil
	}
	p.listSubtitleOptions(group)
	selection := avSend[objc.ID](p.item, "currentMediaSelection")
	selected := avSend[objc.ID](selection, "selectedMediaOptionInMediaSelectionGroup:", group)
	tracks := make([]model.PlayerTrack, 0, len(p.captions.options))
	for _, entry := range p.captions.options {
		track := entry.track
		track.Selected = avSend[bool](entry.native, "isEqual:", selected)
		tracks = append(tracks, track)
	}
	return tracks
}

// selectSubtitle 应用用户点选或关闭内封轨。外挂字幕激活时也会关闭此组。
func (p *darwinAVPlayer) selectSubtitle(id int, effect *avASSInput, bitmap *bitmapSubtitle) (err error) {
	var renderer avSubtitlePainter
	if effect != nil {
		renderer, err = openASSRenderer(effect)
		if err != nil {
			return err
		}
	} else if bitmap != nil {
		renderer = &avBitmapPainter{subtitle: bitmap, index: -2}
	}
	onAVMain(func() {
		if p.player == 0 {
			err = errors.New("AVPlayer 播放已结束")
			return
		}
		p.captions.requested = max(0, id)
		group := p.subtitleGroup()
		p.listSubtitleOptions(group)
		err = p.applySubtitleOption(group, p.captions.requested)
		if err == nil {
			p.replaceSubtitleOverlay(renderer)
			renderer = nil
		}
	})
	if renderer != nil {
		renderer.close()
	}
	return err
}

// applySubtitleOption 按实际媒体组选轨并遵守系统的空选项限制。
func (p *darwinAVPlayer) applySubtitleOption(group objc.ID, id int) error {
	if id == 0 {
		if group == 0 {
			return nil
		}
		if !avSend[bool](group, "allowsEmptySelection") {
			selection := avSend[objc.ID](p.item, "currentMediaSelection")
			if avSend[objc.ID](selection, "selectedMediaOptionInMediaSelectionGroup:", group) != 0 {
				return errors.New("此片源的原生字幕轨无法关闭")
			}
			return nil
		}
		avSend[struct{}](p.item, "selectMediaOption:inMediaSelectionGroup:", objc.ID(0), group)
		return nil
	}
	if id > len(p.captions.options) {
		return errors.New("字幕轨已失效")
	}
	avSend[struct{}](p.item, "selectMediaOption:inMediaSelectionGroup:", p.captions.options[id-1].native, group)
	return nil
}

// closeSubtitleGroup 防止异步加载回调把字幕组交付给已销毁的播放器。
func (p *darwinAVPlayer) closeSubtitleGroup() {
	p.captions.mu.Lock()
	group := p.captions.group
	p.captions.group, p.captions.closed = 0, true
	p.captions.mu.Unlock()
	for _, entry := range p.captions.options {
		avSend[struct{}](entry.native, "release")
	}
	p.captions.options = nil
	if group != 0 {
		avSend[struct{}](group, "release")
	}
}
