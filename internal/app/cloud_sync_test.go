package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/webdavsync"
)

// requireSyncOK 遇到非预期的准备错误就停止，避免把测试环境问题当作缺陷。
func requireSyncOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// newSyncDevice 使用独立 SQLite 库模拟一台设备。
func newSyncDevice(t *testing.T) *App {
	return openSyncTestApp(t, filepath.Join(t.TempDir(), "sync.db"))
}

// testDAVSource 创建不需要与真实服务器连接的非本地测试源。
func testDAVSource(id string) model.MediaSource {
	return model.MediaSource{ID: id, Name: id, Type: model.SourceWebDAV, URL: "https://dav.test/" + id}
}

// syncDevices 让测试包完整经历打包、编码、解码和合并。
func syncDevices(t *testing.T, from, to *App) {
	t.Helper()
	p, _, e := from.buildSyncPayload()
	requireSyncOK(t, e)
	raw, _, e := webdavsync.EncodeEnvelope(p, "test", "")
	requireSyncOK(t, e)
	decoded, env, e := webdavsync.DecodeEnvelope(raw, "")
	requireSyncOK(t, e)
	result, e := to.applySyncPayload(decoded, env, "auto-pull")
	requireSyncOK(t, e)
	if len(result.Warnings) > 0 {
		t.Fatal(result.Warnings)
	}
}

// TestCloudRoundTrip 测试双向同步后的最终数据。
func TestCloudRoundTrip(t *testing.T) {
	t.Run("local-default", func(t *testing.T) {
		a, b := newSyncDevice(t), newSyncDevice(t)
		local := model.MediaSource{ID: "only-here", Type: model.SourceLocal, Name: "local", LocalPaths: []string{"/test"}}
		requireSyncOK(t, a.store.SaveSource(local))
		cfg := model.DefaultSettings()
		cfg.DefaultHomeSourceID = local.ID
		requireSyncOK(t, a.store.SaveSettings(cfg))
		syncDevices(t, a, b)
		requireSyncOK(t, b.store.SaveSource(testDAVSource("b")))
		syncDevices(t, b, a)
		_, e := a.store.GetSource(local.ID)
		requireSyncOK(t, e)
		after, e := a.store.GetSettings()
		requireSyncOK(t, e)
		if after.DefaultHomeSourceID != local.ID {
			t.Errorf("本地目录源仍在，默认首页由 %q 变成 %q", local.ID, after.DefaultHomeSourceID)
		}
	})
	t.Run("remove-favorite", func(t *testing.T) {
		a, b := newSyncDevice(t), newSyncDevice(t)
		requireSyncOK(t, a.store.SaveSource(testDAVSource("dav")))
		requireSyncOK(t, a.store.UpsertFavorite("dav", "ep", 100))
		syncDevices(t, a, b)
		requireSyncOK(t, a.store.RemoveFavorite("dav", "ep"))
		syncDevices(t, a, b)
		favB, e := b.store.ListFavorites()
		requireSyncOK(t, e)
		syncDevices(t, b, a)
		favA, e := a.store.ListFavorites()
		requireSyncOK(t, e)
		if len(favA) > 0 || len(favB) > 0 {
			t.Errorf("取消收藏后，B 仍有 %d 条，回传后 A 重新出现 %d 条", len(favB), len(favA))
		}
		// 重新收藏不能被相同的旧删除记录再次清掉。
		_, e = a.store.ToggleFavorite("dav", "ep")
		requireSyncOK(t, e)
		syncDevices(t, b, a)
		syncDevices(t, a, b)
		favB, e = b.store.ListFavorites()
		requireSyncOK(t, e)
		if len(favB) != 1 {
			t.Fatal("重新收藏未传播")
		}
	})
	t.Run("local-source-same-id", func(t *testing.T) {
		a, b := newSyncDevice(t), newSyncDevice(t)
		local := model.MediaSource{ID: "old-fixed", Type: model.SourceLocal, Name: "local", LocalPaths: []string{"/test"}}
		requireSyncOK(t, a.store.SaveSource(local))
		requireSyncOK(t, b.store.SaveSource(testDAVSource(local.ID)))
		requireSyncOK(t, b.store.UpsertFavorite(local.ID, "remote", 1))
		requireSyncOK(t, a.store.UpsertFavorite(local.ID, "local", 2))
		packet, _, e := b.buildSyncPayload()
		requireSyncOK(t, e)
		d, cfg := newSharedDAV(t, packet, false)
		prepareCloudUpload(t, a, cfg)
		a.runAutoWebDAVPush(context.Background(), "test")
		pushed := readUploadedPayload(t, d)
		if len(pushed.Sources) != 1 || pushed.Sources[0].Type != model.SourceWebDAV || len(pushed.Favorites) != 1 || pushed.Favorites[0].ItemID != "remote" {
			t.Fatal("同 ID 的云端内容被本机目录数据覆盖")
		}
		localFav, e := a.store.ListFavorites()
		requireSyncOK(t, e)
		if len(localFav) != 1 || localFav[0].ItemID != "local" {
			t.Fatal("同 ID 目录的收藏被覆盖")
		}
		src, e := a.store.GetSource(local.ID)
		requireSyncOK(t, e)
		if src.Type != model.SourceLocal {
			t.Errorf("同 ID 远端源覆盖本地目录源：type=%s, paths=%v", src.Type, src.LocalPaths)
		}
	})
	t.Run("delete-and-new-id", func(t *testing.T) {
		a, b := newSyncDevice(t), newSyncDevice(t)
		old := testDAVSource("old")
		requireSyncOK(t, a.store.SaveSource(old))
		syncDevices(t, a, b)
		requireSyncOK(t, a.DeleteSource(old.ID))
		fresh := old
		fresh.ID = newID()
		requireSyncOK(t, b.store.SaveSource(fresh))
		syncDevices(t, a, b)
		syncDevices(t, b, a)
		for _, dev := range []*App{a, b} {
			sources, e := dev.store.ListSources()
			requireSyncOK(t, e)
			if len(sources) != 1 || sources[0].ID != fresh.ID {
				t.Error("删旧源后新 ID 不符合预期")
			}
		}
	})
}

