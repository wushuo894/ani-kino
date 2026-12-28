package plex

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// 账号信息只用于提取头像地址，头像缓存请求不会携带账号令牌。
func TestAccountAvatar(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "account-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"thumb":"https://plex.tv/users/test/avatar?v=42&X-Plex-Token=account-token"}`)
	}))
	defer srv.Close()

	const want = "https://plex.tv/users/test/avatar?v=42"
	got := fetchAccountAvatar(context.Background(), srv.Client(), srv.URL, "account-token")
	if got != want {
		t.Fatalf("头像地址错误：%q", got)
	}
	if got := fetchAccountAvatar(context.Background(), srv.Client(), srv.URL, ""); got != "" {
		t.Fatalf("缺少账号令牌仍返回头像：%q", got)
	}
	client := NewClient(func(id, raw string) string { return id + ":" + raw })
	if got := client.BuildAvatarURL(model.MediaSource{ID: "source", PlexAvatarURL: got}); got != "source:"+want {
		t.Fatalf("没有复用头像缓存：%q", got)
	}
	for _, invalid := range []string{"", "http://plex.tv/users/test/avatar", "https://plex.tv.example/avatar", "https://user@plex.tv/avatar"} {
		if got := client.BuildAvatarURL(model.MediaSource{PlexAvatarURL: invalid}); got != "" {
			t.Fatalf("非法头像地址未回退到来源图标：%q", got)
		}
	}
}
