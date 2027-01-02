package model

import (
	_ "embed"
	"encoding/json"
	"maps"
)

// SourceType 播放源类型。
const (
	SourceLocal    = "local"
	SourceWebDAV   = "webdav"
	SourceOpenList = "openlist"
	SourceSMB      = "smb"
	SourceNFS      = "nfs"
	SourceEmby     = "emby"
	SourceJellyfin = "jellyfin"
	SourcePlex     = "plex"
	SourceAniRSS   = "anirss"
)

// WindowFrameState 表示同一时刻读到的主窗口状态。Revision 用于忽略迟到的桥接消息。
type WindowFrameState struct {
	Revision       uint64 `json:"revision"`
	Maximized      bool   `json:"maximized"`
	Fullscreen     bool   `json:"fullscreen"`
	WebViewCorners bool   `json:"webViewCorners"`
}

// RemoteDirEntry 表示远程文件系统（WebDAV / SMB / NFS）目录浏览器中的单个子目录节点。
type RemoteDirEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// 剧集目录内的映射使用固定文件名，索引只记录来源，不持久化文件路径或 JSON 正文。
const EpisodeGroupFilename = "episodegroup.json"
const LocalEpisodeGroupID = "file:" + EpisodeGroupFilename

// MediaType 媒体类型。
const (
	MediaSeries = "series"
	MediaMovie  = "movie"
)

// MediaSource 统一的播放源配置实体（Emby / Jellyfin / Plex / 本地目录）。
// SourceLine 描述同一播放源下的单条可用线路（内网/公网/反代入口共享同一账号、进度与媒体库）。
type SourceLine struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	ProxyURL      string `json:"proxyUrl,omitempty"`      // 旧版线路代理字段，仅供旧配置读取
	SkipTLSVerify bool   `json:"skipTlsVerify,omitempty"` // 线路独立忽略 TLS 证书校验
}

// SupportsSourceLines 指定共享账号与媒体库的 HTTP 播放源类型。
func SupportsSourceLines(srcType string) bool {
	switch srcType {
	case SourceEmby, SourceJellyfin, SourcePlex, SourceWebDAV, SourceOpenList, SourceAniRSS:
		return true
	default:
		return false
	}
}

// SkipTLSVerifyForLine 在播放源或指定线路允许自签名证书时跳过 TLS 证书校验。
func (src MediaSource) SkipTLSVerifyForLine(line SourceLine) bool {
	return src.SkipTLSVerify || line.SkipTLSVerify
}

// SkipTLSVerifyForActiveLine 返回当前线路的证书校验策略。没有激活线路时使用播放源配置。
func (src MediaSource) SkipTLSVerifyForActiveLine() bool {
	for _, line := range src.Lines {
		if line.ID == src.ActiveLineID {
			return src.SkipTLSVerifyForLine(line)
		}
	}
	return src.SkipTLSVerify
}

// SourceLineProbeResult 描述单条播放源线路的连通性与延迟测速结果。
type SourceLineProbeResult struct {
	LineID    string `json:"lineId"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs"`
	Error     string `json:"error,omitempty"`
}

// RemoteSearchResult 包含成功返回的作品与失败的播放源数量。
type RemoteSearchResult struct {
	Items         []MediaItem `json:"items"`
	FailedSources int         `json:"failedSources"`
}

// PlaybackFailureNotice 保留中断的媒体标识及最后播放位置，供前端原地重试。
type PlaybackFailureNotice struct {
	SourceID     string  `json:"sourceId"`
	ItemID       string  `json:"itemId"`
	EpisodeID    string  `json:"episodeId"`
	PresetID     string  `json:"presetId"`
	PositionSec  float64 `json:"positionSec"`
	HasLocalCopy bool    `json:"hasLocalCopy"`
	Message      string  `json:"message"`
}

// SourceLineSwitchNotice 在后台自动故障回退切换线路时推送给前端刷新状态与轻提示。
type SourceLineSwitchNotice struct {
	SourceID   string `json:"sourceId"`
	SourceName string `json:"sourceName"`
	LineID     string `json:"lineId"`
	LineName   string `json:"lineName"`
	LatencyMs  int64  `json:"latencyMs"`
	Auto       bool   `json:"auto"`
}

type MediaSource struct {
	ID                   string            `json:"id"`
	Name                 string            `json:"name"`
	Type                 string            `json:"type"`
	URL                  string            `json:"url"`
	Lines                []SourceLine      `json:"lines,omitempty"`        // 多线路列表（空表示单线路）
	ActiveLineID         string            `json:"activeLineId,omitempty"` // 当前激活线路 ID
	AutoFailover         bool              `json:"autoFailover,omitempty"` // 开启后连接失败时自动测速切换至最快可用线路
	Username             string            `json:"username"`
	Password             string            `json:"password,omitempty"`
	APIKey               string            `json:"apiKey,omitempty"`
	Token                string            `json:"token,omitempty"`
	UserID               string            `json:"userId,omitempty"`
	AvatarTag            string            `json:"avatarTag,omitempty"`
	AvatarURL            string            `json:"avatarUrl,omitempty"`
	PlexAvatarURL        string            `json:"plexAvatarUrl,omitempty"` // Plex 网页授权取得的原始头像地址
	SkipTLSVerify        bool              `json:"skipTlsVerify"`
	ProxyURL             string            `json:"proxyUrl"`
	LocalPaths           []string          `json:"localPaths"`
	LocalPathTypes       map[string]string `json:"localPathTypes,omitempty"`       // 按目录指定媒体类型（空=自动，movie=电影，series=剧集）
	ScrapeEnabled        bool              `json:"scrapeEnabled"`                  // 是否对此播放源启用在线自动刮削（默认开启）
	ScrapeProviders      []string          `json:"scrapeProviders,omitempty"`      // 播放源独立刮削源与优先级（空=跟随全局；非空则仅按此顺序匹配与回退）
	ScrapeLanguage       string            `json:"scrapeLanguage,omitempty"`       // 播放源独立刮削语言（空=跟随全局设置）
	ScrapeThreads        int               `json:"scrapeThreads,omitempty"`        // 播放源独立刮削并发线程数（1~16，0=默认 4）
	ScrapeDelayMs        int               `json:"scrapeDelayMs,omitempty"`        // 播放源独立请求间隔流控毫秒数（0=不限速，0~30000）
	ScrapeSkipExisting   bool              `json:"scrapeSkipExisting"`             // 跳过已有元数据（增量扫描，默认开启）
	ScrapeWriteNFO       bool              `json:"scrapeWriteNfo,omitempty"`       // 刮削后写入本地 .nfo（仅本地目录有效）
	ScrapeDownloadImages bool              `json:"scrapeDownloadImages,omitempty"` // 预先下载海报、剧照与分集封面到本地目录（仅本地目录有效）
	ScrapeMaxBackdrops   int               `json:"scrapeMaxBackdrops,omitempty"`   // 最多刮削背景图数量（1~10，0=默认 3）
	Hidden               bool              `json:"hidden,omitempty"`               // 是否隐藏该播放源（未解锁隐私锁时全局不可见）
	Extra                map[string]string `json:"extra,omitempty"`                // 插件播放源扩展配置键值
	SortOrder            int               `json:"sortOrder"`
	Online               bool              `json:"online"`
	Scanning             bool              `json:"scanning"`
	ItemCount            int               `json:"itemCount"`
	ItemCountUnknown     bool              `json:"itemCountUnknown,omitempty"` // 远端作品数尚未成功读取
	CreatedAt            int64             `json:"createdAt"`
	UpdatedAt            int64             `json:"updatedAt"`
}

// PrivacyStatus 描述当前隐藏播放源与隐私锁的运行时状态。
type PrivacyStatus struct {
	LockEnabled        bool `json:"lockEnabled"`        // 是否已设置隐私锁 PIN 码
	Unlocked           bool `json:"unlocked"`           // 当前会话是否已解锁显示隐藏播放源
	HiddenSourceCount  int  `json:"hiddenSourceCount"`  // 当前被设为隐藏的播放源数量
	BiometricAvailable bool `json:"biometricAvailable"` // 当前设备是否支持系统生物识别解锁（macOS 触控 ID）
}

// Actor 演职员 / 声优信息。
type Actor struct {
	Name  string `json:"name"`
	Role  string `json:"role"`
	Thumb string `json:"thumb"`
	Type  string `json:"type"`
}

// WorkIdentity 是跨播放源匹配所需的最小作品信息。
type WorkIdentity struct {
	MediaType string `json:"mediaType"`
	Title     string `json:"title"`
	Year      int    `json:"year"`
	TMDBID    int    `json:"tmdbId,omitempty"`
	BangumiID int    `json:"bangumiId,omitempty"`
}

// MatchesWork 先比较双方都有的 ID，没有共同 ID 时使用完全相等的片名和年份。
func (w WorkIdentity) MatchesWork(mediaType, title string, year, tmdbID, bangumiID int) bool {
	if mediaType != w.MediaType {
		return false
	}
	tmdbShared := w.TMDBID > 0 && tmdbID > 0
	bangumiShared := w.BangumiID > 0 && bangumiID > 0
	if tmdbShared && w.TMDBID != tmdbID || bangumiShared && w.BangumiID != bangumiID {
		return false
	}
	return tmdbShared || bangumiShared || w.Title != "" && title == w.Title && w.Year > 0 && year == w.Year
}

// ShelfFilter 描述由播放源或扫描索引执行的二级媒体库筛选。
type ShelfFilter struct {
	TitleInitial string  `json:"titleInitial,omitempty"` // Jellyfin 标题首字母，# 表示 A 之前的标题。
	Genre        string  `json:"genre,omitempty"`
	Year         int     `json:"year,omitempty"`
	Played       string  `json:"played,omitempty"`
	MinRating    float64 `json:"minRating,omitempty"`
	Favorite     bool    `json:"favorite,omitempty"`
	Keyword      string  `json:"keyword,omitempty"`
	Collection   string  `json:"collection,omitempty"`
	Resumable    bool    `json:"resumable,omitempty"`
	Actor        string  `json:"actor,omitempty"`
}

// MediaShelfPage 是一个媒体库分页，NextStart 为零时表示没有下一页。
type MediaShelfPage struct {
	Items     []MediaItem `json:"items"`
	Total     int         `json:"total"`
	Start     int         `json:"start"`
	NextStart int         `json:"nextStart"`
}

// MediaItem 媒体库主条目（番剧或电影）。
type MediaItem struct {
	ID                 string   `json:"id"`
	SourceID           string   `json:"sourceId"`
	SourceType         string   `json:"sourceType"`
	LibraryID          string   `json:"libraryId,omitempty"`
	MediaType          string   `json:"mediaType"`
	Title              string   `json:"title"`
	SortName           string   `json:"sortName,omitempty"`
	OriginalTitle      string   `json:"originalTitle"`
	Plot               string   `json:"plot"`
	Tagline            string   `json:"tagline,omitempty"` // 作品宣传语
	Rating             float64  `json:"rating"`
	Year               int      `json:"year"`
	Premiered          string   `json:"premiered"`
	Runtime            int      `json:"runtime"`
	Genres             []string `json:"genres"`
	Collection         string   `json:"collection"`
	Actors             []Actor  `json:"actors"`
	DirPath            string   `json:"dirPath"`
	PosterPath         string   `json:"posterPath"`
	BackdropPath       string   `json:"backdropPath"`
	BackdropPaths      []string `json:"backdropPaths,omitempty"` // 本地刮削得到的多张背景图路径（供详情页轮播）
	LogoPath           string   `json:"logoPath"`
	PosterURL          string   `json:"posterUrl"`
	BackdropURL        string   `json:"backdropUrl"`
	BackdropURLs       []string `json:"backdropUrls,omitempty"`
	LogoURL            string   `json:"logoUrl"`
	ThumbURL           string   `json:"thumbUrl,omitempty"`
	BannerURL          string   `json:"bannerUrl,omitempty"`
	TotalEpisodes      int      `json:"totalEpisodes"`
	EpisodeCount       int      `json:"episodeCount"`
	Favorite           bool     `json:"favorite"`
	Played             bool     `json:"played"`
	UpdatedAt          int64    `json:"updatedAt"`
	DateAdded          int64    `json:"dateAdded,omitempty"`
	LastEpisodeAddedAt int64    `json:"lastEpisodeAddedAt,omitempty"`
	LastPlayedAt       int64    `json:"lastPlayedAt,omitempty"`
	CriticRating       float64  `json:"criticRating,omitempty"`
	OfficialRating     string   `json:"officialRating,omitempty"`
	Director           string   `json:"director,omitempty"`
	TMDBID             int      `json:"tmdbId,omitempty"`
	BangumiID          int      `json:"bangumiId,omitempty"`
	EpisodeGroupID     string   `json:"episodeGroupId,omitempty"` // TMDB 剧集组 ID、GitHub JSON 链接或目录内剧集组标记
	ScrapeStatus       string   `json:"scrapeStatus,omitempty"`   // nfo | scraped | manual | not_found
	MetadataLocked     bool     `json:"metadataLocked,omitempty"` // 手动修正后加锁，跳过自动刮削覆盖
	Fingerprint        string   `json:"fingerprint,omitempty"`    // 本地增量扫描指纹（path+size+mtime）
	LastScrapedAt      int64    `json:"lastScrapedAt,omitempty"`  // 上次在线刮削时间戳（用于 not_found 冷却）
}