// sharedDAV 模拟有 ETag 的共享 WebDAV 主文件，并可让两个上传者先读到同一个版本。
type sharedDAV struct {
	mu                        sync.Mutex
	data                      []byte
	version, requests, writes int
	both                      chan struct{}
}

// ServeHTTP 按请求处理读取、条件写入以及测试用的并发屏障。
func (d *sharedDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == "MKCOL" || strings.Contains(r.URL.Path, "/snapshots/") {
		w.WriteHeader(201)
		return
	}
	if r.Method == "GET" {
		d.mu.Lock()
		data, ver := d.data, d.version
		d.requests++
		if d.both != nil && d.requests == 2 {
			close(d.both)
		}
		d.mu.Unlock()
		if d.both != nil {
			select {
			case <-d.both:
			case <-time.After(5 * time.Second):
				w.WriteHeader(504)
				return
			}
		}
		tag := fmt.Sprintf("%q", fmt.Sprint(ver))
		w.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(304)
			return
		}
		_, _ = w.Write(data)
		return
	}
	if r.Method == "PUT" {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if match := r.Header.Get("If-Match"); match != "" && match != fmt.Sprintf("%q", fmt.Sprint(d.version)) {
			w.WriteHeader(412)
			return
		}
		d.data = body
		d.writes++
		d.version++
		w.WriteHeader(204)
		return
	}
	w.WriteHeader(405)
}

// newSharedDAV 生成本地共享云端内容，正常设备已获取此版本。
func newSharedDAV(t *testing.T, p webdavsync.SyncPayload, barrier bool) (*sharedDAV, model.WebDAVSyncConfig) {
	raw, env, e := webdavsync.EncodeEnvelope(p, "test", "")
	requireSyncOK(t, e)
	d := &sharedDAV{data: raw, version: 1}
	if barrier {
		d.both = make(chan struct{})
	}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	cfg := model.DefaultWebDAVSyncConfig()
	cfg.URL, cfg.AutoSyncEnabled, cfg.AllowBackgroundSync = srv.URL, true, true
	cfg.LastRemoteUpdatedAt = env.UpdatedAt
	if barrier {
		cfg.LastRemoteDigest = syncDigest(raw)
	}
	cfg.LastSnapshotAt = env.UpdatedAt
	return d, cfg
}

