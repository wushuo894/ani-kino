package scraper

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

// DeleteLocalMetadataResult 记录一次本地元数据清理实际删除的文件数量。
type DeleteLocalMetadataResult struct {
	DeletedNFO    int
	DeletedImages int
}

var (
	reScrapedArtworkBase = regexp.MustCompile(`(?i)^(?:poster|folder|cover|fanart\d*|backdrop|background|clearlogo|logo)$`)
	rePrefixedArtwork    = regexp.MustCompile(`(?i)-(?:poster|fanart\d*|backdrop|clearlogo|logo|thumb)$`)
	artworkImageExts     = map[string]bool{
		".jpg":  true,
		".jpeg": true,
		".png":  true,
		".webp": true,
		".avif": true,
	}
)

// isScrapedImageName 判断文件名是否明确属于刮削生成的图像文件（不误删用户其他图片或视频/字幕）。
func isScrapedImageName(fileName string) bool {
	ext := strings.ToLower(filepath.Ext(fileName))
	if !artworkImageExts[ext] {
		return false
	}
	base := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	if reScrapedArtworkBase.MatchString(base) {
		return true
	}
	return rePrefixedArtwork.MatchString(base)
}

func isPrefixedArtworkForStem(fileName, fileStem string) bool {
	if fileStem == "" {
		return false
	}
	ext := strings.ToLower(filepath.Ext(fileName))
	if !artworkImageExts[ext] {
		return false
	}
	base := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	lowBase := strings.ToLower(base)
	lowPrefix := strings.ToLower(fileStem) + "-"
	if !strings.HasPrefix(lowBase, lowPrefix) {
		return false
	}
	suffix := lowBase[len(lowPrefix):]
	return reScrapedArtworkBase.MatchString(suffix) || suffix == "thumb"
}

// DeleteLocalItemMetadata 安全删除单个本地作品磁盘上的刮削元数据（.nfo 与/或本地图像）。
// 若传入 fileStem（平铺共享目录多电影），仅删除该电影自身前缀的 .nfo 与图像，绝不影响同目录其他影片。
func DeleteLocalItemMetadata(item model.MediaItem, eps []model.EpisodeItem, fileStem string, deleteNFO, deleteImages bool) (DeleteLocalMetadataResult, error) {
	var res DeleteLocalMetadataResult
	if !deleteNFO && !deleteImages {
		return res, nil
	}
	dir := strings.TrimSpace(item.DirPath)
	if dir == "" {
		return res, fmt.Errorf("作品缺少本地目录路径")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return res, err
	}
	if !info.IsDir() {
		return res, fmt.Errorf("%s 不是有效目录", dir)
	}

	// 平铺共享目录电影：仅删除当前电影前缀的 .nfo 与前缀图像
	if stem := strings.TrimSpace(fileStem); stem != "" && item.MediaType != model.MediaSeries {
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			return res, readErr
		}
		targetNFO := strings.ToLower(stem + ".nfo")
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			full := filepath.Join(dir, name)
			if deleteNFO && strings.ToLower(name) == targetNFO {
				if os.Remove(full) == nil {
					res.DeletedNFO++
				}
				continue
			}
			if deleteImages && isPrefixedArtworkForStem(name, stem) {
				if os.Remove(full) == nil {
					res.DeletedImages++
				}
			}
		}
		return res, nil
	}

	// 收集该作品下所有视频基础名（用于精准识别单集 .nfo 与单集 -thumb 图片）
	videoStems := make(map[string]bool, len(eps))
	for _, ep := range eps {
		if ep.FilePath == "" {
			continue
		}
		base := strings.TrimSuffix(filepath.Base(ep.FilePath), filepath.Ext(ep.FilePath))
		if base != "" {
			videoStems[strings.ToLower(base)] = true
		}
	}

	walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "@eaDir" || name == "#recycle" {
					return filepath.SkipDir
				}
				// 电影目录不递归进入子目录，剧集目录允许进入季子目录
				if item.MediaType != model.MediaSeries {
					return filepath.SkipDir
				}
			}
			return nil
		}
		name := d.Name()
		ext := strings.ToLower(filepath.Ext(name))
		lowName := strings.ToLower(name)

		if deleteNFO && ext == ".nfo" {
			base := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
			if lowName == "movie.nfo" || lowName == "tvshow.nfo" || lowName == "season.nfo" || videoStems[base] {
				if os.Remove(p) == nil {
					res.DeletedNFO++
				}
			}
			return nil
		}

		if deleteImages && isScrapedImageName(name) {
			if os.Remove(p) == nil {
				res.DeletedImages++
			}
		}
		return nil
	})
	return res, walkErr
}

// DeleteLocalDirMetadata 递归安全清理指定根目录列表下的所有刮削元数据（.nfo 与/或刮削图像），绝不触碰视频与字幕。
func DeleteLocalDirMetadata(rootDirs []string, deleteNFO, deleteImages bool) (DeleteLocalMetadataResult, error) {
	var res DeleteLocalMetadataResult
	if !deleteNFO && !deleteImages {
		return res, nil
	}
	for _, root := range rootDirs {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, wErr error) error {
			if wErr != nil {
				return nil
			}
			if d.IsDir() {
				if p != root {
					name := d.Name()
					if strings.HasPrefix(name, ".") || name == "@eaDir" || name == "#recycle" {
						return filepath.SkipDir
					}
				}
				return nil
			}
			name := d.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if deleteNFO && ext == ".nfo" {
				if os.Remove(p) == nil {
					res.DeletedNFO++
				}
				return nil
			}
			if deleteImages && isScrapedImageName(name) {
				if os.Remove(p) == nil {
					res.DeletedImages++
				}
			}
			return nil
		})
	}
	return res, nil
}