// TMDBSearchResult 表示在线刮削搜索返回的候选作品（供详情页手动重新识别选择，兼容 TMDB 与刮削插件）。
type TMDBSearchResult struct {
	ProviderID    string  `json:"providerId,omitempty"` // 刮削源 ID："tmdb" 或刮削插件 ID
	ExternalID    string  `json:"externalId,omitempty"` // 通用外部条目 ID（TMDB 为数字字符串，插件自定义）
	TMDBID        int     `json:"tmdbId"`
	MediaType     string  `json:"mediaType"` // movie | series
	Title         string  `json:"title"`
	OriginalTitle string  `json:"originalTitle"`
	Year          int     `json:"year"`
	Premiered     string  `json:"premiered"`
	Overview      string  `json:"overview"`
	Rating        float64 `json:"rating"`
	PosterURL     string  `json:"posterUrl"`
}

// TMDBEpisodeGroup 表示 TMDB 剧集的可用剧集组（如 DVD 顺序、绝对集数、篇章分季等）。
type TMDBEpisodeGroup struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Type         int    `json:"type"`
	TypeLabel    string `json:"typeLabel"`
	EpisodeCount int    `json:"episodeCount"`
	GroupCount   int    `json:"groupCount"`
}

// RelatedMedia 描述详情页底部展示的「所属系列/合集」与「相关推荐」作品。
type RelatedMedia struct {
	CollectionName  string      `json:"collectionName"`
	CollectionItems []MediaItem `json:"collectionItems"`
	SimilarItems    []MediaItem `json:"similarItems"`
}

// SubtitleTrack 字幕轨信息（外挂字幕）。
type SubtitleTrack struct {
	Title        string `json:"title"`
	Language     string `json:"language"`
	Format       string `json:"format"`
	FilePath     string `json:"filePath"`
	URL          string `json:"url"`
	CompanionURL string `json:"companionUrl,omitempty"` // VobSub 索引引用的 .sub 位图数据。
	SourceIndex  *int   `json:"sourceIndex,omitempty"`
}

// MediaTrack 保存详情页展示的媒体轨道信息，与播放时使用的外挂字幕地址独立。
type MediaTrack struct {
	Type        string  `json:"type"` // video | audio | subtitle
	Title       string  `json:"title,omitempty"`
	Language    string  `json:"language,omitempty"`
	Codec       string  `json:"codec,omitempty"`
	Profile     string  `json:"profile,omitempty"`
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
	FrameRate   float64 `json:"frameRate,omitempty"`
	Bitrate     int64   `json:"bitrate,omitempty"`
	BitDepth    int     `json:"bitDepth,omitempty"`
	Channels    int     `json:"channels,omitempty"`
	Layout      string  `json:"layout,omitempty"`
	SampleRate  int     `json:"sampleRate,omitempty"`
	IsDefault   *bool   `json:"isDefault,omitempty"`
	IsForced    *bool   `json:"isForced,omitempty"`
	External    bool    `json:"external,omitempty"`
	SourceIndex *int    `json:"sourceIndex,omitempty"`
}

// PlaybackTrackChoice 对应详情页中一条轨道，Ordinal 是同类型、同内外封轨道中的顺序。
type PlaybackTrackChoice struct {
	Track   MediaTrack `json:"track"`
	Ordinal int        `json:"ordinal"`
}

// PlaybackTrackSelection 保存指定分集版本的手动起播选轨。
type PlaybackTrackSelection struct {
	EpisodeID    string               `json:"episodeId"`
	Audio        *PlaybackTrackChoice `json:"audio,omitempty"`
	Subtitle     *PlaybackTrackChoice `json:"subtitle,omitempty"`
	SubtitlesOff bool                 `json:"subtitlesOff,omitempty"`
}

// PlaybackTrackVersion 标识一份具体视频，并用片源已有的文件信息识别替换。
type PlaybackTrackVersion struct {
	SourceID   string `json:"sourceId"`
	ItemID     string `json:"itemId"`
	EpisodeID  string `json:"episodeId"`
	FileSize   int64  `json:"fileSize"`
	LastModify int64  `json:"lastModify"`
}

// PlaybackTrackPreview 是详情页按当前播放设置计算出的轨道顺序。
type PlaybackTrackPreview struct {
	AudioOrder      []int `json:"audioOrder"`
	SubtitleOrder   []int `json:"subtitleOrder"`
	SubtitleEnabled bool  `json:"subtitleEnabled"`
}

// EpisodeMarker 描述单集片头/片尾跳过时间段（来自 Plex Marker 或 Emby/Jellyfin Intro Skipper）。
type EpisodeMarker struct {
	Origin   string  `json:"-"`        // 仅用于本机跳过日志，不向前端传递服务器信息。
	ToEnd    bool    `json:"-"`        // Emby 仅标记片尾起点时，以实际播放时长为终点。
	Type     string  `json:"type"`     // intro | credits
	StartSec float64 `json:"startSec"` // 起始秒数
	EndSec   float64 `json:"endSec"`   // 结束秒数
}

// EpisodeItem 单集（或电影正片）详情。
type EpisodeItem struct {
	MediaPending bool `json:"mediaPending,omitempty"` // 仅对实际选择的文件按需读取音轨及字幕。
	OutlineOnly  bool `json:"outlineOnly,omitempty"`  // 仅含跨季选集信息，进入本季再加载卡片。
	// 分卷保留各自的播放 ID，以首卷 ID 区分同集各版本的独立队列。
	PartGroupID       string            `json:"partGroupId,omitempty"`
	PartIndex         int               `json:"partIndex,omitempty"`
	PartCount         int               `json:"partCount,omitempty"`
	EmbyMediaSourceID string            `json:"-"` // 进度与转码使用的实际媒体源，可能不同于分卷条目 ID。
	ID                string            `json:"id"`
	ItemID            string            `json:"itemId"`
	Season            int               `json:"season"`
	SeasonTitle       string            `json:"seasonTitle"`
	Episode           float64           `json:"episode"`
	EpisodeEnd        float64           `json:"episodeEnd,omitempty"` // 多集单文件的结束集号（> Episode 时生效，如 S01E01-E02）
	EpisodeTitle      string            `json:"episodeTitle"`
	Overview          string            `json:"overview"`
	Aired             string            `json:"aired"`
	Runtime           string            `json:"runtime"`
	FilePath          string            `json:"filePath"`
	FileName          string            `json:"fileName"`
	ExtName           string            `json:"extName"`
	FileSize          int64             `json:"fileSize"`
	ThumbPath         string            `json:"thumbPath"`
	ThumbURL          string            `json:"thumbUrl"`
	StreamURL         string            `json:"streamUrl"`
	StreamHeaders     map[string]string `json:"streamHeaders,omitempty"` // 播放或下载远端流时需附带的自定义请求头（如插件源鉴权）
	VersionLabel      string            `json:"versionLabel"`
	VideoResolution   string            `json:"videoResolution,omitempty"` // 8K / 4K / 2K / 1080P / 720P / SD
	VideoWidth        int               `json:"videoWidth,omitempty"`      // 视频宽度（像素）
	VideoHeight       int               `json:"videoHeight,omitempty"`     // 视频高度（像素）
	VideoCodec        string            `json:"videoCodec,omitempty"`      // HEVC / H.264 / AV1 / VP9 等
	VideoRange        string            `json:"videoRange,omitempty"`      // DV / HDR10+ / HDR Vivid / HDR10 / HLG / HDR / SDR
	Bitrate           int64             `json:"bitrate,omitempty"`         // 码率（bps，优先容器总码率）
	CanDownload       *bool             `json:"canDownload,omitempty"`     // 服务端条目级下载权限（nil 表示跟随播放源权限）
	DanmakuPath       string            `json:"danmakuPath"`
	Subtitles         []SubtitleTrack   `json:"subtitles"`
	MediaTracks       []MediaTrack      `json:"mediaTracks,omitempty"`
	Markers           []EpisodeMarker   `json:"markers,omitempty"`
	Played            bool              `json:"played"`
	PositionSec       float64           `json:"positionSec"`
	DurationSec       float64           `json:"durationSec"`
	PlaybackUpdatedAt int64             `json:"-"` // 仅供本机判断待传进度是否早于服务器记录。
	LastModify        int64             `json:"lastModify"`
}

// PlexServerResource 是网页登录后账号可访问的一台媒体服务器。
type PlexServerResource struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Owned       bool     `json:"owned"`
	AccessToken string   `json:"accessToken"`
	URLs        []string `json:"urls"`
	AvatarURL   string   `json:"avatarUrl,omitempty"`
}

// PlexPINResult 只返回媒体服务器专用凭据，账号 Token 留在后端。
type PlexPINResult struct {
	Servers []PlexServerResource `json:"servers"`
}

// PlexPINInfo 表示 Plex 官方网页 PIN 授权会话。
type PlexPINInfo struct {
	ID      int64  `json:"id"`
	Code    string `json:"code"`
	AuthURL string `json:"authUrl"`
	Token   string `json:"token,omitempty"`
}

// DanmakuSearchEpisode 表示弹幕 API 搜索返回的单个可匹配分集。
type DanmakuSearchEpisode struct {
	SourceName   string `json:"sourceName"`
	SourceURL    string `json:"sourceUrl"`
	APIKey       string `json:"apiKey,omitempty"`
	AnimeTitle   string `json:"animeTitle"`
	EpisodeID    int64  `json:"episodeId"`
	EpisodeTitle string `json:"episodeTitle"`
}

// ContinueWatchingItem 首页继续观看与观看历史列表项。
type ContinueWatchingItem struct {
	HistoryID    string    `json:"historyId"`
	Item         MediaItem `json:"item"`
	EpisodeID    string    `json:"episodeId"`
	Season       int       `json:"season"`
	Episode      float64   `json:"episode"`
	EpisodeTitle string    `json:"episodeTitle"`
	PositionSec  float64   `json:"positionSec"`
	DurationSec  float64   `json:"durationSec"`
	ProgressPct  int       `json:"progressPct"`
	Completed    bool      `json:"completed"`
	UpdatedAt    int64     `json:"updatedAt"`
}

// BrowseUpdate 是观看记录、收藏页或远端搜索的一批已就绪结果。
type BrowseUpdate struct {
	HomeShelves *HomeShelfSourceResult `json:"homeShelves,omitempty"`
	Revision    int                    `json:"revision"`
	History     []ContinueWatchingItem `json:"history,omitempty"`
	Favorites   *MediaShelfPage        `json:"favorites,omitempty"`
	Search      *RemoteSearchResult    `json:"search,omitempty"`
}

// HomeContinueUpdate 是一次首页刷新中已经就绪的继续观看列表。
type HomeContinueUpdate struct {
	Revision int                    `json:"revision"`
	Items    []ContinueWatchingItem `json:"items"`
}

// PlayDetail 剧场详情页完整聚合数据结构（与 ani-rss 详情页布局对齐）。
type PlayDetail struct {
	// 同一份详情的副本共享只读的分卷索引，按需解析能力仅供后端使用。
	PartIndex        EpisodePartIndex `json:"-"`
	Item             MediaItem        `json:"item"`
	Episodes         []EpisodeItem    `json:"episodes"`
	EpisodeNextStart int              `json:"episodeNextStart,omitempty"`
	LastEpisodeID    string           `json:"lastEpisodeId"`
	LastPosition     float64          `json:"lastPosition"`
}

