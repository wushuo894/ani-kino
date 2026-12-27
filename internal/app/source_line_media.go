package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// verifyLineMedia 发起最小 Range 请求，确认候选线路能提供指定版本的正文。
func (a *App) verifyLineMedia(ctx context.Context, src model.MediaSource, itemID, episodeID, target string, headers map[string]string) error {
	var resp *http.Response
	var err error
	switch src.Type {
	case model.SourceWebDAV, model.SourceOpenList:
		episodes, listErr := a.store.ListLocalEpisodes(itemID)
		if listErr != nil {
			return listErr
		}
		for _, episode := range episodes {
			if episode.ID == episodeID {
				return mediafs.VerifyHTTPFile(ctx, src, episode.FilePath)
			}
		}
		return errors.New("未找到要验证的视频版本")
	default:
		if target == "" {
			return errors.New("线路未返回视频地址")
		}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if reqErr != nil {
			return reqErr
		}
		req.Header.Set("User-Agent", model.UserAgent())
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		req.Header.Set("Range", "bytes=0-0")
		proxy, skipTLS := src.ActiveLineNetworkOptions()
		resp, err = netproxy.SharedHTTPClient(proxy, skipTLS, 0).Do(req)
	}
	if err != nil {
		return err
	}
	return mediafs.CheckMediaRangeResponse(resp)
}

// verifyPlaybackLine 重新解析同一集、同一版本，再确认该线路可读取视频。
func (a *App) verifyPlaybackLine(ctx context.Context, src model.MediaSource, itemID, episodeID string) error {
	if src.Type == model.SourceWebDAV || src.Type == model.SourceOpenList {
		return a.verifyLineMedia(ctx, src, itemID, episodeID, "", nil)
	}
	provider, err := a.registry.Get(src.Type)
	if err != nil {
		return err
	}
	detail, err := provider.GetPlayDetail(ctx, src, itemID)
	if err != nil {
		return err
	}
	if detail != nil {
		for _, episode := range detail.Episodes {
			if episode.ID != episodeID {
				continue
			}
			target, headers := episode.StreamURL, episode.StreamHeaders
			if resolver, ok := a.registry.AsMediaResolve(src.Type); ok {
				resolved, resolveErr := resolver.ResolveStream(ctx, src, itemID, episodeID)
				if resolveErr == nil && resolved != nil && resolved.URL != "" {
					target = resolved.URL
					if len(resolved.Headers) > 0 {
						headers = resolved.Headers
					}
				} else if target == "" && resolveErr != nil {
					return resolveErr
				}
			}
			return a.verifyLineMedia(ctx, src, itemID, episodeID, target, headers)
		}
	}
	return fmt.Errorf("线路「%s」未返回当前视频版本", strings.TrimSpace(src.ActiveLineID))
}

// lineScanFS 在目录读取失败时验证备用线路，并让后续扫描操作复用新文件系统。
type lineScanFS struct {
	mediafs.FS
	app *App
	src model.MediaSource
}

// ReadDir 只在确实读到同一目录后切换，保留扫描已发现的索引条目。
func (s *lineScanFS) ReadDir(ctx context.Context, path string) ([]mediafs.Entry, error) {
	entries, err := s.FS.ReadDir(ctx, path)
	if err == nil {
		return entries, nil
	}
	var nextFS mediafs.FS
	var nextSource model.MediaSource
	var nextEntries []mediafs.Entry
	if s.app.recoverSourceLine(ctx, s.src, err, func(ctx context.Context, candidate model.MediaSource) error {
		var retryErr error
		nextFS, retryErr = mediafs.NewHTTPFS(candidate)
		if retryErr != nil {
			return retryErr
		}
		nextEntries, retryErr = nextFS.ReadDir(ctx, path)
		nextSource = candidate
		return retryErr
	}) {
		s.FS, s.src = nextFS, nextSource
		return nextEntries, nil
	}
	return nil, err
}
