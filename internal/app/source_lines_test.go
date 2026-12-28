package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/store"
)

func TestProbeSourceLine_EmbyPublicInfo(t *testing.T) {
	fastSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/System/Info/Public" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ServerName":"Fast"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer fastSrv.Close()

	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(40 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer slowSrv.Close()

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer errSrv.Close()

	src := model.MediaSource{
		ID:   "emby-1",
		Type: model.SourceEmby,
		Lines: []model.SourceLine{
			{ID: "l-err", Name: "故障线路", URL: errSrv.URL},
			{ID: "l-slow", Name: "较慢线路", URL: slowSrv.URL},
			{ID: "l-fast", Name: "最快线路", URL: fastSrv.URL},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rErr := probeSourceLine(ctx, src, src.Lines[0])
	if rErr.OK {
		t.Fatalf("expected 502 line to fail, got ok=%v", rErr.OK)
	}
	rSlow := probeSourceLine(ctx, src, src.Lines[1])
	rFast := probeSourceLine(ctx, src, src.Lines[2])
	if !rSlow.OK || !rFast.OK {
		t.Fatalf("expected slow & fast lines ok, got slow=%+v fast=%+v", rSlow, rFast)
	}
	if rFast.LatencyMs > rSlow.LatencyMs {
		t.Fatalf("expected fast (%dms) <= slow (%dms)", rFast.LatencyMs, rSlow.LatencyMs)
	}
}

// TestSourceLineSwitchKeepsDefaults 验证切换线路时独立应用 TLS 策略，并保留旧版代理字段。
func TestSourceLineSwitchKeepsDefaults(t *testing.T) {
	a := openLineTestApp(t)
	src := model.MediaSource{
		ID: "source", Type: model.SourceEmby, ProxyURL: "http://proxy.example:8080",
		Lines: []model.SourceLine{
			{ID: "default", URL: "http://default.example"},
			{ID: "direct", URL: "http://direct.example", ProxyURL: "direct", SkipTLSVerify: true},
		},
	}
	if err := a.store.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	direct, err := a.SwitchSourceLine(src.ID, "direct")
	if err != nil {
		t.Fatal(err)
	}
	if !direct.SkipTLSVerifyForActiveLine() {
		t.Fatal("激活线路的 TLS 策略未生效")
	}
	if len(direct.Lines) != 2 || direct.ProxyURL != src.ProxyURL || direct.Lines[1].ProxyURL != "direct" {
		t.Fatal("切换线路时丢失了旧版代理字段")
	}
	if direct.SkipTLSVerifyForLine(direct.Lines[0]) {
		t.Fatal("备用线路继承了激活线路的 TLS 策略")
	}
	restored, err := a.SwitchSourceLine(src.ID, "default")
	if err != nil {
		t.Fatal(err)
	}
	if restored.SkipTLSVerifyForActiveLine() {
		t.Fatal("恢复默认线路后仍在跳过 TLS 证书校验")
	}
}

// TestSourceLineFailoverValidatesRequest 验证拒绝探测及原请求失败的线路均不会被提交。
func TestSourceLineFailoverValidatesRequest(t *testing.T) {
	server := func(status int, delay time.Duration) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(delay)
			w.WriteHeader(status)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	a := openLineTestApp(t)
	src := model.MediaSource{
		ID: "source", Type: model.SourceEmby, AutoFailover: true,
		Lines: []model.SourceLine{
			{ID: "original", URL: server(http.StatusBadGateway, 0)},
			{ID: "forbidden", URL: server(http.StatusForbidden, 0)},
			{ID: "broken", URL: server(http.StatusOK, 0)},
			{ID: "working", URL: server(http.StatusOK, 30*time.Millisecond)},
		},
	}
	if err := a.store.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	current, err := a.store.GetSource(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	var attempted []string
	probe := func(_ context.Context, candidate model.MediaSource) error {
		attempted = append(attempted, candidate.ActiveLineID)
		if candidate.ActiveLineID != "working" {
			return errors.New("无法读取媒体")
		}
		return nil
	}
	if a.recoverSourceLine(context.Background(), *current, netproxy.HTTPStatusError{Code: 404}, probe) || len(attempted) != 0 {
		t.Fatal("作品不存在时不应开始故障转移")
	}
	if !a.recoverSourceLine(context.Background(), *current, netproxy.HTTPStatusError{Code: 503}, probe) {
		t.Fatal("可读的备用线路未被选中")
	}
	if len(attempted) != 2 || attempted[0] != "broken" || attempted[1] != "working" {
		t.Fatalf("尝试线路顺序错误：%v", attempted)
	}
	saved, err := a.store.GetSource(src.ID)
	if err != nil || saved.ActiveLineID != "working" {
		t.Fatalf("备用线路未正确写入：%v", err)
	}
}

// TestSourceLineFailoverRespectsManualSwitch 验证过期测速结果不会覆盖手动切线。
func TestSourceLineFailoverRespectsManualSwitch(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer primary.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer backup.Close()
	a := openLineTestApp(t)
	src := model.MediaSource{
		ID: "source", Type: model.SourceEmby, AutoFailover: true,
		Lines: []model.SourceLine{
			{ID: "a", URL: primary.URL},
			{ID: "b", URL: backup.URL},
			{ID: "manual", URL: primary.URL + "/other"},
		},
	}
	if err := a.store.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	current, err := a.store.GetSource(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !a.recoverSourceLine(context.Background(), *current, netproxy.HTTPStatusError{Code: 503}, func(_ context.Context, candidate model.MediaSource) error {
		if candidate.ActiveLineID == "b" {
			_, err := a.SwitchSourceLine(src.ID, "manual")
			return err
		}
		return nil
	}) {
		t.Fatal("没有在手动选择的线路上重试请求")
	}
	saved, err := a.store.GetSource(src.ID)
	if err != nil || saved.ActiveLineID != "manual" {
		t.Fatalf("手动线路被后台回退覆盖：%v", err)
	}
}

// openLineTestApp 用应用的常规存储路径覆盖线路持久化。
func openLineTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	box, err := secret.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "test.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &App{store: db}
}