// EpisodePartIndex 按选中的首卷或已知子卷 ID 解析当前版本，避免为整季发起补充请求。
type EpisodePartIndex interface {
	Resolve(episodeID string) (rootID string, parts []EpisodeItem)
}

// SourcePermissions 表示当前账号在播放源上的管理与下载权限。
type SourcePermissions struct {
	IsAdmin     bool `json:"isAdmin"`
	CanDownload bool `json:"canDownload"`
}

// EpisodePage 是分页播放源返回的一批分集与后续目录偏移。
type EpisodePage struct {
	Episodes  []EpisodeItem `json:"episodes"`
	NextStart int           `json:"nextStart"`
}

// EmbyEpisodeGroupInfo 描述 Emby 剧集的神医助手（StrmAssistant）剧集组检测结果与可选列表。
type EmbyEpisodeGroupInfo struct {
	Supported      bool               `json:"supported"`      // 服务端是否检测到神医助手等剧集组外部 ID 字段
	ProviderKey    string             `json:"providerKey"`    // Emby 服务端注册的外部 ID Key（由 ExternalIdInfos 自动识别）
	CurrentGroupID string             `json:"currentGroupId"` // 当前剧集已设置的剧集组 ID
	TMDBID         int                `json:"tmdbId"`         // 当前剧集在 Emby 中绑定的 TMDB ID
	Groups         []TMDBEpisodeGroup `json:"groups"`         // 可选 TMDB 剧集组列表（配置了本地 TMDB Key 时自动拉取）
}

