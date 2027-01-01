package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/source/emby"
)

// TestNativeSourceDetection 确认保存时识别功能，线路测速、后台统计和重新打开媒体库都复用已保存的结果。
func TestNativeSourceDetection(t *testing.T) {
	var probes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users":
			fmt.Fprint(w, `[{"Id":"me"}]`)
		case "/Users/me":
			fmt.Fprint(w, `{"Id":"me"}`)
		case "/Users/me/Items":
			fmt.Fprint(w, `{"TotalRecordCount":1}`)
		case "/AniKino/Capabilities":
			if probes.Add(1) == 1 {
				fmt.Fprint(w, `{"ProductName":"AniKinoServer","ProtocolVersion":1,"ServerId":"ak","UserId":"me","Features":{"HomeShelves":true,"MergedResume":true}}`)
				return
			}
			// 模拟用户编辑播放源后，该地址改为普通 Emby 服务。
			http.NotFound(w, r)
		case "/AniKino/Home/Shelves":
			fmt.Fprint(w, `[{"view":{"Id":"tv"},"items":[]}]`)
		default:
			t.Errorf("出现额外请求 %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a := openLineTestApp(t)
	a.emby = emby.NewClient(nil)
	a.registry = source.NewDefaultRegistry(a.store, a.emby, nil, nil)
	draft := model.MediaSource{Name: "Test", Type: model.SourceEmby, URL: srv.URL, APIKey: "test"}
	if results, err := a.TestSourceLines(draft); err != nil || len(results) != 1 || !results[0].OK || probes.Load() != 0 {
		t.Fatalf("线路测试异常，能力请求 %d 次，错误 %v", probes.Load(), err)
	}
	saved, err := a.SaveSource(draft)
	if err != nil || saved.Extra["aniKinoFeatures"] != "HomeShelves,MergedResume" || probes.Load() != 1 {
		t.Fatalf("未保存正确的原生功能，能力请求 %d 次，错误 %v", probes.Load(), err)
	}

	// 同步执行统计任务，保证断言前所有相关请求均已结束。
	entry := &remoteCountEntry{}
	a.remoteCounts = map[string]*remoteCountEntry{saved.ID: entry}
	provider, err := a.registry.Get(saved.Type)
	if err != nil {
		t.Fatal(err)
	}
	a.refreshRemoteSourceStats(saved, provider, nil, entry)
	list, err := a.ListSources()
	if err != nil || len(list) != 1 || list[0].ItemCount != 1 {
		t.Fatalf("读取播放源统计失败 %v", err)
	}
	shelves, err := emby.NewClient(nil).ListShelves(t.Context(), list[0], 24)
	if err != nil || len(shelves) != 1 || shelves[0].ID != "tv" || probes.Load() != 1 {
		t.Fatalf("浏览未复用播放源配置，能力请求 %d 次，错误 %v", probes.Load(), err)
	}
	edited, err := a.SaveSource(saved)
	if err != nil || probes.Load() != 2 || edited.Extra["aniKinoServerId"] != "" || edited.Extra["aniKinoFeatures"] != "" {
		t.Fatalf("重新保存后未清理旧服务的功能，能力请求 %d 次，错误 %v", probes.Load(), err)
	}
}
