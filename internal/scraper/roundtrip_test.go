package scraper

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source/local"
)

// 在临时目录验证作品级 NFO 回写保留宣传语、作品及分集身份。
func TestScanAfterNFOExport(t *testing.T) {
	for _, name := range []string{"Dune (2021).mkv", "Show S01E01.mkv"} {
		dir := filepath.Join(t.TempDir(), "Example")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
		scan := func() *local.ScanResult {
			r, err := local.ScanDirsWithContext(context.Background(), "s", []string{dir}, local.ScanOptions{IncludeUnscraped: true}, nil)
			if err != nil || len(r.Items) != 1 {
				t.Fatalf("扫描失败 %v %v", r, err)
			}
			return r
		}
		before := scan()
		item := before.Items[0]
		item.TMDBID = 123
		item.Tagline = "跨过山海，再次相见"
		item.Director = "导演甲、导演乙"
		if err := WriteLocalNFOWithStem(item, ""); err != nil {
			t.Fatal(err)
		}
		after := scan()
		if after.Items[0].Director != item.Director {
			t.Fatalf("导演回读失败 %s: %q", name, after.Items[0].Director)
		}
		if after.Items[0].Tagline != item.Tagline {
			t.Fatalf("宣传语回读失败 %s: %q", name, after.Items[0].Tagline)
		}
		if after.Items[0].ID != item.ID || after.Items[0].TMDBID != 123 || after.Episodes[item.ID][0].ID != before.Episodes[item.ID][0].ID {
			t.Fatalf("作品身份发生变化 %s", name)
		}
	}
}