// prepareCloudUpload 在本地登记待上传版本。
func prepareCloudUpload(t *testing.T, a *App, cfg model.WebDAVSyncConfig) {
	requireSyncOK(t, a.store.SaveWebDAVSyncConfig(cfg))
	requireSyncOK(t, a.store.MarkSyncPending(syncTargetKey(cfg), newID()))
}

// readUploadedPayload 读回同步主文件中的最终内容。
func readUploadedPayload(t *testing.T, d *sharedDAV) webdavsync.SyncPayload {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, _, e := webdavsync.DecodeEnvelope(d.data, "")
	requireSyncOK(t, e)
	return p
}

// TestCloudAutoPush 检查不同设备并发写和远端更新时的上传合并。
func TestCloudAutoPush(t *testing.T) {
	t.Run("concurrent", func(t *testing.T) {
		d, cfg := newSharedDAV(t, webdavsync.SyncPayload{Settings: model.DefaultSettings()}, true)
		devices := []*App{newSyncDevice(t), newSyncDevice(t)}
		for i, dev := range devices {
			requireSyncOK(t, dev.store.SaveSource(testDAVSource(fmt.Sprintf("src-%d", i))))
			prepareCloudUpload(t, dev, cfg)
		}
		var wg sync.WaitGroup
		for _, dev := range devices {
			wg.Go(func() { dev.runAutoWebDAVPush(context.Background(), "test") })
		}
		wg.Wait()
		cleared := 0
		for _, dev := range devices {
			version, e := dev.store.PendingSyncVersion(syncTargetKey(cfg))
			requireSyncOK(t, e)
			if version == "" {
				cleared++
			}
		}
		p := readUploadedPayload(t, d)
		if len(p.Sources) != 2 || cleared != 2 || d.writes != 2 {
			t.Errorf("两台设备成功 PUT %d 次，待上传已确认 %d 台，云端仅剩 %d 个播放源", d.writes, cleared, len(p.Sources))
		}
	})
	t.Run("pending-edit", func(t *testing.T) {
		src := testDAVSource("shared")
		src.Name = "old"
		d, cfg := newSharedDAV(t, webdavsync.SyncPayload{Sources: []model.MediaSource{src, testDAVSource("other")}, Settings: model.DefaultSettings()}, false)
		cfg.LastRemoteUpdatedAt--
		a := newSyncDevice(t)
		src.Name = "new"
		requireSyncOK(t, a.store.SaveSource(src))
		prepareCloudUpload(t, a, cfg)
		a.runAutoWebDAVPush(context.Background(), "test")
		p := readUploadedPayload(t, d)
		local, e := a.store.GetSource(src.ID)
		requireSyncOK(t, e)
		pending, e := a.store.PendingSyncVersion(syncTargetKey(cfg))
		requireSyncOK(t, e)
		if len(p.Sources) != 2 || local.Name != src.Name || pending != "" {
			t.Fatal("预合并丢失本机修改或云端新增源")
		}
		for _, v := range p.Sources {
			if v.ID == src.ID && v.Name != src.Name {
				t.Fatal("上传包丢失本机编辑")
			}
		}
	})
	t.Run("slower-clock", func(t *testing.T) {
		d, cfg := newSharedDAV(t, webdavsync.SyncPayload{Sources: []model.MediaSource{testDAVSource("other")}, Settings: model.DefaultSettings()}, false)
		cfg.LastRemoteUpdatedAt += 60000
		cfg.LastRemoteDigest = "previous-digest"
		a := newSyncDevice(t)
		requireSyncOK(t, a.store.SaveSource(testDAVSource("mine")))
		prepareCloudUpload(t, a, cfg)
		a.runAutoWebDAVPull()
		a.runAutoWebDAVPush(context.Background(), "test")
		p := readUploadedPayload(t, d)
		if len(p.Sources) != 2 {
			t.Errorf("远端时间戳落后一分钟，自动拉取及上传后云端只剩 %d 个播放源，GET %d 次 PUT %d 次", len(p.Sources), d.requests, d.writes)
		}
	})
	t.Run("automatic-delete-and-offline-add", func(t *testing.T) {
		old := testDAVSource("old")
		d, cfg := newSharedDAV(t, webdavsync.SyncPayload{SourceDeletions: []model.SourceDeletion{{SourceID: old.ID, DeletedAt: time.Now().UnixMilli()}}, Settings: model.DefaultSettings()}, false)
		cfg.LastRemoteUpdatedAt--
		a := newSyncDevice(t)
		requireSyncOK(t, a.store.SaveSource(old))
		requireSyncOK(t, a.store.SaveSource(testDAVSource("new")))
		prepareCloudUpload(t, a, cfg)
		a.runAutoWebDAVPush(context.Background(), "test")
		p := readUploadedPayload(t, d)
		if len(p.Sources) != 1 || p.Sources[0].ID != "new" || len(p.SourceDeletions) != 1 {
			t.Errorf("自动合并删除与离线新增失败")
		}
	})
}

