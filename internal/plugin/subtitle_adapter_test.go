package plugin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/subtitle"
)

// TestPluginSubtitleDates 插件返回的日期字符串与时间戳应转换为统一的毫秒值。
func TestPluginSubtitleDates(t *testing.T) {
	dir := t.TempDir()
	script := `module.exports={search:function(){return [
		{title:"a",fileSize:"131072",groupName:"示例字幕组",resolution:1080,scope:"single",score:9.2,publishedAt:"2024-01-01T00:00:00Z"},
		{title:"b",createdAt:1704067200},
		{title:"c",publishedAt:"unknown"}
	]}}`
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	adapter := NewSubtitleAdapter(model.PluginManifest{ID: "test", Name: "test", Type: "subtitle", Entry: "index.js"}, dir, nil)
	items, err := adapter.Search(context.Background(), subtitle.OnlineSearchRequest{Query: "test"})
	if err != nil || len(items) != 3 || items[0].PublishedAt != 1704067200000 || items[1].PublishedAt != items[0].PublishedAt || items[2].PublishedAt != 0 {
		t.Fatalf("插件时间解析异常：%+v %v", items, err)
	}
	if items[0].FileSize != 131072 || items[0].GroupName != "示例字幕组" || items[0].Resolution != "1080p" || items[0].Scope != "single" || items[0].Score != 9.2 {
		t.Fatalf("插件扩展字段异常：%+v", items[0])
	}
}

// TestSubtitleCancelHTTP 模拟慢字幕源，取消必须传到 HTTP 层且下次调用可复用同一插件。
func TestSubtitleCancelHTTP(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(4 * time.Second):
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	script := `module.exports={search:function(req){if(req.query==="slow")anikino.http.request({url:"` + srv.URL + `"});return [{title:"next"}]}}`
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	adapter := NewSubtitleAdapter(model.PluginManifest{ID: "test", Name: "test", Type: "subtitle", Entry: "index.js", Permissions: []string{"http"}}, dir, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := adapter.Search(ctx, subtitle.OnlineSearchRequest{Query: "slow"}); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("请求没有发出: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("等待请求超时")
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("请求未取消")
	}
	if err := <-done; err == nil {
		t.Fatal("应返回取消错误")
	}
	items, err := adapter.Search(context.Background(), subtitle.OnlineSearchRequest{Query: "next"})
	if err != nil || len(items) != 1 {
		t.Fatalf("取消影响了下一次调用: %v", err)
	}
}
