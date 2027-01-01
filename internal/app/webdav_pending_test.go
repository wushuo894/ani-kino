package app

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store"
	"github.com/wushuo894/ani-kino/internal/webdavsync"
)

// openSyncTestApp 使用独立数据库，结束时取消防抖任务，不触发退出上传。
func openSyncTestApp(t *testing.T, path string) *App {
	t.Helper()
	db, err := store.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{store: db}
	t.Cleanup(func() {
		a.webdavAutoMu.Lock()
		a.webdavAutoClosing = true
		a.stopAutoTimerLocked()
		a.stopCloudPullTimerLocked()
		a.webdavAutoMu.Unlock()
		db.Close()
	})
	return a
}

// TestManualPushReplacesOldPasswordPackage 验证普通上传阻止错误密码，仅确认覆盖时替换并归档旧包。
func TestManualPushReplacesOldPasswordPackage(t *testing.T) {
	oldRaw, _, err := webdavsync.EncodeEnvelope(webdavsync.SyncPayload{}, "test", "old-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, password string }{
		{"更换密码", "new-password"},
		{"清除密码", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := openSyncTestApp(t, filepath.Join(t.TempDir(), "sync.db"))
			var archived, uploaded atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case "GET":
					_, _ = w.Write(oldRaw)
				case "MKCOL":
					w.WriteHeader(http.StatusCreated)
				case "PUT":
					raw, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if strings.Contains(r.URL.Path, "/snapshots/") {
						archived.Store(bytes.Equal(raw, oldRaw))
					} else {
						_, env, err := webdavsync.DecodeEnvelope(raw, tt.password)
						uploaded.Store(err == nil && env.Encrypted == (tt.password != ""))
					}
					w.WriteHeader(http.StatusCreated)
				default:
					w.WriteHeader(http.StatusMethodNotAllowed)
				}
			}))
			defer srv.Close()
			cfg := model.WebDAVSyncConfig{URL: srv.URL, EncryptionPassword: tt.password, MaxSnapshots: 3}
			if err := a.store.SaveWebDAVSyncConfig(cfg); err != nil {
				t.Fatal(err)
			}
			if _, err := a.PushWebDAVSync(); err == nil || archived.Load() || uploaded.Load() {
				t.Fatal("普通上传不应覆盖无法解密的主文件")
			}
			if _, err := a.ForcePushWebDAVSync(); err != nil || !archived.Load() || !uploaded.Load() {
				t.Fatalf("手动上传未替换旧包或归档失败：归档=%t 上传=%t，错误=%v", archived.Load(), uploaded.Load(), err)
			}
		})
	}
}

// TestSyncTargetChange 验证旧目录的同步进度不会跳过新目录较早的有效数据。
func TestSyncTargetChange(t *testing.T) {
	a := openSyncTestApp(t, filepath.Join(t.TempDir(), "sync.db"))
	raw, env, err := webdavsync.EncodeEnvelope(webdavsync.SyncPayload{Sources: []model.MediaSource{{ID: "remote", Name: "remote", Type: model.SourceAniRSS}}}, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(raw) }))
	defer srv.Close()
	cfg := model.WebDAVSyncConfig{URL: srv.URL, AutoSyncEnabled: true, AllowBackgroundSync: true, RemoteDir: "/old", LastSnapshotAt: 1, LastRemoteUpdatedAt: env.UpdatedAt + 1000}
	if err := a.store.SaveWebDAVSyncConfig(cfg); err != nil {
		t.Fatal(err)
	}
	a.scheduleAutoWebDAVPush("old")
	cfg.RemoteDir = "/new"
	if err := a.SaveWebDAVSyncConfig(cfg); err != nil {
		t.Fatal(err)
	}
	saved, err := a.GetWebDAVSyncConfig()
	if err != nil || saved.LastRemoteUpdatedAt != 0 || saved.LastSnapshotAt != 0 || a.webdavAutoTimer != nil {
		t.Fatalf("旧状态泄漏 %v", err)
	}
	a.runAutoWebDAVPull()
	if _, err := a.store.GetSource("remote"); err != nil {
		t.Fatal(err)
	}
}

