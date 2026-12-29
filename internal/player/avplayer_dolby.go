package player

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// needsAVPlayerMP4Remux 判断 HEVC MP4 是否需要兼容封装。hev1 直放可能只有音频，使用带完整解码参数的 hvc1/dvh1 分片。
func needsAVPlayerMP4Remux(track mkvTrack) bool {
	if track.Type != "video" || track.Disposition.AttachedPicture != 0 || track.Codec != "hevc" {
		return false
	}
	output := avPlayerVideoPolicy(track, "", true, true)
	return (track.CodecTag == "hev1" && supportsMKVVideo(track)) ||
		output.filter != "" || (output.dolbyVision && track.DVProfile == 5 && track.CodecTag != output.tag)
}

// prepareAVPlayerMP4 为需要兼容处理的本地和远程 MP4 生成播放分片。
func prepareAVPlayerMP4(ctx context.Context, req PlayRequest, cacheDir string,
	mount func(string) (string, func()), onSpeedReady func(func() int64), onProgress func(string, int),
	onPlaylistReady func(string, *mkvLivePlayback) error,
) (mkvPlaybackFiles, error) {
	ffprobe := findMKVTool("ffprobe")
	if ffprobe == "" {
		return mkvPlaybackFiles{}, nil
	}
	target, remote, err := mkvInput(req.TargetURL)
	if err != nil {
		return mkvPlaybackFiles{}, nil
	}
	probeTimeout := 2 * time.Second
	if remote {
		probeTimeout = 5 * time.Second
	}
	probeCtx, cancelProbe := context.WithTimeout(ctx, probeTimeout)
	input := []string{"-f", "mov", "-i", target}
	manifest, err := probeRemuxManifest(ctx, probeCtx, ffprobe, input, remote)
	cancelProbe()
	if err != nil {
		return mkvPlaybackFiles{}, ctx.Err()
	}
	for _, track := range manifest.Tracks {
		if needsAVPlayerMP4Remux(track) {
			// Profile 7 的增强层需要 FFmpeg 的 dovi_split 过滤器。
			if track.DVProfile == 7 {
				ffmpeg := findMKVTool("ffmpeg")
				if ffmpeg == "" || !ffmpegSupportsDoviSplit(ffmpeg) {
					return mkvPlaybackFiles{}, errors.New("此 Profile 7 视频需要支持 dovi_split 的 FFmpeg 才能输出 HDR10")
				}
			}
			return streamAVPlayerMP4(ctx, req, cacheDir, input, ffprobe, manifest, remote, mount, onSpeedReady, onProgress, onPlaylistReady)
		}
	}
	return mkvPlaybackFiles{}, nil
}

// streamAVPlayerMP4 只等待起播所需分片，续播和跳转沿用 Range 定位与分片重建。
func streamAVPlayerMP4(ctx context.Context, req PlayRequest, cacheDir string, input []string, ffprobe string,
	manifest mkvManifest, remote bool, mount func(string) (string, func()), onSpeedReady func(func() int64),
	onProgress func(string, int), onPlaylistReady func(string, *mkvLivePlayback) error,
) (mkvPlaybackFiles, error) {
	ffmpeg := findMKVTool("ffmpeg")
	if ffmpeg == "" {
		return mkvPlaybackFiles{}, errors.New("HEVC MP4 转封装需要安装 FFmpeg")
	}
	if mount == nil || manifest.Duration <= 0 {
		return mkvPlaybackFiles{}, errors.New("HEVC MP4 缺少可用的分片播放条件")
	}
	var tracks []mkvTrack
	for _, track := range manifest.Tracks {
		if track.Type == "video" || track.Type == "audio" || track.Type == "subtitle" && !remote {
			tracks = append(tracks, track)
		}
	}
	opts := mkvRemuxOptionsFromSettings(req.Settings)
	opts.dolbyMP4Compatibility = true
	opts.fastSingleAudio = true
	if remote {
		opts.multiAudioMode = "single"
	}
	selected, ordinal, audioTracks := selectMKVAudioTrack(tracks, req.Settings.PreferAudioLang, req.TrackSelection)
	prepare, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	// 部分 hev1 文件只在开头提供完整的 HEVC 参数。定位后的初始化片必须带上同一轨道的参数。
	openPlaylist := onPlaylistReady
	if req.StartSec > 0.5 {
		openPlaylist = func(target string, live *mkvLivePlayback) error {
			initName := "init.mp4"
			if live.multiAudio {
				initName = "init-vid.mp4"
			}
			if err := repairHEVCInit(prepare, ffmpeg, req.TargetURL, tracks, filepath.Join(filepath.Dir(live.playlist), initName)); err != nil {
				return err
			}
			if onPlaylistReady != nil {
				return onPlaylistReady(target, live)
			}
			return nil
		}
	}
	files, err := startMKVLive(prepare, ffmpeg, ffprobe, input, tracks, cacheDir, "", req.StartSec,
		manifest.Duration, manifest.SourceStart, selected, ordinal, remote, opts, mount, onSpeedReady, onProgress, openPlaylist)
	if err == nil {
		files.audioTracks, files.chapters = audioTracks, manifest.Chapters
	}
	return files, err
}

