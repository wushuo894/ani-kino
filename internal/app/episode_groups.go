package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/scraper"
	"github.com/wushuo894/ani-kino/internal/source/local"
)

// readGroupFile 只允许作品根目录的固定文件。全库扫描复用挂载与目录清单，单部操作按需挂载。
func readGroupFile(ctx context.Context, src *model.MediaSource, dir string, fs mediafs.FS, hint *local.ScrapeHint) ([]byte, error) {
	if src == nil || dir == "" {
		return nil, errors.New("无法定位剧集目录")
	}
	const maxSize = scraper.MaxEpisodeGroupJSONSize
	var data []byte
	var err error
	if src.Type == model.SourceLocal {
		name := filepath.Join(dir, model.EpisodeGroupFilename)
		info, statErr := os.Stat(name)
		if errors.Is(statErr, os.ErrNotExist) {
			return nil, nil
		}
		if statErr != nil {
			return nil, statErr
		}
		if !info.Mode().IsRegular() || info.Size() > maxSize {
			return nil, errors.New("episodegroup.json 必须是小于等于 4 MiB 的普通文件")
		}
		f, openErr := os.Open(name)
		if openErr != nil {
			return nil, openErr
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, maxSize+1))
	} else {
		if hint != nil && hint.GroupFile.Path == "" {
			return nil, nil
		}
		if fs == nil {
			switch src.Type {
			case model.SourceSMB:
				fs, err = mediafs.NewSMB(*src)
			case model.SourceNFS:
				fs, err = mediafs.NewNFS(*src)
			case model.SourceWebDAV, model.SourceOpenList:
				fs, err = mediafs.NewHTTPFS(*src)
			default:
				return nil, errors.New("该播放源不支持读取剧集目录")
			}
			if err != nil {
				return nil, err
			}
			if closer, ok := fs.(io.Closer); ok {
				defer closer.Close()
			}
		}
		var entry mediafs.Entry
		if hint != nil {
			entry = hint.GroupFile
		} else {
			// OpenList 对缺失文件可能返回通用错误，通过目录清单区分缺失与网络异常。
			files, listErr := fs.ReadDir(ctx, dir)
			if listErr != nil {
				return nil, listErr
			}
			for _, candidate := range files {
				if strings.EqualFold(candidate.Name, model.EpisodeGroupFilename) {
					entry = candidate
					break
				}
			}
			if entry.Path == "" {
				return nil, nil
			}
		}
		if entry.IsDir || entry.Size > maxSize {
			return nil, errors.New("episodegroup.json 必须是小于等于 4 MiB 的文件")
		}
		data, err = fs.ReadFile(ctx, entry.Path)
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxSize {
		return nil, errors.New("episodegroup.json 为空或超过 4 MiB")
	}
	return data, nil
}

// resolveEpisodeGroup 优先使用手动选择的链接或 ID。没有绑定时自动发现目录文件，手动恢复默认后尊重锁定设置。
func resolveEpisodeGroup(ctx context.Context, src *model.MediaSource, item model.MediaItem, fs mediafs.FS, hint *local.ScrapeHint, manual bool) ([]byte, error) {
	if item.MediaType != model.MediaSeries {
		return nil, nil
	}
	selected := item.EpisodeGroupID
	if selected != model.LocalEpisodeGroupID && (selected != "" || manual || item.MetadataLocked) {
		return nil, nil
	}
	data, err := readGroupFile(ctx, src, item.DirPath, fs, hint)
	if err != nil {
		return nil, fmt.Errorf("读取剧集组失败：%w", err)
	}
	if data == nil && selected == model.LocalEpisodeGroupID && (manual || item.MetadataLocked) {
		return nil, errors.New("剧集目录中没有 episodegroup.json，请选择其他剧集组或恢复默认播出季")
	}
	return data, nil
}
