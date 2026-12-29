package player

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const (
	mkvProbeCacheMax = 16
	mkvProbeCacheTTL = 30 * time.Minute
)

type mkvProbeCacheEntry struct {
	manifest mkvManifest
	cachedAt time.Time
}

var (
	mkvProbeCacheMu sync.Mutex
	mkvProbeCache   = map[string]mkvProbeCacheEntry{}
)

func getCachedMKVManifest(key string) (mkvManifest, bool) {
	mkvProbeCacheMu.Lock()
	defer mkvProbeCacheMu.Unlock()
	entry, ok := mkvProbeCache[key]
	if !ok {
		return mkvManifest{}, false
	}
	if time.Since(entry.cachedAt) > mkvProbeCacheTTL {
		delete(mkvProbeCache, key)
		return mkvManifest{}, false
	}
	m := entry.manifest
	m.Tracks = append([]mkvTrack(nil), m.Tracks...)
	return m, true
}

func putCachedMKVManifest(key string, manifest mkvManifest) {
	mkvProbeCacheMu.Lock()
	defer mkvProbeCacheMu.Unlock()
	if len(mkvProbeCache) >= mkvProbeCacheMax {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range mkvProbeCache {
			if oldestKey == "" || v.cachedAt.Before(oldestAt) {
				oldestKey, oldestAt = k, v.cachedAt
			}
		}
		if oldestKey != "" {
			delete(mkvProbeCache, oldestKey)
		}
	}
	cp := manifest
	cp.Tracks = append([]mkvTrack(nil), manifest.Tracks...)
	mkvProbeCache[key] = mkvProbeCacheEntry{manifest: cp, cachedAt: time.Now()}
}

type mkvTrack struct {
	Index          int    `json:"index"`
	Type           string `json:"codec_type"`
	Codec          string `json:"codec_name"`
	CodecTag       string `json:"codec_tag_string"`
	PixelFormat    string `json:"pix_fmt"`
	ColorTransfer  string `json:"color_transfer"`
	ColorPrimaries string `json:"color_primaries"`
	ColorSpace     string `json:"color_space"`
	Channels       int    `json:"channels"`
	DVProfile      int    `json:"-"` // 杜比视界 Profile（如 5 / 7 / 8 / 10；0 表示非杜比视界）
	DVCompatID     int    `json:"-"` // 杜比视界基础层兼容信号 ID（如 8.1 -> 1，8.4 -> 4）
	SideData       []struct {
		Type       string `json:"side_data_type"`
		DVProfile  int    `json:"dv_profile"`
		DVCompatID int    `json:"dv_bl_signal_compatibility_id"`
	} `json:"side_data_list"`
	Tags struct {
		Title    string `json:"title"`
		Language string `json:"language"`
		Filename string `json:"filename"`
	} `json:"tags"`
	Disposition struct {
		AttachedPicture int `json:"attached_pic"`
	} `json:"disposition"`
}

type mkvPlaybackFiles struct {
	dir, video, fonts string
	effects           []model.SubtitleTrack
	chapters          []model.PlayerChapter
	audioTracks       []model.PlayerTrack
	sourceColorInfo   string // 原片色彩信令，独立于转封装后的解码色彩。
	dvLabel           string // 杜比视界展示标签（如 "Dolby Vision (Profile 8.1)"）
	live              *mkvLivePlayback
	multiAudioMP4     bool // 完整 MP4 可通过原生音轨组切换。
}

type mkvRemuxOptions struct {
	dolbyMP4Compatibility bool   // 用源 MP4 的 HDR10 或 HLG 基础层输出兼容分片。
	mpegTSInput           bool   // MPEG-TS 的 AAC 直拷贝需要转换 ADTS 封装。
	dolbyVisionMode       string // auto | hdr10
	multiAudioMode        string // auto | single
	sdrMultiAudio         bool   // SDR 显示环境下保持流式多音轨。
	sourceVideoRange      string // SDR 重试之前从初始化分片识别到的原始动态范围。
	checkHDRDisplay       bool   // 允许把不适用的 HDR 多音轨重建为 SDR。
	fastSingleAudio       bool   // 普通文件的单轨分片可使用较短的起播缓冲。
	multiAudioMP4         bool   // 多音轨 HLS 加载失败后使用完整 MP4。
	surroundMode          string // spatial | lossless | stereo
	flacMode              string // alac | aac
	liveCacheMaxBytes     int64
	bluraySelect          string // 按 MPLS 区间排除解码预卷。
	blurayPTS             string // 把裁剪后的帧映射回正片时间轴。
}

