package app

import "log"

// RecordLoadTiming 只记录页面与内核的耗时，供本机日志和诊断包对照。
func (a *App) RecordLoadTiming(kind string, beforeMS, totalMS int, engine string) {
	if beforeMS < 0 || totalMS < beforeMS || totalMS > 10*60*1000 {
		return
	}
	switch kind {
	case "home", "history", "favorites", "search", "shelf", "detail":
		log.Printf("[AniKino][Load] page=%s first_data_ms=%d first_commit_ms=%d", kind, beforeMS, totalMS)
	case "playback":
		if engine == "avplayer" || engine == "libmpv" {
			log.Printf("[AniKino][Load] playback engine=%s dispatch_ms=%d ready_ms=%d", engine, beforeMS, totalMS)
		}
	}
}
