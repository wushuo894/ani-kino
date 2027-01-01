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
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/scraper"
	"github.com/wushuo894/ani-kino/internal/source/local"
)

// groupReadError 只暴露错误类别，不把绝对路径、网盘地址或签名参数传到日志和界面。
func groupReadError(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return fmt.Errorf("无法读取 episodegroup.json（%s）", netproxy.DiagnosticError(err))
}

// readLocalGroupFile 从播放源配置的根目录逐层打开剧集目录，仅接受其中的普通文件。
func readLocalGroupFile(src *model.MediaSource, dir string) ([]byte, error) {
	idx := matchLocalRootIndex(dir, src.LocalPaths)
	if idx < 0 {
		return nil, errors.New("剧集目录不属于当前播放源")
	}
	base := strings.TrimSpace(src.LocalPaths[idx])
	rel, err := filepath.Rel(base, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, errors.New("剧集目录无效")
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, groupReadError(err)
	}
	defer root.Close()
	series, err := root.OpenRoot(rel)
	if err != nil {
		return nil, groupReadError(err)
	}
	defer series.Close()

	const name = model.EpisodeGroupFilename
	before, err := series.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, groupReadError(err)
	}
	if !before.Mode().IsRegular() || before.Size() > scraper.MaxEpisodeGroupJSONSize {
		return nil, errors.New("episodegroup.json 必须是小于等于 4 MiB 的普通文件，不支持符号链接")
	}
	f, err := series.Open(name)
	if err != nil {
		return nil, groupReadError(err)
	}
	defer f.Close()
	// 对已打开的文件再次确认身份，避免扫描期间替换文件造成读错版本。
	opened, err := f.Stat()
	if err != nil {
		return nil, groupReadError(err)
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return nil, errors.New("剧集组文件已变更，请重试")
	}
	data, err := io.ReadAll(io.LimitReader(f, scraper.MaxEpisodeGroupJSONSize+1))
	if err != nil {
		return nil, groupReadError(err)
	}
	return data, nil
}

// readGroupFile 只允许作品根目录的固定文件。全库扫描复用挂载与目录清单，单部操作按需挂载。
func readGroupFile(ctx context.Context, src *model.MediaSource, dir string, fs mediafs.FS, hint *local.ScrapeHint) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if src == nil || dir == "" {
		return nil, errors.New("无法定位剧集目录")
	}
	const maxSize = scraper.MaxEpisodeGroupJSONSize
	var data []byte
	var err error
	if src.Type == model.SourceLocal {
		data, err = readLocalGroupFile(src, dir)
		if err != nil || data == nil {
			return nil, err
		}
	} else {
		// 先核对来源及媒体库边界，未指定子目录的网络源继续使用其默认挂载根。
		scheme, id, _, ok := mediafs.ParseRemotePath(dir)
		if !ok || scheme != src.Type || id != src.ID || (len(src.LocalPaths) > 0 && matchLocalRootIndex(dir, src.LocalPaths) < 0) {
			return nil, errors.New("远程剧集目录不属于当前播放源")
		}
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
				return nil, groupReadError(err)
			}
			if closer, ok := fs.(io.Closer); ok {
				defer closer.Close()
			}
		}
		// 目录查询也必须使用与当前播放源一致的规范路径。
		if fs.Scheme() != src.Type || fs.Clean(dir) != dir {
			return nil, errors.New("远程剧集目录与当前挂载不匹配")
		}
		var entry mediafs.Entry
		if hint != nil {
			entry = hint.GroupFile
		} else {
			// OpenList 对缺失文件可能返回通用错误，通过目录清单区分缺失与网络异常。
			files, listErr := fs.ReadDir(ctx, dir)
			if listErr != nil {
				return nil, groupReadError(listErr)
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
		// 读取地址始终由当前挂载和目录生成，清单只负责确认文件名及大小。
		if !strings.EqualFold(entry.Name, model.EpisodeGroupFilename) {
			return nil, errors.New("远程剧集组来源不匹配")
		}
		target := fs.Join(dir, entry.Name)
		if entry.Path != target {
			return nil, errors.New("远程剧集组路径与目录不匹配")
		}
		if entry.IsDir || entry.Size > maxSize {
			return nil, errors.New("episodegroup.json 必须是小于等于 4 MiB 的文件")
		}
		data, err = fs.ReadFilePrefix(ctx, target, maxSize+1)
		if err != nil {
			return nil, groupReadError(err)
		}
	}
	if len(data) == 0 || len(data) > maxSize {
		return nil, errors.New("episodegroup.json 为空或超过 4 MiB")
	}
	return data, nil
}

// resolveEpisodeGroup 优先使用手动选择的链接或 ID。没有绑定时自动发现目录文件，手动恢复默认后尊重锁定设置。
func resolveEpisodeGroup(ctx context.Context, src *model.MediaSource, item model.MediaItem, fs mediafs.FS, hint *local.ScrapeHint, manual bool) ([]byte, error) {
	if src == nil || item.SourceID != "" && item.SourceID != src.ID {
		return nil, errors.New("作品不属于当前播放源")
	}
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