// TestCorruptRemoteBlocksPush 空响应、非法 ZIP 和只有清单的包均不能触发自动覆盖。
func TestCorruptRemoteBlocksPush(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte(`{"schemaVersion":2,"updatedAt":1}`)); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"empty": nil, "bad": []byte("bad"), "partial": buf.Bytes()} {
		t.Run(name, func(t *testing.T) {
			a := openSyncTestApp(t, filepath.Join(t.TempDir(), "sync.db"))
			var writes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case "GET":
					w.Write(raw)
				case "PUT":
					writes.Add(1)
				default:
					w.WriteHeader(201)
				}
			}))
			defer srv.Close()
			cfg := model.WebDAVSyncConfig{URL: srv.URL, AutoSyncEnabled: true, AllowBackgroundSync: true, LastRemoteUpdatedAt: 2}
			if err := a.store.SaveWebDAVSyncConfig(cfg); err != nil {
				t.Fatal(err)
			}
			a.scheduleAutoWebDAVPush("test")
			a.runAutoWebDAVPush(context.Background(), "test")
			saved, err := a.GetWebDAVSyncConfig()
			if err != nil || saved.LastSyncError == "" || writes.Load() != 0 {
				t.Fatalf("异常包未阻止写入 %v", err)
			}
		})
	}
}

// TestPendingChangeDuringUpload 在第一次 PUT 中新增播放源，模拟退出后从同一数据库恢复并再次上传。
func TestPendingChangeDuringUpload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sync.db")
	a := openSyncTestApp(t, path)
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			w.WriteHeader(404)
			return
		case "PUT":
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			payload, _, err := webdavsync.DecodeEnvelope(data, "")
			if err != nil {
				t.Error(err)
				return
			}
			if writes.Add(1) == 1 {
				if len(payload.Sources) != 0 {
					t.Error("首次上传不应包含新源")
				}
				if err := a.store.SaveSource(model.MediaSource{ID: "new", Name: "new", Type: model.SourceAniRSS}); err != nil {
					t.Error(err)
				}
				a.scheduleAutoWebDAVPush("new")
			} else if len(payload.Sources) != 1 || payload.Sources[0].ID != "new" {
				t.Error("补传缺少新增播放源")
			}
		}
		w.WriteHeader(201)
	}))
	defer srv.Close()
	cfg := model.WebDAVSyncConfig{URL: srv.URL, AutoSyncEnabled: true, AllowBackgroundSync: true, LastSnapshotAt: time.Now().UnixMilli()}
	if err := a.SaveWebDAVSyncConfig(cfg); err != nil {
		t.Fatal(err)
	}
	a.scheduleAutoWebDAVPush("initial")
	a.runAutoWebDAVPush(context.Background(), "test")
	a.webdavAutoMu.Lock()
	pending := a.webdavAutoTimer != nil
	a.stopAutoTimerLocked()
	a.webdavAutoMu.Unlock()
	if !pending || writes.Load() != 1 {
		t.Fatal("新增任务未保留")
	}
	if err := a.store.Close(); err != nil {
		t.Fatal(err)
	}
	b := openSyncTestApp(t, path)
	b.runAutoWebDAVPush(context.Background(), "restart")
	version, err := b.store.PendingSyncVersion(syncTargetKey(cfg))
	if err != nil || version != "" || writes.Load() != 2 {
		t.Fatalf("重启补传异常 %v", err)
	}
}