// 验证平铺共享目录下的多部电影按 <视频名> 前缀写入 NFO 与海报/多背景图/Logo 后，回扫能各自完整读取且互不覆盖。
func TestFlatSharedMoviesNFOAndArtworkRoundtrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "剧场版合集")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := []string{"千与千寻 (2001).mkv", "天气之子 (2019).mp4"}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("video"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	res1, err := local.ScanDirsWithContext(context.Background(), "s", []string{dir}, local.ScanOptions{IncludeUnscraped: true}, nil)
	if err != nil || len(res1.Items) != 2 {
		t.Fatalf("首次扫描失败: err=%v items=%d", err, len(res1.Items))
	}

	for _, it := range res1.Items {
		ep := res1.Episodes[it.ID][0]
		stem := filepath.Base(ep.FilePath)
		stem = stem[:len(stem)-len(filepath.Ext(stem))]
		it.TMDBID = 100
		if stem == "天气之子 (2019)" {
			it.TMDBID = 200
		}
		if err := WriteLocalNFOWithStem(it, stem); err != nil {
			t.Fatalf("WriteLocalNFOWithStem(%s): %v", stem, err)
		}
		for _, suffix := range []string{"-poster.jpg", "-fanart.jpg", "-fanart1.jpg", "-clearlogo.png"} {
			if err := os.WriteFile(filepath.Join(dir, stem+suffix), []byte("img"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	res2, err := local.ScanDirsWithContext(context.Background(), "s", []string{dir}, local.ScanOptions{IncludeUnscraped: true}, nil)
	if err != nil || len(res2.Items) != 2 {
		t.Fatalf("回扫失败: err=%v items=%d", err, len(res2.Items))
	}
	for _, it := range res2.Items {
		if it.ScrapeStatus != "nfo" || it.PosterPath == "" || it.BackdropPath == "" || it.LogoPath == "" || len(it.BackdropPaths) != 2 {
			t.Fatalf("平铺电影回扫元数据不完整: %+v", it)
		}
	}
}

// 验证多季剧集写入 tvshow.nfo 与各季子目录 season.nfo 后，回扫能完整读取各季标题且不在根目录生成 season.nfo。
func TestSeriesSeasonNFORoundtrip(t *testing.T) {
	showDir := filepath.Join(t.TempDir(), "葬送的芙莉莲")
	s0Dir := filepath.Join(showDir, "Specials")
	s1Dir := filepath.Join(showDir, "Season 01")
	s2Dir := filepath.Join(showDir, "Season 02")
	for _, d := range []string{s0Dir, s1Dir, s2Dir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{
		filepath.Join(s0Dir, "S00E01.mkv"),
		filepath.Join(s1Dir, "S01E01.mkv"),
		filepath.Join(s2Dir, "S02E01.mkv"),
	} {
		if err := os.WriteFile(p, []byte("video"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	res1, err := local.ScanDirsWithContext(context.Background(), "s", []string{showDir}, local.ScanOptions{IncludeUnscraped: true}, nil)
	if err != nil || len(res1.Items) != 1 {
		t.Fatalf("首次扫描失败: err=%v items=%d", err, len(res1.Items))
	}
	item := res1.Items[0]
	item.Title = "葬送的芙莉莲"
	item.TMDBID = 209867
	item.EpisodeGroupID = "641eb9d6b234b9007ac67063"
	eps := res1.Episodes[item.ID]
	for i := range eps {
		eps[i].EpisodeTitle = "剧集标题-" + filepath.Base(eps[i].FilePath)
		eps[i].Overview = "单集简介内容"
		eps[i].Runtime = "24 分钟"
	}
	if err := WriteLocalNFOWithStem(item, ""); err != nil {
		t.Fatalf("WriteLocalNFOWithStem: %v", err)
	}
	seasonsMeta := map[int]SeasonNFOData{
		0: {SeasonNumber: 0, Title: "特别篇合集", Plot: "OVA 与特典", Premiered: "2023-10-11", Year: 2023},
		1: {SeasonNumber: 1, Title: "勇者一行之后的旅途", Plot: "第一季简介", Premiered: "2023-09-29", Year: 2023},
		2: {SeasonNumber: 2, Title: "北部高原篇", Plot: "第二季简介", Premiered: "2026-01-16", Year: 2026},
	}
	if err := WriteSeasonNFOs(item, eps, seasonsMeta); err != nil {
		t.Fatalf("WriteSeasonNFOs: %v", err)
	}
	if err := WriteEpisodeNFOs(item, eps); err != nil {
		t.Fatalf("WriteEpisodeNFOs: %v", err)
	}

	tvRaw, err := os.ReadFile(filepath.Join(showDir, "tvshow.nfo"))
	if err != nil {
		t.Fatalf("读取 tvshow.nfo 失败: %v", err)
	}
	if !strings.Contains(string(tvRaw), "<tmdbegid>641eb9d6b234b9007ac67063</tmdbegid>") {
		t.Fatalf("tvshow.nfo 缺少 <tmdbegid>: %s", string(tvRaw))
	}

	if _, err := os.Stat(filepath.Join(showDir, "season.nfo")); !os.IsNotExist(err) {
		t.Fatalf("剧集根目录不应生成 season.nfo")
	}
	for _, d := range []string{s0Dir, s1Dir, s2Dir} {
		if _, err := os.Stat(filepath.Join(d, "season.nfo")); err != nil {
			t.Fatalf("季目录缺少 season.nfo (%s): %v", d, err)
		}
	}

	res2, err := local.ScanDirsWithContext(context.Background(), "s", []string{showDir}, local.ScanOptions{IncludeUnscraped: true}, nil)
	if err != nil || len(res2.Items) != 1 {
		t.Fatalf("回扫失败: err=%v items=%d", err, len(res2.Items))
	}
	if res2.Items[0].EpisodeGroupID != "641eb9d6b234b9007ac67063" {
		t.Fatalf("回扫未还原 EpisodeGroupID: got=%q", res2.Items[0].EpisodeGroupID)
	}
	gotTitles := map[int]string{}
	for _, ep := range res2.Episodes[res2.Items[0].ID] {
		gotTitles[ep.Season] = ep.SeasonTitle
		if !strings.HasPrefix(ep.EpisodeTitle, "剧集标题-") || ep.Overview != "单集简介内容" || ep.Runtime != "24 分钟" {
			t.Fatalf("回扫未还原单集 NFO: %+v", ep)
		}
	}
	if gotTitles[0] != "特别篇合集" || gotTitles[1] != "勇者一行之后的旅途" || gotTitles[2] != "北部高原篇" {
		t.Fatalf("回扫季标题不匹配: %+v", gotTitles)
	}
}

// 验证剧集组绝对集数兜底匹配（本地单季连续编号映射到多季篇章）以及强制重新刮削保留已有剧集组 ID。
func TestEpisodeGroupPreservedOnForceRescrapeAndAbsoluteFallback(t *testing.T) {
	const egID = "641eb9d6b234b9007ac67063"
	var groupHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/tv/999":
			_, _ = w.Write([]byte(`{"id":999,"name":"测试番剧","first_air_date":"2023-01-01","seasons":[{"season_number":1,"name":"默认季"}]}`))
		case "/tv/episode_group/" + egID:
			groupHits++
			_, _ = w.Write([]byte(`{
				"groups":[
					{"name":"第一章","order":1,"episodes":[
						{"order":0,"episode_number":1,"name":"序幕","overview":"一集简介","runtime":24},
						{"order":1,"episode_number":2,"name":"启程","overview":"二集简介","runtime":24}
					]},
					{"name":"第二章","order":2,"episodes":[
						{"order":0,"episode_number":3,"name":"新篇章","overview":"三集简介","runtime":25}
					]}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	showDir := filepath.Join(t.TempDir(), "测试番剧")
	if err := os.MkdirAll(showDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"Show S01E01.mkv", "Show S01E02.mkv", "Show S01E03.mkv"} {
		if err := os.WriteFile(filepath.Join(showDir, fn), []byte("video"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	res, err := local.ScanDirsWithContext(context.Background(), "s", []string{showDir}, local.ScanOptions{IncludeUnscraped: true}, nil)
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("扫描失败: %v", err)
	}

	cli := NewClient(Config{
		APIKey:   "test-key",
		APIBase:  srv.URL,
		WriteNFO: true,
	})
	// 首次按剧集组刮削
	out1 := cli.ScrapeOne(context.Background(), ScrapeTask{
		Item:           res.Items[0],
		Episodes:       res.Episodes[res.Items[0].ID],
		HintTMDBID:     999,
		ForceType:      "series",
		EpisodeGroupID: egID,
	})
	if out1.Err != nil || !out1.Matched {
		t.Fatalf("首次剧集组刮削失败: %+v", out1)
	}
	if out1.Item.EpisodeGroupID != egID {
		t.Fatalf("首次刮削未保存 EpisodeGroupID: %q", out1.Item.EpisodeGroupID)
	}
	if len(out1.Episodes) != 3 || out1.Episodes[2].Season != 2 || out1.Episodes[2].Episode != 1 || out1.Episodes[2].EpisodeTitle != "新篇章" || out1.Episodes[2].SeasonTitle != "第二章" {
		t.Fatalf("绝对集数兜底映射失败: %+v", out1.Episodes)
	}

	// 强制重新刮削（未重新传 EpisodeGroupID，但 Item 已带 EpisodeGroupID）：应继续沿用剧集组而不刷掉
	out2 := cli.ScrapeOne(context.Background(), ScrapeTask{
		Item:              out1.Item,
		Episodes:          out1.Episodes,
		HintTMDBID:        999,
		ForceOverwriteNFO: true,
	})
	if out2.Err != nil || out2.Item.EpisodeGroupID != egID || groupHits != 2 {
		t.Fatalf("强制重刮未保留剧集组: err=%v eg=%q hits=%d", out2.Err, out2.Item.EpisodeGroupID, groupHits)
	}
}

// 已绑定剧集组时，加载失败不得请求默认季、回退到插件或覆盖现有 NFO。
func TestEpisodeGroupFailureKeepsExistingMetadata(t *testing.T) {
	for name, response := range map[string]string{
		"请求失败": "",
		"没有分集": `{"groups":[{"order":1,"episodes":[]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/tv/999":
					_, _ = w.Write([]byte(`{"name":"远端片名","poster_path":"/poster.jpg"}`))
				case "/tv/episode_group/group":
					if response == "" {
						http.Error(w, "unavailable", http.StatusServiceUnavailable)
						return
					}
					_, _ = w.Write([]byte(response))
				default:
					t.Errorf("加载剧集组失败后收到额外请求：%s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			dir := t.TempDir()
			nfoPath := filepath.Join(dir, "tvshow.nfo")
			const existingNFO = "<tvshow><title>原片名</title><tmdbegid>group</tmdbegid></tvshow>"
			if err := os.WriteFile(nfoPath, []byte(existingNFO), 0o600); err != nil {
				t.Fatal(err)
			}
			client := NewClient(Config{
				APIKey: "test-key", APIBase: srv.URL, ImageBase: srv.URL, WriteNFO: true, DownloadImages: true,
			})
			other := &stubProvider{name: "other", fn: func(task ScrapeTask) ScrapeOutcome {
				t.Error("已绑定剧集组的作品不应回退到其他刮削源")
				return ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Matched: true}
			}}
			out := NewEngine(other, client).ScrapeOne(context.Background(), ScrapeTask{
				Item:     model.MediaItem{MediaType: "series", DirPath: dir, TMDBID: 999, EpisodeGroupID: "group"},
				Episodes: []model.EpisodeItem{{Season: 2, Episode: 1, EpisodeTitle: "原集名"}},
			})
			if out.Err == nil || !strings.Contains(out.Err.Error(), "剧集组") || out.Matched ||
				out.Episodes[0].Season != 2 || out.Episodes[0].EpisodeTitle != "原集名" {
				t.Fatalf("剧集组失败结果异常：%+v", out)
			}
			if raw, err := os.ReadFile(nfoPath); err != nil || string(raw) != existingNFO {
				t.Fatalf("原 NFO 未保留：%q，%v", raw, err)
			}
		})
	}
}