func mkvRemuxOptionsFromSettings(cfg model.AppSettings) mkvRemuxOptions {
	dvMode := strings.ToLower(strings.TrimSpace(cfg.AVDolbyVisionMode))
	if dvMode != "hdr10" {
		dvMode = "auto"
	}
	multiAudio := strings.ToLower(strings.TrimSpace(cfg.AVMultiAudioMode))
	if multiAudio != "single" {
		multiAudio = "auto"
	}
	surround := strings.ToLower(strings.TrimSpace(cfg.AVSurroundMode))
	if surround != "stereo" && surround != "lossless" {
		surround = "spatial"
	}
	flac := strings.ToLower(strings.TrimSpace(cfg.AVFlacMode))
	if flac != "aac" {
		flac = "alac"
	}
	cacheMB := cfg.AVLiveCacheLimitMB
	if cacheMB <= 0 {
		cacheMB = 1536
	}
	if cacheMB < 256 {
		cacheMB = 256
	} else if cacheMB > 8192 {
		cacheMB = 8192
	}
	return mkvRemuxOptions{
		dolbyVisionMode:   dvMode,
		multiAudioMode:    multiAudio,
		surroundMode:      surround,
		flacMode:          flac,
		liveCacheMaxBytes: int64(cacheMB) << 20,
	}
}

// formatMKVDolbyVisionLabel 生成用于实时统计面板的杜比视界 Profile 标签。
func formatMKVDolbyVisionLabel(tracks []mkvTrack, dvMode ...string) string {
	forceHDR10 := len(dvMode) > 0 && dvMode[0] == "hdr10"
	for _, tr := range tracks {
		if tr.Type != "video" || tr.Disposition.AttachedPicture != 0 || tr.DVProfile <= 0 {
			continue
		}
		if forceHDR10 && tr.DVProfile != 5 {
			return fmt.Sprintf("Dolby Vision P%d → HDR10", tr.DVProfile)
		}
		switch tr.DVProfile {
		case 5:
			return "Dolby Vision (Profile 5)"
		case 7:
			return "Dolby Vision P7 → HDR10"
		case 8:
			if tr.DVCompatID > 0 {
				return fmt.Sprintf("Dolby Vision (Profile 8.%d)", tr.DVCompatID)
			}
			return "Dolby Vision (Profile 8)"
		default:
			return fmt.Sprintf("Dolby Vision (Profile %d)", tr.DVProfile)
		}
	}
	return ""
}

// scoreAudioTrack 按用户首选音频语言评分，供 AVPlayer 原生音轨与 MKV 音轨共用。
func scoreAudioTrack(t mpvTrackItem, preferLang string) int {
	pref := strings.ToLower(strings.TrimSpace(preferLang))
	if pref == "" {
		return 0
	}
	lang := strings.ToLower(strings.TrimSpace(t.Lang))
	title := strings.ToLower(strings.TrimSpace(t.Title))
	for _, token := range strings.Split(pref, ",") {
		tok := strings.TrimSpace(token)
		if tok == "" {
			continue
		}
		if lang == tok || strings.HasPrefix(lang, tok+"-") || strings.HasPrefix(lang, tok+"_") {
			return 100
		}
		if strings.Contains(title, tok) {
			return 60
		}
	}
	return 0
}

// selectMKVAudioTrack 根据用户手动选轨记忆或首选语言确定 MKV 映射音轨，并返回完整音轨列表与 1-based 选中序号。
func selectMKVAudioTrack(tracks []mkvTrack, preferLang string, selection *model.PlaybackTrackSelection) (selectedStreamIdx int, chosenOrdinal int, list []model.PlayerTrack) {
	selectedStreamIdx = -1
	var candidates []mpvTrackItem
	var streamIndices []int
	for _, tr := range tracks {
		if tr.Type != "audio" {
			continue
		}
		id := len(list) + 1
		title := strings.TrimSpace(tr.Tags.Title)
		if title == "" {
			title = strings.TrimSpace(tr.Tags.Language)
		}
		if title == "" {
			if tr.Channels >= 6 {
				title = fmt.Sprintf("音轨 %d (%s %d.%d)", id, strings.ToUpper(tr.Codec), tr.Channels-1, 1)
			} else {
				title = fmt.Sprintf("音轨 %d (%s)", id, strings.ToUpper(tr.Codec))
			}
		}
		list = append(list, model.PlayerTrack{
			ID:    id,
			Type:  "audio",
			Title: title,
			Lang:  tr.Tags.Language,
			Codec: tr.Codec,
		})
		streamIdx := tr.Index
		candidates = append(candidates, mpvTrackItem{
			ID:    id,
			Type:  "audio",
			Title: tr.Tags.Title,
			Lang:  tr.Tags.Language,
			Codec: tr.Codec,
			Index: &streamIdx,
		})
		streamIndices = append(streamIndices, tr.Index)
	}
	if len(list) == 0 {
		return -1, 0, nil
	}
	chosenID := 1
	if selection != nil && selection.Audio != nil {
		if matched := requestedTrackID(candidates, "audio", selection.Audio); matched > 0 {
			chosenID = matched
		}
	} else if preferLang != "" {
		bestScore := 0
		for _, c := range candidates {
			if sc := scoreAudioTrack(c, preferLang); sc > bestScore {
				bestScore = sc
				chosenID = c.ID
			}
		}
	}
	list[chosenID-1].Selected = true
	return streamIndices[chosenID-1], chosenID, list
}

