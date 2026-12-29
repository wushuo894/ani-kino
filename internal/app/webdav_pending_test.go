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

// TestManualPushReplacesOldPasswordPackage 覆盖手动更换或清除同步密码后直接上传，并保留旧快照。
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
			if _, err := a.PushWebDAVSync(); err != nil || !archived.Load() || !uploaded.Load() {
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