// repairHEVCInit 从影片首帧取出 HEVC 解码参数，补齐跳转后 FFmpeg 可能写出的空 hvcC。
func repairHEVCInit(ctx context.Context, ffmpeg, input string, tracks []mkvTrack, initPath string) error {
	init, err := os.ReadFile(initPath)
	if err != nil {
		return err
	}
	path, ok := hevcConfigPath(init)
	if !ok {
		return errors.New("初始化分片缺少 HEVC 配置")
	}
	if path[len(path)-1][1] > 31 {
		return nil
	}
	for _, track := range tracks {
		if !needsAVPlayerMP4Remux(track) {
			continue
		}
		reference := filepath.Join(filepath.Dir(initPath), "base-config.mp4")
		defer os.Remove(reference)
		args := []string{"-nostdin", "-v", "error", "-y", "-rw_timeout", "12000000", "-i", input,
			"-map", "0:" + strconv.Itoa(track.Index), "-c", "copy"}
		output := avPlayerVideoPolicy(track, "", true, true)
		args = output.appendArgs(args)
		if output.dolbyVision {
			args = append(args, "-strict", "unofficial")
		}
		args = append(args, "-frames:v", "1", reference)
		err := exec.CommandContext(ctx, ffmpeg, args...).Run()
		if err != nil {
			return errors.New("无法读取 HEVC 首帧解码参数")
		}
		raw, err := os.ReadFile(reference)
		if err != nil {
			return err
		}
		refPath, ok := hevcConfigPath(raw)
		if !ok || refPath[len(refPath)-1][1] <= 31 {
			return errors.New("视频缺少有效的 HEVC 解码参数")
		}
		old, ref := path[len(path)-1], refPath[len(refPath)-1]
		delta := ref[1] - old[1]
		for _, box := range path[:len(path)-1] {
			binary.BigEndian.PutUint32(init[box[0]:], uint32(box[1]+delta))
		}
		updated := bytes.Join([][]byte{init[:old[0]], raw[ref[0] : ref[0]+ref[1]], init[old[0]+old[1]:]}, nil)
		temp := initPath + ".hlg"
		defer os.Remove(temp)
		if err := os.WriteFile(temp, updated, 0o600); err != nil {
			return err
		}
		return os.Rename(temp, initPath)
	}
	return errors.New("HEVC 视频轨已失效")
}

// hevcConfigPath 记录 hvcC 及其父盒偏移，用于更新 FFmpeg 生成的普通 32 位 MP4 盒长度。
func hevcConfigPath(data []byte) ([][2]int, bool) {
	return hevcSampleBoxPath(data, "hvcC")
}

// hevcSampleBoxPath 定位 HEVC 样本描述中的指定配置盒。
func hevcSampleBoxPath(data []byte, kind string) ([][2]int, bool) {
	var walk func(int, int, [][2]int) ([][2]int, bool)
	walk = func(start, end int, parents [][2]int) ([][2]int, bool) {
		for at := start; at+8 <= end; {
			typ, size, header, ok := readMP4BoxHeader(data[at:end])
			// 修补仅处理 FFmpeg 使用的显式 32 位盒长度。
			if !ok || header != 8 || binary.BigEndian.Uint32(data[at:]) == 0 {
				break
			}
			if typ == kind {
				return append(parents, [2]int{at, size}), true
			}
			switch typ {
			case "moov", "trak", "mdia", "minf", "stbl":
			case "stsd":
				header = 16
			case "hvc1", "hev1", "dvh1", "dvhe":
				header = 86
			default:
				at += size
				continue
			}
			if path, ok := walk(at+header, at+size, append(parents, [2]int{at, size})); ok {
				return path, true
			}
			at += size
		}
		return nil, false
	}
	return walk(0, len(data), nil)
}
