package macisland

// NowPlayingInfo 描述当前正在播放的媒体元数据，用于上报 macOS 系统媒体中心（灵动岛 / 控制中心 / 媒体键）。
type NowPlayingInfo struct {
	Title        string  // 主标题（例如：第 04 集 · 标题，或片名）
	Artist       string  // 副标题/作者（例如：剧集名称）
	Album        string  // 专辑/来源（例如：第 1 季 · AniKino）
	DurationSec  float64 // 总时长（秒）
	ElapsedSec   float64 // 当前进度（秒）
	PlaybackRate float64 // 当前播放倍速（播放时 > 0，暂停时为 0）
	Playing      bool    // 是否处于播放状态
	CanNext      bool    // 是否存在下一集
	CanPrevious  bool    // 是否存在上一集
	ArtworkKey   string  // 封面唯一标识（用于去重，避免重复解码创建 NSImage）
	ArtworkBytes []byte  // 封面图片原始字节（PNG / JPEG）
}

// RemoteHandlers 定义系统媒体遥控指令的回调（来自灵动岛、键盘媒体键、AirPods、控制中心）。
type RemoteHandlers struct {
	OnPlay         func()
	OnPause        func()
	OnTogglePause  func()
	OnStop         func()
	OnNext         func()
	OnPrevious     func()
	OnSeek         func(positionSec float64)
	OnSkipForward  func(intervalSec float64)
	OnSkipBackward func(intervalSec float64)
	OnRaise        func() // 唤起并聚焦主窗口（供 Linux MPRIS Raise 调用）
}