// mkvSharedFontDir 返回按片源地址复用的字体缓存目录，避免跳转进度或切音轨时重复提取几十 MB 字体。
func mkvSharedFontDir(cacheDir, target string) string {
	sum := sha256.Sum256([]byte(target))
	return filepath.Join(cacheDir, "mkv-fonts-"+hex.EncodeToString(sum[:8]))
}

// WarmupMediaProbe 在后台静默对即将连播的 MKV 片源执行纯 Go EBML 头部轨探并写入内存缓存，
// 使连播切集时直接以 probeMs=0 命中缓存，且不拉起任何外部子进程。
func (m *Manager) WarmupMediaProbe(ctx context.Context, target, formatHint string) {
	if m == nil || !strings.EqualFold(TargetFormatHint(target, formatHint), ".mkv") {
		return
	}
	input, remote, err := mkvInput(target)
	if err != nil {
		return
	}
	if _, ok := getCachedMKVManifest(input); ok {
		return
	}
	var sharedFonts string
	if m.cacheDir != "" {
		sharedFonts = mkvSharedFontDir(m.cacheDir, target)
	}
	if parsed, ok := probeMKVEBML(ctx, input, remote, sharedFonts); ok {
		putCachedMKVManifest(input, parsed)
	}
}

// remuxMKV 按片源能力选择分片式起播或可任意拖动的临时 MP4，兼容 MKV 与 MPEG-TS（.m2ts / .ts）。
func remuxMKV(ctx context.Context, target string, format AVPlayerFormat, cacheDir, assPath string, startSec float64,
	preferAudioLang string, selection *model.PlaybackTrackSelection, opts mkvRemuxOptions,
	mount func(string) (string, func()), onSpeedReady func(func() int64),
	onProgress func(stage string, pct int), onPlaylistReady func(string, *mkvLivePlayback) error,
) (mkvPlaybackFiles, error) {
	input, remote, err := mkvInput(target)
	if err != nil {
		return mkvPlaybackFiles{}, err
	}
	isMPEGTS := format == AVPlayerMPEGTS
	opts.mpegTSInput = isMPEGTS
	opts.checkHDRDisplay = !isMPEGTS && !opts.sdrMultiAudio
	opts.fastSingleAudio = format == AVPlayerMatroska
	ffmpeg, ffprobe := findMKVTool("ffmpeg"), findMKVTool("ffprobe")
	if ffmpeg == "" || ffprobe == "" {
		return mkvPlaybackFiles{}, fmt.Errorf("%w：视频流转封装需要安装 FFmpeg（含 ffprobe）", errAVPlayerUnsupported)
	}

	// 单独限制探测时间，长视频的多音轨优先走分片。
	budget := 30 * time.Second
	inputArgs := []string{"-protocol_whitelist", "file"}
	if remote {
		budget = 20 * time.Second
		inputArgs = []string{"-protocol_whitelist", "http,https,tcp,tls", "-user_agent", model.UserAgent()}
		if opts.multiAudioMP4 {
			// 完整 MP4 分支没有 HLS 进程的回源读超时，避免网络卡住时无限等待。
			inputArgs = append(inputArgs, "-rw_timeout", "12000000")
		}
	}
	prepare, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	demuxer := "matroska"
	if isMPEGTS {
		demuxer = "mpegts"
	}
	inputArgs = append(inputArgs, "-f", demuxer, "-i", input)

	sharedFonts := mkvSharedFontDir(cacheDir, target)
	if onProgress != nil {
		onProgress("正在解析视频轨道", 20)
	}
	probeStarted := time.Now()
	var (
		manifest mkvManifest
		probeSrc string
	)
	if isMPEGTS {
		manifest, err = probeRemuxManifest(ctx, prepare, ffprobe, inputArgs, false)
		probeSrc = "ffprobe"
	} else {
		manifest, probeSrc, err = probeMKVManifest(ctx, prepare, ffprobe, input, inputArgs, remote, sharedFonts)
	}
	if err != nil {
		return mkvPlaybackFiles{}, err
	}
	probeMs := time.Since(probeStarted).Milliseconds()
	hasASSTrack := slices.ContainsFunc(manifest.Tracks, func(track mkvTrack) bool {
		return track.Type == "subtitle" && (track.Codec == "ass" || track.Codec == "ssa")
	})
	manifest.Tracks = filterRemuxSubtitleTracks(manifest.Tracks, hasASSTrack && canRenderASS(assPath))
	hasASS, hasBitmap := false, false
	for _, track := range manifest.Tracks {
		if track.Type != "subtitle" {
			continue
		}
		if track.Codec == "ass" || track.Codec == "ssa" {
			hasASS = true
		}
		if isBitmapSubtitle(track.Codec) {
			hasBitmap = true
		}
	}
	selectedAudioIdx, chosenAudioID, audioTracks := selectMKVAudioTrack(manifest.Tracks, preferAudioLang, selection)
	doviSplit := mkvNeedsDoviSplit(manifest.Tracks) && ffmpegSupportsDoviSplit(ffmpeg)
	if opts.multiAudioMP4 && !canCacheMultiAudioMP4(manifest.Duration) {
		return mkvPlaybackFiles{}, errors.New("长视频优先使用流式分片，跳过完整 MP4 缓存")
	}
	mapAudioIdx := selectedAudioIdx
	if opts.multiAudioMP4 {
		mapAudioIdx = -1
	}
	trackArgs, err := mkvOutputArgs(manifest.Tracks, hasASS, mapAudioIdx, doviSplit, opts)
	if err != nil {
		return mkvPlaybackFiles{}, err
	}
	// 原片标签使用未覆盖的 Profile，去掉仅描述转封装结果的箭头后缀。
	sourceColorInfo, _, _ := strings.Cut(formatMKVDolbyVisionLabel(manifest.Tracks), " → ")
	if sourceColorInfo == "" && opts.sourceVideoRange != "" {
		sourceColorInfo = "HDR · " + opts.sourceVideoRange
	}
	dvLabel := formatMKVDolbyVisionLabel(manifest.Tracks, opts.dolbyVisionMode)
	if opts.sdrMultiAudio {
		// 重编码后的分片是 BT.709，解码统计不可继续显示源轨的杜比标签。
		dvLabel = ""
	}
	duration := manifest.Duration
	sourceStart := manifest.SourceStart
	if !opts.multiAudioMP4 && mount != nil && duration > 0 {
		liveStarted := time.Now()
		files, err := startMKVLive(prepare, ffmpeg, ffprobe, inputArgs, manifest.Tracks, cacheDir, sharedFonts, startSec, duration, sourceStart, selectedAudioIdx, chosenAudioID, remote, opts, mount, onSpeedReady, onProgress, onPlaylistReady)
		if err == nil {
			files.chapters = append([]model.PlayerChapter(nil), manifest.Chapters...)
			files.audioTracks = audioTracks
			files.dvLabel = dvLabel
			files.sourceColorInfo = sourceColorInfo
			// 视频直通时，分片保留源轨色彩信令，也能补充未上报色彩的 ani-rss 等片源。
			if files.sourceColorInfo == "" && !opts.sdrMultiAudio && files.live != nil {
				if videoRange := files.live.videoRange; videoRange == "PQ" || videoRange == "HLG" {
					files.sourceColorInfo = "HDR · " + videoRange
				} else {
					files.sourceColorInfo = files.live.colorInfo
				}
			}
			log.Printf("[AniKino][Player] MKV 流式起播准备：remote=%t probeSrc=%s probeMs=%d firstSegMs=%d chapters=%d audios=%d multiAudio=%t dv=%q",
				remote, probeSrc, probeMs, time.Since(liveStarted).Milliseconds(), len(files.chapters), len(files.audioTracks), files.live != nil && files.live.multiAudio, dvLabel)
		}
		return files, err
	}
	if onProgress != nil {
		onProgress("正在转封装视频", 45)
	}

	dir, err := os.MkdirTemp(cacheDir, "avplayer-mkv-")
	if err != nil {
		return mkvPlaybackFiles{}, fmt.Errorf("%w：无法创建 MKV 播放缓存", errAVPlayerUnsupported)
	}
	files := mkvPlaybackFiles{
		dir:             dir,
		video:           filepath.Join(dir, "video.mp4"),
		chapters:        append([]model.PlayerChapter(nil), manifest.Chapters...),
		audioTracks:     audioTracks,
		dvLabel:         dvLabel,
		sourceColorInfo: sourceColorInfo,
		multiAudioMP4:   opts.multiAudioMP4,
	}
	ready := false
	defer func() {
		if !ready {
			removeRemuxDir(dir)
		}
	}()

	args := []string{"-nostdin", "-v", "error", "-y"}
	var effectArgs []string
	if hasASS || hasBitmap {
		fontArgs, subtitleArgs, err := mkvEffectArgs(&files, manifest.Tracks, sharedFonts, false)
		if err != nil {
			return mkvPlaybackFiles{}, err
		}
		args = append(args, fontArgs...)
		effectArgs = subtitleArgs
	}
	args = append(args, inputArgs...)
	args = append(args, trackArgs...)
	if opts.multiAudioMP4 {
		// 在原生音轨组加载前，先让 MP4 默认音轨与本次请求一致。
		for i := range audioTracks {
			disposition := "-default"
			if i+1 == chosenAudioID {
				disposition = "+default"
			}
			args = append(args, "-disposition:a:"+strconv.Itoa(i), disposition)
		}
		if err := writeMKVMultiAudioMP4(ctx, ffmpeg, args, effectArgs, files, duration, onProgress); err != nil {
			return mkvPlaybackFiles{}, err
		}
		ready = true
		return files, nil
	}
	args = append(args, "-f", "mp4", files.video)
	args = append(args, effectArgs...)
	if err := exec.CommandContext(prepare, ffmpeg, args...).Run(); err != nil {
		return mkvPlaybackFiles{}, mkvPreparationError(ctx, prepare, "MKV 转封装失败")
	}
	if err := ctx.Err(); err != nil {
		return mkvPlaybackFiles{}, err
	}
	ready = true
	return files, nil
}

