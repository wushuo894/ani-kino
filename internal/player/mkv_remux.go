package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

type mkvTrack struct {
	Index       int    `json:"index"`
	Type        string `json:"codec_type"`
	Codec       string `json:"codec_name"`
	PixelFormat string `json:"pix_fmt"`
	Tags        struct {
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
	live              *mkvLivePlayback
}

// remuxMKV 按片源能力选择分片式起播或可任意拖动的临时 MP4。
func remuxMKV(ctx context.Context, target, cacheDir, assPath string, startSec float64,
	mount func(string) (string, func()),
) (mkvPlaybackFiles, error) {
	input, remote, err := mkvInput(target)
	if err != nil {
		return mkvPlaybackFiles{}, err
	}
	ffmpeg, ffprobe := findMKVTool("ffmpeg"), findMKVTool("ffprobe")
	if ffmpeg == "" || ffprobe == "" {
		return mkvPlaybackFiles{}, fmt.Errorf("%w：MKV 转封装需要安装 FFmpeg（含 ffprobe）", errAVPlayerUnsupported)
	}

	// 临时 MP4 完成后才向 AVPlayer 发布，以便从任意位置续播。准备时间过长时交给 libmpv。
	budget := 30 * time.Second
	inputArgs := []string{"-protocol_whitelist", "file"}
	if remote {
		budget = 20 * time.Second
		inputArgs = []string{"-protocol_whitelist", "http,https,tcp,tls", "-user_agent", model.UserAgent()}
	}
	prepare, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	inputArgs = append(inputArgs, "-f", "matroska", "-i", input)

	probeArgs := append([]string{"-v", "error", "-show_entries",
		"format=start_time,duration:stream=index,codec_type,codec_name,pix_fmt:stream_disposition=attached_pic:stream_tags=title,language,filename",
		"-of", "json"}, inputArgs...)
	info, err := exec.CommandContext(prepare, ffprobe, probeArgs...).Output()
	if err != nil {
		return mkvPlaybackFiles{}, mkvPreparationError(ctx, prepare, "无法读取 MKV 轨道信息")
	}
	var manifest struct {
		Tracks []mkvTrack `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
			Start    string `json:"start_time"`
		} `json:"format"`
	}
	if err := json.Unmarshal(info, &manifest); err != nil {
		return mkvPlaybackFiles{}, fmt.Errorf("%w：无法解析 MKV 轨道信息", errAVPlayerUnsupported)
	}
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
	trackArgs, err := mkvOutputArgs(manifest.Tracks, hasASS && canRenderASS(assPath))
	if err != nil {
		return mkvPlaybackFiles{}, err
	}
	duration, _ := strconv.ParseFloat(manifest.Format.Duration, 64)
	sourceStart, _ := strconv.ParseFloat(manifest.Format.Start, 64)
	if remote && mount != nil && duration > 0 && !hasBitmap && streamableMKVTracks(manifest.Tracks) {
		return startMKVLive(prepare, ffmpeg, ffprobe, inputArgs, manifest.Tracks, cacheDir, startSec, duration, sourceStart, mount)
	}

	dir, err := os.MkdirTemp(cacheDir, "avplayer-mkv-")
	if err != nil {
		return mkvPlaybackFiles{}, fmt.Errorf("%w：无法创建 MKV 播放缓存", errAVPlayerUnsupported)
	}
	files := mkvPlaybackFiles{dir: dir, video: filepath.Join(dir, "video.mp4")}
	ready := false
	defer func() {
		if !ready {
			removeRemuxDir(dir)
		}
	}()

	args := []string{"-nostdin", "-v", "error", "-y"}
	var effectArgs []string
	if hasASS || hasBitmap {
		fontArgs, subtitleArgs, err := mkvEffectArgs(&files, manifest.Tracks, false)
		if err != nil {
			return mkvPlaybackFiles{}, err
		}
		args = append(args, fontArgs...)
		effectArgs = subtitleArgs
	}
	args = append(args, inputArgs...)
	args = append(args, trackArgs...)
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

// mkvEffectArgs 同次读取提取原始 ASS/SSA 事件及字体附件，输出文件名只使用受控的流索引。
func mkvEffectArgs(files *mkvPlaybackFiles, tracks []mkvTrack, progressive bool) (inputs, outputs []string, err error) {
	files.fonts = filepath.Join(files.dir, "fonts")
	if err := os.Mkdir(files.fonts, 0o700); err != nil {
		return nil, nil, fmt.Errorf("%w：无法创建 MKV 字体缓存", errAVPlayerUnsupported)
	}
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
			inputs = append(inputs, "-dump_attachment:"+index, filepath.Join(files.fonts, "font-"+index+ext))
		case "subtitle":
			isBitmap := isBitmapSubtitle(track.Codec)
			if track.Codec != "ass" && track.Codec != "ssa" && !isBitmap {
				continue
			}
			container, ext := "ass", ".ass"
			if isBitmap {
				container, ext = "matroska", ".mks"
			}
			file := filepath.Join(files.dir, "subtitle-"+index+ext)
			outputs = append(outputs, "-map", "0:"+index, "-c:s", "copy", "-f", container)
			if progressive {
				outputs = append(outputs, "-flush_packets", "1")
			}
			outputs = append(outputs, file)
			sourceIndex := track.Index
			files.effects = append(files.effects, model.SubtitleTrack{
				FilePath: file, Format: track.Codec, Title: track.Tags.Title, Language: track.Tags.Language, SourceIndex: &sourceIndex,
			})
		}
	}
	return inputs, outputs, nil
}

// mkvOutputArgs 保留兼容的视频和音轨，并转换可安全装入 MP4 的内封文本字幕。
func mkvOutputArgs(tracks []mkvTrack, extractASS bool) ([]string, error) {
	args := []string{"-c", "copy", "-c:s", "mov_text"}
	hasVideo := false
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
			if track.Codec == "hevc" {
				args = append(args, "-tag:v:0", "hvc1")
			}
		case "audio":
			args = append(args, "-map", index)
			specifier := ":a:" + strconv.Itoa(audioIndex)
			switch track.Codec {
			case "aac", "alac", "ac3", "eac3":
				// 系统可播放的音轨直接复制。
			case "flac":
				args = append(args, "-c"+specifier, "alac")
			default:
				args = append(args, "-c"+specifier, "aac", "-b"+specifier, "256k")
			}
			audioIndex++
		case "subtitle":
			switch track.Codec {
			case "subrip", "text", "webvtt", "mov_text":
				args = append(args, "-map", index)
			default:
				if isBitmapSubtitle(track.Codec) || (extractASS && (track.Codec == "ass" || track.Codec == "ssa")) {
					continue
				}
				return nil, fmt.Errorf("%w：此 MKV 的内封字幕需要 libmpv", errAVPlayerUnsupported)
			}
		}
	}
	if !hasVideo {
		return nil, fmt.Errorf("%w：MKV 没有可用于 AVPlayer 的视频轨", errAVPlayerUnsupported)
	}
	return args, nil
}

// supportsMKVVideo 判断是否能将压缩视频包直接交给系统解码。
func supportsMKVVideo(track mkvTrack) bool {
	switch track.Codec {
	case "h264":
		return track.PixelFormat == "yuv420p" || track.PixelFormat == "yuvj420p"
	case "hevc":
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

// findMKVTool 同时兼容终端 PATH 和 macOS 图形应用常见的 Homebrew、MacPorts 安装目录。
func findMKVTool(name string) string {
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
