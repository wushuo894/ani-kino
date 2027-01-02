package emby

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestFetchEpisodeMarkers 用独立响应验证版本 ID、时间单位、原生标记和两代插件的选择顺序。
func TestFetchEpisodeMarkers(t *testing.T) {
	const id = "00000000000000000000000000000001"
	const detail = "/Users/user/Items/" + id
	const segments = "/MediaSegments/" + id
	const plugin = "/Episode/" + id + "/IntroSkipperSegments"
	const legacy = "/Episode/" + id + "/IntroTimestamps"
	for _, tc := range []struct {
		name, source, episode string
		responses             map[string]string
		want                  []model.EpisodeMarker
	}{
		{
			"AniKino 主版本保留彩蛋", model.SourceEmby, id,
			map[string]string{detail: `{"Chapters":[{"MarkerType":"CreditsStart","StartPositionTicks":11000000000}],"AniKinoCreditEndTicks":11600250000}`},
			[]model.EpisodeMarker{{Origin: "emby", Type: "credits", StartSec: 1100, EndSec: 1160.025}},
		},
		{
			"AniKino 备用剪辑不得继承主版本", model.SourceEmby, id + "::mediasource_alt",
			map[string]string{detail: `{"Chapters":[{"MarkerType":"CreditsStart","StartPositionTicks":11000000000}],"AniKinoCreditEndTicks":11600000000,"MediaSources":[{"Id":"mediasource_alt"}]}`}, nil,
		},
		{
			"备用剪辑使用自身的片尾终点", model.SourceEmby, id + "::alt",
			map[string]string{detail: `{"AniKinoCreditEndTicks":11100000000,"MediaSources":[{"Id":"alt","Chapters":[{"MarkerType":"CreditsStart","StartPositionTicks":11000000000}],"AniKinoCreditEndTicks":11600000000}]}`},
			[]model.EpisodeMarker{{Origin: "emby", Type: "credits", StartSec: 1100, EndSec: 1160}},
		},
		{
			"片尾终点倒置不得直接跳到剧终", model.SourceEmby, id,
			map[string]string{detail: `{"Chapters":[{"MarkerType":"CreditsStart","StartPositionTicks":11000000000}],"AniKinoCreditEndTicks":10000000000}`}, nil,
		},
		{
			"Emby 原生标记无序且片尾只有起点", model.SourceEmby, id,
			map[string]string{detail: `{"Chapters":[
				{"MarkerType":"IntroEnd","StartPositionTicks":1010000000},
				{"MarkerType":"Chapter","StartPositionTicks":200000000},
				{"MarkerType":"IntroStart","StartPositionTicks":110000000},
				{"MarkerType":"CreditsStart","StartPositionTicks":12000000000}]}`},
			[]model.EpisodeMarker{
				{Origin: "emby", Type: "intro", StartSec: 11, EndSec: 101},
				{Origin: "emby", Type: "credits", StartSec: 1200, ToEnd: true},
			},
		},
		{
			"Emby 只取选中的版本", model.SourceEmby, id + "::alt",
			map[string]string{detail: `{"MediaSources":[
				{"Id":"other","Chapters":[{"MarkerType":"CreditsStart","StartPositionTicks":10000000000}]},
				{"Id":"alt","Chapters":[{"MarkerType":"IntroStart","StartPositionTicks":0},{"MarkerType":"IntroEnd","StartPositionTicks":900000000}]}]}`},
			[]model.EpisodeMarker{{Origin: "emby", Type: "intro", EndSec: 90}},
		},
		{
			"Jellyfin 多版本仅发送分集 ID", model.SourceJellyfin, id + "::alt",
			map[string]string{segments: `{"Items":[
				{"Type":"Intro","StartTicks":110000000,"EndTicks":1010000000},
				{"Type":"Outro","StartTicks":12000000000,"EndTicks":12610000000}]}`},
			[]model.EpisodeMarker{
				{Origin: "jellyfin", Type: "intro", StartSec: 11, EndSec: 101},
				{Origin: "jellyfin", Type: "credits", StartSec: 1200, EndSec: 1261},
			},
		},
		{
			"原生片头优先，插件补齐片尾", model.SourceJellyfin, id,
			map[string]string{
				segments: `{"Items":[{"Type":"Intro","StartTicks":0,"EndTicks":900000000}]}`,
				plugin:   `{"Introduction":{"Start":1,"End":20},"Credits":{"Start":1100.5,"End":1190.5}}`,
			},
			[]model.EpisodeMarker{
				{Origin: "jellyfin", Type: "intro", EndSec: 90},
				{Origin: "intro-skipper", Type: "credits", StartSec: 1100.5, EndSec: 1190.5},
			},
		},
		{
			"插件旧字段按秒处理", model.SourceJellyfin, id,
			map[string]string{plugin: `{"Introduction":{"IntroStart":0,"IntroEnd":90},"Credits":{"Valid":false,"IntroStart":10,"IntroEnd":20}}`},
			[]model.EpisodeMarker{{Origin: "intro-skipper", Type: "intro", EndSec: 90}},
		},
		{
			"旧插件单独接口", model.SourceJellyfin, id + "::alt",
			map[string]string{legacy: `{"Valid":true,"IntroStart":1.5,"IntroEnd":91.5}`},
			[]model.EpisodeMarker{{Origin: "intro-skipper", Type: "intro", StartSec: 1.5, EndSec: 91.5}},
		},
		{
			"缺失起点及无效范围", model.SourceJellyfin, id,
			map[string]string{
				segments: `{"Items":[{"Type":"Intro","EndTicks":900000000},{"Type":"Outro","StartTicks":1,"EndTicks":1}]}`,
				plugin:   `{"Introduction":{"Start":-1,"End":10},"Credits":{"End":20}}`,
			}, nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 未安装的接口模拟 404，禁止把 UI 复合 ID 发给任意备用接口。
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// 每次回退都保留版本信息，不能在主接口返回空值后改用主文件时间轴。
				_, mediaID, _ := strings.Cut(tc.episode, "::")
				if r.URL.Query().Get("MediaSourceId") != mediaID {
					t.Errorf("版本参数错误：%s", r.URL.RequestURI())
				}
				if strings.Contains(r.URL.Path, "::") {
					t.Errorf("复合 ID 泄漏到接口：%s", r.URL.Path)
				}
				if body, ok := tc.responses[r.URL.Path]; ok {
					_, _ = io.WriteString(w, body)
					return
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()
			src := model.MediaSource{Type: tc.source, URL: srv.URL, UserID: "user", Token: "test"}
			got := NewClient(nil).FetchEpisodeMarkers(t.Context(), src, tc.episode)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