// TestCloudPartialImport 模拟暂时无法写入一项，检查同一包能否重试，以及下次上传是否保护该项。
func TestCloudPartialImport(t *testing.T) {
	d, cfg := newSharedDAV(t, webdavsync.SyncPayload{Sources: []model.MediaSource{testDAVSource("ok"), testDAVSource("retry")}, Settings: model.DefaultSettings()}, false)
	incoming := cfg.LastRemoteUpdatedAt
	cfg.LastRemoteUpdatedAt = 0
	path := filepath.Join(t.TempDir(), "temporary.db")
	a := openSyncTestApp(t, path)
	requireSyncOK(t, a.store.SaveWebDAVSyncConfig(cfg))
	// 只对独立的临时数据库模拟单条播放源写入失败。
	tmp, e := sql.Open("sqlite", path)
	requireSyncOK(t, e)
	defer tmp.Close()
	_, e = tmp.Exec("CREATE TRIGGER stop_one BEFORE INSERT ON media_sources WHEN NEW.id='retry' BEGIN SELECT RAISE(FAIL,'temporary error'); END;")
	requireSyncOK(t, e)
	a.runAutoWebDAVPull()
	_, e = tmp.Exec("DROP TRIGGER stop_one")
	requireSyncOK(t, e)
	after, e := a.store.GetWebDAVSyncConfig()
	requireSyncOK(t, e)
	a.webdavLastPullAt = time.Now().Add(-1 * time.Hour)
	a.runAutoWebDAVPull()
	_, readErr := a.store.GetSource("retry")
	requireSyncOK(t, a.store.SaveSource(testDAVSource("mine")))
	requireSyncOK(t, a.store.MarkSyncPending(syncTargetKey(cfg), newID()))
	a.runAutoWebDAVPush(context.Background(), "test")
	p := readUploadedPayload(t, d)
	if after.LastRemoteUpdatedAt == incoming || after.LastSyncError == "" || readErr != nil || len(p.Sources) != 3 {
		t.Errorf("临时错误后已确认版本=%t, 错误记录=%q, 后续拉取缺项=%t, 再次上传后主包只剩 %d/3 项", after.LastRemoteUpdatedAt == incoming, after.LastSyncError, readErr != nil, len(p.Sources))
	}
}

// TestCloudRestoreVersion 主动恢复在各端胜过已看到的删除，新一轮主动删除仍正常传播。
func TestCloudRestoreVersion(t *testing.T) {
	a, b := newSyncDevice(t), newSyncDevice(t)
	src := testDAVSource("shared")
	requireSyncOK(t, a.store.SaveSource(src))
	snap, _, err := a.buildSyncPayload()
	requireSyncOK(t, err)
	syncDevices(t, a, b)
	requireSyncOK(t, a.DeleteSource(src.ID))
	syncDevices(t, a, b)
	deleted, _, err := a.buildSyncPayload()
	requireSyncOK(t, err)
	_, err = b.applySyncPayload(snap, webdavsync.Envelope{}, "restore")
	requireSyncOK(t, err)
	_, err = b.applySyncPayload(deleted, webdavsync.Envelope{}, "auto-pull")
	requireSyncOK(t, err)
	_, err = b.store.GetSource(src.ID)
	requireSyncOK(t, err)
	syncDevices(t, b, a)
	_, err = a.store.GetSource(src.ID)
	requireSyncOK(t, err)
	requireSyncOK(t, a.DeleteSource(src.ID))
	syncDevices(t, a, b)
	if _, err = b.store.GetSource(src.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("主动删除未传播：%v", err)
	}
}