// canCacheMultiAudioMP4 仅允许已知时长的短片使用需要完整写入的兼容封装。
func canCacheMultiAudioMP4(duration float64) bool {
	return duration > 0 && duration <= 120
}

// writeMKVMultiAudioMP4 等完整索引写入后再发布，避免 AVPlayer 将未完成的文件识别成短片。
func writeMKVMultiAudioMP4(ctx context.Context, ffmpeg string, args, effects []string, files mkvPlaybackFiles,
	duration float64, onProgress func(string, int),
) error {
	const diskReserve = 2 << 30
	maxBytes := queryDiskFreeBytes(files.dir) - diskReserve
	if maxBytes <= 0 {
		return errors.New("多音轨 MP4 缓存空间不足")
	}
	args = append(args, "-nostats", "-progress", "pipe:1", "-fs", strconv.FormatInt(maxBytes, 10), "-f", "mp4", files.video)
	args = append(args, effects...)
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return mkvPreparationError(ctx, ctx, "无法读取多音轨 MP4 转封装进度")
	}
	defer stdout.Close()
	if err := cmd.Start(); err != nil {
		return mkvPreparationError(ctx, ctx, "无法启动多音轨 MP4 转封装")
	}
	lastProgress := 45
	if onProgress != nil {
		onProgress("正在封装多音轨 MP4", lastProgress)
	}
	// FFmpeg 以微秒报告输出进度，缓存仅用于当前播放会话。
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		value, ok := strings.CutPrefix(scanner.Text(), "out_time_us=")
		if !ok || duration <= 0 || onProgress == nil {
			continue
		}
		micros, err := strconv.ParseInt(value, 10, 64)
		if err == nil {
			progress := 45 + int(min(1, max(0, float64(micros)/(duration*1e6)))*30)
			if progress > lastProgress {
				lastProgress = progress
				onProgress("正在封装多音轨 MP4", progress)
			}
		}
	}
	waitErr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	// FFmpeg 到达 -fs 可能正常退出，达到上限的 MP4 不能当作完整正片播放。
	info, err := os.Stat(files.video)
	if err == nil && info.Size() >= maxBytes {
		return errors.New("多音轨 MP4 缓存空间不足")
	}
	if waitErr != nil || scanner.Err() != nil || err != nil || info.Size() == 0 {
		return mkvPreparationError(ctx, ctx, "多音轨 MP4 转封装失败")
	}
	return nil
}