// TestCloudPullFrequency 验证后台开关、拉取节流和条件请求共用同一入口。
func TestCloudPullFrequency(t *testing.T) {
	a := openSyncTestApp(t, filepath.Join(t.TempDir(), "sync.db"))
	raw, _, err := webdavsync.EncodeEnvelope(webdavsync.SyncPayload{}, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	var requests, conditional atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("ETag", `"sync-v1"`)
		if r.Header.Get("If-None-Match") == `"sync-v1"` {
			conditional.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write(raw)
	}))
	defer srv.Close()
	cfg := model.DefaultWebDAVSyncConfig()
	cfg.URL, cfg.AutoSyncEnabled, cfg.AllowBackgroundSync = srv.URL, true, false
	if err := a.SaveWebDAVSyncConfig(cfg); err != nil {
		t.Fatal(err)
	}

	a.checkCloudUpdates()
	if requests.Load() != 0 || a.webdavPullTimer != nil {
		t.Fatal("关闭后台同步后发起了拉取或重新安排了计时器")
	}

	cfg.AllowBackgroundSync = true
	if err := a.store.SaveWebDAVSyncConfig(cfg); err != nil {
		t.Fatal(err)
	}
	a.runAutoWebDAVPull()
	a.webdavLastPullAt = time.Now().Add(-time.Minute)
	a.runAutoWebDAVPull()
	if requests.Load() != 1 {
		t.Fatal("拉取没有遵守默认五分钟间隔")
	}
	a.webdavLastPullAt = time.Now().Add(-5 * time.Minute)
	a.runAutoWebDAVPull()
	if requests.Load() != 2 || conditional.Load() != 1 {
		t.Fatal("到期后未使用条件请求")
	}
}

