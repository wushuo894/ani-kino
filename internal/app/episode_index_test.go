package app

import (
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
)

// TestPlaybackEpisodeIndex 验证浏览不展开整季，选段、播放与进度刷新复用同一个版本。
func TestPlaybackEpisodeIndex(t *testing.T) {
	var lists, parts, bookmarks atomic.Int32
	a, src := newPlaybackTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users/u/Items/show":
			io.WriteString(w, `{"Id":"show","Type":"Series","Name":"Series"}`)
		case "/Shows/show/Episodes":
			lists.Add(1)
			io.WriteString(w, `{"Items":[
                {"Id":"e1","Type":"Episode","ParentIndexNumber":1,"IndexNumber":1,"PartCount":2,"MediaSources":[{"Id":"m1"}]},
                {"Id":"e2","Type":"Episode","ParentIndexNumber":1,"IndexNumber":2,"PartCount":2,"MediaSources":[{"Id":"m2"}]}
            ]}`)
		case "/Videos/e1/AdditionalParts":
			parts.Add(1)
			io.WriteString(w, `{"Items":[{"Id":"e1b","MediaSources":[{"Id":"m1b"}]}]}`)
		case "/Users/u/Items/e1b":
			bookmarks.Add(1)
			io.WriteString(w, `{"Id":"e1b","UserData":{"PlaybackPositionTicks":420000000}}`)
		default:
			t.Errorf("不应发起请求 %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	overview, err := a.GetPlayDetail(src.ID, "show")
	if err != nil || len(overview.Episodes) != 2 || overview.PartIndex == nil || parts.Load() != 0 {
		t.Fatalf("详情应只包含首卷，集数 %d，分卷请求 %d，错误 %v", len(overview.Episodes), parts.Load(), err)
	}
	// 模拟点击选段时播放器也在取同一版本，且各调用方可以独立更新自己的结果。
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			files, err := a.GetEpisodeParts(src.ID, "show", "e1")
			if err != nil || len(files) != 2 || files[1].ID != "e1b" {
				t.Errorf("选段结果错误，卷数 %d，错误 %v", len(files), err)
				return
			}
			files[1].ID = "changed"
		})
	}
	group.Wait()
	detail, err := a.GetQuickPlayDetail(src.ID, "show", "e1b")
	if err != nil || len(detail.Episodes) != 3 || detail.Episodes[1].ID != "e1b" || detail.Episodes[2].PartGroupID != "" {
		t.Fatalf("从子卷打开时应仅展开对应分集，集数 %d，错误 %v", len(detail.Episodes), err)
	}
	// 进度上报令短缓存过期，再次播放只应补一次单集进度。
	a.expirePlaybackProgress(src.ID, "show")
	detail, err = a.playbackDetail(src.ID, "show", "e1b")
	if err != nil || len(detail.Episodes) != 3 || detail.Episodes[1].PositionSec != 42 {
		t.Fatalf("刷新子卷播放位置失败，错误 %v", err)
	}
	if lists.Load() != 1 || parts.Load() != 1 || bookmarks.Load() != 1 {
		t.Fatalf("选集、分卷、进度各应只请求一次，实际 %d/%d/%d", lists.Load(), parts.Load(), bookmarks.Load())
	}
	a.invalidatePlayDetailCache(src.ID, "show")
	if _, ok := a.cachedEpisodeIndex(src.ID, "show"); ok {
		t.Fatal("媒体库变更后不应保留旧选集")
	}
}
