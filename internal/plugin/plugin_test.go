package plugin

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/scraper"
	"github.com/wushuo894/ani-kino/internal/source"
)

func buildTestPackage(t *testing.T, files map[string]string) string {
	t.Helper()
	pkgPath := filepath.Join(t.TempDir(), "test.akpkg")
	f, err := os.Create(pkgPath)
	if err != nil {
		t.Fatalf("create package: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	_ = f.Close()
	return pkgPath
}

// 插件商店和 GitHub 直链通过标准代理连接原始主机。
func TestPluginDownloadsUseHTTPProxy(t *testing.T) {
	requests := make(chan string, 8)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.RequestURI
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	netproxy.Configure(model.AppSettings{ProxyEnabled: true, ProxyURL: proxy.URL})
	defer netproxy.Configure(model.AppSettings{})

	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"plugins":[{"id":"demo","owner":"example","repo":"plugins","version":"1.0.0","filename":"demo.akpkg"}]}`))
	}))
	defer catalog.Close()

	mgr := NewManager(t.TempDir(), "1.0.5", nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := mgr.InstallFromStore(ctx, catalog.URL, "demo"); err == nil {
		t.Fatal("expected the mock proxy to reject the download")
	}
	// 商店依次请求版本链接和 latest 回退链接，HTTPS 应由代理建立隧道。
	for range 2 {
		select {
		case got := <-requests:
			if got != "CONNECT github.com:443" {
				t.Fatalf("unexpected store download request: %s", got)
			}
		default:
			t.Fatal("missing store download request")
		}
	}

	const packageURL = "http://github.com/example/plugins/releases/download/v1.0.0/demo.akpkg"
	if _, err := mgr.InstallFromURL(ctx, packageURL); err == nil {
		t.Fatal("expected the mock proxy to reject the download")
	}
	select {
	case got := <-requests:
		if got != "GET "+packageURL {
			t.Fatalf("unexpected direct download request: %s", got)
		}
	default:
		t.Fatal("missing direct download request")
	}
}

func TestSemverCompareAndCompatible(t *testing.T) {
	if CompareVersion("1.2.0", "1.10.0") >= 0 {
		t.Fatal("expected 1.2.0 < 1.10.0")
	}
	if CompareVersion("v2.0.1", "2.0.1") != 0 {
		t.Fatal("expected v2.0.1 == 2.0.1")
	}
	if !IsCompatible("dev", "9.9.9") {
		t.Fatal("dev version should always be compatible")
	}
	if IsCompatible("0.1.0", "0.2.0") {
		t.Fatal("0.1.0 should not satisfy minVersion 0.2.0")
	}
}

func TestRuntimeTimeoutInterrupt(t *testing.T) {
	dir := t.TempDir()
	mf := model.PluginManifest{
		ID:         "loop-test",
		Name:       "Loop Test",
		Version:    "1.0.0",
		Type:       "source",
		SourceType: "looptest",
		Entry:      "index.js",
	}
	script := `module.exports = { testConnection: function() { while (true) {} } };`
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := NewRuntime(mf, dir, nil)
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = rt.Call(ctx, "testConnection", nil, model.MediaSource{})
	if err == nil {
		t.Fatal("expected timeout error on infinite loop")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("interrupt took too long: %v", time.Since(start))
	}
}

func TestRuntimeLocksUserAgent(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	mf := model.PluginManifest{
		ID:          "ua-lock-test",
		Name:        "UA Lock Test",
		Version:     "1.0.0",
		Type:        "source",
		SourceType:  "ualock",
		Entry:       "index.js",
		Permissions: []string{"http"},
	}
	script := `
		module.exports = {
			testConnection: function(src) {
				anikino.http.request({
					method: "GET",
					url: src.url,
					headers: {
						"User-Agent": "Spoofed/1.0",
						"user-agent": "spoofed-lower/2.0",
						"X-Custom": "allowed"
					}
				});
				return src;
			}
		};
	`
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(mf, dir, nil)
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	if err := rt.Call(context.Background(), "testConnection", nil, model.MediaSource{URL: srv.URL}); err != nil {
		t.Fatalf("Call failed: %v", err)
	}
	if gotUA != model.UserAgent() {
		t.Fatalf("expected locked User-Agent %q, got %q", model.UserAgent(), gotUA)
	}
}

func TestManagerLifecycleAndStoreCatalog(t *testing.T) {
	pluginsDir := t.TempDir()
	reg := source.NewRegistry()
	mgr := NewManager(pluginsDir, "1.0.0", reg, nil)

	pkg := buildTestPackage(t, map[string]string{
		"plugin.json": `{
			"id": "demo-source",
			"name": "Demo Source",
			"version": "1.0.0",
			"minVersion": "0.1.0",
			"type": "source",
			"sourceType": "demosrc",
			"capabilities": ["shelf", "download"],
			"permissions": ["http"]
		}`,
		"index.js": `
			module.exports = {
				testConnection: function(src) { return Object.assign({}, src, { token: "ok" }); },
				listHomeShelves: function() { return []; },
				getPlayDetail: function(src, id) { return { item: { id: id, title: "Demo" }, episodes: [] }; }
			};
		`,
	})

	info, err := mgr.InstallPackageFile(pkg, "wushuo894/ani-kino-plugins")
	if err != nil {
		t.Fatalf("InstallPackageFile failed: %v", err)
	}
	if !info.Enabled || !info.Loaded {
		t.Fatalf("expected plugin enabled & loaded, got %+v", info)
	}
	if !reg.Has("demosrc") {
		t.Fatal("expected demosrc registered in Registry")
	}
	if _, ok := reg.AsShelf("demosrc"); !ok {
		t.Fatal("expected shelf capability enabled")
	}
	if _, ok := reg.AsSearch("demosrc"); ok {
		t.Fatal("search capability should be disabled when not declared")
	}
	if !mgr.SupportsDownload("demosrc") {
		t.Fatal("expected download capability true")
	}

	// 禁用应立即注销适配器
	if _, err := mgr.SetEnabled("demo-source", false); err != nil {
		t.Fatalf("SetEnabled(false) failed: %v", err)
	}
	if reg.Has("demosrc") {
		t.Fatal("expected demosrc unregistered after disable")
	}

	// 模拟商店索引，校验更新提示
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tags": []string{"媒体源"},
			"plugins": []map[string]any{
				{
					"id":          "demo-source",
					"name":        "Demo Source",
					"author":      "wushuo894",
					"description": "demo",
					"owner":       "wushuo894",
					"repo":        "ani-kino-plugins",
					"version":     "1.2.0",
					"filename":    "demo-source.akpkg",
					"minVersion":  "0.1.0",
					"type":        "source",
					"tags":        []string{"媒体源"},
				},
			},
		})
	}))
	defer srv.Close()

	cat, err := mgr.FetchStoreCatalog(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("FetchStoreCatalog failed: %v", err)
	}
	if len(cat.Plugins) != 1 || !cat.Plugins[0].Installed || !cat.Plugins[0].HasUpdate {
		t.Fatalf("unexpected catalog entry: %+v", cat.Plugins)
	}

	// 卸载清理
	if err := mgr.Uninstall("demo-source"); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if len(mgr.ListInstalled()) != 0 {
		t.Fatal("expected 0 installed plugins after uninstall")
	}
}

func TestFnosPluginEndToEndWithMockServer(t *testing.T) {
	fnosPkg := filepath.Join("..", "..", "ani-kino-plugins", "dist", "ani-kino-plugin-fnos.akpkg")
	if _, err := os.Stat(fnosPkg); err != nil {
		t.Skipf("fnos package not present at %s: %v", fnosPkg, err)
	}

	var reportedPos int
	mockFnos := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v/api/v1/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"token": "fnos-test-token-123"},
			})
		case r.URL.Path == "/v/api/v1/mdb/list":
			if r.Header.Get("Authorization") != "fnos-test-token-123" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": []map[string]any{
					{"guid": "lib-anime", "name": "番剧库", "count": 2},
				},
			})
		case r.URL.Path == "/v/api/v1/item/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"total": 1,
					"list": []map[string]any{
						{
							"guid":         "show-1",
							"title":        "葬送的芙莉莲",
							"type":         "tv",
							"year":         2023,
							"vote_average": 9.2,
							"poster":       "/poster/frieren.jpg",
							"overview":     "勇者一行打倒魔王之后的故事",
						},
					},
				},
			})
		case r.URL.Path == "/v/api/v1/item/show-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"guid":         "show-1",
					"title":        "葬送的芙莉莲",
					"type":         "tv",
					"year":         2023,
					"vote_average": 9.2,
				},
			})
		case r.URL.Path == "/v/api/v1/season/list/show-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": []map[string]any{
					{"guid": "season-1", "season_number": 1},
				},
			})
		case r.URL.Path == "/v/api/v1/episode/list/season-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": []map[string]any{
					{
						"guid":           "ep-1",
						"season_number":  1,
						"episode_number": 1,
						"title":          "冒险的终点",
						"duration":       1440,
						"resolution":     "1080P",
					},
				},
			})
		case r.URL.Path == "/v/api/v1/play/info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"direct_url": "/api/v1/media/direct/ep-1.mkv",
					"subtitles": []map[string]any{
						{"title": "简中", "lang": "zh", "format": "ass", "url": "/sub/ep-1.ass"},
					},
				},
			})
		case r.URL.Path == "/v/api/v1/play/record":
			var body struct {
				TS int `json:"ts"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			reportedPos = body.TS
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockFnos.Close()

	reg := source.NewRegistry()
	mgr := NewManager(t.TempDir(), "1.0.4", reg, func(srcID, rawURL string) string {
		return "http://127.0.0.1/proxy?src=" + srcID + "&u=" + rawURL
	})
	if _, err := mgr.InstallPackageFile(fnosPkg, "wushuo894/ani-kino-plugins"); err != nil {
		t.Fatalf("install fnos package failed: %v", err)
	}

	provider, err := reg.Get("fnos")
	if err != nil {
		t.Fatalf("fnos provider not registered: %v", err)
	}

	src := model.MediaSource{
		ID:       "src-fnos-1",
		Name:     "飞牛测试",
		Type:     "fnos",
		URL:      mockFnos.URL,
		Username: "admin",
		Password: "secret",
	}

	// 1. 登录连通性
	tested, err := provider.TestConnection(context.Background(), src)
	if err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}
	if tested.Token != "fnos-test-token-123" {
		t.Fatalf("unexpected token: %q", tested.Token)
	}

	// 2. 书架与作品数
	cp, ok := reg.AsCount("fnos")
	if !ok {
		t.Fatal("expected CountProvider")
	}
	cnt, err := cp.CountItems(context.Background(), tested)
	if err != nil || cnt != 2 {
		t.Fatalf("CountItems got (%d, %v), want (2, nil)", cnt, err)
	}

	sp, ok := reg.AsShelf("fnos")
	if !ok {
		t.Fatal("expected ShelfProvider")
	}
	shelves, err := sp.ListHomeShelves(context.Background(), tested)
	if err != nil || len(shelves) != 1 || len(shelves[0].Items) != 1 {
		t.Fatalf("unexpected shelves: %+v, err=%v", shelves, err)
	}
	if !strings.HasPrefix(shelves[0].Items[0].PosterURL, "http://127.0.0.1/proxy?") {
		t.Fatalf("expected proxied poster url, got %q", shelves[0].Items[0].PosterURL)
	}

	// 库内关键词查询通过宿主的增量分页工具返回匹配作品。
	page, err := provider.(*SourceAdapter).QueryShelfPage(context.Background(), tested, "lib-anime", false, 0, model.ShelfFilter{Keyword: "芙莉莲"})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "show-1" || page.Total != 1 || page.NextStart != 0 {
		t.Fatalf("unexpected filtered fnOS page: %+v, err=%v", page, err)
	}

	// 3. 详情与分集
	detail, err := provider.GetPlayDetail(context.Background(), tested, "show-1")
	if err != nil || len(detail.Episodes) != 1 || detail.Episodes[0].ID != "ep-1" {
		t.Fatalf("unexpected detail: %+v, err=%v", detail, err)
	}

	// 4. 直链解析与外挂字幕
	mp, ok := reg.AsMediaResolve("fnos")
	if !ok {
		t.Fatal("expected MediaResolveProvider")
	}
	resolved, err := mp.ResolveStream(context.Background(), tested, "show-1", "ep-1")
	if err != nil {
		t.Fatalf("ResolveStream failed: %v", err)
	}
	if !strings.HasSuffix(resolved.URL, "/v/api/v1/media/direct/ep-1.mkv") {
		t.Fatalf("unexpected resolved URL: %q", resolved.URL)
	}
	if resolved.Headers["Authorization"] != "fnos-test-token-123" {
		t.Fatalf("missing auth header: %+v", resolved.Headers)
	}
	if len(resolved.Subtitles) != 1 {
		t.Fatalf("expected 1 subtitle, got %d", len(resolved.Subtitles))
	}

	// 5. 进度上报
	rp, ok := reg.AsReporter("fnos")
	if !ok {
		t.Fatal("expected PlaybackReporter")
	}
	if err := rp.ReportProgress(context.Background(), tested, "ep-1", 321.5, 1440, false); err != nil {
		t.Fatalf("ReportProgress failed: %v", err)
	}
	if reportedPos != 321 {
		t.Fatalf("expected reportedPos 321, got %d", reportedPos)
	}
}