// FolderEntry 表示二级媒体库「文件夹」视图中的单个目录或媒体作品条目。
type FolderEntry struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`      // folder | item
	ItemCount int        `json:"itemCount"` // 子文件夹内包含的子项数（若已知）
	PosterURL string     `json:"posterUrl"` // 文件夹封面或作品海报
	Item      *MediaItem `json:"item,omitempty"`
}

// FolderBrowseResult 表示二级媒体库「文件夹」视图单层目录的浏览结果。
type FolderBrowseResult struct {
	FolderID  string        `json:"folderId"`
	Title     string        `json:"title"`
	Entries   []FolderEntry `json:"entries"`
	NextStart int           `json:"nextStart,omitempty"`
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

// WatchHistoryDeletion 记录一次播放历史清除。HistoryID 指向单条历史，空 ItemID 指向整个源的历史。
// 指定 ItemID 时同时清除已看状态，EpisodeID 为空时覆盖整部作品。
type WatchHistoryDeletion struct {
	SourceID  string `json:"sourceId"`
	ItemID    string `json:"itemId,omitempty"`
	EpisodeID string `json:"episodeId,omitempty"`
	HistoryID string `json:"historyId,omitempty"`
	DeletedAt int64  `json:"deletedAt"`
}

// FavoriteDeletion 按来源和作品记录取消收藏的时间，供其他设备忽略旧收藏。
type FavoriteDeletion struct {
	SourceID  string `json:"sourceId"`
	ItemID    string `json:"itemId"`
	DeletedAt int64  `json:"deletedAt"`
}

// SourceDeletion 记录一次非本地播放源的删除，用于跨设备同步删除并拦截旧快照恢复。
type SourceDeletion struct {
	SourceID  string `json:"sourceId"`
	DeletedAt int64  `json:"deletedAt"`
}

// PlaybackBookmark 是从媒体服务器读取的单集续播位置、已看状态和更新时间。
type PlaybackBookmark struct {
	PositionSec float64 `json:"positionSec"`
	Played      bool    `json:"played"`
	UpdatedAt   int64   `json:"updatedAt"`
}

// DanmakuAPISource 单个在线弹幕 API 源配置（兼容弹弹Play v2 / 自建 danmaku-api）。
type DanmakuAPISource struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	APIKey  string `json:"apiKey,omitempty"`
	Enabled bool   `json:"enabled"`
}

// AppSettings 全局应用与播放器设置。
// AppSettings 保存应用配置，cloud:"local" 表示云同步包省略该字段，拉取时保留本机值。
type AppSettings struct {
	Theme                  string             `json:"theme"`                              // system | dark | light
	AccentColor            string             `json:"accentColor"`                        // indigo | sakura | sky | amber | teal | violet
	EnableMonetBg          bool               `json:"enableMonetBg"`                      // 动态莫奈氛围高斯模糊底图
	DefaultHomeSourceID    string             `json:"defaultHomeSourceId"`                // 默认首页播放源 ID（空字符串表示全部播放源聚合首页）
	DefaultStartTab        string             `json:"defaultStartTab"`                    // home | library | history | favorites
	HomeShowHero           bool               `json:"homeShowHero"`                       // 首页显示 Hero 大图轮播
	HomeShowContinue       bool               `json:"homeShowContinue"`                   // 首页显示「继续观看」
	HomeShowSchedule       bool               `json:"homeShowSchedule"`                   // 首页显示「追番时间表」
	HomeShowMyMedia        bool               `json:"homeShowMyMedia"`                    // 首页显示「我的媒体」
	MyMediaCoverStyle      string             `json:"myMediaCoverStyle"`                  // 我的媒体卡片封面样式（wall | slant | fan | strips | coverflow | filmstrip | bento | polaroid | vinyl | mosaic | spotlight | ticket | minimal）
	HomeSectionOrder       []string           `json:"homeSectionOrder"`                   // 首页模块排序（continue | schedule | mymedia | shelves）
	HomeShelfOrder         []string           `json:"homeShelfOrder"`                     // 首页媒体库自定义排序（key 为 sourceId:shelfId）
	HomeHiddenShelves      []string           `json:"homeHiddenShelves"`                  // 首页海报行隐藏的媒体库 key 列表（sourceId:shelfId）
	HomeHiddenMediaShelves []string           `json:"homeHiddenMediaShelves"`             // 「我的媒体」隐藏的媒体库 key 列表（sourceId:shelfId）
	HistoryHiddenShelves   []string           `json:"historyHiddenShelves"`               // 观看记录隐藏的媒体库 key 列表（sourceId:shelfId）
	ContinueHiddenShelves  []string           `json:"continueHiddenShelves"`              // 继续观看隐藏的媒体库 key 列表（sourceId:shelfId）
	SearchHiddenShelves    []string           `json:"searchHiddenShelves"`                // 搜索结果隐藏的媒体库 key 列表（sourceId:shelfId）
	RelatedHiddenShelves   []string           `json:"relatedHiddenShelves"`               // 详情推荐隐藏的媒体库 key 列表（sourceId:shelfId）
	HeroExcludedShelves    []string           `json:"heroExcludedShelves"`                // 首页轮播排除的媒体库 key 列表（sourceId:shelfId）
	HeroAutoPlay           bool               `json:"heroAutoPlay"`                       // Hero 自动轮播
	HeroAutoPlaySec        int                `json:"heroAutoPlaySec"`                    // Hero 轮播间隔秒数
	PosterDensity          string             `json:"posterDensity"`                      // compact | normal | large
	DefaultSortBy          string             `json:"defaultSortBy"`                      // updated | rating | year | title
	ShowPosterBadges       bool               `json:"showPosterBadges"`                   // 封面显示未看集数圆点 / 已看对勾
	ShowRatingBadge        bool               `json:"showRatingBadge"`                    // 封面显示社区评分角标
	ShowOriginalTitle      bool               `json:"showOriginalTitle"`                  // 卡片与详情页显示日语原名 / 副标题
	RememberWindowBounds   bool               `json:"rememberWindowBounds" cloud:"local"` // 记住上次窗口大小与位置
	EnableTray             bool               `json:"enableTray" cloud:"local"`           // 启用系统托盘图标
	CloseToTray            bool               `json:"closeToTray" cloud:"local"`          // 关闭主窗口时最小化到系统托盘
	EnableSystemNotify     bool               `json:"enableSystemNotify" cloud:"local"`   // 后台任务完成或异常时发送桌面系统通知
	WindowWidth            int                `json:"windowWidth" cloud:"local"`          // 上次窗口宽度
	WindowHeight           int                `json:"windowHeight" cloud:"local"`         // 上次窗口高度
	WindowX                int                `json:"windowX" cloud:"local"`              // 上次窗口 X 坐标（-1 表示默认居中）
	WindowY                int                `json:"windowY" cloud:"local"`              // 上次窗口 Y 坐标（-1 表示默认居中）
	Anime4KMode            string             `json:"anime4kMode" cloud:"local"`          // off | fast | hq
	Deband                 bool               `json:"deband" cloud:"local"`               // 去色带（修复暗部断层）
	HDRMode                string             `json:"hdrMode,omitempty" cloud:"local"`    // auto | tone-map | off
	HDRTargetPeak          int                `json:"hdrTargetPeak" cloud:"local"`        // 显示器峰值亮度（nit，0 表示自动协商，支持 100..4000）
	HighQualityScale       bool               `json:"highQualityScale" cloud:"local"`     // 高质量缩放（ewa_lanczossharp）
	HwdecMode              string             `json:"hwdecMode" cloud:"local"`            // auto-safe | auto-copy | no
	Interpolation          bool               `json:"interpolation" cloud:"local"`        // 补帧平滑 / 防抖动（display-resample + oversample）
	ICCProfileAuto         bool               `json:"iccProfileAuto" cloud:"local"`       // ICC 广色域自动色彩管理
	AspectMode             string             `json:"aspectMode" cloud:"local"`           // auto | fill | stretch
	VideoBrightness        int                `json:"videoBrightness" cloud:"local"`      // 画面亮度微调（-50..50）
	VideoContrast          int                `json:"videoContrast" cloud:"local"`        // 画面对比度微调（-50..50）
	VideoSaturation        int                `json:"videoSaturation" cloud:"local"`      // 画面饱和度微调（-50..50）
	VideoGamma             int                `json:"videoGamma" cloud:"local"`           // 画面伽马微调（-50..50）
	PlaybackEngine         string             `json:"playbackEngine" cloud:"local"`       // libmpv | avplayer
	LibmpvPath             string             `json:"libmpvPath" cloud:"local"`           // 自定义或自动下载的 libmpv 路径
	AVDolbyVisionMode      string             `json:"avDolbyVisionMode" cloud:"local"`    // AVPlayer 杜比视界策略：auto | hdr10
	AVMetalFXUpscale       bool               `json:"avMetalFXUpscale" cloud:"local"`     // AVPlayer Apple MetalFX 硬件超分
	AVAllowAirPlay         bool               `json:"avAllowAirPlay" cloud:"local"`       // AVPlayer 允许 AirPlay 隔空播放
	AVMultiAudioMode       string             `json:"avMultiAudioMode" cloud:"local"`     // AVPlayer MKV 多音轨策略：auto（无缝秒切）| single（单轨省流）
	AVSurroundMode         string             `json:"avSurroundMode" cloud:"local"`       // AVPlayer 多声道输出：spatial | lossless | stereo
	AVFlacMode             string             `json:"avFlacMode" cloud:"local"`           // AVPlayer FLAC 音轨策略：alac（无损直通）| aac（轻量转码）
	AVForwardBufferSec     int                `json:"avForwardBufferSec" cloud:"local"`   // AVPlayer 前置缓冲秒数：0（系统自动）| 15 | 30 | 60 | 120
	AVLiveCacheLimitMB     int                `json:"avLiveCacheLimitMb" cloud:"local"`   // AVPlayer MKV 长播分片磁盘滑窗上限（MB，512/1536/3072）
	AudioNormalize         bool               `json:"audioNormalize" cloud:"local"`       // 多声道混音标准化
	AudioPassthrough       bool               `json:"audioPassthrough" cloud:"local"`     // 源码直通（TrueHD/DTS/AC3）
	AudioPitchCorrection   bool               `json:"audioPitchCorrection" cloud:"local"` // 倍速播放保持原声调不变声
	MaxVolume              int                `json:"maxVolume" cloud:"local"`            // 最大音量上限（默认 150）
	RememberVolume         bool               `json:"rememberVolume" cloud:"local"`       // 记忆上次退出时的音量与静音状态
	LastVolume             int                `json:"lastVolume" cloud:"local"`           // 上次记忆音量（0..MaxVolume）
	LastMuted              bool               `json:"lastMuted" cloud:"local"`            // 上次记忆静音状态
	DefaultSpeed           float64            `json:"defaultSpeed"`                       // 默认播放倍速（0.25..8.0）
	SeekStepSec            int                `json:"seekStepSec"`                        // 方向键快进/快退步长（秒）
	HoldSpeed              float64            `json:"holdSpeed"`                          // 长按右方向键临时倍速（1.5..8.0）
	ShowPlaybackSpeed      bool               `json:"showPlaybackSpeed"`                  // 播放中常驻显示视频流实时加载速度（默认关闭；载入与缓冲阶段始终显示）
	ShowPlayerChapters     bool               `json:"showPlayerChapters"`                 // 播放页面显示进度条章节标记与底部章节列表按钮（默认开启）
	ShowSeekPreview        bool               `json:"showSeekPreview"`                    // 悬停或拖拽进度条时显示画面缩略图预览（默认开启）
	DemuxerCacheMB         int                `json:"demuxerCacheMb" cloud:"local"`       // 高码率缓冲（MB）
	CacheMode              string             `json:"cacheMode" cloud:"local"`            // memory | disk（磁盘缓存适合 4K Remux）
	CacheReadAheadSec      int                `json:"cacheReadAheadSec" cloud:"local"`    // 前向预读秒数（60/120/300/600）
	PrefetchNextEpisode    bool               `json:"prefetchNextEpisode" cloud:"local"`  // 播放中后台静默预热下一集
	MultiThreadStream      bool               `json:"multiThreadStream" cloud:"local"`    // 本地 HTTP Range 多线程分片预读代理
	MultiThreadConns       int                `json:"multiThreadConns" cloud:"local"`     // 多线程分片预读并发数（2..8）
	EmbyMaxBitrateMbps     int                `json:"embyMaxBitrateMbps" cloud:"local"`   // Emby 播放码率上限，0 表示优先原画
	PreferAudioLang        string             `json:"preferAudioLang"`                    // 首选音轨语言（默认 jpn,ja）
	PreferSubtitleLang     string             `json:"preferSubtitleLang"`                 // 首选字幕语言（默认 chs,sc...）
	SubScale               float64            `json:"subScale" cloud:"local"`             // 字幕缩放倍率（0.5..2.0）
	SubPos                 int                `json:"subPos" cloud:"local"`               // 字幕垂直位置（0..100，默认 100 底部）
	SubASSOverride         string             `json:"subAssOverride" cloud:"local"`       // no | yes | force
	SubUseMargins          bool               `json:"subUseMargins" cloud:"local"`        // 字幕优先显示在黑边区域
	SubAvoidControls       bool               `json:"subAvoidControls"`                   // 底部控制栏显示时自动上移字幕避让遮挡（默认关闭）
	AISubProvider          string             `json:"aiSubProvider"`                      // AI 字幕引擎：openai | apple_translate（macOS 离线翻译）| apple（macOS 端侧 FoundationModels）
	AISubBaseURL           string             `json:"aiSubBaseUrl"`                       // OpenAI 兼容 API 地址（支持 DeepSeek / 通义千问 / 本机 Ollama / MLX）
	AISubAPIKey            string             `json:"aiSubApiKey"`                        // OpenAI 兼容 API Key（本机 Ollama 可留空）
	AISubModel             string             `json:"aiSubModel"`                         // 翻译模型名称（如 deepseek-chat / qwen2.5:7b）
	AISubTargetLang        string             `json:"aiSubTargetLang"`                    // AI 翻译目标语言（默认 简体中文）
	AISubBilingual         bool               `json:"aiSubBilingual"`                     // AI 翻译输出双语对照（译文在上、原文在下，默认开启）
	AutoPlayNext           bool               `json:"autoPlayNext"`                       // 播完自动连播下一集
	SkipIntroEnabled       bool               `json:"skipIntroEnabled"`                   // 自动/提示跳过 OP/ED
	AutoSkipIntro          bool               `json:"autoSkipIntro"`                      // 检测到片头时自动跳过
	AutoSkipCredits        bool               `json:"autoSkipCredits"`                    // 检测到片尾时自动跳过
	DanmakuEnabled         bool               `json:"danmakuEnabled"`                     // 是否启用弹幕叠加
	DanmakuRenderer        string             `json:"danmakuRenderer" cloud:"local"`      // 本机弹幕渲染器：auto、webgl2 或 canvas2d
	DanmakuHeatmap         bool               `json:"danmakuHeatmap"`                     // 是否在播放器进度条上方显示弹幕热力图（默认关闭）
	DanmakuDisabledShelves []string           `json:"danmakuDisabledShelves"`             // 禁用自动弹幕的媒体库列表（格式：sourceId:shelfId）
	DanmakuAPIEnabled      bool               `json:"danmakuApiEnabled"`                  // 是否启用在线弹幕 API
	DanmakuAPITimeoutSec   int                `json:"danmakuApiTimeoutSec"`               // 在线弹幕 API 请求超时秒数（3..60，默认 15）
	DanmakuAPISources      []DanmakuAPISource `json:"danmakuApiSources"`                  // 多个在线弹幕 API 源（按顺序优先匹配）
	DanmakuOpacity         int                `json:"danmakuOpacity"`                     // 弹幕不透明度（20-100）
	DanmakuFontSize        int                `json:"danmakuFontSize"`                    // 弹幕字号（18-60）
	DanmakuAreaPct         int                `json:"danmakuAreaPct"`                     // 弹幕显示区域百分比（25/50/75/100）
	DanmakuSpeed           float64            `json:"danmakuSpeed"`                       // 弹幕滚动速度倍率（0.5..2.0）
	DanmakuBlockTop        bool               `json:"danmakuBlockTop"`                    // 屏蔽顶部弹幕
	DanmakuBlockBottom     bool               `json:"danmakuBlockBottom"`                 // 屏蔽底部弹幕
	DanmakuBlockScroll     bool               `json:"danmakuBlockScroll"`                 // 屏蔽滚动弹幕
	DanmakuBlockKeywords   string             `json:"danmakuBlockKeywords"`               // 弹幕屏蔽词（每行一个，支持 /regex/）
	BangumiToken           string             `json:"bangumiToken"`                       // Bangumi 个人 Access Token
	BangumiAutoSync        bool               `json:"bangumiAutoSync"`                    // 播完自动同步 Bangumi 进度点格子
	Keybindings            map[string]string  `json:"keybindings" cloud:"local"`          // 播放器快捷键按设备保存，旧云端快照也不覆盖
	ScreenshotDir          string             `json:"screenshotDir" cloud:"local"`        // 截图保存目录（留空默认桌面）
	ScreenshotFormat       string             `json:"screenshotFormat"`                   // png | webp | jpg
	ScreenshotIncludeSub   bool               `json:"screenshotIncludeSub"`               // 截图是否包含字幕与弹幕
	ProxyEnabled           bool               `json:"proxyEnabled"`                       // 启用程序全局代理
	ProxyURL               string             `json:"proxyUrl"`                           // 全局代理地址（支持 http:// / https:// / socks5://）
	ProxyNoProxy           string             `json:"proxyNoProxy"`                       // 不走代理的 IP、网段或域名列表（逗号/换行分隔）
	ProxyAllowLAN          bool               `json:"proxyAllowLan"`                      // 允许局域网走全局代理，旧配置缺省时保持局域网直连
	ProxyBypassPlayer      bool               `json:"proxyBypassPlayer" cloud:"local"`    // 播放器回源直连，缺省时跟随全局代理
	EnableLocalScrape      bool               `json:"enableLocalScrape"`                  // 本地目录扫描时自动在线刮削无 NFO 的影片
	ScraperPriority        []string           `json:"scraperPriority"`                    // 刮削源优先级列表（"tmdb" 或刮削插件 ID，按顺序优先匹配与回退）
	TMDBAPIKey             string             `json:"tmdbApiKey"`                         // TMDB API Key（支持 v3 Key 或 v4 Read Access Token）
	TMDBLanguage           string             `json:"tmdbLanguage"`                       // TMDB 刮削首选语言（默认 zh-CN）
	ScrapeThreads          int                `json:"scrapeThreads"`                      // 本地刮削并发线程数（1..16，默认 4）
	ScrapeSkipExisting     bool               `json:"scrapeSkipExisting"`                 // 跳过已有 NFO 或已刮削的条目（增量扫描）
	ScrapeWriteNFO         bool               `json:"scrapeWriteNfo"`                     // 刮削成功后同时写入本地 .nfo 元数据
	ScrapeDownloadImages   bool               `json:"scrapeDownloadImages"`               // 写入本地元数据时预先下载海报、剧照与分集封面到作品目录
	ScrapeMaxBackdrops     int                `json:"scrapeMaxBackdrops"`                 // 每部作品最多刮削的背景图数量（1..10，默认 3）
	ImageCacheMaxMB        int                `json:"imageCacheMaxMb" cloud:"local"`      // 图片与缩略图缓存上限（MB，0 表示不限制，默认 2048）
	DownloadDir            string             `json:"downloadDir" cloud:"local"`          // 媒体下载根目录（留空使用系统下载目录下的 AniKino）
	DownloadMovieTemplate  string             `json:"downloadMovieTemplate"`              // 电影保存相对路径模板（支持 ${title} / ${year} / ${filename} 等占位符）
	DownloadSeriesTemplate string             `json:"downloadSeriesTemplate"`             // 剧集保存相对路径模板（支持 ${title} / ${season00} / ${episode00} 等占位符）
	DownloadMaxConcurrent  int                `json:"downloadMaxConcurrent"`              // 最大同时下载任务数（1..5，默认 2）
	DownloadSpeedLimitMB   int                `json:"downloadSpeedLimitMb"`               // 下载限速上限（MB/s，0 表示不限速）
	DownloadWithSubtitles  bool               `json:"downloadWithSubtitles"`              // 下载视频时同步下载匹配的外挂字幕（默认开启）
	DownloadPauseOnPlay    bool               `json:"downloadPauseOnPlay"`                // 播放视频时自动暂停下载，退出播放后恢复（默认开启）
	DownloadNotifyMode     string             `json:"downloadNotifyMode"`                 // 下载完成通知模式：batch（整部作品完成）| each（每项通知）| off（关闭）
	DownloadAutoResume     bool               `json:"downloadAutoResume"`                 // 启动应用时自动继续上次未完成任务（默认开启）
	DownloadPreventSleep   bool               `json:"downloadPreventSleep"`               // 下载进行中阻止系统自动休眠（默认开启）
	DownloadConflictPolicy string             `json:"downloadConflictPolicy"`             // 同名文件冲突策略：auto（大小一致跳过否则覆盖）| skip（跳过）| overwrite（覆盖）
	DownloadMaxRetries     int                `json:"downloadMaxRetries"`                 // 网络波动自动重试次数（0..5，默认 3）
	DownloadCleanEmptyDirs bool               `json:"downloadCleanEmptyDirs"`             // 删除本地文件时自动向上清理空文件夹（默认开启）
}

// DefaultSettings 返回默认应用设置。
func DefaultSettings() AppSettings {
	return AppSettings{
		Theme:                  "system",
		AccentColor:            "indigo",
		EnableMonetBg:          true,
		DefaultHomeSourceID:    "",
		DefaultStartTab:        "home",
		HomeShowHero:           true,
		HomeShowContinue:       true,
		HomeShowSchedule:       true,
		HomeShowMyMedia:        true,
		MyMediaCoverStyle:      "wall",
		HomeSectionOrder:       []string{"continue", "schedule", "mymedia", "shelves"},
		HomeShelfOrder:         []string{},
		HomeHiddenShelves:      []string{},
		HistoryHiddenShelves:   []string{},
		ContinueHiddenShelves:  []string{},
		SearchHiddenShelves:    []string{},
		RelatedHiddenShelves:   []string{},
		HeroExcludedShelves:    []string{},
		HeroAutoPlay:           true,
		HeroAutoPlaySec:        8,
		PosterDensity:          "normal",
		DefaultSortBy:          "updated",
		ShowPosterBadges:       true,
		ShowRatingBadge:        true,
		ShowOriginalTitle:      false,
		RememberWindowBounds:   true,
		EnableTray:             false,
		CloseToTray:            true,
		EnableSystemNotify:     true,
		WindowWidth:            1280,
		WindowHeight:           820,
		WindowX:                -1,
		WindowY:                -1,
		PlaybackEngine:         DefaultPlaybackEngine(),
		AVDolbyVisionMode:      "auto",
		AVAllowAirPlay:         true,
		AVMultiAudioMode:       "auto",
		AVSurroundMode:         "spatial",
		AVFlacMode:             "alac",
		AVForwardBufferSec:     0,
		AVLiveCacheLimitMB:     1536,
		Anime4KMode:            "off",
		Deband:                 false,
		HDRMode:                HDRModeAuto,
		HighQualityScale:       false,
		HwdecMode:              "auto-safe",
		Interpolation:          false,
		ICCProfileAuto:         true,
		AspectMode:             "auto",
		VideoBrightness:        0,
		VideoContrast:          0,
		VideoSaturation:        0,
		VideoGamma:             0,
		AudioNormalize:         true,
		AudioPassthrough:       false,
		AudioPitchCorrection:   true,
		MaxVolume:              150,
		RememberVolume:         true,
		LastVolume:             100,
		LastMuted:              false,
		DefaultSpeed:           1.0,
		SeekStepSec:            5,
		HoldSpeed:              2.0,
		ShowPlaybackSpeed:      false,
		ShowPlayerChapters:     true,
		ShowSeekPreview:        true,
		DemuxerCacheMB:         256,
		CacheMode:              "memory",
		CacheReadAheadSec:      120,
		PrefetchNextEpisode:    false, // 用户可在设置中手动启用下一集预热
		MultiThreadStream:      false,
		MultiThreadConns:       4,
		PreferAudioLang:        "jpn,ja,jp",
		PreferSubtitleLang:     "chs,sc,zh-hans,zho,chi,zh",
		SubScale:               1.0,
		SubPos:                 100,
		SubASSOverride:         "no",
		SubUseMargins:          false,
		SubAvoidControls:       false,
		AISubProvider:          "openai",
		AISubBaseURL:           "https://api.deepseek.com/v1",
		AISubAPIKey:            "",
		AISubModel:             "deepseek-chat",
		AISubTargetLang:        "简体中文",
		AISubBilingual:         true,
		AutoPlayNext:           true,
		SkipIntroEnabled:       true,
		AutoSkipIntro:          false,
		AutoSkipCredits:        false,
		DanmakuEnabled:         true,
		DanmakuRenderer:        "auto",
		DanmakuHeatmap:         false,
		DanmakuDisabledShelves: []string{},
		DanmakuAPIEnabled:      false,
		DanmakuAPITimeoutSec:   15,
		DanmakuAPISources:      []DanmakuAPISource{},
		DanmakuOpacity:         80,
		DanmakuFontSize:        38,
		DanmakuAreaPct:         50,
		DanmakuSpeed:           1.0,
		DanmakuBlockTop:        false,
		DanmakuBlockBottom:     false,
		DanmakuBlockScroll:     false,
		DanmakuBlockKeywords:   "",
		BangumiToken:           "",
		BangumiAutoSync:        false,
		Keybindings:            DefaultKeybindings(),
		ScreenshotDir:          "",
		ScreenshotFormat:       "png",
		ScreenshotIncludeSub:   true,
		EnableLocalScrape:      true,
		TMDBAPIKey:             "",
		TMDBLanguage:           "zh-CN",
		ScrapeThreads:          4,
		ScrapeSkipExisting:     true,
		ScrapeWriteNFO:         false,
		ScrapeDownloadImages:   false,
		ScrapeMaxBackdrops:     3,
		ImageCacheMaxMB:        2048,
		DownloadDir:            "",
		DownloadMovieTemplate:  "${initial}/${title} (${year})/${filename}",
		DownloadSeriesTemplate: "${initial}/${title} (${year})/Season ${season00}/${filename}",
		DownloadMaxConcurrent:  2,
		DownloadSpeedLimitMB:   0,
		DownloadWithSubtitles:  true,
		DownloadPauseOnPlay:    true,
		DownloadNotifyMode:     "batch",
		DownloadAutoResume:     true,
		DownloadPreventSleep:   true,
		DownloadConflictPolicy: "auto",
		DownloadMaxRetries:     3,
		DownloadCleanEmptyDirs: true,
	}
}

// DownloadStatus 下载任务状态常量。
const (
	DownloadStatusQueued      = "queued"
	DownloadStatusDownloading = "downloading"
	DownloadStatusPaused      = "paused"
	DownloadStatusCompleted   = "completed"
	DownloadStatusFailed      = "failed"
	DownloadStatusCancelled   = "cancelled"
)

// DownloadTask 描述单个持久化媒体下载任务实体。
type DownloadTask struct {
	ID              string  `json:"id"`
	SourceID        string  `json:"sourceId"`
	SourceName      string  `json:"sourceName"`
	SourceType      string  `json:"sourceType"`
	ItemID          string  `json:"itemId"`
	EpisodeID       string  `json:"episodeId"`
	MediaType       string  `json:"mediaType"` // movie | series
	Title           string  `json:"title"`
	OriginalTitle   string  `json:"originalTitle,omitempty"`
	Year            int     `json:"year,omitempty"`
	EpisodeTitle    string  `json:"episodeTitle"`
	Season          int     `json:"season"`
	Episode         float64 `json:"episode"`
	PosterURL       string  `json:"posterUrl"`
	VersionLabel    string  `json:"versionLabel,omitempty"`
	VideoResolution string  `json:"videoResolution,omitempty"`
	VideoRange      string  `json:"videoRange,omitempty"`
	SavePath        string  `json:"savePath"`
	TempPath        string  `json:"tempPath,omitempty"`
	TotalBytes      int64   `json:"totalBytes"`
	DownloadedBytes int64   `json:"downloadedBytes"`
	SpeedBps        int64   `json:"speedBps"`
	Status          string  `json:"status"` // queued | downloading | paused | completed | failed | cancelled
	ErrorMsg        string  `json:"errorMsg,omitempty"`
	FileMissing     bool    `json:"fileMissing,omitempty"` // 本地已下载文件是否已被外部删除或移动
	CreatedAt       int64   `json:"createdAt"`
	UpdatedAt       int64   `json:"updatedAt"`
}

// DownloadEnqueueItem 描述前端提交的单个待下载分集/影片条目。
type DownloadEnqueueItem struct {
	SourceID  string `json:"sourceId"`
	ItemID    string `json:"itemId"`
	EpisodeID string `json:"episodeId"`
}

// DownloadSummaryEvent 描述向前端实时推送的下载队列全局状态与变更任务。
type DownloadSummaryEvent struct {
	ActiveCount int           `json:"activeCount"` // downloading + queued 数量
	TotalSpeed  int64         `json:"totalSpeed"`  // 当前全部任务实时总速率（bytes/s）
	Task        *DownloadTask `json:"task,omitempty"`
}

const (
	HDRModeAuto    = "auto"
	HDRModeToneMap = "tone-map"
	HDRModeOff     = "off"
)

// UnmarshalJSON 读取正式版的旧 HDR 开关，新的设置只保存 HDRMode。
func (s *AppSettings) UnmarshalJSON(data []byte) error {
	type current AppSettings
	value := struct {
		*current
		Mode        *string `json:"hdrMode"`
		ToneMapping *bool   `json:"hdrToneMapping"`
	}{current: (*current)(s)}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if value.Mode != nil {
		s.HDRMode = *value.Mode
		switch s.HDRMode {
		case HDRModeAuto, HDRModeToneMap, HDRModeOff:
			return nil
		}
	}
	if value.ToneMapping != nil {
		s.HDRMode = HDRModeAuto
		if *value.ToneMapping {
			s.HDRMode = HDRModeToneMap
		}
	}
	return nil
}

// NormalizeHDRMode 为缺省或无效设置选择自动 HDR。
func NormalizeHDRMode(mode string) string {
	switch mode {
	case HDRModeAuto, HDRModeToneMap, HDRModeOff:
		return mode
	default:
		return HDRModeAuto
	}
}

// NormalizeHDRTargetPeak 规范化 libmpv target-peak 尼特值（0 表示 auto，有效区间 100..4000）。
func NormalizeHDRTargetPeak(peak int) int {
	if peak <= 0 {
		return 0
	}
	if peak < 100 {
		return 100
	}
	if peak > 4000 {
		return 4000
	}
	return peak
}

// VideoQualityOptions 播放画质、色彩与解码独立开关组（支持播放中实时热切换）。
type VideoQualityOptions struct {
	Anime4KMode      string `json:"anime4kMode"`       // off | fast | hq
	AVMetalFXUpscale bool   `json:"avMetalFXUpscale"`  // AVPlayer Apple MetalFX 超分
	Deband           bool   `json:"deband"`            // 去色带
	HDRMode          string `json:"hdrMode,omitempty"` // auto | tone-map | off
	HDRTargetPeak    int    `json:"hdrTargetPeak"`     // 峰值亮度（nit，0 表示自动）
	HighQualityScale bool   `json:"highQualityScale"`  // 高质量缩放
	HwdecMode        string `json:"hwdecMode"`         // auto-safe | auto-copy | no
	Interpolation    bool   `json:"interpolation"`     // 补帧平滑
	ICCProfileAuto   bool   `json:"iccProfileAuto"`    // ICC 自动校色
	AspectMode       string `json:"aspectMode"`        // auto | fill | stretch
	VideoRotate      int    `json:"videoRotate"`       // 0 | 90 | 180 | 270（会话级顺时针旋转度数）
	VideoMirror      bool   `json:"videoMirror"`       // 会话级水平镜像翻转
	VideoBrightness  int    `json:"videoBrightness"`   // -50..50
	VideoContrast    int    `json:"videoContrast"`     // -50..50
	VideoSaturation  int    `json:"videoSaturation"`   // -50..50
	VideoGamma       int    `json:"videoGamma"`        // -50..50
}

// SubtitleStyleOptions 字幕外观与排布实时参数。
type SubtitleStyleOptions struct {
	SubScale       float64 `json:"subScale"`       // 0.5..2.0
	SubPos         int     `json:"subPos"`         // 0..100
	SubASSOverride string  `json:"subAssOverride"` // no | yes | force
	SubUseMargins  bool    `json:"subUseMargins"`  // 优先黑边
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
	AVPlayerAvailable  bool   `json:"avPlayerAvailable"`
	AVMetalFXSupported bool   `json:"avMetalFXSupported"`
	PreferredEngine    string `json:"preferredEngine"`
	ActiveEngine       string `json:"activeEngine"`
	LibmpvReady        bool   `json:"libmpvReady"`
	LibmpvPath         string `json:"libmpvPath"`
	LibmpvVersion      string `json:"libmpvVersion"`
	FFmpegReady        bool   `json:"ffmpegReady"`
	FFmpegPath         string `json:"ffmpegPath"`
	FFmpegBundled      bool   `json:"ffmpegBundled"`
	LibassReady        bool   `json:"libassReady"`
	ShadersReady       bool   `json:"shadersReady"`
	ShaderCount        int    `json:"shaderCount"`
	FontReady          bool   `json:"fontReady"`
	Downloading        bool   `json:"downloading"`
	DownloadStage      string `json:"downloadStage"`
	DownloadProgress   int    `json:"downloadProgress"`
	DownloadError      string `json:"downloadError"`
	Playing            bool   `json:"playing"`
	CurrentTitle       string `json:"currentTitle"`
	CurrentPreset      string `json:"currentPreset"`
	Platform           string `json:"platform"`
	CPU                string `json:"cpu"`
	GPU                string `json:"gpu"`
	Memory             string `json:"memory"`
}

// PlayerAssetGuide 描述当前平台手动下载与导入播放内核、着色器、字体的指引信息。
type PlayerAssetGuide struct {
	OS                string `json:"os"`
	Arch              string `json:"arch"`
	PlatformLabel     string `json:"platformLabel"`
	RuntimeDir        string `json:"runtimeDir"`
	LibmpvPageURL     string `json:"libmpvPageUrl"`
	LibmpvFileHint    string `json:"libmpvFileHint"`
	LibmpvLinuxCmd    string `json:"libmpvLinuxCmd"`
	LibmpvAcceptHint  string `json:"libmpvAcceptHint"`
	FFmpegDownloadURL string `json:"ffmpegDownloadUrl"`
	FFmpegProbeURL    string `json:"ffmpegProbeUrl"`
	FFmpegFileHint    string `json:"ffmpegFileHint"`
	FFmpegAcceptHint  string `json:"ffmpegAcceptHint"`
	ShaderDownloadURL string `json:"shaderDownloadUrl"`
	ShaderPageURL     string `json:"shaderPageUrl"`
	ShaderFileHint    string `json:"shaderFileHint"`
	ShaderAcceptHint  string `json:"shaderAcceptHint"`
	FontDownloadURL   string `json:"fontDownloadUrl"`
	FontFileHint      string `json:"fontFileHint"`
	FontAcceptHint    string `json:"fontAcceptHint"`
}

// ScanProgress 本地/远程文件系统扫描与刮削进度快照。
type ScanProgress struct {
	SourceID     string  `json:"sourceId"`
	SourceName   string  `json:"sourceName"`
	SourceType   string  `json:"sourceType"`
	Running      bool    `json:"running"`
	Stage        string  `json:"stage"` // scanning | scraping | saving | done | canceled | error
	Scanned      int     `json:"scanned"`
	Items        int     `json:"items"`
	Episodes     int     `json:"episodes"`
	Done         int     `json:"done"`
	Total        int     `json:"total"`
	Percent      float64 `json:"percent"` // 0..100，未知精确进度时为 -1
	CurrentTitle string  `json:"currentTitle"`
	Message      string  `json:"message"`
	LastError    string  `json:"lastError"`
	UpdatedAt    int64   `json:"updatedAt"`
}

// ForceScrapeOptions 控制本地媒体库/单部作品强制重新刮削的细粒度覆盖行为。
type ForceScrapeOptions struct {
	OverwriteMetadata bool `json:"overwriteMetadata"` // 忽略增量跳过，强制向 TMDB 重拉元数据
	OverwriteNFO      bool `json:"overwriteNfo"`      // 强制生成并覆盖作品目录内 .nfo 文件
	OverwriteImages   bool `json:"overwriteImages"`   // 强制重新下载并覆盖海报、剧照与分集封面
	IncludeLocked     bool `json:"includeLocked"`     // 批量刮削时是否包含已手动锁定的条目
}

// LibraryScanProgress 统一媒体库扫描进度快照（兼容本地源、Emby、Jellyfin 与 Plex）。
type LibraryScanProgress struct {
	SourceID  string  `json:"sourceId"`
	LibraryID string  `json:"libraryId"`
	Running   bool    `json:"running"`
	Progress  float64 `json:"progress"` // 0..100，未知精确百分比时为 -1
	Message   string  `json:"message"`
	LastError string  `json:"lastError"`
}

// ImageCacheStats 远端图片本地磁盘缓存统计。
type ImageCacheStats struct {
	FileCount int   `json:"fileCount"`
	TotalSize int64 `json:"totalSize"`
}

// FavoriteRecord 本地收藏记录（用于配置导出与导入）。
type FavoriteRecord struct {
	SourceID  string `json:"sourceId"`
	ItemID    string `json:"itemId"`
	CreatedAt int64  `json:"createdAt"`
}

// AppUpdateStatus 描述自定义应用更新弹窗的实时状态快照。
type AppUpdateStatus struct {
	State          string `json:"state"` // idle | checking | available | uptodate | downloading | ready | error
	BuiltinEnabled bool   `json:"builtinEnabled"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	ReleaseNotes   string `json:"releaseNotes"`
	PublishedAt    string `json:"publishedAt"`
	ReleaseURL     string `json:"releaseUrl"`
	Downloaded     int64  `json:"downloaded"`
	Total          int64  `json:"total"`
	ProgressPct    int    `json:"progressPct"`
	Error          string `json:"error"`
}