// filterRemuxSubtitleTracks 保留能独立渲染的字幕，其他字幕轨不应影响视频转封装。
func filterRemuxSubtitleTracks(tracks []mkvTrack, assReady bool) []mkvTrack {
	return slices.DeleteFunc(slices.Clone(tracks), func(track mkvTrack) bool {
		if track.Type != "subtitle" {
			return false
		}
		if track.Codec == "ass" || track.Codec == "ssa" {
			return !assReady
		}
		return !isMKVStreamTextSubtitle(track.Codec) && !isBitmapSubtitle(track.Codec)
	})
}

// mkvNeedsDoviSplit 只对需要剥离增强层的杜比视界 Profile 7 查询 FFmpeg 滤镜能力。
func mkvNeedsDoviSplit(tracks []mkvTrack) bool {
	for _, track := range tracks {
		if track.Type == "video" && track.Codec == "hevc" && track.DVProfile == 7 {
			return true
		}
	}
	return false
}

// probeMKVManifest 依次尝试内存缓存、纯 Go EBML 头部解析和紧凑 ffprobe，最大限度压缩探测耗时。
func probeMKVManifest(ctx, prepare context.Context, ffprobe, target string, inputArgs []string, remote bool, sharedFontDirs ...string) (mkvManifest, string, error) {
	if cached, ok := getCachedMKVManifest(target); ok {
		return cached, "cache", nil
	}
	var sharedFontDir string
	if len(sharedFontDirs) > 0 {
		sharedFontDir = sharedFontDirs[0]
	}
	if parsed, ok := probeMKVEBML(prepare, target, remote, sharedFontDir); ok {
		putCachedMKVManifest(target, parsed)
		return parsed, "ebml", nil
	}
	manifest, err := probeRemuxManifest(ctx, prepare, ffprobe, inputArgs, remote)
	if err == nil && len(manifest.Tracks) > 0 && manifest.Duration > 0 {
		putCachedMKVManifest(target, manifest)
	}
	return manifest, "ffprobe", err
}

