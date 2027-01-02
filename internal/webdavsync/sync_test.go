package webdavsync

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestDecodeReleasedHDRSettings 覆盖正式版明文同步包中的旧开关和显式 HDR 模式。
func TestDecodeReleasedHDRSettings(t *testing.T) {
	for _, tt := range []struct {
		version  string
		settings string
		want     string
	}{
		{"1.0.5", `{"hdrToneMapping":true}`, model.HDRModeToneMap},
		{"1.0.6", `{"hdrToneMapping":true,"hdrMode":"off"}`, model.HDRModeOff},
	} {
		t.Run(tt.version, func(t *testing.T) {
			var data bytes.Buffer
			zw := zip.NewWriter(&data)
			if err := writeZipJSON(zw, zipManifestFile, Envelope{
				SchemaVersion: 2, AppVersion: tt.version, UpdatedAt: 1,
			}); err != nil {
				t.Fatal(err)
			}
			if err := writeZipBytes(zw, zipSettingsFile, []byte(tt.settings), zip.Deflate); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{zipSourcesFile, zipFavoritesFile, zipHistoryFile, zipPlayedItemsFile} {
				if err := writeZipBytes(zw, name, []byte("[]"), zip.Deflate); err != nil {
					t.Fatal(err)
				}
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			payload, _, err := DecodeEnvelope(data.Bytes(), "")
			if err != nil || payload.Settings.HDRMode != tt.want {
				t.Fatalf("HDR mode = %q, want %q (%v)", payload.Settings.HDRMode, tt.want, err)
			}
		})
	}
}

func TestEncodeDecodeEnvelopePlainAndEncrypted(t *testing.T) {
	// 模拟 Windows 发出的 TMDB 缓存链接，以及只能在发送设备读取的文件。
	tmdbFile := base64.RawURLEncoding.EncodeToString([]byte(`C:\Users\me\AniKino\tmdb\w500_poster.jpg`))
	localFile := base64.RawURLEncoding.EncodeToString([]byte(`C:\Users\me\Videos\backdrop.jpg`))
	localTMDBURL := "http://127.0.0.1:50444/stream/file?p=" + tmdbFile + "&v=123"
	localBackdropURL := "http://127.0.0.1:50444/stream/file?p=" + localFile
	wantPoster := model.HistoryTMDBImagePrefix + "w500_poster.jpg"
	payload := SyncPayload{
		SchemaVersion: CurrentSchemaVersion,
		AppVersion:    "1.0.0",
		Sources: []model.MediaSource{
			{ID: "src-emby", Name: "NAS Emby", Type: model.SourceEmby, URL: "https://emby.example.com"},
		},
		Settings: model.DefaultSettings(),
		Favorites: []model.FavoriteRecord{
			{SourceID: "src-emby", ItemID: "item-1", CreatedAt: 1700000000000},
		},
		WatchHistory: []model.WatchHistoryItem{
			{ID: "src-emby:item-1", SourceID: "src-emby", ItemID: "item-1", Title: "葬送的芙莉莲",
				PositionSec: 420, DurationSec: 1440, UpdatedAt: 1700000005000,
				PosterURL: localTMDBURL, BackdropURL: localBackdropURL},
		},
		PlayedItems: []model.PlayedItemRecord{
			{ID: "src-emby:item-1:ep-1", SourceID: "src-emby", ItemID: "item-1", EpisodeID: "ep-1", Played: true, UpdatedAt: 1700000006000},
		},
		HistoryDeletions: []model.WatchHistoryDeletion{
			{SourceID: "src-emby", ItemID: "item-2", DeletedAt: 1700000007000},
		},
		SourceRestores:    map[string]int64{"src-emby": 1700000009000},
		FavoriteDeletions: []model.FavoriteDeletion{{SourceID: "src-emby", ItemID: "old", DeletedAt: 1700000009000}},
		SourceDeletions: []model.SourceDeletion{
			{SourceID: "src-deleted", DeletedAt: 1700000008000},
		},
	}

	payload.Settings.LibmpvPath = "/other-device/libmpv.dylib"
	payload.Settings.HDRTargetPeak = 1500
	payload.Settings.AVForwardBufferSec = 60
	payload.Settings.PreferAudioLang = "eng"
	payload.Settings.Keybindings["togglePause"] = "Ctrl+KeyK"
	payload.Settings.DownloadDir = "/other-device/downloads"
	payload.Settings.EnableTray = true
	payload.Settings.CloseToTray = false
	payload.Settings.EnableSystemNotify = false

	// 1. 明文模式（空密码）：验证标准 ZIP 内包含 manifest.json 与各模块 JSON 文件
	rawPlain, envPlain, err := EncodeEnvelope(payload, "1.0.0", "")
	if err != nil {
		t.Fatalf("明文打包失败：%v", err)
	}
	if envPlain.Encrypted {
		t.Fatalf("期望明文信封 Encrypted=false")
	}
	zrPlain, err := zip.NewReader(bytes.NewReader(rawPlain), int64(len(rawPlain)))
	if err != nil {
		t.Fatalf("明文同步包不是合法 ZIP：%v", err)
	}
	plainFiles := map[string]bool{}
	for _, f := range zrPlain.File {
		plainFiles[f.Name] = true
	}
	for _, must := range []string{zipManifestFile, zipSourcesFile, zipSettingsFile, zipFavoritesFile, zipHistoryFile, zipPlayedItemsFile} {
		if !plainFiles[must] {
			t.Fatalf("明文 ZIP 缺少条目 %s", must)
		}
	}
	// 检查 ZIP 中实际保存的字段，区分完全省略和写入默认值。
	rawSettings, err := readZipEntry(zrPlain, zipSettingsFile)
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(rawSettings, &settings); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{
		"playbackEngine", "libmpvPath", "hdrTargetPeak", "avForwardBufferSec",
		"downloadDir", "enableTray", "closeToTray", "enableSystemNotify", "keybindings",
	} {
		if _, ok := settings[field]; ok {
			t.Errorf("明文同步包包含本机字段 %q", field)
		}
	}
	decodedPlain, _, err := DecodeEnvelope(rawPlain, "")
	if err != nil {
		t.Fatalf("明文解包失败：%v", err)
	}
	if len(decodedPlain.Sources) != 1 || decodedPlain.Sources[0].ID != "src-emby" {
		t.Fatalf("明文解包播放源不匹配：%+v", decodedPlain.Sources)
	}
	if len(decodedPlain.WatchHistory) != 1 || decodedPlain.WatchHistory[0].PositionSec != 420 {
		t.Fatalf("明文解包观看历史不匹配：%+v", decodedPlain.WatchHistory)
	}
	if len(decodedPlain.HistoryDeletions) != 1 || decodedPlain.HistoryDeletions[0] != payload.HistoryDeletions[0] {
		t.Fatalf("明文解包删除记录不匹配：%+v", decodedPlain.HistoryDeletions)
	}
	if decodedPlain.SourceRestores["src-emby"] != payload.SourceRestores["src-emby"] || len(decodedPlain.FavoriteDeletions) != 1 || decodedPlain.FavoriteDeletions[0] != payload.FavoriteDeletions[0] {
		t.Fatal("同步包丢失播放源恢复或取消收藏版本")
	}
	if len(decodedPlain.SourceDeletions) != 1 || decodedPlain.SourceDeletions[0] != payload.SourceDeletions[0] {
		t.Fatalf("明文解包播放源删除记录不匹配：%+v", decodedPlain.SourceDeletions)
	}
	if decodedPlain.Settings.PreferAudioLang != "eng" {
		t.Fatal("明文同步包未保留首选音轨语言")
	}
	// 直接检查归档里的数据，避免解包时的旧格式转换掩盖上传端的问题。
	rawHistory, err := readZipEntry(zrPlain, zipHistoryFile)
	if err != nil {
		t.Fatal(err)
	}
	var archivedHistory []model.WatchHistoryItem
	if err := json.Unmarshal(rawHistory, &archivedHistory); err != nil ||
		len(archivedHistory) != 1 || archivedHistory[0].PosterURL != wantPoster || archivedHistory[0].BackdropURL != "" {
		t.Fatalf("明文同步包历史图片引用有误：%s (%v)", rawHistory, err)
	}
	if payload.WatchHistory[0].PosterURL != localTMDBURL || payload.WatchHistory[0].BackdropURL != localBackdropURL {
		t.Fatal("打包修改了调用方的本机历史图片")
	}

	// 2. 加密模式（AES-256-GCM + PBKDF2-SHA256）：ZIP 仅包含 manifest.json 与 payload.enc
	rawEnc, envEnc, err := EncodeEnvelope(payload, "1.0.0", "my-secret-pass")
	if err != nil {
		t.Fatalf("加密打包失败：%v", err)
	}
	if !envEnc.Encrypted || envEnc.Salt == "" || envEnc.Nonce == "" {
		t.Fatalf("加密信封字段缺失：%+v", envEnc)
	}
	zrEnc, err := zip.NewReader(bytes.NewReader(rawEnc), int64(len(rawEnc)))
	if err != nil {
		t.Fatalf("加密同步包不是合法 ZIP：%v", err)
	}
	if len(zrEnc.File) != 2 {
		t.Fatalf("加密 ZIP 期望仅含 manifest.json 和 payload.enc，实际 %d 个文件", len(zrEnc.File))
	}
	// 无密码应返回明确错误
	if _, _, err := DecodeEnvelope(rawEnc, ""); !errors.Is(err, ErrEncryptionPasswordRequired) {
		t.Fatalf("期望 ErrEncryptionPasswordRequired，实际：%v", err)
	}
	// 错误密码应返回明确错误
	if _, _, err := DecodeEnvelope(rawEnc, "wrong-pass"); !errors.Is(err, ErrInvalidEncryptionPassword) {
		t.Fatalf("期望 ErrInvalidEncryptionPassword，实际：%v", err)
	}
	// 正确密码应完整还原
	decodedEnc, peekEnv, err := DecodeEnvelope(rawEnc, "my-secret-pass")
	if err != nil {
		t.Fatalf("加密解包失败：%v", err)
	}
	if peekEnv.Stats.Sources != 1 || peekEnv.Stats.WatchHistory != 1 || peekEnv.Stats.Favorites != 1 || peekEnv.Stats.PlayedItems != 1 {
		t.Fatalf("明文摘要统计异常：%+v", peekEnv.Stats)
	}
	if len(decodedEnc.PlayedItems) != 1 || !decodedEnc.PlayedItems[0].Played {
		t.Fatalf("加密解包已看标记不匹配：%+v", decodedEnc.PlayedItems)
	}
	if len(decodedEnc.HistoryDeletions) != 1 || decodedEnc.HistoryDeletions[0] != payload.HistoryDeletions[0] {
		t.Fatalf("加密解包删除记录不匹配：%+v", decodedEnc.HistoryDeletions)
	}
	if decodedEnc.SourceRestores["src-emby"] != payload.SourceRestores["src-emby"] || len(decodedEnc.FavoriteDeletions) != 1 || decodedEnc.FavoriteDeletions[0] != payload.FavoriteDeletions[0] {
		t.Fatal("同步包丢失播放源恢复或取消收藏版本")
	}
	if len(decodedEnc.SourceDeletions) != 1 || decodedEnc.SourceDeletions[0] != payload.SourceDeletions[0] {
		t.Fatalf("加密解包播放源删除记录不匹配：%+v", decodedEnc.SourceDeletions)
	}
	if len(decodedEnc.WatchHistory) != 1 || decodedEnc.WatchHistory[0].PosterURL != wantPoster || decodedEnc.WatchHistory[0].BackdropURL != "" {
		t.Fatalf("加密同步包历史图片引用有误：%+v", decodedEnc.WatchHistory)
	}
	defaults := model.DefaultSettings()
	// 加密包解码时缺省字段使用默认值，不能带回发送设备的快捷键。
	if decodedEnc.Settings.Keybindings["togglePause"] != defaults.Keybindings["togglePause"] {
		t.Fatal("加密同步包包含本机快捷键")
	}
	if decodedEnc.Settings.LibmpvPath != defaults.LibmpvPath ||
		decodedEnc.Settings.HDRTargetPeak != defaults.HDRTargetPeak ||
		decodedEnc.Settings.AVForwardBufferSec != defaults.AVForwardBufferSec ||
		decodedEnc.Settings.PreferAudioLang != "eng" {
		t.Fatal("加密同步包的本机字段或通用设置不正确")
	}
	if decodedEnc.Settings.DownloadDir != defaults.DownloadDir ||
		decodedEnc.Settings.EnableTray != defaults.EnableTray ||
		decodedEnc.Settings.CloseToTray != defaults.CloseToTray ||
		decodedEnc.Settings.EnableSystemNotify != defaults.EnableSystemNotify {
		t.Fatal("加密同步包包含本机下载目录或桌面设置")
	}
}

// TestKeybindingsStayLocal 覆盖仅修改快捷键、同时修改通用设置和恢复旧版快照。
func TestKeybindingsStayLocal(t *testing.T) {
	local, remote := model.DefaultSettings(), model.DefaultSettings()
	local.Keybindings["togglePause"] = "Ctrl+KeyK"
	remote.Keybindings["togglePause"] = "Alt+KeyP"
	if CloudSettingsChanged(local, remote) {
		t.Fatal("仅修改快捷键不应触发自动上传")
	}
	remote.SeekStepSec = local.SeekStepSec + 5
	if !CloudSettingsChanged(local, remote) {
		t.Fatal("同时修改快进步长应触发自动上传")
	}
	merged := MergeDeviceLocalSettings(local, remote)
	if merged.Keybindings["togglePause"] != "Ctrl+KeyK" || merged.SeekStepSec != remote.SeekStepSec {
		t.Fatal("合并旧同步包时应保留本机快捷键并应用云端快进步长")
	}
}

func TestMergeDeviceLocalSettingsPreservesDeviceFields(t *testing.T) {
	local := model.DefaultSettings()
	local.WindowWidth = 1600
	local.WindowHeight = 960
	local.HwdecMode = "auto-copy"
	local.ScreenshotDir = "/Users/me/Desktop"
	local.ImageCacheMaxMB = 4096
	local.PlaybackEngine = model.PlaybackEngineAVPlayer
	local.LibmpvPath = ""
	local.AVMetalFXUpscale = true
	local.DanmakuRenderer = "canvas2d"
	local.AVForwardBufferSec = 0
	local.HDRTargetPeak = 600
	local.AudioPassthrough = false
	local.DownloadDir = "/Users/me/Downloads/Anime"
	local.EnableTray = true
	local.CloseToTray = false
	local.EnableSystemNotify = false

	remote := model.DefaultSettings()
	remote.Theme = "dark"
	remote.AccentColor = "sakura"
	remote.TMDBAPIKey = "remote-tmdb-key"
	remote.WindowWidth = 1280
	remote.HwdecMode = "no"
	remote.ScreenshotDir = `C:\Users\win\Pictures`
	remote.ImageCacheMaxMB = 512
	// 模拟旧同步包仍携带其他设备的内核参数。
	remote.PlaybackEngine = model.PlaybackEngineMPV
	remote.LibmpvPath = "/other-device/libmpv.dylib"
	remote.AVMetalFXUpscale = false
	remote.DanmakuRenderer = "webgl2"
	remote.AVForwardBufferSec = 60
	remote.HDRTargetPeak = 1500
	remote.AudioPassthrough = true
	remote.DownloadDir = `C:\Users\win\Downloads`
	remote.EnableTray = false
	remote.CloseToTray = true
	remote.EnableSystemNotify = true

	merged := MergeDeviceLocalSettings(local, remote)
	// 低性能设备手动指定的弹幕渲染器不能被其他机器覆盖。
	if merged.DanmakuRenderer != local.DanmakuRenderer {
		t.Fatal("云同步覆盖了本机弹幕渲染器")
	}
	if merged.Theme != "dark" || merged.AccentColor != "sakura" || merged.TMDBAPIKey != "remote-tmdb-key" {
		t.Fatalf("远端通用设置未生效：%+v", merged)
	}
	if merged.WindowWidth != 1600 || merged.HwdecMode != "auto-copy" || merged.ScreenshotDir != "/Users/me/Desktop" || merged.ImageCacheMaxMB != 4096 {
		t.Fatalf("本机设备专属设置被误覆盖：%+v", merged)
	}
	if merged.PlaybackEngine != model.PlaybackEngineAVPlayer || merged.LibmpvPath != "" ||
		!merged.AVMetalFXUpscale || merged.AVForwardBufferSec != 0 ||
		merged.HDRTargetPeak != 600 || merged.AudioPassthrough {
		t.Fatal("旧同步包覆盖了本机播放内核配置")
	}
	if merged.DownloadDir != local.DownloadDir || merged.EnableTray != local.EnableTray ||
		merged.CloseToTray != local.CloseToTray || merged.EnableSystemNotify != local.EnableSystemNotify {
		t.Fatal("旧同步包覆盖了本机下载目录或桌面设置")
	}
}

func TestWebDAVClientReadWriteAndList(t *testing.T) {
	var mu sync.Mutex
	dirs := map[string]bool{"/": true}
	files := map[string][]byte{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "alice" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		cleanPath := path.Clean(r.URL.Path)
		mu.Lock()
		defer mu.Unlock()

		switch r.Method {
		case "MKCOL":
			if dirs[cleanPath] {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			dirs[cleanPath] = true
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			files[cleanPath] = body
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			data, exists := files[cleanPath]
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			if _, exists := files[cleanPath]; !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(files, cleanPath)
			w.WriteHeader(http.StatusNoContent)
		case "PROPFIND":
			if !dirs[cleanPath] {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var sb strings.Builder
			sb.WriteString(`<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`)
			sb.WriteString(`<d:response><d:href>` + cleanPath + `/</d:href><d:propstat><d:status>HTTP/1.1 200 OK</d:status><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop></d:propstat></d:response>`)
			prefix := strings.TrimRight(cleanPath, "/") + "/"
			for fp, data := range files {
				if strings.HasPrefix(fp, prefix) && !strings.Contains(strings.TrimPrefix(fp, prefix), "/") {
					sb.WriteString(`<d:response><d:href>` + fp + `</d:href><d:propstat><d:status>HTTP/1.1 200 OK</d:status><d:prop><d:resourcetype/><d:getcontentlength>` +
						string(rune('0'+len(data)%10)) + `</d:getcontentlength><d:getlastmodified>Sat, 26 Dec 2026 06:00:00 GMT</d:getlastmodified></d:prop></d:propstat></d:response>`)
				}
			}
			sb.WriteString(`</d:multistatus>`)
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(sb.String()))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	client, err := NewClient(model.WebDAVSyncConfig{
		URL:       srv.URL + "/dav",
		Username:  "alice",
		Password:  "secret",
		RemoteDir: "/AniKino",
	})
	if err != nil {
		t.Fatalf("NewClient 失败：%v", err)
	}
	ctx := context.Background()
	if err := client.TestReadWrite(ctx); err != nil {
		t.Fatalf("TestReadWrite 失败：%v", err)
	}
	if err := client.EnsureDir(ctx, SnapshotsDirName); err != nil {
		t.Fatalf("EnsureDir snapshots 失败：%v", err)
	}
	if err := client.Put(ctx, SnapshotsDirName+"/snap-1.json", []byte(`{"ok":true}`), "application/json"); err != nil {
		t.Fatalf("Put snapshot 失败：%v", err)
	}
	entries, err := client.ListDir(ctx, SnapshotsDirName)
	if err != nil {
		t.Fatalf("ListDir 失败：%v", err)
	}
	if len(entries) != 1 || entries[0].Name != "snap-1.json" {
		t.Fatalf("ListDir 结果异常：%+v", entries)
	}
	got, err := client.Get(ctx, SnapshotsDirName+"/snap-1.json")
	if err != nil || string(got) != `{"ok":true}` {
		t.Fatalf("Get snapshot 异常：err=%v body=%s", err, string(got))
	}
}

func TestICloudClientAtomicReadWriteAndPlaceholderList(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "AniKino")
	cli := &ICloudClient{syncDir: dir}
	ctx := context.Background()

	if err := cli.TestReadWrite(ctx); err != nil {
		t.Fatalf("iCloud TestReadWrite 失败：%v", err)
	}
	if err := cli.Put(ctx, SyncFileName, []byte("zip-bytes-v1"), "application/zip"); err != nil {
		t.Fatalf("iCloud Put 失败：%v", err)
	}
	if err := cli.Put(ctx, SyncFileName, []byte("zip-bytes-v2"), "application/zip"); err != nil {
		t.Fatalf("iCloud 覆盖写入失败：%v", err)
	}
	got, err := cli.Get(ctx, SyncFileName)
	if err != nil || string(got) != "zip-bytes-v2" {
		t.Fatalf("iCloud Get 异常：err=%v body=%q", err, string(got))
	}

	// iCloud 后台同步落盘的新内容不能被基于旧版本的提交覆盖。
	if err := cli.PutIfUnchanged(ctx, SyncFileName, []byte("mine"), []byte("zip-bytes-v1"), ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("旧版本应报告冲突：%v", err)
	}
	if err := cli.PutIfUnchanged(ctx, SyncFileName, []byte("mine"), got, ""); err != nil {
		t.Fatal(err)
	}

	// 验证快照目录列举与 .icloud 占位符名称还原
	if err := cli.EnsureDir(ctx, SnapshotsDirName); err != nil {
		t.Fatalf("EnsureDir snapshots 失败：%v", err)
	}
	if err := cli.Put(ctx, SnapshotsDirName+"/anikino-sync-20261226-150000.zip", []byte("s1"), "application/zip"); err != nil {
		t.Fatalf("写入快照失败：%v", err)
	}
	placeholderPath := filepath.Join(dir, SnapshotsDirName, ".anikino-sync-20261226-140000.zip.icloud")
	if err := os.WriteFile(placeholderPath, []byte("stub"), 0o600); err != nil {
		t.Fatalf("创建占位文件失败：%v", err)
	}
	entries, err := cli.ListDir(ctx, SnapshotsDirName)
	if err != nil {
		t.Fatalf("ListDir 失败：%v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("期望列出 2 个快照条目（含占位符还原），实际 %d：%+v", len(entries), entries)
	}

	// 路径穿越防护
	if _, err := cli.Get(ctx, "../outside.zip"); err == nil {
		t.Fatalf("期望路径穿越被拦截")
	}
	// 删除不存在文件应返回 nil
	if err := cli.Delete(ctx, "not-exists.zip"); err != nil {
		t.Fatalf("删除不存在文件应幂等成功：%v", err)
	}
}

func TestStripAndMergeDeviceLocalShelfSettings(t *testing.T) {
	localIDsA := map[string]struct{}{"local-a": {}}
	cfgA := model.DefaultSettings()
	cfgA.HomeShelfOrder = []string{"emby-1:anime", "local-a:local-dir:local-a:0", "emby-1:movie"}
	cfgA.HomeHiddenShelves = []string{"emby-1:anime", "local-a:local-dir:local-a:0"}
	cfgA.HomeHiddenMediaShelves = []string{"local-a:local-dir:local-a:0"}
	cfgA.HistoryHiddenShelves = []string{"emby-1:anime", "local-a:local-dir:local-a:1"}
	cfgA.ContinueHiddenShelves = []string{"emby-1:anime"}
	cfgA.SearchHiddenShelves = []string{"local-a:local-dir:local-a:1"}
	cfgA.RelatedHiddenShelves = []string{"emby-1:movie"}
	cfgA.HeroExcludedShelves = []string{"emby-1:anime", "local-a:local-dir:local-a:0"}

	stripped := StripLocalShelfSettings(cfgA, localIDsA)
	if len(stripped.HomeShelfOrder) != 2 || stripped.HomeShelfOrder[0] != "emby-1:anime" || stripped.HomeShelfOrder[1] != "emby-1:movie" {
		t.Fatalf("上传前未剔除本地源排序 key：%+v", stripped.HomeShelfOrder)
	}
	if len(stripped.HomeHiddenShelves) != 1 || stripped.HomeHiddenShelves[0] != "emby-1:anime" {
		t.Fatalf("上传前未剔除本地源海报行隐藏 key：%+v", stripped.HomeHiddenShelves)
	}
	if len(stripped.HomeHiddenMediaShelves) != 0 {
		t.Fatalf("上传前未剔除本地源媒体库隐藏 key：%+v", stripped.HomeHiddenMediaShelves)
	}
	if len(stripped.SearchHiddenShelves) != 0 {
		t.Fatalf("上传前未剔除本地源搜索隐藏 key：%+v", stripped.SearchHiddenShelves)
	}

	// 设备 B 拥有自己的本地源 local-b，合并后应保留 local-b 的隐藏与排序，同时应用设备 A 的 emby-1 设置。
	localIDsB := map[string]struct{}{"local-b": {}}
	cfgB := model.DefaultSettings()
	cfgB.HomeShelfOrder = []string{"local-b:local-dir:local-b:0", "emby-1:movie"}
	cfgB.HomeHiddenShelves = []string{"local-b:local-dir:local-b:0", "emby-1:old"}
	cfgB.HomeHiddenMediaShelves = []string{"local-b:local-dir:local-b:0"}
	cfgB.HistoryHiddenShelves = []string{"local-b:local-dir:local-b:1"}
	cfgB.HeroExcludedShelves = []string{"local-b:local-dir:local-b:0"}

	merged := MergeDeviceLocalShelfSettings(stripped, cfgB, localIDsB)
	if len(merged.HomeHiddenShelves) != 2 || merged.HomeHiddenShelves[0] != "emby-1:anime" || merged.HomeHiddenShelves[1] != "local-b:local-dir:local-b:0" {
		t.Fatalf("合并后海报行隐藏异常：%+v", merged.HomeHiddenShelves)
	}
	if len(merged.HomeHiddenMediaShelves) != 1 || merged.HomeHiddenMediaShelves[0] != "local-b:local-dir:local-b:0" {
		t.Fatalf("合并后媒体库隐藏未保留本机本地源：%+v", merged.HomeHiddenMediaShelves)
	}
	if len(merged.HistoryHiddenShelves) != 2 || merged.HistoryHiddenShelves[0] != "emby-1:anime" || merged.HistoryHiddenShelves[1] != "local-b:local-dir:local-b:1" {
		t.Fatalf("合并后观看记录隐藏异常：%+v", merged.HistoryHiddenShelves)
	}
	if len(merged.ContinueHiddenShelves) != 1 || merged.ContinueHiddenShelves[0] != "emby-1:anime" {
		t.Fatalf("合并后继续观看隐藏异常：%+v", merged.ContinueHiddenShelves)
	}

	// 兼容旧版同步包：远端 HomeHiddenMediaShelves 为 nil 时，应继承远端海报行隐藏并保留本机本地源隐藏。
	legacyRemote := model.DefaultSettings()
	legacyRemote.HomeHiddenShelves = []string{"emby-1:legacy"}
	legacyRemote.HomeHiddenMediaShelves = nil
	mergedLegacy := MergeDeviceLocalShelfSettings(legacyRemote, cfgB, localIDsB)
	if len(mergedLegacy.HomeHiddenMediaShelves) != 2 || mergedLegacy.HomeHiddenMediaShelves[0] != "emby-1:legacy" || mergedLegacy.HomeHiddenMediaShelves[1] != "local-b:local-dir:local-b:0" {
		t.Fatalf("旧版同步包媒体库隐藏继承异常：%+v", mergedLegacy.HomeHiddenMediaShelves)
	}
}

// TestSyncReadLimit 验证边界大小可以完整读取，串联压缩流的累计长度超限时拒绝整个结果。
func TestSyncReadLimit(t *testing.T) {
	first, err := gzipCompress([]byte("abcd"))
	if err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int64{7, 8} {
		zr, err := gzip.NewReader(io.MultiReader(bytes.NewReader(first), bytes.NewReader(first)))
		if err != nil {
			t.Fatal(err)
		}
		data, err := readSyncData(zr, limit)
		zr.Close()
		if limit == 8 && (err != nil || string(data) != "abcdabcd") {
			t.Fatalf("恰好到达限制应成功：%q, %v", data, err)
		}
		if limit == 7 && (data != nil || !errors.Is(err, errSyncTooLarge)) {
			t.Fatalf("超限不应返回截断数据：%q, %v", data, err)
		}
	}
}

// TestChangeManifest 拒绝新包中缺失的删除模块，同时允许没有操作计数的旧版清单。
func TestChangeManifest(t *testing.T) {
	payload := SyncPayload{SourceDeletions: []model.SourceDeletion{{SourceID: "gone", DeletedAt: 100}}}
	raw, _, err := EncodeEnvelope(payload, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var truncated bytes.Buffer
	writer := zip.NewWriter(&truncated)
	for _, file := range zr.File {
		if file.Name != zipSourceDeletionsFile {
			if err := writer.Copy(file); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecodeEnvelope(truncated.Bytes(), ""); err == nil {
		t.Fatal("缺失的删除记录被当作空数据")
	}
	old, manifest, err := DecodeEnvelope(raw, "")
	if err != nil {
		t.Fatal(err)
	}
	manifest.Changes = nil
	if _, _, err := validateSyncPayload(old, manifest); err != nil {
		t.Fatal(err)
	}
}

// TestConditionalCreateAndFallback 验证首次上传与无强 ETag 时，云端已变化均会阻止覆盖。
func TestConditionalCreateAndFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			_, _ = w.Write([]byte("other"))
			return
		}
		if r.Header.Get("If-None-Match") != "*" {
			t.Error("未保护首次创建或覆写了已变化的文件")
		}
		w.WriteHeader(http.StatusPreconditionFailed)
	}))
	defer srv.Close()
	c, err := NewClient(model.WebDAVSyncConfig{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, previous := range [][]byte{nil, []byte("old")} {
		if err := c.PutIfUnchanged(context.Background(), SyncFileName, []byte("new"), previous, ""); !errors.Is(err, ErrConflict) {
			t.Fatalf("应提示冲突：%v", err)
		}
	}
}