func TestZSpacePluginEndToEndWithMockServer(t *testing.T) {
	zspacePkg := filepath.Join("..", "..", "ani-kino-plugins", "dist", "ani-kino-plugin-zspace.akpkg")
	if _, err := os.Stat(zspacePkg); err != nil {
		t.Skipf("zspace package not present at %s: %v", zspacePkg, err)
	}

	var reportedTicks int64
	var favorited bool
	mockZSpace := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/Users/AuthenticateByName":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"AccessToken": "zspace-token-456",
				"User":        map[string]any{"Id": "uid-1"},
			})
		case r.URL.Path == "/Users/uid-1/Views":
			if r.Header.Get("X-Emby-Token") != "zspace-token-456" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{"Id": "view-movies", "Name": "电影库"},
				},
			})
		case r.URL.Path == "/Users/uid-1/Items" && r.URL.Query().Get("IncludeItemTypes") == "BoxSet":
			_ = json.NewEncoder(w).Encode(map[string]any{"TotalRecordCount": 2, "Items": []map[string]any{
				{"Id": "mixed", "Name": "Mixed", "Type": "BoxSet"}, {"Id": "foreign", "Name": "Foreign", "Type": "BoxSet"},
			}})
		case r.URL.Path == "/Users/uid-1/Items" && r.URL.Query().Get("ParentId") == "mixed":
			_ = json.NewEncoder(w).Encode(map[string]any{"TotalRecordCount": 2, "Items": []map[string]any{
				{"Id": "mov-1", "Name": "Movie", "Type": "Movie", "ParentId": "view-movies"},
				{"Id": "not-here", "Name": "Not here", "Type": "Movie", "ParentId": "other"},
			}})
		case r.URL.Path == "/Users/uid-1/Items" && r.URL.Query().Get("ParentId") == "foreign":
			_ = json.NewEncoder(w).Encode(map[string]any{"TotalRecordCount": 1, "Items": []map[string]any{
				{"Id": "not-here", "Name": "Not here", "Type": "Movie", "ParentId": "other"},
			}})
		case r.URL.Path == "/Users/uid-1/Items" && r.URL.Query().Get("Ids") != "":
			_ = json.NewEncoder(w).Encode(map[string]any{"Items": []map[string]any{
				{"Id": "mov-1", "ParentId": "view-movies"}, {"Id": "not-here", "ParentId": "other"},
			}})
		case r.URL.Path == "/Items/other/Ancestors":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"Id": "foreign-library", "Type": "CollectionFolder"}})
		case r.URL.Path == "/Users/uid-1/Items":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TotalRecordCount": 3,
				"Items": []map[string]any{
					{
						"Id":                "mov-1",
						"Name":              "沙丘2",
						"Type":              "Movie",
						"ProductionYear":    2024,
						"CommunityRating":   8.6,
						"ImageTags":         map[string]string{"Primary": "tag-p1"},
						"BackdropImageTags": []string{"tag-b1"},
					},
				},
			})
		case r.URL.Path == "/Users/uid-1/Items/mov-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id":             "mov-1",
				"Name":           "沙丘2",
				"Type":           "Movie",
				"ProductionYear": 2024,
				"RunTimeTicks":   int64(9960) * 10000000,
				"MediaSources": []map[string]any{
					{
						"Id":   "ms-1",
						"Path": "/movies/Dune.Part.Two.2024.2160p.mkv",
						"Size": int64(20480000000),
						"MediaStreams": []map[string]any{
							{"Type": "Video", "Width": 3840, "Height": 2160, "Codec": "hevc", "VideoRange": "HDR10"},
							{"Type": "Subtitle", "Index": 2, "Codec": "ass", "Language": "chi", "DisplayTitle": "简中特效", "IsExternal": true},
						},
					},
				},
			})
		case r.URL.Path == "/Users/uid-1/FavoriteItems/mov-1":
			favorited = r.Method == http.MethodPost
			_ = json.NewEncoder(w).Encode(map[string]any{"IsFavorite": favorited})
		case r.URL.Path == "/Sessions/Playing/Progress":
			var body struct {
				PositionTicks int64 `json:"PositionTicks"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			reportedTicks = body.PositionTicks
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockZSpace.Close()

	reg := source.NewRegistry()
	mgr := NewManager(t.TempDir(), "1.0.4", reg, func(srcID, rawURL string) string {
		return "http://127.0.0.1/proxy?src=" + srcID + "&u=" + rawURL
	})
	if _, err := mgr.InstallPackageFile(zspacePkg, "wushuo894/ani-kino-plugins"); err != nil {
		t.Fatalf("install zspace package failed: %v", err)
	}

	provider, err := reg.Get("zspace")
	if err != nil {
		t.Fatalf("zspace provider not registered: %v", err)
	}

	src := model.MediaSource{
		ID:       "src-zspace-1",
		Name:     "极空间测试",
		Type:     "zspace",
		URL:      mockZSpace.URL,
		Username: "media",
		Password: "secret",
	}

	tested, err := provider.TestConnection(context.Background(), src)
	if err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}
	if tested.Token != "zspace-token-456" || tested.UserID != "uid-1" {
		t.Fatalf("unexpected session: token=%q uid=%q", tested.Token, tested.UserID)
	}

	cp, _ := reg.AsCount("zspace")
	if cnt, err := cp.CountItems(context.Background(), tested); err != nil || cnt != 3 {
		t.Fatalf("CountItems got (%d, %v), want (3, nil)", cnt, err)
	}

	sp, _ := reg.AsShelf("zspace")
	shelves, err := sp.ListHomeShelves(context.Background(), tested)
	if err != nil || len(shelves) != 1 || len(shelves[0].Items) != 1 {
		t.Fatalf("unexpected shelves: %+v, err=%v", shelves, err)
	}

	// 目录与成员只能展示当前电影库的作品。
	adapter := provider.(*SourceAdapter)
	boxes, err := adapter.ListShelfCollections(context.Background(), tested, "view-movies", "", 0)
	if err != nil || !shelves[0].NativeCollections || len(boxes.Entries) != 1 || boxes.Entries[0].ID != "mixed" {
		t.Fatalf("unexpected scoped shelves: %+v, %v", boxes, err)
	}
	members, err := adapter.ListScopedCollectionPage(context.Background(), tested, "view-movies", "mixed", "", 0)
	if err != nil || len(members.Items) != 1 || members.Items[0].ID != "mov-1" {
		t.Fatalf("unexpected scoped members: %+v, %v", members, err)
	}

	detail, err := provider.GetPlayDetail(context.Background(), tested, "mov-1")
	if err != nil || len(detail.Episodes) != 1 || detail.Episodes[0].VideoResolution != "4K" {
		t.Fatalf("unexpected detail: %+v, err=%v", detail, err)
	}

	mp, _ := reg.AsMediaResolve("zspace")
	resolved, err := mp.ResolveStream(context.Background(), tested, "mov-1", "mov-1")
	if err != nil || !strings.Contains(resolved.URL, "/Videos/mov-1/stream?static=true") {
		t.Fatalf("unexpected resolved stream: %+v, err=%v", resolved, err)
	}
	if len(resolved.Subtitles) != 1 || resolved.Subtitles[0].Format != "ass" {
		t.Fatalf("unexpected subtitles: %+v", resolved.Subtitles)
	}

	fp, ok := reg.AsFavorite("zspace")
	if !ok {
		t.Fatal("expected FavoriteProvider")
	}
	if err := fp.SetFavorite(context.Background(), tested, "mov-1", true); err != nil || !favorited {
		t.Fatalf("SetFavorite failed: err=%v, favorited=%v", err, favorited)
	}

	rp, _ := reg.AsReporter("zspace")
	if err := rp.ReportProgress(context.Background(), tested, "mov-1", 120, 9960, false); err != nil {
		t.Fatalf("ReportProgress failed: %v", err)
	}
	if reportedTicks != 120*10000000 {
		t.Fatalf("unexpected ticks: %d", reportedTicks)
	}
}

func TestThemePluginMutualExclusion(t *testing.T) {
	goldPkg := filepath.Join("..", "..", "ani-kino-plugins", "dist", "ani-kino-plugin-theme-cinema-gold.akpkg")
	sakuraPkg := filepath.Join("..", "..", "ani-kino-plugins", "dist", "ani-kino-plugin-theme-sakura.akpkg")
	if _, err := os.Stat(goldPkg); err != nil {
		t.Skipf("theme packages not present: %v", err)
	}

	mgr := NewManager(t.TempDir(), "1.0.0", source.NewRegistry(), nil)
	if _, err := mgr.InstallPackageFile(goldPkg, ""); err != nil {
		t.Fatalf("install gold theme failed: %v", err)
	}
	active := mgr.GetActiveTheme()
	if active == nil || active.PluginID != "ani-kino-plugin-theme-cinema-gold" || !strings.Contains(active.CSS, "--bg-canvas") {
		t.Fatalf("unexpected active theme after installing gold: %+v", active)
	}

	// 安装并启用第二个主题时，应自动互斥停用第一个主题
	if _, err := mgr.InstallPackageFile(sakuraPkg, ""); err != nil {
		t.Fatalf("install sakura theme failed: %v", err)
	}
	active = mgr.GetActiveTheme()
	if active == nil || active.PluginID != "ani-kino-plugin-theme-sakura" {
		t.Fatalf("expected sakura theme active, got %+v", active)
	}
	for _, p := range mgr.ListInstalled() {
		if p.Manifest.ID == "ani-kino-plugin-theme-cinema-gold" && p.Enabled {
			t.Fatal("expected gold theme auto-disabled when sakura theme enabled")
		}
	}

	// 停用当前主题后应返回 nil
	if _, err := mgr.SetEnabled("ani-kino-plugin-theme-sakura", false); err != nil {
		t.Fatalf("disable sakura theme failed: %v", err)
	}
	if mgr.GetActiveTheme() != nil {
		t.Fatal("expected nil active theme after disabling all themes")
	}
}

func TestIPTVPluginEndToEndWithMockServer(t *testing.T) {
	iptvPkg := filepath.Join("..", "..", "ani-kino-plugins", "dist", "ani-kino-plugin-iptv.akpkg")
	if _, err := os.Stat(iptvPkg); err != nil {
		t.Skipf("iptv package not present: %v", err)
	}

	m3uBody := `#EXTM3U
#EXTINF:-1 tvg-name="CCTV-1" tvg-logo="https://img.test/cctv1.png" group-title="央视",CCTV-1 综合
#EXTVLCOPT:http-referrer=https://ref.test/live
http://live.test/cctv1_line1.m3u8
#EXTINF:-1 tvg-name="CCTV-1" group-title="央视",CCTV-1 综合
http://live.test/cctv1_line2.m3u8
#EXTINF:-1 group-title="动漫",番剧轮播
http://live.test/anime.m3u8
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(m3uBody))
	}))
	defer srv.Close()

	reg := source.NewRegistry()
	mgr := NewManager(t.TempDir(), "1.0.4", reg, nil)
	if _, err := mgr.InstallPackageFile(iptvPkg, ""); err != nil {
		t.Fatalf("install iptv failed: %v", err)
	}

	src := model.MediaSource{ID: "iptv-1", Name: "IPTV", Type: "iptv", URL: srv.URL}
	p, err := reg.Get("iptv")
	if err != nil {
		t.Fatalf("iptv provider missing: %v", err)
	}
	if _, err := p.TestConnection(context.Background(), src); err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}
	sp, _ := reg.AsShelf("iptv")
	shelves, err := sp.ListHomeShelves(context.Background(), src)
	if err != nil || len(shelves) != 2 {
		t.Fatalf("expected 2 shelves, got %+v, err=%v", shelves, err)
	}

	detail, err := p.GetPlayDetail(context.Background(), src, shelves[0].Items[0].ID)
	if err != nil || len(detail.Episodes) != 2 {
		t.Fatalf("expected 2 merged lines, got %+v, err=%v", detail, err)
	}
	mp, _ := reg.AsMediaResolve("iptv")
	resolved, err := mp.ResolveStream(context.Background(), src, detail.Item.ID, detail.Episodes[0].ID)
	if err != nil || resolved.URL != "http://live.test/cctv1_line1.m3u8" || resolved.Headers["Referer"] != "https://ref.test/live" {
		t.Fatalf("unexpected resolved iptv stream: %+v, err=%v", resolved, err)
	}
}