// probeRemuxManifest 读取 FFmpeg 转封装前需要的轨道、时长和时间轴信息。
func probeRemuxManifest(ctx, prepare context.Context, ffprobe string, inputArgs []string, remote bool) (mkvManifest, error) {
	// 先用 256 KiB / 0.2s 极速窗口探测，若缺少关键视频像素格式再以 1 MiB / 1s 兜底。
	for i, window := range [][2]string{{"262144", "200000"}, {"1000000", "1000000"}} {
		probeArgs := []string{"-v", "error", "-probesize", window[0], "-analyzeduration", window[1]}
		if remote {
			probeArgs = append(probeArgs, "-rw_timeout", "12000000")
		}
		probeArgs = append(probeArgs, "-show_chapters", "-show_entries",
			"format=start_time,duration:stream=index,codec_type,codec_name,codec_tag_string,pix_fmt,color_transfer,color_primaries,color_space,channels:stream_disposition=attached_pic:stream_tags=title,language,filename:stream_side_data=side_data_type,dv_profile,dv_bl_signal_compatibility_id:chapter=start_time:chapter_tags=title",
			"-of", "json")
		probeArgs = append(probeArgs, inputArgs...)
		info, err := exec.CommandContext(prepare, ffprobe, probeArgs...).Output()
		if err != nil {
			if i == 0 && prepare.Err() == nil {
				continue
			}
			return mkvManifest{}, mkvPreparationError(ctx, prepare, "无法读取媒体轨道信息")
		}
		var raw struct {
			Tracks []mkvTrack `json:"streams"`
			Format struct {
				Duration string `json:"duration"`
				Start    string `json:"start_time"`
			} `json:"format"`
			Chapters []struct {
				StartTime string `json:"start_time"`
				Tags      struct {
					Title string `json:"title"`
				} `json:"tags"`
			} `json:"chapters"`
		}
		if err := json.Unmarshal(info, &raw); err != nil {
			return mkvManifest{}, fmt.Errorf("%w：无法解析媒体轨道信息", errAVPlayerUnsupported)
		}
		duration, _ := strconv.ParseFloat(raw.Format.Duration, 64)
		sourceStart, _ := strconv.ParseFloat(raw.Format.Start, 64)
		needRetry := false
		if i == 0 {
			for _, tr := range raw.Tracks {
				if tr.Type == "video" && tr.Disposition.AttachedPicture == 0 && tr.PixelFormat == "" {
					needRetry = true
					break
				}
			}
		}
		if needRetry {
			continue
		}
		for i := range raw.Tracks {
			for _, sd := range raw.Tracks[i].SideData {
				if sd.DVProfile > 0 {
					raw.Tracks[i].DVProfile = sd.DVProfile
					raw.Tracks[i].DVCompatID = sd.DVCompatID
					break
				}
			}
		}
		var chapters []model.PlayerChapter
		for idx, ch := range raw.Chapters {
			sec, err := strconv.ParseFloat(strings.TrimSpace(ch.StartTime), 64)
			if err != nil || sec < 0 {
				continue
			}
			title := strings.TrimSpace(ch.Tags.Title)
			if title == "" {
				title = fmt.Sprintf("第 %d 章", idx+1)
			}
			chapters = append(chapters, model.PlayerChapter{Title: title, Time: sec})
		}
		manifest := mkvManifest{Tracks: raw.Tracks, Chapters: chapters, Duration: duration, SourceStart: sourceStart}
		return manifest, nil
	}
	return mkvManifest{}, mkvPreparationError(ctx, prepare, "无法读取媒体轨道信息")
}

// mkvEffectArgs 同次读取提取原始 ASS/SSA 事件及字体附件，并复用已提取的共享字体目录避免重复落盘。
func mkvEffectArgs(files *mkvPlaybackFiles, tracks []mkvTrack, sharedFontDir string, progressive bool) (inputs, outputs []string, err error) {
	fontDir := sharedFontDir
	if fontDir == "" {
		fontDir = filepath.Join(files.dir, "fonts")
	}
	files.fonts = fontDir
	if err := os.MkdirAll(fontDir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("%w：无法创建 MKV 字体缓存", errAVPlayerUnsupported)
	}
	touchMKVFontDir(fontDir)
	for _, track := range tracks {
		index := strconv.Itoa(track.Index)
		switch track.Type {
		case "attachment":
			ext := strings.ToLower(filepath.Ext(track.Tags.Filename))
			switch ext {
			case ".ttf", ".ttc", ".otf":
			default:
				if track.Codec != "ttf" && track.Codec != "otf" {
					continue
				}
				ext = "." + track.Codec
			}
			fontFile := filepath.Join(fontDir, "font-"+index+ext)
			// 已有缓存字体时直接复用，跳过重复 dump_attachment。
			if info, statErr := os.Stat(fontFile); statErr == nil && info.Size() > 0 {
				continue
			}
			inputs = append(inputs, "-dump_attachment:"+index, fontFile)
		case "subtitle":
			isBitmap := isBitmapSubtitle(track.Codec)
			isASS := track.Codec == "ass" || track.Codec == "ssa"
			isText := progressive && isMKVStreamTextSubtitle(track.Codec)
			if !isASS && !isBitmap && !isText {
				continue
			}
			container, ext, subCodec, effectFormat := "ass", ".ass", "copy", track.Codec
			if isBitmap {
				container, ext, subCodec, effectFormat = "matroska", ".mks", "copy", track.Codec
			} else if isText {
				container, ext, subCodec, effectFormat = "webvtt", ".vtt", "webvtt", "vtt"
			}
			file := filepath.Join(files.dir, "subtitle-"+index+ext)
			outputs = append(outputs, "-map", "0:"+index, "-c:s", subCodec, "-f", container)
			// 从中途续播时 ASS 的 ReadOrder 不从零开始；立即写出事件，避免等到 FFmpeg 退出。
			if progressive && isASS {
				outputs = append(outputs, "-ignore_readorder", "1")
			}
			if progressive {
				outputs = append(outputs, "-flush_packets", "1")
			}
			outputs = append(outputs, file)
			sourceIndex := track.Index
			files.effects = append(files.effects, model.SubtitleTrack{
				FilePath: file, Format: effectFormat, Title: track.Tags.Title, Language: track.Tags.Language, SourceIndex: &sourceIndex,
			})
		}
	}
	return inputs, outputs, nil
}