// ImportResult 供界面区分取消、部分恢复和完整恢复。
type ImportResult struct {
	Summary string `json:"summary"`
	Partial bool   `json:"partial"`
}

// ConfigBackup 完整配置备份 JSON 结构（播放源、全局设置与本地收藏）。
type ConfigBackup struct {
	SchemaVersion int              `json:"schemaVersion"`
	AppVersion    string           `json:"appVersion"`
	ExportedAt    int64            `json:"exportedAt"`
	Sources       []MediaSource    `json:"sources"`
	Settings      AppSettings      `json:"settings"`
	Favorites     []FavoriteRecord `json:"favorites"`
}

// MediaShelf 首页按媒体库（电影 / 番剧 / 动画电影 / 电视剧等）分组的横向海报货架。
type MediaShelf struct {
	ID                string      `json:"id"`
	SourceID          string      `json:"sourceId"`
	SourceType        string      `json:"sourceType,omitempty"`
	Title             string      `json:"title"`
	CoverURL          string      `json:"coverUrl"`
	Collection        string      `json:"collection"`
	CanScan           bool        `json:"canScan"`
	TotalCount        int         `json:"totalCount,omitempty"`
	NativePaging      bool        `json:"nativePaging,omitempty"`      // 播放源插件支持按加入日期分页。
	NativeRandom      bool        `json:"nativeRandom,omitempty"`      // 播放源插件支持原生随机选片。
	NativeFilters     bool        `json:"nativeFilters,omitempty"`     // 播放源插件支持先筛选再分页。
	NativeCollections bool        `json:"nativeCollections,omitempty"` // 播放源插件支持当前库的合集浏览。
	NativeFolders     bool        `json:"nativeFolders,omitempty"`     // 播放源插件支持文件夹浏览。
	NativeKeyword     bool        `json:"nativeKeyword,omitempty"`     // 仅支持在媒体库内按关键词分页搜索。
	Items             []MediaItem `json:"items"`
}

