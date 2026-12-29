package stream

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store"
)

// TestArtworkPreviewCache 验证文件系统和 HTTP 图片代理都可复用原图与预览缓存。
func TestArtworkPreviewCache(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1200, 1800))
	for y := 0; y < 1800; y++ {
		for x := 0; x < 1200; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: uint8(x ^ y), A: 255})
		}
	}
	var original bytes.Buffer
	if err := jpeg.Encode(&original, img, nil); err != nil {
		t.Fatal(err)
	}
	var downloads atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/fs/get":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": map[string]string{
				"name": "poster.jpg", "raw_url": "http://" + r.Host + "/poster.jpg",
			}})
		case "/poster.jpg", "/media/poster.jpg":
			downloads.Add(1)
			_, _ = w.Write(original.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	dir := t.TempDir()
	box, err := secret.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "index.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, source := range []model.MediaSource{
		{ID: "openlist", Type: model.SourceOpenList, URL: upstream.URL, APIKey: "token"},
		{ID: "webdav", Type: model.SourceWebDAV, URL: upstream.URL},
	} {
		if err := st.SaveSource(source); err != nil {
			t.Fatal(err)
		}
	}
	cache := t.TempDir()
	s, err := Start(st, cache)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	load := func(target string, height int) {
		res, err := http.Get(target)
		if err != nil {
			t.Error(err)
			return
		}
		defer res.Body.Close()
		cfg, err := jpeg.DecodeConfig(res.Body)
		if res.StatusCode != 200 || err != nil || cfg.Height != height {
			t.Errorf("海报返回 HTTP %d，尺寸 %dx%d，错误 %v", res.StatusCode, cfg.Width, cfg.Height, err)
		}
	}
	for _, target := range []struct {
		name string
		url  func(*Server) string
	}{
		{"OpenList", func(s *Server) string { return s.FileURL("openlist://openlist/media/poster.jpg") }},
		{"WebDAV", func(s *Server) string { return s.FileURL("webdav://webdav/media/poster.jpg") }},
		{"HTTP", func(s *Server) string { return s.RemoteImageURL("", upstream.URL+"/poster.jpg") }},
	} {
		t.Run(target.name, func(t *testing.T) {
			before := downloads.Load()
			originalURL := target.url(s)
			var wg sync.WaitGroup
			wg.Go(func() { load(originalURL+"&preview=poster", 480) })
			wg.Go(func() { load(originalURL+"&preview=poster", 480) })
			wg.Go(func() { load(originalURL, 1800) })
			wg.Wait()
			if got := downloads.Load() - before; got != 1 {
				t.Fatalf("应只回源一次，实际下载 %d 次", got)
			}
			_ = s.Close()
			reopened, err := Start(st, cache)
			if err != nil {
				t.Fatal(err)
			}
			s = reopened
			load(target.url(s)+"&preview=poster", 480)
			if got := downloads.Load() - before; got != 1 {
				t.Fatalf("重启后应命中本地预览，实际下载 %d 次", got)
			}
		})
	}
}

// TestArtworkPreviewPreservesFormat 验证静态透明图片会缩放，动画图片保留原始帧。
func TestArtworkPreviewPreservesFormat(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 1200, 1000))
	for y := 0; y < 1000; y++ {
		for x := 0; x < 1200; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: uint8(x ^ y), A: 128})
		}
	}
	var raw bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&raw, src); err != nil {
		t.Fatal(err)
	}
	small, ct := resizeArtwork(raw.Bytes(), 480)
	got, err := png.Decode(bytes.NewReader(small))
	if err != nil || ct != "image/png" || got.Bounds().Dx() != 480 {
		t.Fatalf("透明 PNG 预览异常：%s %v", ct, err)
	}
	if _, _, _, a := got.At(2, 2).RGBA(); a == 0xffff || a == 0 {
		t.Fatalf("透明度丢失：%d", a)
	}

	raw.Reset()
	frame := image.NewPaletted(image.Rect(0, 0, 640, 640), palette.Plan9)
	if err := gif.EncodeAll(&raw, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{10, 10}}); err != nil {
		t.Fatal(err)
	}
	if small, _ := resizeArtwork(raw.Bytes(), 480); len(small) > 0 {
		t.Fatal("动态 GIF 应保留原始数据")
	}
}
