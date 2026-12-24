package model

// SourceType 播放源类型。
const (
	SourceLocal    = "local"
	SourceEmby     = "emby"
	SourceJellyfin = "jellyfin"
	SourcePlex     = "plex"
)

// MediaType 媒体类型。
const (
	MediaSeries = "series"
	MediaMovie  = "movie"
)

// MediaSource 统一的播放源配置实体（Emby / Jellyfin / Plex / 本地目录）。
type MediaSource struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Type          string   `json:"type"`
	URL           string   `json:"url"`
	Username      string   `json:"username"`
	Password      string   `json:"password,omitempty"`
	APIKey        string   `json:"apiKey,omitempty"`
	Token         string   `json:"token,omitempty"`
	UserID        string   `json:"userId,omitempty"`
	AvatarTag     string   `json:"avatarTag,omitempty"`
	AvatarURL     string   `json:"avatarUrl,omitempty"`
	SkipTLSVerify bool     `json:"skipTlsVerify"`
	ProxyURL      string   `json:"proxyUrl"`
	LocalPaths    []string `json:"localPaths"`
	SortOrder     int      `json:"sortOrder"`
	Online        bool     `json:"online"`
	Scanning      bool     `json:"scanning"`
	ItemCount     int      `json:"itemCount"`
	CreatedAt     int64    `json:"createdAt"`
	UpdatedAt     int64    `json:"updatedAt"`
}

// Actor 演职员 / 声优信息。
type Actor struct {
	Name  string `json:"name"`
	Role  string `json:"role"`
	Thumb string `json:"thumb"`
	Type  string `json:"type"`
}

// MediaItem 媒体库主条目（番剧或电影）。
type MediaItem struct {
	ID            string   `json:"id"`
	SourceID      string   `json:"sourceId"`
	SourceType    string   `json:"sourceType"`
	MediaType     string   `json:"mediaType"`
	Title         string   `json:"title"`
	OriginalTitle string   `json:"originalTitle"`
	Plot          string   `json:"plot"`
	Rating        float64  `json:"rating"`
	Year          int      `json:"year"`
	Premiered     string   `json:"premiered"`
	Runtime       int      `json:"runtime"`
	Genres        []string `json:"genres"`
	Collection    string   `json:"collection"`
	Actors        []Actor  `json:"actors"`
	DirPath       string   `json:"dirPath"`
	PosterPath    string   `json:"posterPath"`
	BackdropPath  string   `json:"backdropPath"`
	LogoPath      string   `json:"logoPath"`
	PosterURL     string   `json:"posterUrl"`
	BackdropURL   string   `json:"backdropUrl"`
	LogoURL       string   `json:"logoUrl"`
	TotalEpisodes int      `json:"totalEpisodes"`
	EpisodeCount  int      `json:"episodeCount"`
	Favorite      bool     `json:"favorite"`
	Played        bool     `json:"played"`
	UpdatedAt     int64    `json:"updatedAt"`
}

// SubtitleTrack 字幕轨信息（外挂字幕）。
type SubtitleTrack struct {
	Title    string `json:"title"`
	Language string `json:"language"`
	Format   string `json:"format"`
	FilePath string `json:"filePath"`
	URL      string `json:"url"`
}

// EpisodeItem 单集（或电影正片）详情。
type EpisodeItem struct {
	ID           string          `json:"id"`
	ItemID       string          `json:"itemId"`
	Season       int             `json:"season"`
	SeasonTitle  string          `json:"seasonTitle"`
	Episode      float64         `json:"episode"`
	EpisodeTitle string          `json:"episodeTitle"`
	Overview     string          `json:"overview"`
	Aired        string          `json:"aired"`
	Runtime      string          `json:"runtime"`
	FilePath     string          `json:"filePath"`
	FileName     string          `json:"fileName"`
	ExtName      string          `json:"extName"`
	FileSize     int64           `json:"fileSize"`
	ThumbPath    string          `json:"thumbPath"`
	ThumbURL     string          `json:"thumbUrl"`
	StreamURL    string          `json:"streamUrl"`
	VersionLabel string          `json:"versionLabel"`
	DanmakuPath  string          `json:"danmakuPath"`
	Subtitles    []SubtitleTrack `json:"subtitles"`
	Played       bool            `json:"played"`
	PositionSec  float64         `json:"positionSec"`
	DurationSec  float64         `json:"durationSec"`
	LastModify   int64           `json:"lastModify"`
}

// ContinueWatchingItem 首页继续观看与观看历史列表项。
type ContinueWatchingItem struct {
	HistoryID     string    `json:"historyId"`
	Item          MediaItem `json:"item"`
	EpisodeID     string    `json:"episodeId"`
	Season        int       `json:"season"`
	Episode       float64   `json:"episode"`
	EpisodeTitle  string    `json:"episodeTitle"`
	PositionSec   float64   `json:"positionSec"`
	DurationSec   float64   `json:"durationSec"`
	ProgressPct   int       `json:"progressPct"`
	Completed     bool      `json:"completed"`
	UpdatedAt     int64     `json:"updatedAt"`
}