// HomeShelfSourceResult 描述单个可见播放源的首页货架与刷新结果。
type HomeShelfSourceResult struct {
	SourceID    string       `json:"sourceId"`
	Shelves     []MediaShelf `json:"shelves,omitempty"`
	Unavailable bool         `json:"unavailable,omitempty"`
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

// PlayerSubtitleCue 表示外挂文本字幕在媒体时间轴上的显示区间。
type PlayerSubtitleCue struct {
	StartSec float64 `json:"startSec"`
	EndSec   float64 `json:"endSec"`
	Text     string  `json:"text"`
}

// PlayerChapter 描述当前媒体的章节信息（用于进度条刻度与跳过片头/片尾）。
type PlayerChapter struct {
	Title string  `json:"title"`
	Time  float64 `json:"time"`
}

// DanmakuComment 表示单条供前端 Canvas 弹幕层渲染的弹幕数据。
type DanmakuComment struct {
	TimeSec float64 `json:"t"`
	Mode    int     `json:"m"` // 1: 滚动, 4: 底部, 5: 顶部
	Color   int     `json:"c"` // RGB 整型颜色
	Text    string  `json:"text"`
}

// DanmakuMatchInfo 描述当前加载弹幕的来源与匹配详情，便于用户确认是否匹配正确。
type DanmakuMatchInfo struct {
	SourceName   string `json:"sourceName,omitempty"`   // 弹幕源名称（在线源名或「本地弹幕」）
	AnimeTitle   string `json:"animeTitle,omitempty"`   // 匹配到的番剧名
	EpisodeTitle string `json:"episodeTitle,omitempty"` // 匹配到的分集标题（本地文件时为文件名）
	EpisodeID    int64  `json:"episodeId,omitempty"`    // 在线弹幕池分集 ID
	MatchMode    string `json:"matchMode,omitempty"`    // "title" | "file" | "derived" | "manual" | "local"
}

// PlayerDanmakuPayload 返回当前播放分集的弹幕数据与渲染样式配置。
type PlayerDanmakuPayload struct {
	Version   int64             `json:"version"`
	Visible   bool              `json:"visible"`
	OffsetSec float64           `json:"offsetSec"`
	FontSize  int               `json:"fontSize"`
	Opacity   int               `json:"opacity"`
	AreaPct   int               `json:"areaPct"`
	Speed     float64           `json:"speed"`
	Match     *DanmakuMatchInfo `json:"match,omitempty"`
	Comments  []DanmakuComment  `json:"comments"`
}

// SystemUsage 描述当前主机的实时 CPU 与 GPU 利用率（-1 表示不可获取）。
type SystemUsage struct {
	CPUPercent float64 `json:"cpuPercent"`
	GPUPercent float64 `json:"gpuPercent"`
}

// AVPlayerPlaybackMetrics 描述原生播放的首帧耗时和最近一条访问日志的监测值。
type AVPlayerPlaybackMetrics struct {
	FirstFrameMs        int64   `json:"firstFrameMs"`
	DroppedFrames       *int    `json:"droppedFrames,omitempty"` // nil 表示系统未提供，0 表示没有掉帧。
	Stalls              *int    `json:"stalls,omitempty"`
	AverageVideoBitrate float64 `json:"averageVideoBitrate,omitempty"`
	AverageAudioBitrate float64 `json:"averageAudioBitrate,omitempty"`
}

// PlayerPlaybackState 实时播放状态快照，供 Vue 自制播放页高频同步渲染。
type PlayerPlaybackState struct {
	Engine           string            `json:"engine"`                     // 当前实际使用的播放内核。
	SubtitleRevision uint64            `json:"subtitleRevision,omitempty"` // 当前外挂文本字幕数据的版本，零表示由内核渲染或无字幕。
	SubtitleNotice   string            `json:"subtitleNotice,omitempty"`   // 自动恢复已选字幕失败时的非阻塞提示。
	Active           bool              `json:"active"`
	PlaybackReady    bool              `json:"playbackReady"`             // 当前媒体已完成起播
	StartupStage     string            `json:"startupStage,omitempty"`    // 起播阶段中文说明（如解析轨道、准备分片、解码首帧）
	StartupProgress  int               `json:"startupProgress,omitempty"` // 起播进度百分比（0~100）
	Paused           bool              `json:"paused"`
	Buffering        bool              `json:"buffering"`
	Muted            bool              `json:"muted"`
	Fullscreen       bool              `json:"fullscreen"`
	OfflineLocal     bool              `json:"offlineLocal,omitempty"` // 当前是否命中本地已下载文件进行离线优先播放
	SeekSerial       uint64            `json:"seekSerial"`             // 仅在内核完成一次跳转后递增。
	PositionSec      float64           `json:"positionSec"`
	DurationSec      float64           `json:"durationSec"`
	CacheEndSec      float64           `json:"cacheEndSec"`
	CacheDurationSec float64           `json:"cacheDurationSec"`
	CacheSpeedBytes  int64             `json:"cacheSpeedBytes"`
	VideoBitrate     float64           `json:"videoBitrate"`
	AudioBitrate     float64           `json:"audioBitrate"`
	AVSyncSec        float64           `json:"avSyncSec"`
	ColorInfo        string            `json:"colorInfo"`
	HDREDR           bool              `json:"hdrEDR,omitempty"`           // 当前渲染路径报告使用 macOS EDR。
	SourceColorInfo  string            `json:"sourceColorInfo,omitempty"`  // 转封装前从原片读取的色彩信息。
	DisplayOutput    string            `json:"displayOutput,omitempty"`    // macOS 已呈现的范围或 libmpv 渲染目标的传输类型。
	DisplayPrimaries string            `json:"displayPrimaries,omitempty"` // 渲染目标色域，独立于解码帧色域。
	AudioInfo        string            `json:"audioInfo"`
	Volume           int               `json:"volume"`
	Speed            float64           `json:"speed"`
	SubDelay         float64           `json:"subDelay"`
	AudioDelay       float64           `json:"audioDelay"`
	ABLoopA          float64           `json:"abLoopA"` // -1 表示未设置
	ABLoopB          float64           `json:"abLoopB"` // -1 表示未设置
	MiniMode         bool              `json:"miniMode"`
	PipActive        bool              `json:"pipActive,omitempty"` // AVPlayer macOS 原生画中画激活状态
	PresetID         string            `json:"presetId"`
	Anime4KMode      string            `json:"anime4kMode"`
	AVMetalFXUpscale bool              `json:"avMetalFXUpscale"`
	Deband           bool              `json:"deband"`
	HDRMode          string            `json:"hdrMode"`
	HDRTargetPeak    int               `json:"hdrTargetPeak"`
	HighQualityScale bool              `json:"highQualityScale"`
	HwdecMode        string            `json:"hwdecMode"`
	Interpolation    bool              `json:"interpolation"`
	ICCProfileAuto   bool              `json:"iccProfileAuto"`
	AspectMode       string            `json:"aspectMode"`
	VideoRotate      int               `json:"videoRotate,omitempty"`
	VideoMirror      bool              `json:"videoMirror,omitempty"`
	VideoBrightness  int               `json:"videoBrightness"`
	VideoContrast    int               `json:"videoContrast"`
	VideoSaturation  int               `json:"videoSaturation"`
	VideoGamma       int               `json:"videoGamma"`
	SubScale         float64           `json:"subScale"`
	SubPos           int               `json:"subPos"`
	SubASSOverride   string            `json:"subAssOverride"`
	SubUseMargins    bool              `json:"subUseMargins"`
	SecondarySubID   int               `json:"secondarySubId"`
	SeekStepSec      int               `json:"seekStepSec"`
	HoldSpeed        float64           `json:"holdSpeed"`
	DanmakuLoaded    bool              `json:"danmakuLoaded"`
	DanmakuVisible   bool              `json:"danmakuVisible"`
	DanmakuCount     int               `json:"danmakuCount"`
	DanmakuStatus    string            `json:"danmakuStatus"` // "idle" | "loading" | "loaded" | "empty"
	DanmakuVersion   int64             `json:"danmakuVersion"`
	DanmakuMatch     *DanmakuMatchInfo `json:"danmakuMatch,omitempty"`
	Title            string            `json:"title"`
	SourceID         string            `json:"sourceId"`
	ItemID           string            `json:"itemId"`
	EpisodeID        string            `json:"episodeId"`
	VideoCodec       string            `json:"videoCodec"`
	HwdecCurrent     string            `json:"hwdecCurrent"`
	VideoWidth       int               `json:"videoWidth"`
	VideoHeight      int               `json:"videoHeight"`
	FPS              float64           `json:"fps"`
	Tracks           []PlayerTrack     `json:"tracks"`
	Chapters         []PlayerChapter   `json:"chapters"`
	SkipLoadGen      uint64            `json:"skipLoadGen,omitempty"` // 仅在可跳过时提供，拒绝旧播放实例的跳转请求。
	SkipOrigin       string            `json:"-"`                     // 执行跳过时由后端复核来源和时间区间。
	SkipStartSec     float64           `json:"-"`
	SkipKind         string            `json:"skipKind"`      // "" | "op" | "ed"
	SkipLabel        string            `json:"skipLabel"`     // "跳过片头" | "跳过片尾"
	SkipTargetSec    float64           `json:"skipTargetSec"` // 已校验的跳转目标秒数

	AVPlayerMetrics *AVPlayerPlaybackMetrics `json:"avPlayerMetrics,omitempty"`
}

// DeepLinkAction 描述一次 anikino:// 自定义协议唤起动作。
type DeepLinkAction struct {
	Action string `json:"action"` // "play" | "open" | "search" | "go" | "plugin_install" | "source_add" | "control"

	// play 直链播放参数
	URL      string  `json:"url,omitempty"`      // 直接播放的视频流或本地文件路径
	Title    string  `json:"title,omitempty"`    // 可选播放标题
	SubURL   string  `json:"subUrl,omitempty"`   // 可选外挂字幕地址
	StartSec float64 `json:"startSec,omitempty"` // 可选起播秒数（play 与 open 时间点分享共用）
	Preset   string  `json:"preset,omitempty"`   // 可选画质预设 ID

	// open 作品定位参数（支持 source+item 或 tmdbId / bangumiId）
	Source    string  `json:"source,omitempty"`    // 播放源 ID 或类型（如 "anirss"）
	ItemID    string  `json:"itemId,omitempty"`    // 作品 / 订阅 ID
	TMDBID    int     `json:"tmdbId,omitempty"`    // TMDB 作品 ID
	BangumiID int     `json:"bangumiId,omitempty"` // Bangumi 条目 ID
	MediaType string  `json:"mediaType,omitempty"` // "movie" | "series"
	Season    int     `json:"season,omitempty"`    // 可选季号
	HasSeason bool    `json:"hasSeason,omitempty"` // 区分显式传入第 0 季与未指定季号
	Episode   float64 `json:"episode,omitempty"`   // 可选目标集数
	Autoplay  bool    `json:"autoplay,omitempty"`  // 是否自动起播

	// search / go 导航参数
	Query  string `json:"query,omitempty"`  // 搜索关键词
	Target string `json:"target,omitempty"` // 页面直达目标（home | library | favorites | history | sources | settings | plugins | downloads）

	// plugin_install 插件安装参数（前端必须先弹确认框）
	PluginID   string `json:"pluginId,omitempty"`   // 官方商店插件 ID
	PluginURL  string `json:"pluginUrl,omitempty"`  // 外部 .akpkg 下载链接
	PluginPath string `json:"pluginPath,omitempty"` // 本机拖入或双击打开的 .akpkg 路径（仅内部文件关联产生）

	// source_add 预填新播放源的类型及连接信息，保存时由应用生成 ID。
	SourceType     string `json:"sourceType,omitempty"`     // emby | jellyfin | plex | anirss | webdav | openlist | smb | nfs | local | 插件源 ID
	SourceName     string `json:"sourceName,omitempty"`     // 播放源名称
	SourceURL      string `json:"sourceUrl,omitempty"`      // 服务器地址
	Username       string `json:"username,omitempty"`       // 可选用户名
	SourcePassword string `json:"sourcePassword,omitempty"` // 可选密码，仅用于预填
	SourceAPIKey   string `json:"sourceApiKey,omitempty"`   // 可选 API Key，仅用于预填
	SourceToken    string `json:"sourceToken,omitempty"`    // 可选 Token，仅用于预填

	// control 播放遥控参数
	Command  string  `json:"command,omitempty"`  // toggle | play | pause | next | prev | seek | mute | volume | stop
	Value    float64 `json:"value,omitempty"`    // 绝对值（如 volume=80 或 seek pos=120）
	HasValue bool    `json:"hasValue,omitempty"` // 是否显式传入 value/pos
	Delta    float64 `json:"delta,omitempty"`    // 相对增量（如 seek delta=15）
	HasDelta bool    `json:"hasDelta,omitempty"` // 是否显式传入 delta
}

// URLSchemeStatus 描述 anikino:// 协议在当前系统的注册状态。
type URLSchemeStatus struct {
	Scheme     string `json:"scheme"`
	Registered bool   `json:"registered"`
}

// ScheduleItem 追番时间表中的单部在追番剧条目。
type ScheduleItem struct {
	Item             MediaItem `json:"item"`
	Subgroup         string    `json:"subgroup"`
	CurrentEpisode   int       `json:"currentEpisode"`
	TotalEpisode     int       `json:"totalEpisode"`
	Enable           bool      `json:"enable"`
	UpdatedToday     bool      `json:"updatedToday"`
	LastDownloadTime int64     `json:"lastDownloadTime"`
}

// ScheduleDay 追番时间表按星期分组的一天数据（0=周日 ~ 6=周六）。
type ScheduleDay struct {
	Weekday int            `json:"weekday"`
	Label   string         `json:"label"`
	IsToday bool           `json:"isToday"`
	Items   []ScheduleItem `json:"items"`
}

// BangumiUser 描述已连接的 Bangumi 账号信息。
type BangumiUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
}