// TestCloudManualMerge 手动上传也必须导入云端新增的源和删除记录。
func TestCloudManualMerge(t *testing.T) {
	d, cfg := newSharedDAV(t, webdavsync.SyncPayload{
		Sources:         []model.MediaSource{testDAVSource("other")},
		SourceDeletions: []model.SourceDeletion{{SourceID: "deleted", DeletedAt: time.Now().UnixMilli()}},
		Settings:        model.DefaultSettings()}, false)
	a := newSyncDevice(t)
	requireSyncOK(t, a.store.SaveSource(testDAVSource("deleted")))
	requireSyncOK(t, a.store.SaveSource(testDAVSource("new")))
	prepareCloudUpload(t, a, cfg)
	_, err := a.PushWebDAVSync()
	requireSyncOK(t, err)
	p := readUploadedPayload(t, d)
	if len(p.Sources) != 2 || len(p.SourceDeletions) != 1 || p.SourceDeletions[0].SourceID != "deleted" {
		t.Fatal("手动上传未保留远端变化")
	}
	for _, s := range p.Sources {
		if s.ID == "deleted" {
			t.Fatal("手动上传复活了已删源")
		}
	}
}

// TestCloudEditsInFlight 只清除上传开始时看到的编辑，之后的编辑和远端更新互不覆盖。
func TestCloudEditsInFlight(t *testing.T) {
	a := newSyncDevice(t)
	src := testDAVSource("edit")
	requireSyncOK(t, a.store.SaveSource(src))
	pending, _, err := a.store.SourceSyncState()
	requireSyncOK(t, err)
	local := src
	local.Name = "修改后"
	requireSyncOK(t, a.store.SaveSource(local))
	requireSyncOK(t, a.store.ConfirmSourceEdits(pending))
	ok, err := a.store.MergeCloudSource(src, 0, false)
	requireSyncOK(t, err)
	if ok {
		t.Fatal("上一轮上传确认清除了最新编辑")
	}
	pending, _, err = a.store.SourceSyncState()
	requireSyncOK(t, err)
	requireSyncOK(t, a.store.ConfirmSourceEdits(pending))
	ok, err = a.store.MergeCloudSource(src, 0, false)
	requireSyncOK(t, err)
	if !ok {
		t.Fatal("已上传后仍拦截其他设备的正常更新")
	}
}

// TestCloudWriteConflicts 连续冲突不能确认本机改动，显式覆盖遇到并发更新也应停止。
func TestCloudWriteConflicts(t *testing.T) {
	raw, _, err := webdavsync.EncodeEnvelope(webdavsync.SyncPayload{Settings: model.DefaultSettings()}, "test", "")
	requireSyncOK(t, err)
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET":
			w.Header().Set("ETag", `"base"`)
			_, _ = w.Write(raw)
		case r.Method == "PUT" && !strings.Contains(r.URL.Path, "/snapshots/"):
			if r.Header.Get("If-Match") != `"base"` {
				t.Error("缺少主文件版本前提")
			}
			writes.Add(1)
			w.WriteHeader(http.StatusPreconditionFailed)
		default:
			w.WriteHeader(http.StatusCreated)
		}
	}))
	defer srv.Close()
	a := newSyncDevice(t)
	cfg := model.WebDAVSyncConfig{URL: srv.URL, AutoSyncEnabled: true, AllowBackgroundSync: true, LastSnapshotAt: time.Now().UnixMilli()}
	requireSyncOK(t, a.store.SaveSource(testDAVSource("mine")))
	prepareCloudUpload(t, a, cfg)
	a.runAutoWebDAVPush(context.Background(), "test")
	if writes.Load() != 3 {
		t.Fatalf("预期最多三次写入，实际 %d", writes.Load())
	}
	if _, err := a.ForcePushWebDAVSync(); !errors.Is(err, webdavsync.ErrConflict) || writes.Load() != 4 {
		t.Fatalf("显式覆盖不应在冲突时自动重试，写入次数 %d，错误 %v", writes.Load(), err)
	}
	edits, _, err := a.store.SourceSyncState()
	requireSyncOK(t, err)
	pending, err := a.store.PendingSyncVersion(syncTargetKey(cfg))
	requireSyncOK(t, err)
	if edits["mine"] == "" || pending == "" {
		t.Fatal("失败的上传错误确认了本机版本")
	}
}