// PlayDetail 剧场详情页完整聚合数据结构（与 ani-rss 详情页布局对齐）。
type PlayDetail struct {
	Item          MediaItem     `json:"item"`
	Episodes      []EpisodeItem `json:"episodes"`
	LastEpisodeID string        `json:"lastEpisodeId"`
	LastPosition  float64       `json:"lastPosition"`
}

// WatchHistoryItem 观看历史记录（含轻量化作品与单集快照，支持跨本地与远端源的独立本机历史展示）。
type WatchHistoryItem struct {
	ID           string  `json:"id"`
	SourceID     string  `json:"sourceId"`
	SourceType   string  `json:"sourceType"`
	ItemID       string  `json:"itemId"`
	EpisodeID    string  `json:"episodeId"`
	MediaType    string  `json:"mediaType"`
	Title        string  `json:"title"`
	PosterURL    string  `json:"posterUrl"`
	BackdropURL  string  `json:"backdropUrl"`
	Season       int     `json:"season"`
	Episode      float64 `json:"episode"`
	EpisodeTitle string  `json:"episodeTitle"`
	PositionSec  float64 `json:"positionSec"`
	DurationSec  float64 `json:"durationSec"`
	Completed    bool    `json:"completed"`
	UpdatedAt    int64   `json:"updatedAt"`
}

// AppSettings 全局应用与播放器设置。
type AppSettings struct {
	Theme              string `json:"theme"`              // system | dark | light
	QualityPreset      string `json:"qualityPreset"`      // 兼容旧版字段（已拆分为独立画质开关）
	Anime4KMode        string `json:"anime4kMode"`        // off | fast | hq
	Deband             bool   `json:"deband"`             // 去色带（修复暗部断层）
	HDRToneMapping     bool   `json:"hdrToneMapping"`     // HDR 动态色调映射优化
	HighQualityScale   bool   `json:"highQualityScale"`   // 高质量缩放（ewa_lanczossharp）
	HardwareDecode     bool   `json:"hardwareDecode"`     // 硬件解码（auto-safe / no）
	LibmpvPath         string `json:"libmpvPath"`         // 自定义或自动下载的 libmpv 路径
	AudioNormalize     bool   `json:"audioNormalize"`     // 多声道混音标准化
	AudioPassthrough   bool   `json:"audioPassthrough"`   // 源码直通（TrueHD/DTS/AC3）
	MaxVolume          int    `json:"maxVolume"`          // 最大音量上限（默认 150）
	DemuxerCacheMB     int    `json:"demuxerCacheMb"`     // 高码率缓冲（MB）
	PreferAudioLang    string `json:"preferAudioLang"`    // 首选音轨语言（默认 jpn,ja）
	PreferSubtitleLang string `json:"preferSubtitleLang"` // 首选字幕语言（默认 zho,chi,chs,sc）
	AutoPlayNext       bool   `json:"autoPlayNext"`       // 播完自动连播下一集
	SkipIntroEnabled   bool   `json:"skipIntroEnabled"`   // 自动/提示跳过 OP/ED
	DanmakuEnabled     bool   `json:"danmakuEnabled"`     // 是否启用弹幕叠加
	DanmakuAPIEnabled  bool   `json:"danmakuApiEnabled"`  // 是否启用在线弹幕 API
	DanmakuAPIURL      string `json:"danmakuApiUrl"`      // 在线弹幕 API 基础地址（兼容弹弹Play / 自建 danmaku-api）
	DanmakuAPIKey      string `json:"danmakuApiKey"`      // 在线弹幕 API 密钥 / Token（可选）
	DanmakuOpacity     int    `json:"danmakuOpacity"`     // 弹幕不透明度（20-100）
	DanmakuFontSize    int    `json:"danmakuFontSize"`    // 弹幕字号（24-60）
	DownloadProxy      string `json:"downloadProxy"`      // 内核与着色器下载代理
}

// DefaultSettings 返回默认应用设置。
func DefaultSettings() AppSettings {
	return AppSettings{
		Theme:              "system",
		QualityPreset:      "anime4k",
		Anime4KMode:        "fast",
		Deband:             true,
		HDRToneMapping:     true,
		HighQualityScale:   true,
		HardwareDecode:     true,
		AudioNormalize:     true,
		AudioPassthrough:   false,
		MaxVolume:          150,
		DemuxerCacheMB:     256,
		PreferAudioLang:    "jpn,ja,jp",
		PreferSubtitleLang: "chs,sc,zh-hans,zho,chi,zh",
		AutoPlayNext:       true,
		SkipIntroEnabled:   true,
		DanmakuEnabled:     true,
		DanmakuAPIEnabled:  false,
		DanmakuAPIURL:      "",
		DanmakuAPIKey:      "",
		DanmakuOpacity:     80,
		DanmakuFontSize:    38,
	}
}