//go:embed default_keybindings.json
var defaultKeybindingsJSON []byte

var defaultKeybindings = func() map[string]string {
	var bindings map[string]string
	if err := json.Unmarshal(defaultKeybindingsJSON, &bindings); err != nil {
		panic(err)
	}
	return bindings
}()

// DefaultKeybindings 返回与前端共享的默认快捷键，每次返回独立的映射。
func DefaultKeybindings() map[string]string {
	return maps.Clone(defaultKeybindings)
}

// DBCleanupReport 描述一次手动数据库无效（孤儿）记录清理的统计结果。
type DBCleanupReport struct {
	LocalItemsRemoved    int   `json:"localItemsRemoved"`
	LocalEpisodesRemoved int   `json:"localEpisodesRemoved"`
	WatchHistoryRemoved  int   `json:"watchHistoryRemoved"`
	FavoritesRemoved     int   `json:"favoritesRemoved"`
	PlayedItemsRemoved   int   `json:"playedItemsRemoved"`
	TotalRemoved         int   `json:"totalRemoved"`
	DurationMs           int64 `json:"durationMs"`
}

// DonatePromptStatus 返回当前是否应弹出居中感谢/捐赠提示及观影陪伴统计。
type DonatePromptStatus struct {
	ShouldShow      bool `json:"shouldShow"`      // 当前是否达到弹出条件
	WatchedEpisodes int  `json:"watchedEpisodes"` // 累计完整看完的集数
}

// DonatePromptState 持久化在 app_kv 中的捐赠提示频控状态。
type DonatePromptState struct {
	CompletedEpisodes int   `json:"completedEpisodes"` // 累计播完集数（自然结束或进度 >= 85%）
	PromptCount       int   `json:"promptCount"`       // 已提示次数（终身最多 3 次）
	LastPromptAt      int64 `json:"lastPromptAt"`      // 上次提示时间戳（毫秒）
	NextAllowedAt     int64 `json:"nextAllowedAt"`     // 下次允许提示的时间戳（毫秒，支持 7 天 / 14 天动态冷却）
}

// PlayedItemRecord 单条已观看标记记录（用于跨设备同步）。
type PlayedItemRecord struct {
	ID        string `json:"id"`
	SourceID  string `json:"sourceId"`
	ItemID    string `json:"itemId"`
	EpisodeID string `json:"episodeId"`
	Played    bool   `json:"played"`
	UpdatedAt int64  `json:"updatedAt"`
}

// WebDAVSyncConfig 持久化在本地 app_kv 的云同步配置（支持 WebDAV 与 iCloud Drive，不随同步包上传）。
type WebDAVSyncConfig struct {
	Provider            string `json:"provider"`            // webdav | icloud（默认 webdav）
	URL                 string `json:"url"`                 // WebDAV 服务根地址
	Username            string `json:"username"`            // WebDAV 用户名
	Password            string `json:"password"`            // WebDAV 密码（本地加密存储）
	RemoteDir           string `json:"remoteDir"`           // WebDAV 远端同步目录（默认 /AniKino）
	ICloudSubDir        string `json:"icloudSubDir"`        // iCloud Drive 子目录名（默认 AniKino）
	SkipTLSVerify       bool   `json:"skipTlsVerify"`       // 跳过 TLS 证书校验（自建 NAS 自签证书）
	EncryptionPassword  string `json:"encryptionPassword"`  // 可选同步加密口令（留空表示明文传输）
	AutoSyncEnabled     bool   `json:"autoSyncEnabled"`     // 启用自动同步（启动拉取 + 变更/观影后防抖上传）
	PullIntervalMinutes int    `json:"pullIntervalMinutes"` // 0 表示仅响应启动和窗口事件
	AllowBackgroundSync bool   `json:"allowBackgroundSync"` // 允许窗口在后台时自动拉取与上传
	MaxSnapshots        int    `json:"maxSnapshots"`        // 远端保留的历史快照数量（默认 5）
	LastSyncAt          int64  `json:"lastSyncAt"`          // 上次同步时间戳（毫秒）
	LastSyncAction      string `json:"lastSyncAction"`      // push | pull | restore | auto-push | auto-pull
	LastSyncSummary     string `json:"lastSyncSummary"`     // 上次同步摘要
	LastSyncError       string `json:"lastSyncError"`       // 最近一次同步失败原因（成功时清空）
	LastRemoteDigest    string `json:"-"`                   // 仅后端保存上次完整同步的主文件摘要
	LastRemoteUpdatedAt int64  `json:"lastRemoteUpdatedAt"` // 上次同步时远端文件的更新时间（毫秒）
	LastSnapshotAt      int64  `json:"lastSnapshotAt"`      // 上次归档远端历史快照的时间戳（毫秒）
}