// mkvAudioCodecArgs 按音轨原编码、声道数及用户 AVPlayer 音频偏好选择最优封装/转码参数。
func mkvAudioCodecArgs(specifier string, track mkvTrack, opts mkvRemuxOptions) []string {
	if opts.mpegTSInput && track.Codec == "aac" {
		// 从 TS 复制 AAC 到 fMP4 时显式去除 ADTS 帧头，保留原始音频编码。
		return []string{"-bsf" + specifier, "aac_adtstoasc"}
	}
	switch track.Codec {
	case "aac", "alac", "ac3", "eac3":
		// 系统原生支持硬解/多声道空间音频的格式直接零拷贝封装。
		return nil
	case "flac":
		if opts.flacMode == "aac" {
			return []string{"-c" + specifier, "aac", "-b" + specifier, "256k"}
		}
		// Apple 原生支持 2.0 / 5.1 / 7.1 多声道 ALAC 无损直通。
		return []string{"-c" + specifier, "alac"}
	default:
		if opts.surroundMode == "lossless" && (track.Codec == "truehd" || track.Codec == "dts" || track.Codec == "mlp") {
			// 明确锁定声道数，避免 ALAC 自动匹配布局时将普通 7.1 降成 6.1。
			args := []string{"-c" + specifier, "alac"}
			if track.Channels > 0 {
				args = append(args, "-ac"+specifier, strconv.Itoa(min(track.Channels, 8)))
			}
			return args
		}
		if opts.surroundMode == "stereo" && track.Channels > 2 {
			return []string{"-c" + specifier, "aac", "-ac" + specifier, "2", "-b" + specifier, "256k"}
		}
		// DTS / TrueHD / Opus / Vorbis 等按声道数自适应：
		// >= 6 声道（5.1 / 7.1）转 640kbps E-AC-3 (Dolby Digital Plus 5.1) 以激活 macOS 空间音频；
		// 3~5 声道转 384kbps AAC；双声道/单声道保持 256kbps AAC。
		if track.Channels >= 6 {
			args := []string{"-c" + specifier, "eac3", "-b" + specifier, "640k"}
			if track.Channels > 6 {
				args = append(args, "-ac"+specifier, "6")
			}
			return args
		}
		if track.Channels > 2 {
			return []string{"-c" + specifier, "aac", "-b" + specifier, "384k"}
		}
		return []string{"-c" + specifier, "aac", "-b" + specifier, "256k"}
	}
}

// mkvOutputArgs 保留兼容的视频（含真杜比视界 dvh1 + dvcC/dvvC 元数据）和目标音轨，并转换可安全装入 MP4 的内封文本字幕。
// 当 selectedAudioIdx < 0 时，保留全部音轨（用于 HLS 多音频变体组无缝秒切）。
func mkvOutputArgs(tracks []mkvTrack, extractASS bool, selectedAudioIdx int, allowDoviSplit bool, remuxOpts ...mkvRemuxOptions) ([]string, error) {
	var opts mkvRemuxOptions
	if len(remuxOpts) > 0 {
		opts = remuxOpts[0]
	}
	args := []string{"-c", "copy", "-c:s", "mov_text"}
	hasVideo := false
	hasDolbyVision := false
	audioIndex := 0
	for _, track := range tracks {
		index := "0:" + strconv.Itoa(track.Index)
		switch track.Type {
		case "video":
			if track.Disposition.AttachedPicture != 0 {
				continue
			}
			// 保留原视频码流。高位深 H.264 和多画面等不兼容轨道留给 libmpv。
			if hasVideo || !supportsMKVVideo(track) {
				return nil, fmt.Errorf("%w：此 MKV 的视频轨需要 libmpv", errAVPlayerUnsupported)
			}
			hasVideo = true
			args = append(args, "-map", index)
			output := avPlayerVideoPolicy(track, opts.dolbyVisionMode, opts.dolbyMP4Compatibility, allowDoviSplit)
			args = output.appendArgs(args)
			hasDolbyVision = output.dolbyVision
		case "audio":
			if selectedAudioIdx >= 0 && track.Index != selectedAudioIdx {
				continue
			}
			args = append(args, "-map", index)
			specifier := ":a:" + strconv.Itoa(audioIndex)
			args = append(args, mkvAudioCodecArgs(specifier, track, opts)...)
			audioIndex++
		case "subtitle":
			switch track.Codec {
			case "subrip", "srt", "text", "webvtt", "vtt", "mov_text":
				args = append(args, "-map", index)
			default:
				if isBitmapSubtitle(track.Codec) {
					continue
				}
				if track.Codec == "ass" || track.Codec == "ssa" {
					if extractASS {
						continue
					}
					return nil, fmt.Errorf("%w：MKV 内封 ASS/SSA 字幕需要 libass 渲染库", errAVPlayerUnsupported)
				}
				return nil, fmt.Errorf("%w：此 MKV 的内封字幕需要 libmpv", errAVPlayerUnsupported)
			}
		}
	}
	if !hasVideo {
		return nil, fmt.Errorf("%w：MKV 没有可用于 AVPlayer 的视频轨", errAVPlayerUnsupported)
	}
	if hasDolbyVision {
		// FFmpeg 需要 -strict unofficial 才会在 fMP4/MP4 中完整写入 dvcC/dvvC 杜比视界配置盒。
		args = append(args, "-strict", "unofficial")
	}
	return args, nil
}

