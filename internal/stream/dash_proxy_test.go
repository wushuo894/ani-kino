package stream

import (
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// 验证 MPD 经重定向后用正确的源路径解析模板，跨域音频分片独立匹配代理并保留 Range。
func TestDASHPlaybackRelaysManifestAndSegments(t *testing.T) {
	const mpd = `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static">
  <Period>
    <AdaptationSet>
      <BaseURL>video/</BaseURL>
      <SegmentTemplate initialization="init.mp4" media="part-$Number%05d$.m4s"/>
    </AdaptationSet>
    <AdaptationSet>
      <SegmentTemplate media="http://cdn.example.com/audio/$RepresentationID$/part-$Number%05d$.m4s?sig=a%2Bb&amp;t=$Time$"/>
    </AdaptationSet>
  </Period>
</MPD>`
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "cdn.example.com" && r.URL.Path == "/audio/main/part-00007.m4s" &&
			r.URL.RawQuery == "sig=a%2Bb&t=9" && r.Header.Get("Range") == "bytes=0-4" {
			w.Header().Set("Content-Range", "bytes 0-4/10")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, "audio")
			return
		}
		http.NotFound(w, r)
	}))
	defer proxy.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/entry":
			http.Redirect(w, r, "/vod/manifest", http.StatusFound)
		case "/vod/manifest":
			w.Header().Set("Content-Type", dashContentType)
			_, _ = io.WriteString(w, mpd)
		case "/vod/video/init.mp4":
			_, _ = io.WriteString(w, "video init")
		case "/vod/video/part-00007.m4s":
			_, _ = io.WriteString(w, "video part")
		default:
			http.NotFound(w, r)
		}
	}))
	defer origin.Close()

	netproxy.Configure(model.AppSettings{ProxyEnabled: true, ProxyURL: proxy.URL})
	defer netproxy.Configure(model.AppSettings{})

	srv, err := Start(nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	// 从不带扩展名的入口开始，覆盖 Range 探测与回源 Content-Type 识别。
	entry := srv.RegisterRangeProxy(origin.URL+"/entry", 4, model.MediaSource{})
	manifest := readProxyResponse(t, entry)
	var rewritten struct {
		BaseURL string
		Sets    []struct {
			BaseURL  string
			Template struct {
				Initialization string `xml:"initialization,attr"`
				Media          string `xml:"media,attr"`
			} `xml:"SegmentTemplate"`
		} `xml:"Period>AdaptationSet"`
	}
	if err := xml.Unmarshal([]byte(manifest), &rewritten); err != nil {
		t.Fatal(err)
	}
	if len(rewritten.Sets) != 2 || !strings.HasPrefix(rewritten.BaseURL, srv.BaseURL()+dashProxyPath) {
		t.Fatalf("unexpected DASH manifest: %s", manifest)
	}

	root, err := url.Parse(rewritten.BaseURL)
	if err != nil {
		t.Fatal(err)
	}
	video, err := root.Parse(rewritten.Sets[0].BaseURL)
	if err != nil {
		t.Fatal(err)
	}
	for link, want := range map[string]string{
		rewritten.Sets[0].Template.Initialization:                                     "video init",
		strings.ReplaceAll(rewritten.Sets[0].Template.Media, "$Number%05d$", "00007"): "video part",
	} {
		target, err := video.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		if got := readProxyResponse(t, target.String()); got != want {
			t.Fatalf("unexpected DASH video resource %q, want %q", got, want)
		}
	}

	audio := strings.NewReplacer("$RepresentationID$", "main", "$Number%05d$", "00007", "$Time$", "9").
		Replace(rewritten.Sets[1].Template.Media)
	req, err := http.NewRequest(http.MethodGet, audio, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-4")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Range") != "bytes 0-4/10" || string(data) != "audio" {
		t.Fatalf("unexpected DASH audio response %s range=%q body=%q err=%v",
			resp.Status, resp.Header.Get("Content-Range"), data, err)
	}
}