// DefaultWebDAVSyncConfig 返回云同步默认配置。
func DefaultWebDAVSyncConfig() WebDAVSyncConfig {
	return WebDAVSyncConfig{
		Provider:            "webdav",
		RemoteDir:           "/AniKino",
		ICloudSubDir:        "AniKino",
		MaxSnapshots:        5,
		PullIntervalMinutes: 5,
		AllowBackgroundSync: true,
	}
}

// ICloudDriveStatus 描述当前设备 iCloud Drive 本地同步目录的可用状态。
type ICloudDriveStatus struct {
	Available bool   `json:"available"`
	RootDir   string `json:"rootDir"`
	SyncDir   string `json:"syncDir"`
	Reason    string `json:"reason,omitempty"`
}

// SyncPayloadStats 远端同步包中的明文统计摘要（无需解密即可展示）。
type SyncPayloadStats struct {
	Sources      int `json:"sources"`
	Favorites    int `json:"favorites"`
	WatchHistory int `json:"watchHistory"`
	PlayedItems  int `json:"playedItems"`
}

// WebDAVRemoteInfo 测试连接或探测远端同步文件时返回的状态信息。
type WebDAVRemoteInfo struct {
	Connected      bool             `json:"connected"`
	LatencyMs      int64            `json:"latencyMs"`
	HasRemoteFile  bool             `json:"hasRemoteFile"`
	RemoteSize     int64            `json:"remoteSize"`
	UpdatedAt      int64            `json:"updatedAt"`
	DeviceName     string           `json:"deviceName"`
	AppVersion     string           `json:"appVersion"`
	Encrypted      bool             `json:"encrypted"`
	Stats          SyncPayloadStats `json:"stats"`
	SnapshotCount  int              `json:"snapshotCount"`
	WarningMessage string           `json:"warningMessage,omitempty"`
}

// WebDAVSnapshotItem 远端历史快照文件描述。
type WebDAVSnapshotItem struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	ModifiedAt int64  `json:"modifiedAt"`
}

// WebDAVSyncResult 一次上传、拉取、恢复快照或自动同步的结果。
type WebDAVSyncResult struct {
	Action          string           `json:"action"` // push | pull | restore | auto-push | auto-pull | auto-error
	Summary         string           `json:"summary"`
	Error           string           `json:"error,omitempty"`
	SyncedAt        int64            `json:"syncedAt"`
	Encrypted       bool             `json:"encrypted"`
	Stats           SyncPayloadStats `json:"stats"`
	SkippedLocalSrc int              `json:"skippedLocalSources"`
	Warnings        []string         `json:"warnings,omitempty"`
}

// PluginParamField 描述插件在前端动态表单中声明的单个配置字段（对齐 ani-rss params.fields 规范）。
type PluginParamField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"` // text | password | url | number | switch | select
	Required    bool     `json:"required,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Default     string   `json:"default,omitempty"`
	Description string   `json:"description,omitempty"`
	Options     []string `json:"options,omitempty"`
}

// PluginParams 描述插件的声明式参数配置。
type PluginParams struct {
	Fields []PluginParamField `json:"fields,omitempty"`
}

// PluginManifest 是 .akpkg 插件包根目录 plugin.json 的标准清单结构。
type PluginManifest struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	MinVersion   string       `json:"minVersion"`
	Author       string       `json:"author,omitempty"`
	Description  string       `json:"description,omitempty"`
	Homepage     string       `json:"homepage,omitempty"`
	Type         string       `json:"type"`                   // source | danmaku | scraper | shader | theme
	SourceType   string       `json:"sourceType,omitempty"`   // type=="source" 时的播放源类型标识（如 fnos）
	Entry        string       `json:"entry,omitempty"`        // JS 入口文件，默认 index.js
	Style        string       `json:"style,omitempty"`        // type=="theme" 时的 CSS 样式入口，默认 theme.css
	Icon         string       `json:"icon,omitempty"`         // 可选相对路径图标文件（如 icon.svg）
	Capabilities []string     `json:"capabilities,omitempty"` // shelf | search | history | progress | favorite | download | count
	Permissions  []string     `json:"permissions,omitempty"`  // http
	Tags         []string     `json:"tags,omitempty"`
	Params       PluginParams `json:"params,omitempty"`
}

// InstalledPlugin 描述本地已安装插件的完整运行时状态。
type InstalledPlugin struct {
	Manifest    PluginManifest `json:"manifest"`
	Enabled     bool           `json:"enabled"`
	Loaded      bool           `json:"loaded"`
	Error       string         `json:"error,omitempty"`
	IconDataURL string         `json:"iconDataUrl,omitempty"`
	InstalledAt int64          `json:"installedAt"`
	UpdatedAt   int64          `json:"updatedAt"`
	SourceRepo  string         `json:"sourceRepo,omitempty"` // owner/repo，来自商店安装时记录
}

// PluginStoreEntry 对应插件源仓库 plugins.json 中的单条插件索引（对齐 ani-rss-plugins-sources）。
type PluginStoreEntry struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Author           string   `json:"author"`
	Description      string   `json:"description"`
	Owner            string   `json:"owner"`
	Repo             string   `json:"repo"`
	Version          string   `json:"version"`
	Filename         string   `json:"filename"`
	MinVersion       string   `json:"minVersion"`
	Type             string   `json:"type"`
	Icon             string   `json:"icon,omitempty"`
	Homepage         string   `json:"homepage,omitempty"`
	Tags             []string `json:"tags"`
	Installed        bool     `json:"installed,omitempty"`
	InstalledVersion string   `json:"installedVersion,omitempty"`
	HasUpdate        bool     `json:"hasUpdate,omitempty"`
	Compatible       bool     `json:"compatible"`
}

// PluginStoreCatalog 是拉取并标注本地安装状态后的插件商店完整目录。
type PluginStoreCatalog struct {
	SourceURL  string             `json:"sourceUrl"`
	AppVersion string             `json:"appVersion"`
	Tags       []string           `json:"tags"`
	Plugins    []PluginStoreEntry `json:"plugins"`
}

// PluginPackagePreview 描述本地 .akpkg 插件包安装前的只读预检信息（用于二次确认弹窗展示）。
type PluginPackagePreview struct {
	Manifest           PluginManifest `json:"manifest"`
	IconDataURL        string         `json:"iconDataUrl,omitempty"`
	FileName           string         `json:"fileName"`
	FileSize           int64          `json:"fileSize"`
	Installed          bool           `json:"installed"`
	InstalledVersion   string         `json:"installedVersion,omitempty"`
	Compatible         bool           `json:"compatible"`
	IncompatibleReason string         `json:"incompatibleReason,omitempty"`
}

// PluginSourceMeta 描述已启用且可被添加的插件媒体源元信息，供前端动态渲染添加源表单。
type PluginSourceMeta struct {
	PluginID     string             `json:"pluginId"`
	SourceType   string             `json:"sourceType"`
	Name         string             `json:"name"`
	Description  string             `json:"description"`
	Version      string             `json:"version"`
	IconDataURL  string             `json:"iconDataUrl,omitempty"`
	Capabilities []string           `json:"capabilities,omitempty"`
	Fields       []PluginParamField `json:"fields,omitempty"`
}

// ResolvedStream 描述动态解析出的可播放或可下载直链及附加信息。
type ResolvedStream struct {
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	Subtitles []SubtitleTrack   `json:"subtitles,omitempty"`
}

// ActiveThemePlugin 描述当前生效的主题插件及其注入 CSS 内容。
type ActiveThemePlugin struct {
	PluginID string `json:"pluginId"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	CSS      string `json:"css"`
}

// PluginScraperMeta 描述可用的在线刮削源元信息（内置 TMDB 与已启用刮削插件统一表示）。
type PluginScraperMeta struct {
	ID          string             `json:"id"` // "tmdb" 或刮削插件 ID
	Name        string             `json:"name"`
	Description string             `json:"description,omitempty"`
	Version     string             `json:"version,omitempty"`
	Builtin     bool               `json:"builtin,omitempty"`
	Configured  bool               `json:"configured"` // 是否已就绪（如 TMDB 已填 Key，或插件已启用加载）
	IconDataURL string             `json:"iconDataUrl,omitempty"`
	Fields      []PluginParamField `json:"fields,omitempty"`
}

// AISubtitleCapability 描述当前设备对端侧 AI 字幕模型的支持状态。
type AISubtitleCapability struct {
	Platform                string `json:"platform"`
	AppleSupported          bool   `json:"appleSupported"` // 是否在 macOS 平台上支持检测 Apple 端侧能力
	AppleAvailable          bool   `json:"appleAvailable"` // Apple FoundationModels 当前是否就绪可用
	AppleReason             string `json:"appleReason,omitempty"`
	AppleTranslateSupported bool   `json:"appleTranslateSupported"` // macOS 15+ 系统离线 Translation 框架是否支持
	AppleTranslateHint      string `json:"appleTranslateHint,omitempty"`
}

// AISubtitleTranslateProgress 描述当前播放器 AI 字幕翻译的实时进度。
type AISubtitleTranslateProgress struct {
	Running bool   `json:"running"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Percent int    `json:"percent"`
	Stage   string `json:"stage,omitempty"`
	Error   string `json:"error,omitempty"`
}

// OnlineSubtitleItem 表示在线字幕检索返回的单条候选字幕（兼容内置迅雷源与 subtitle 插件）。
type OnlineSubtitleItem struct {
	FileSize     int64             `json:"fileSize,omitempty"`    // 字幕文件或压缩包大小（字节）
	GroupName    string            `json:"groupName,omitempty"`   // 字幕组
	VideoSource  string            `json:"videoSource,omitempty"` // 适配的视频版本
	Resolution   string            `json:"resolution,omitempty"`  // 适配的分辨率
	Scope        string            `json:"scope,omitempty"`       // 单集、合集或全集
	PublishedAt  int64             `json:"publishedAt,omitempty"` // 发布时间（Unix 毫秒），未知时省略
	ProviderID   string            `json:"providerId"`
	ProviderName string            `json:"providerName"`
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Language     string            `json:"language,omitempty"`
	Format       string            `json:"format,omitempty"` // ass | srt | vtt | zip 等
	DownloadURL  string            `json:"downloadUrl,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	Score        float64           `json:"score,omitempty"`
	Downloads    int               `json:"downloads,omitempty"`
}

// PluginSubtitleMeta 描述可用的在线字幕源元信息（内置迅雷与已启用字幕插件统一表示）。
type PluginSubtitleMeta struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Description string             `json:"description,omitempty"`
	Version     string             `json:"version,omitempty"`
	Builtin     bool               `json:"builtin,omitempty"`
	IconDataURL string             `json:"iconDataUrl,omitempty"`
	Fields      []PluginParamField `json:"fields,omitempty"`
}

// FileAssociationGroup 描述一组可设为系统默认打开方式的文件格式及其接管状态。
type FileAssociationGroup struct {
	ID             string   `json:"id"`             // video | bluray | plugin
	Name           string   `json:"name"`           // 分组展示名称
	Description    string   `json:"description"`    // 分组说明
	Extensions     []string `json:"extensions"`     // 扩展名列表（不含点号）
	DefaultChecked bool     `json:"defaultChecked"` // 一键勾选时的默认选中状态
	MatchedCount   int      `json:"matchedCount"`   // 当前已指向 AniKino 的扩展名数量
	TotalCount     int      `json:"totalCount"`     // 该分组总扩展名数量
}

// FileAssociationStatus 描述当前平台文件默认打开方式的能力与各分组接管状态。
type FileAssociationStatus struct {
	Platform        string                 `json:"platform"`
	Supported       bool                   `json:"supported"`                 // 是否支持应用内直接一键设置（macOS / Linux）
	OpenSettingsURL bool                   `json:"openSettingsUrl,omitempty"` // 是否需跳转系统「默认应用」设置页（Windows）
	Available       bool                   `json:"available"`                 // 当前运行态是否可执行设置
	UnavailableHint string                 `json:"unavailableHint,omitempty"` // 不可用说明（如 macOS 开发态无 .app 包）
	Groups          []FileAssociationGroup `json:"groups"`
}

// FileAssociationApplyResult 返回一键设置默认打开方式的执行结果统计。
type FileAssociationApplyResult struct {
	Succeeded int      `json:"succeeded"`
	Failed    int      `json:"failed"`
	FailedExt []string `json:"failedExt,omitempty"`
}