// supportsMKVVideo 判断是否能将压缩视频包直接交给系统解码（含 Apple Silicon 原生 AV1 硬解）。
func supportsMKVVideo(track mkvTrack) bool {
	switch track.Codec {
	case "h264":
		return track.PixelFormat == "yuv420p" || track.PixelFormat == "yuvj420p"
	case "hevc", "av1":
		return track.PixelFormat == "yuv420p" || track.PixelFormat == "yuv420p10le"
	default:
		return false
	}
}

// mkvInput 接受本地普通文件及应用已经解析并处理代理、鉴权的 HTTP 媒体地址。
func mkvInput(target string) (input string, remote bool, err error) {
	if filepath.IsAbs(target) {
		return localMKVInput(target)
	}
	parsed, err := url.Parse(target)
	if err == nil {
		switch parsed.Scheme {
		case "http", "https":
			if parsed.Host != "" {
				return target, true, nil
			}
		case "file":
			if (parsed.Host == "" || parsed.Host == "localhost") && filepath.IsAbs(parsed.Path) {
				return localMKVInput(parsed.Path)
			}
		}
	}
	return "", false, fmt.Errorf("%w：此 MKV 地址无法转封装", errAVPlayerUnsupported)
}

// localMKVInput 避免将设备、管道或目录交给 FFmpeg 作为输入。
func localMKVInput(file string) (string, bool, error) {
	if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
		return file, false, nil
	}
	return "", false, fmt.Errorf("%w：无法读取本地 MKV 文件", errAVPlayerUnsupported)
}

var (
	bundledFFmpegDirMu sync.RWMutex
	bundledFFmpegDir   string
)

// SetBundledFFmpegDir 登记应用内置 FFmpeg/ffprobe 目录，供转封装、位图字幕和进度条缩略图优先查找。
func SetBundledFFmpegDir(dir string) {
	bundledFFmpegDirMu.Lock()
	bundledFFmpegDir = strings.TrimSpace(dir)
	bundledFFmpegDirMu.Unlock()
}

func getBundledFFmpegDir() string {
	bundledFFmpegDirMu.RLock()
	defer bundledFFmpegDirMu.RUnlock()
	return bundledFFmpegDir
}

// FindFFmpegBinary 返回可用的 ffmpeg 可执行文件路径（优先应用内置目录，其次系统 PATH 与 Homebrew）。
func FindFFmpegBinary() string {
	return findMKVTool("ffmpeg")
}

// FindFFprobeBinary 返回可用的 ffprobe 可执行文件路径（优先应用内置目录，其次系统 PATH 与 Homebrew）。
func FindFFprobeBinary() string {
	return findMKVTool("ffprobe")
}

// findMKVTool 优先查找应用内置 runtime/ffmpeg 目录，再兼容终端 PATH 和 macOS 常见 Homebrew/MacPorts 目录。
func findMKVTool(name string) string {
	if dir := getBundledFFmpegDir(); dir != "" {
		candidate := filepath.Join(dir, name)
		if filepath.Ext(candidate) == "" {
			if info, err := os.Stat(candidate + ".exe"); err == nil && !info.IsDir() && info.Size() > 0 {
				return candidate + ".exe"
			}
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Size() > 0 {
			return candidate
		}
	}
	if binary, err := exec.LookPath(name); err == nil {
		return binary
	}
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/opt/local/bin"} {
		if binary, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return binary
		}
	}
	return ""
}

// mkvPreparationError 区分用户取消和准备失败，避免输出子进程报错中的签名地址及鉴权参数。
func mkvPreparationError(session, prepare context.Context, reason string) error {
	if err := session.Err(); err != nil {
		return err
	}
	if errors.Is(prepare.Err(), context.DeadlineExceeded) {
		reason = "MKV 转封装等待超时"
	}
	return fmt.Errorf("%w：%s", errAVPlayerUnsupported, reason)
}

// removeRemuxDir 清理本次生成的 MP4、字幕和字体附件，原片始终保留。
func removeRemuxDir(dir string) {
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}