// TestSourceDeletionCloudSync 覆盖跨设备删除播放源、保护未上传新源、防止旧包复活以及历史快照恢复。
func TestSourceDeletionCloudSync(t *testing.T) {
	devA := openSyncTestApp(t, filepath.Join(t.TempDir(), "a.db"))
	devB := openSyncTestApp(t, filepath.Join(t.TempDir(), "b.db"))

	src1 := model.MediaSource{ID: "src-1", Name: "主 Emby", Type: model.SourceEmby, URL: "https://emby1.test"}
	src2 := model.MediaSource{ID: "src-2", Name: "备 Emby", Type: model.SourceEmby, URL: "https://emby2.test"}
	localSrc := model.MediaSource{ID: "local-1", Name: "本地目录", Type: model.SourceLocal, LocalPaths: []string{"/media"}}

	// 两台设备都以 src-1 为默认首页，确保旧快照也带有这个 ID。
	for _, a := range []*App{devA, devB} {
		if err := a.store.SaveSource(src1); err != nil {
			t.Fatal(err)
		}
		if err := a.store.SaveSource(localSrc); err != nil {
			t.Fatal(err)
		}
		settings, err := a.store.GetSettings()
		if err != nil {
			t.Fatal(err)
		}
		settings.DefaultHomeSourceID = src1.ID
		if err := a.store.SaveSettings(settings); err != nil {
			t.Fatal(err)
		}
	}
	// 设备 B 额外新建一个尚未上传的源。
	if err := devB.store.SaveSource(src2); err != nil {
		t.Fatal(err)
	}

	// 1. 先保存一份包含 src-1 的旧快照，稍后用于验证防复活与快照恢复
	oldSnapshotPayload, _, err := devA.buildSyncPayload()
	if err != nil {
		t.Fatal(err)
	}
	if oldSnapshotPayload.Settings.DefaultHomeSourceID != src1.ID {
		t.Fatal("有效的默认首页源应随快照上传")
	}
	oldSnapshotEnv := webdavsync.Envelope{UpdatedAt: time.Now().UnixMilli()}

	// 2. 设备 A 删除 src-1 并打包
	if err := devA.DeleteSource(src1.ID); err != nil {
		t.Fatal(err)
	}
	afterDeletePayload, _, err := devA.buildSyncPayload()
	if err != nil {
		t.Fatal(err)
	}
	if len(afterDeletePayload.SourceDeletions) != 1 || afterDeletePayload.SourceDeletions[0].SourceID != src1.ID {
		t.Fatalf("设备 A 打包缺少 src-1 删除记录：%+v", afterDeletePayload.SourceDeletions)
	}

	// 3. 设备 B 拉取同步包：src-1 应被删除且默认首页重置，本地源与未上传的 src-2 应保留
	// 模拟旧版客户端上传删除记录时仍携带原首页配置。
	afterDeletePayload.Settings.DefaultHomeSourceID = src1.ID
	res, err := devB.applySyncPayload(afterDeletePayload, webdavsync.Envelope{UpdatedAt: time.Now().UnixMilli()}, "pull")
	if err != nil {
		t.Fatalf("设备 B 应用同步包失败：%v", err)
	}
	if !strings.Contains(res.Summary, "移除 1 个") {
		t.Fatalf("同步摘要应体现移除数量：%s", res.Summary)
	}
	if _, err := devB.store.GetSource(src1.ID); err == nil {
		t.Fatal("设备 B 的 src-1 应被同步删除")
	}
	if _, err := devB.store.GetSource(src2.ID); err != nil {
		t.Fatalf("设备 B 未上传的新增源 src-2 不应被误删：%v", err)
	}
	if _, err := devB.store.GetSource(localSrc.ID); err != nil {
		t.Fatalf("设备 B 本地目录源不应被删除：%v", err)
	}
	if curSettings, err := devB.store.GetSettings(); err != nil || curSettings.DefaultHomeSourceID != "" {
		t.Fatalf("被删源的默认首页配置应清空：got=%q err=%v", curSettings.DefaultHomeSourceID, err)
	}

	// 4. 模拟旧同步包再次到达（如预合并或离线设备旧包）：普通拉取应拦截 src-1 不让其复活
	if _, err := devB.applySyncPayload(oldSnapshotPayload, oldSnapshotEnv, "auto-pull"); err != nil {
		t.Fatalf("设备 B 合并旧包失败：%v", err)
	}
	if _, err := devB.store.GetSource(src1.ID); err == nil {
		t.Fatal("旧同步包不应使已删除的 src-1 复活")
	}
	if cfg, err := devB.store.GetSettings(); err != nil || cfg.DefaultHomeSourceID != "" {
		t.Fatalf("旧包不应恢复失效的默认首页源：got=%q err=%v", cfg.DefaultHomeSourceID, err)
	}

	// 5. 显式执行历史快照恢复（restore）：应成功恢复 src-1 并清除本机墓碑
	if _, err := devB.applySyncPayload(oldSnapshotPayload, oldSnapshotEnv, "restore"); err != nil {
		t.Fatalf("设备 B 恢复历史快照失败：%v", err)
	}
	if _, err := devB.store.GetSource(src1.ID); err != nil {
		t.Fatalf("历史快照恢复应还原 src-1：%v", err)
	}
	if deleted, err := devB.store.IsSourceDeleted(src1.ID); err != nil || deleted {
		t.Fatalf("历史快照恢复后应清除 src-1 的删除墓碑：deleted=%v err=%v", deleted, err)
	}
	if cfg, err := devB.store.GetSettings(); err != nil || cfg.DefaultHomeSourceID != src1.ID {
		t.Fatalf("快照还原播放源后应保留有效的默认首页：got=%q err=%v", cfg.DefaultHomeSourceID, err)
	}
}

// TestSyncHomeSourceExport 验证同步包不会携带失效或本机目录源的首页 ID，打包不改本机设置。
func TestSyncHomeSourceExport(t *testing.T) {
	a := openSyncTestApp(t, filepath.Join(t.TempDir(), "home.db"))
	if err := a.store.SaveSource(model.MediaSource{ID: "local", Name: "本地目录", Type: model.SourceLocal}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"missing", "local"} {
		cfg := model.DefaultSettings()
		cfg.DefaultHomeSourceID = id
		if err := a.store.SaveSettings(cfg); err != nil {
			t.Fatal(err)
		}
		payload, _, err := a.buildSyncPayload()
		if err != nil {
			t.Fatal(err)
		}
		if payload.Settings.DefaultHomeSourceID != "" {
			t.Fatalf("同步包包含未导出的首页源 %q", id)
		}
		if saved, err := a.store.GetSettings(); err != nil || saved.DefaultHomeSourceID != id {
			t.Fatalf("打包不应改写本机默认首页 %q：got=%q err=%v", id, saved.DefaultHomeSourceID, err)
		}
	}
}