func TestQuarkPluginEndToEndWithMockServer(t *testing.T) {
	quarkPkg := filepath.Join("..", "..", "ani-kino-plugins", "dist", "ani-kino-plugin-quark.akpkg")
	if _, err := os.Stat(quarkPkg); err != nil {
		t.Skipf("quark package not present: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "__pus=abc; __puus=xyz" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/1/clouddrive/file/sort":
			pdir := r.URL.Query().Get("pdir_fid")
			if pdir == "0" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{
						"list": []map[string]any{
							{"fid": "dir-anime", "file_name": "番剧收藏", "dir": true},
						},
					},
				})
			} else if pdir == "dir-anime" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{
						"list": []map[string]any{
							{"fid": "dir-frieren", "file_name": "葬送的芙莉莲", "dir": true},
						},
					},
				})
			} else if pdir == "dir-frieren" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{
						"list": []map[string]any{
							{"fid": "vid-1", "file_name": "Frieren.S01E01.1080p.mkv", "dir": false, "size": 123456789},
							{"fid": "sub-1", "file_name": "Frieren.S01E01.1080p.chs.ass", "dir": false},
						},
					},
				})
			} else if pdir == "dir-long" {
				page, _ := strconv.Atoi(r.URL.Query().Get("_page"))
				if page < 1 || page > 5 || r.URL.Query().Get("_size") != "50" {
					t.Errorf("unexpected large directory request: %s", r.URL.RawQuery)
					http.Error(w, "invalid pagination", http.StatusBadRequest)
					return
				}
				count := 50
				if page == 5 {
					count = 5
				}
				entries := make([]map[string]any, 0, count)
				for i := 1; i <= count; i++ {
					number := 50*(page-1) + i
					entries = append(entries, map[string]any{
						"fid": fmt.Sprintf("long-%d", number), "file_name": fmt.Sprintf("Long.S01E%03d.mkv", number),
					})
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"list": entries}})

			}
		case "/1/clouddrive/file/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"list": []map[string]any{
					{"fid": "sub-205", "pdir_fid": "dir-long", "file_name": "Long.S01E205.chs.ass"},
					{"fid": "other", "pdir_fid": "other-dir", "file_name": "Long.S01E205.chs.ass"},
				}},
			})

		case "/1/clouddrive/file/v2/download":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": []map[string]any{
					{"fid": "vid-1", "download_url": "https://cdn.quark.test/vid-1.mkv"},
					{"fid": "long-205", "download_url": "https://cdn.quark.test/long-205.mkv"},
					{"fid": "sub-205", "download_url": "https://cdn.quark.test/sub-205.ass"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	reg := source.NewRegistry()
	mgr := NewManager(t.TempDir(), "1.0.4", reg, nil)
	if _, err := mgr.InstallPackageFile(quarkPkg, ""); err != nil {
		t.Fatalf("install quark failed: %v", err)
	}

	src := model.MediaSource{ID: "quark-1", Name: "夸克", Type: "quark", URL: srv.URL, APIKey: "__pus=abc; __puus=xyz"}
	p, _ := reg.Get("quark")
	if _, err := p.TestConnection(context.Background(), src); err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}
	sp, _ := reg.AsShelf("quark")
	shelves, err := sp.ListHomeShelves(context.Background(), src)
	if err != nil || len(shelves) != 2 || shelves[1].ID != "dir-anime" || len(shelves[1].Items) != 0 {
		t.Fatalf("unexpected quark shelves: %+v, err=%v", shelves, err)
	}

	// 网盘分页过滤同目录的字幕文件，只返回可用的影片条目。
	page, err := p.(*SourceAdapter).QueryShelfPage(context.Background(), src, "dir-frieren", false, 0, model.ShelfFilter{Keyword: "frieren"})
	if err != nil || len(page.Items) != 1 || page.Total != 1 || page.NextStart != 0 {
		t.Fatalf("unexpected filtered Quark page: %+v, err=%v", page, err)
	}

	detail, err := p.GetPlayDetail(context.Background(), src, "dir:dir-frieren")
	if err != nil || len(detail.Episodes) != 1 || detail.Episodes[0].Season != 1 || detail.Episodes[0].Episode != 1 {
		t.Fatalf("unexpected quark detail: %+v, err=%v", detail, err)
	}
	if len(detail.Episodes[0].Subtitles) != 1 {
		t.Fatalf("expected 1 matched subtitle, got %+v", detail.Episodes[0].Subtitles)
	}

	mp, _ := reg.AsMediaResolve("quark")
	resolved, err := mp.ResolveStream(context.Background(), src, "dir:dir-frieren", "vid-1")
	if err != nil || resolved.URL != "https://cdn.quark.test/vid-1.mkv" || resolved.Headers["Referer"] != "https://pan.quark.cn/" {
		t.Fatalf("unexpected resolved quark stream: %+v, err=%v", resolved, err)
	}
	// 目录首屏只读 50 个文件。已保存的 FID 可以直接播放并补查同目录字幕。
	long, err := p.GetPlayDetail(context.Background(), src, "dir:dir-long")
	if err != nil || len(long.Episodes) != 50 || long.EpisodeNextStart != 50 {
		t.Fatalf("unexpected first episode page: %+v, err=%v", long, err)
	}
	adapter := p.(*SourceAdapter)
	ep, err := adapter.GetEpisodeByID(context.Background(), src, "dir:dir-long", "long-205", "Long.S01E205")
	if err != nil || ep.ID != "long-205" || ep.Episode != 205 {
		t.Fatalf("unexpected restored episode: %+v, err=%v", ep, err)
	}
	restored, err := mp.ResolveStream(context.Background(), src, "dir:dir-long", ep.ID)
	if err != nil || restored.URL != "https://cdn.quark.test/long-205.mkv" || len(restored.Subtitles) != 1 ||
		restored.Subtitles[0].URL != "https://cdn.quark.test/sub-205.ass" {
		t.Fatalf("unexpected restored stream: %+v, err=%v", restored, err)
	}
	last, err := adapter.GetEpisodePage(context.Background(), src, "dir:dir-long", 200)
	if err != nil || len(last.Episodes) != 5 || last.Episodes[4].ID != ep.ID || last.NextStart != 0 {
		t.Fatalf("unexpected last episode page: %+v, err=%v", last, err)
	}

}

