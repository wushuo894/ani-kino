package player

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/subtitle"
)

// prepareMPVSubtitle 转为 libmpv 可读取的入口，原生支持的字幕继续使用原文件。
func (m *Manager) prepareMPVSubtitle(track model.SubtitleTrack) (string, error) {
	source := resolveVobSubIndex(subtitleSource(track))
	ttml := subtitle.IsTTMLFormat(nativeSubtitleFormat(track))
	address, _ := url.Parse(source)
	splitVobSub := track.CompanionURL != "" && address != nil && (address.Scheme == "http" || address.Scheme == "https")
	if !ttml && !splitVobSub {
		return source, nil
	}
	dir := filepath.Join(m.cacheDir, "subtitles")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", errors.New("无法创建字幕缓存")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if splitVobSub {
		return cacheVobSubPair(ctx, dir, source, track.CompanionURL)
	}
	raw, err := readNativeCaption(ctx, source)
	if err != nil {
		return "", err
	}
	text, err := subtitle.TTMLToSRT(raw)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(text)
	file := filepath.Join(dir, fmt.Sprintf("ttml-%x.srt", sum[:12]))
	tmp, err := os.CreateTemp(dir, ".ttml-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(text)
	closeErr := tmp.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	return file, os.Rename(tmp.Name(), file)
}

// cacheVobSubPair 将远程 IDX 和 SUB 原子发布为同名文件，供 libmpv 直接读取。
func cacheVobSubPair(ctx context.Context, parent, index, data string) (string, error) {
	sum := sha256.Sum256([]byte(index + "\x00" + data))
	dir := filepath.Join(parent, fmt.Sprintf("vobsub-%x", sum[:12]))
	idx := filepath.Join(dir, "source.idx")
	if _, err := os.Stat(idx); err == nil {
		return idx, nil
	}
	staging, err := os.MkdirTemp(parent, ".vobsub-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	if err := writeVobSubPart(ctx, index, filepath.Join(staging, "source.idx")); err != nil {
		return "", err
	}
	if err := writeVobSubPart(ctx, data, filepath.Join(staging, "source.sub")); err != nil {
		return "", err
	}
	if err := os.Rename(staging, dir); err != nil {
		if _, statErr := os.Stat(idx); statErr != nil {
			return "", err
		}
	}
	return idx, nil
}