// VideoQualityOptions 播放画质与解码独立开关组。
type VideoQualityOptions struct {
	Anime4KMode      string `json:"anime4kMode"`      // off | fast | hq
	Deband           bool   `json:"deband"`           // 去色带
	HDRToneMapping   bool   `json:"hdrToneMapping"`   // HDR 动态色调映射
	HighQualityScale bool   `json:"highQualityScale"` // 高质量缩放
	HardwareDecode   bool   `json:"hardwareDecode"`   // 硬件解码
}

// PlayerPreset 画质与超分预设描述。
type PlayerPreset struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Shaders     []string `json:"shaders"`
	Deband      bool     `json:"deband"`
	HDRMode     string   `json:"hdrMode"`
}

// PlayerRuntimeStatus 播放器内核与下载状态快照。
type PlayerRuntimeStatus struct {
	LibmpvReady      bool   `json:"libmpvReady"`
	LibmpvPath       string `json:"libmpvPath"`
	LibmpvVersion    string `json:"libmpvVersion"`
	ShadersReady     bool   `json:"shadersReady"`
	ShaderCount      int    `json:"shaderCount"`
	FontReady        bool   `json:"fontReady"`
	Downloading      bool   `json:"downloading"`
	DownloadStage    string `json:"downloadStage"`
	DownloadProgress int    `json:"downloadProgress"`
	DownloadError    string `json:"downloadError"`
	Playing          bool   `json:"playing"`
	CurrentTitle     string `json:"currentTitle"`
	CurrentPreset    string `json:"currentPreset"`
}

// ScanProgress 本地扫描进度快照。
type ScanProgress struct {
	SourceID  string `json:"sourceId"`
	Running   bool   `json:"running"`
	Scanned   int    `json:"scanned"`
	Items     int    `json:"items"`
	Episodes  int    `json:"episodes"`
	Message   string `json:"message"`
	LastError string `json:"lastError"`
}

// ImageCacheStats 远端图片本地磁盘缓存统计。
type ImageCacheStats struct {
	FileCount int   `json:"fileCount"`
	TotalSize int64 `json:"totalSize"`
}

// MediaShelf 首页按媒体库（电影 / 番剧 / 动画电影 / 电视剧等）分组的横向海报货架。
type MediaShelf struct {
	ID         string      `json:"id"`
	SourceID   string      `json:"sourceId"`
	Title      string      `json:"title"`
	CoverURL   string      `json:"coverUrl"`
	Collection string      `json:"collection"`
	Items      []MediaItem `json:"items"`
}

// PlayerTrack 描述播放器当前媒体的音轨或字幕轨。
type PlayerTrack struct {
	ID       int    `json:"id"`
	Type     string `json:"type"` // audio | sub
	Title    string `json:"title"`
	Lang     string `json:"lang"`
	Codec    string `json:"codec"`
	Selected bool   `json:"selected"`
	External bool   `json:"external"`
}

// PlayerChapter 描述当前媒体的章节信息（用于进度条刻度与跳过片头/片尾）。
type PlayerChapter struct {
	Title string  `json:"title"`
	Time  float64 `json:"time"`
}

// PlayerPlaybackState 实时播放状态快照，供 Vue 自制播放页高频同步渲染。
type PlayerPlaybackState struct {
	Active        bool            `json:"active"`
	Paused        bool            `json:"paused"`
	Muted         bool            `json:"muted"`
	Fullscreen    bool            `json:"fullscreen"`
	PositionSec   float64         `json:"positionSec"`
	DurationSec   float64         `json:"durationSec"`
	CacheEndSec   float64         `json:"cacheEndSec"`
	Volume        int             `json:"volume"`
	Speed         float64         `json:"speed"`
	SubDelay         float64         `json:"subDelay"`
	PresetID         string          `json:"presetId"`
	Anime4KMode      string          `json:"anime4kMode"`
	Deband           bool            `json:"deband"`
	HDRToneMapping   bool            `json:"hdrToneMapping"`
	HighQualityScale bool            `json:"highQualityScale"`
	HardwareDecode   bool            `json:"hardwareDecode"`
	DanmakuLoaded    bool            `json:"danmakuLoaded"`
	DanmakuVisible   bool            `json:"danmakuVisible"`
	DanmakuCount     int             `json:"danmakuCount"`
	Title            string          `json:"title"`
	SourceID      string          `json:"sourceId"`
	ItemID        string          `json:"itemId"`
	EpisodeID     string          `json:"episodeId"`
	VideoCodec    string          `json:"videoCodec"`
	HwdecCurrent  string          `json:"hwdecCurrent"`
	VideoWidth    int             `json:"videoWidth"`
	VideoHeight   int             `json:"videoHeight"`
	FPS           float64         `json:"fps"`
	Tracks        []PlayerTrack   `json:"tracks"`
	Chapters      []PlayerChapter `json:"chapters"`
	SkipKind      string          `json:"skipKind"`      // "" | "op" | "ed"
	SkipLabel     string          `json:"skipLabel"`     // "跳过片头" | "跳过片尾"
	SkipTargetSec float64         `json:"skipTargetSec"` // 跳转目标秒数（片尾无下一章时为 0）
}