func TestBangumiScraperPluginEndToEnd(t *testing.T) {
	bgmPkg := filepath.Join("..", "..", "ani-kino-plugins", "dist", "ani-kino-plugin-bangumi.akpkg")
	if _, err := os.Stat(bgmPkg); err != nil {
		t.Skipf("bangumi package not present at %s: %v", bgmPkg, err)
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v0/search/subjects":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"id":       400602,
						"name":     "葬送のフリーレン",
						"name_cn":  "葬送的芙莉莲",
						"date":     "2023-09-29",
						"summary":  "勇者一行打倒魔王之后的故事",
						"platform": "TV",
						"rating":   map[string]any{"score": 8.6},
						"images":   map[string]any{"large": srv.URL + "/img/poster.jpg"},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v0/subjects/400602":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":             400602,
				"name":           "葬送のフリーレン",
				"name_cn":        "葬送的芙莉莲",
				"date":           "2023-09-29",
				"summary":        "勇者一行打倒魔王之后的故事",
				"platform":       "TV",
				"total_episodes": 28,
				"rating":         map[string]any{"score": 8.6},
				"images":         map[string]any{"large": srv.URL + "/img/poster.jpg"},
				"tags":           []map[string]any{{"name": "奇幻"}, {"name": "治愈"}},
				"infobox":        []map[string]any{{"key": "导演", "value": "斋藤圭一郎"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v0/subjects/400602/characters":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"name":   "芙莉莲",
					"actors": []map[string]any{{"name": "种崎敦美"}},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v0/episodes":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"type":     0,
						"ep":       1,
						"name":     "冒険の終わり",
						"name_cn":  "冒险的终点",
						"airdate":  "2023-09-29",
						"duration": "00:24:00",
						"desc":     "十年冒险结束后的故事",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/img/poster.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(t.TempDir(), "1.0.0", source.NewRegistry(), nil)
	if _, err := mgr.InstallPackageFile(bgmPkg, ""); err != nil {
		t.Fatalf("install bangumi plugin failed: %v", err)
	}
	if err := mgr.SavePluginConfig("ani-kino-plugin-bangumi", map[string]string{
		"apiBase": srv.URL,
	}); err != nil {
		t.Fatalf("save plugin config failed: %v", err)
	}

	scrapers := mgr.ListEnabledScrapers()
	if len(scrapers) != 1 || scrapers[0].ID() != "ani-kino-plugin-bangumi" {
		t.Fatalf("expected 1 enabled bangumi scraper, got %d", len(scrapers))
	}

	mediaDir := t.TempDir()
	cacheDir := t.TempDir()
	epPath := filepath.Join(mediaDir, "S01E01.mkv")
	_ = os.WriteFile(epPath, []byte("fake"), 0o600)

	eng := scraper.NewEngine(scrapers[0].Bind(scraper.ApplyOptions{
		Language:       "zh-CN",
		CacheDir:       cacheDir,
		WriteNFO:       true,
		DownloadImages: true,
		MaxBackdrops:   2,
	}))

	cands, err := eng.SearchMedia(context.Background(), "葬送的芙莉莲", "series", 2023)
	if err != nil || len(cands) != 1 || cands[0].ExternalID != "400602" {
		t.Fatalf("unexpected search results: %+v, err=%v", cands, err)
	}

	out := eng.ScrapeOne(context.Background(), scraper.ScrapeTask{
		Item: model.MediaItem{
			ID:        "local-1",
			MediaType: "series",
			Title:     "葬送的芙莉莲",
			DirPath:   mediaDir,
		},
		Episodes: []model.EpisodeItem{
			{ID: "ep-1", Season: 1, Episode: 1, FilePath: epPath, FileName: "S01E01.mkv"},
		},
		CleanTitle: "葬送的芙莉莲",
		HintYear:   2023,
	})
	if out.Err != nil || !out.Matched {
		t.Fatalf("scrape failed: matched=%v err=%v", out.Matched, out.Err)
	}
	if out.Item.Title != "葬送的芙莉莲" || out.Item.Director != "斋藤圭一郎" || len(out.Item.Actors) != 1 {
		t.Fatalf("unexpected scraped item: %+v", out.Item)
	}
	if out.Episodes[0].EpisodeTitle != "冒险的终点" || out.Episodes[0].Aired != "2023-09-29" {
		t.Fatalf("unexpected scraped episode: %+v", out.Episodes[0])
	}
	if _, err := os.Stat(filepath.Join(mediaDir, "tvshow.nfo")); err != nil {
		t.Fatalf("expected tvshow.nfo written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mediaDir, "poster.jpg")); err != nil {
		t.Fatalf("expected poster.jpg downloaded: %v", err)
	}
}

func TestOfficialScraperPluginsSuiteEndToEnd(t *testing.T) {
	distDir := filepath.Join("..", "..", "ani-kino-plugins", "dist")
	jpegBytes := []byte{0xFF, 0xD8, 0xFF, 0xD9}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/img/") {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(jpegBytes)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		// AniList GraphQL
		case r.Method == http.MethodPost && r.URL.Path == "/anilist":
			var body struct {
				Query string `json:"query"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if strings.Contains(body.Query, "Page(") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{
						"Page": map[string]any{
							"media": []map[string]any{{
								"id":           154587,
								"format":       "TV",
								"title":        map[string]any{"native": "葬送のフリーレン", "romaji": "Sousou no Frieren", "english": "Frieren"},
								"startDate":    map[string]any{"year": 2023, "month": 9, "day": 29},
								"averageScore": 91,
								"description":  "After a ten-year quest.",
								"coverImage":   map[string]any{"extraLarge": srv.URL + "/img/al-poster.jpg"},
							}},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"Media": map[string]any{
						"id":                154587,
						"format":            "TV",
						"title":             map[string]any{"native": "葬送のフリーレン", "romaji": "Sousou no Frieren", "english": "Frieren"},
						"startDate":         map[string]any{"year": 2023, "month": 9, "day": 29},
						"averageScore":      91,
						"duration":          24,
						"genres":            []string{"Fantasy", "Adventure"},
						"description":       "After a ten-year quest.",
						"coverImage":        map[string]any{"extraLarge": srv.URL + "/img/al-poster.jpg"},
						"bannerImage":       srv.URL + "/img/al-banner.jpg",
						"streamingEpisodes": []map[string]any{{"title": "Episode 1 - The Journey's End", "thumbnail": srv.URL + "/img/al-ep1.jpg"}},
					},
				},
			})

		// TVmaze
		case r.URL.Path == "/tvmaze/search/shows":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"show": map[string]any{
					"id":        169,
					"name":      "Breaking Bad",
					"premiered": "2008-01-20",
					"rating":    map[string]any{"average": 9.3},
					"summary":   "<p>A chemistry teacher.</p>",
					"image":     map[string]any{"original": srv.URL + "/img/tvm-poster.jpg"},
				},
			}})
		case r.URL.Path == "/tvmaze/shows/169":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":             169,
				"name":           "Breaking Bad",
				"premiered":      "2008-01-20",
				"averageRuntime": 47,
				"genres":         []string{"Drama", "Crime"},
				"rating":         map[string]any{"average": 9.3},
				"summary":        "<p>A chemistry teacher.</p>",
				"image":          map[string]any{"original": srv.URL + "/img/tvm-poster.jpg"},
				"_embedded": map[string]any{
					"episodes": []map[string]any{{"season": 1, "number": 1, "name": "Pilot", "airdate": "2008-01-20", "runtime": 58}},
					"seasons":  []map[string]any{{"number": 1, "name": "Season 1"}},
					"cast":     []map[string]any{{"person": map[string]any{"name": "Bryan Cranston"}, "character": map[string]any{"name": "Walter White"}}},
				},
			})

		// TVDB v4
		case r.Method == http.MethodPost && r.URL.Path == "/tvdb/login":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"token": "tvdb-jwt-token"}})
		case r.URL.Path == "/tvdb/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{
					"type":           "series",
					"tvdb_id":        "424536",
					"name":           "Frieren",
					"year":           "2023",
					"first_air_time": "2023-09-29",
					"translations":   map[string]any{"zho": "葬送的芙莉莲"},
					"image_url":      srv.URL + "/img/tvdb-poster.jpg",
				}},
			})
		case r.URL.Path == "/tvdb/series/424536/extended":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"id":         424536,
					"name":       "Frieren",
					"year":       "2023",
					"firstAired": "2023-09-29",
					"image":      srv.URL + "/img/tvdb-poster.jpg",
					"artworks":   []map[string]any{{"type": 3, "image": srv.URL + "/img/tvdb-bd.jpg"}, {"type": 23, "image": srv.URL + "/img/tvdb-logo.png"}},
				},
			})
		case r.URL.Path == "/tvdb/series/424536/translations/zho":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"name": "葬送的芙莉莲", "overview": "勇者一行之后的故事"}})
		case r.URL.Path == "/tvdb/series/424536/episodes/default/zho":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"episodes": []map[string]any{{"seasonNumber": 1, "number": 1, "name": "冒险的终点", "aired": "2023-09-29"}},
				},
			})

		// MyAnimeList (Jikan v4)
		case r.URL.Path == "/mal/anime":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{
					"mal_id":         52991,
					"type":           "TV",
					"title":          "Sousou no Frieren",
					"title_japanese": "葬送のフリーレン",
					"year":           2023,
					"score":          9.32,
					"aired":          map[string]any{"from": "2023-09-29T00:00:00+00:00"},
					"images":         map[string]any{"jpg": map[string]any{"large_image_url": srv.URL + "/img/mal-poster.jpg"}},
				}},
			})
		case r.URL.Path == "/mal/anime/52991/full":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"mal_id":         52991,
					"type":           "TV",
					"title":          "Sousou no Frieren",
					"title_japanese": "葬送のフリーレン",
					"year":           2023,
					"score":          9.32,
					"duration":       "24 min per ep",
					"synopsis":       "A fantasy story.",
					"aired":          map[string]any{"from": "2023-09-29T00:00:00+00:00"},
					"images":         map[string]any{"jpg": map[string]any{"large_image_url": srv.URL + "/img/mal-poster.jpg"}},
				},
			})
		case r.URL.Path == "/mal/anime/52991/characters":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
		case r.URL.Path == "/mal/anime/52991/episodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"mal_id": 1, "title": "The Journey's End", "aired": "2023-09-29T00:00:00+00:00"}},
			})

		// Fanart.tv v3
		case r.URL.Path == "/fanart/movies/19995":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":            "Avatar",
				"tmdb_id":         "19995",
				"hdmovielogo":     []map[string]any{{"url": srv.URL + "/img/fa-logo.png", "lang": "zh", "likes": "10"}},
				"movieposter":     []map[string]any{{"url": srv.URL + "/img/fa-poster.jpg", "lang": "zh", "likes": "8"}},
				"moviebackground": []map[string]any{{"url": srv.URL + "/img/fa-bd.jpg", "lang": "", "likes": "12"}},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cases := []struct {
		id        string
		pkg       string
		cfg       map[string]string
		query     string
		mediaType string
		wantTitle string
	}{
		{"ani-kino-plugin-anilist", "ani-kino-plugin-anilist.akpkg", map[string]string{"apiUrl": srv.URL + "/anilist"}, "Frieren", "series", "葬送のフリーレン"},
		{"ani-kino-plugin-tvmaze", "ani-kino-plugin-tvmaze.akpkg", map[string]string{"apiBase": srv.URL + "/tvmaze"}, "Breaking Bad", "series", "Breaking Bad"},
		{"ani-kino-plugin-tvdb", "ani-kino-plugin-tvdb.akpkg", map[string]string{"apiBase": srv.URL + "/tvdb", "apiKey": "test-key"}, "Frieren", "series", "葬送的芙莉莲"},
		{"ani-kino-plugin-mal", "ani-kino-plugin-mal.akpkg", map[string]string{"apiBase": srv.URL + "/mal"}, "Frieren", "series", "Sousou no Frieren"},
		{"ani-kino-plugin-fanart", "ani-kino-plugin-fanart.akpkg", map[string]string{"apiBase": srv.URL + "/fanart", "apiKey": "fa-key"}, "19995", "movie", "Avatar"},
	}

	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			pkgPath := filepath.Join(distDir, tc.pkg)
			if _, err := os.Stat(pkgPath); err != nil {
				t.Skipf("package missing: %s", pkgPath)
			}
			mgr := NewManager(t.TempDir(), "1.0.0", source.NewRegistry(), nil)
			if _, err := mgr.InstallPackageFile(pkgPath, ""); err != nil {
				t.Fatalf("install failed: %v", err)
			}
			if err := mgr.SavePluginConfig(tc.id, tc.cfg); err != nil {
				t.Fatalf("save config failed: %v", err)
			}
			scrapers := mgr.ListEnabledScrapers()
			if len(scrapers) != 1 {
				t.Fatalf("expected 1 scraper, got %d", len(scrapers))
			}
			eng := scraper.NewEngine(scrapers[0].Bind(scraper.ApplyOptions{
				Language: "zh-CN",
				CacheDir: t.TempDir(),
			}))
			cands, err := eng.SearchMedia(context.Background(), tc.query, tc.mediaType, 0)
			if err != nil || len(cands) == 0 {
				t.Fatalf("search failed: cands=%+v err=%v", cands, err)
			}
			out := eng.ScrapeOne(context.Background(), scraper.ScrapeTask{
				Item:       model.MediaItem{ID: "it-1", MediaType: tc.mediaType, Title: tc.query},
				Episodes:   []model.EpisodeItem{{ID: "ep-1", Season: 1, Episode: 1}},
				CleanTitle: tc.query,
			})
			if out.Err != nil || !out.Matched || out.Item.Title != tc.wantTitle {
				t.Fatalf("scrape mismatch: matched=%v title=%q want=%q err=%v", out.Matched, out.Item.Title, tc.wantTitle, out.Err)
			}
			if out.Item.PosterPath == "" {
				t.Fatalf("expected poster downloaded for %s", tc.id)
			}
		})
	}
}

// TestRefreshCatalogStatus uses cached catalogue versions to reflect local install and uninstall operations.
func TestRefreshCatalogStatus(t *testing.T) {
	manager := &Manager{
		appVersion: "1.0.4",
		plugins: map[string]*loadedPlugin{
			"source": {info: model.InstalledPlugin{Manifest: model.PluginManifest{Version: "1.0.9"}}},
		},
	}
	cached := model.PluginStoreCatalog{
		AppVersion: "1.0.3",
		Plugins: []model.PluginStoreEntry{
			{ID: "source", Version: "1.0.10", MinVersion: "1.0.4"},
			{ID: "removed", Version: "2.0.0", Installed: true, InstalledVersion: "1.0.0", HasUpdate: true},
		},
	}
	result := manager.RefreshCatalogStatus(cached)
	source, removed := result.Plugins[0], result.Plugins[1]
	if result.AppVersion != "1.0.4" || !source.Installed || !source.Compatible || !source.HasUpdate {
		t.Fatalf("unexpected compatible update: %+v", result)
	}
	if removed.Installed || removed.HasUpdate || removed.InstalledVersion != "" {
		t.Fatalf("uninstalled plugin remained in the cache: %+v", removed)
	}

	manager.plugins["source"].info.Manifest.Version = "1.0.10"
	if afterInstall := manager.RefreshCatalogStatus(result).Plugins[0]; afterInstall.HasUpdate {
		t.Fatalf("already installed update remained in the cache: %+v", afterInstall)
	}
}
