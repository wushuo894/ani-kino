package subtitle

import (
	"net/http"
	"net/http/httptest"

	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTraditionalToSimplified(t *testing.T) {
	got := TraditionalToSimplified("這是一段繁體中文字幕，歡迎來到新的冒險世界。")
	if got != "这是一段繁体中文字幕，欢迎来到新的冒险世界。" {
		t.Fatalf("unexpected converted text: %q", got)
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "ep01.cht.srt")
	if err := os.WriteFile(src, []byte("1\n00:00:01,000 --> 00:00:03,000\n歡迎來到這裡\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outPath, err := ConvertFileToSimplified(src, filepath.Join(dir, "cache"))
	if err != nil {
		t.Fatalf("ConvertFileToSimplified failed: %v", err)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "欢迎来到这里") {
		t.Fatalf("unexpected converted file content: %q", string(raw))
	}
}

// TestRemoteSubtitleSizeLimit 验证恰好达到上限时完整转换，多一个字节时拒绝生成残缺缓存。
func TestRemoteSubtitleSizeLimit(t *testing.T) {
	raw := strings.Repeat("a", maxRemoteSubtitleBytes) + "Z"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/exact.srt" {
			w.Write([]byte(raw[:maxRemoteSubtitleBytes]))
			return
		}
		w.Write([]byte(raw))
	}))
	defer srv.Close()
	dir := t.TempDir()
	if path, err := ConvertFileToSimplified(srv.URL+"/large.srt", dir); err == nil || path != "" {
		t.Fatalf("超限字幕未拒绝 %q %v", path, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("超限字幕留下了缓存文件")
	}
	path, err := ConvertFileToSimplified(srv.URL+"/exact.srt", dir)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || st.Size() != maxRemoteSubtitleBytes {
		t.Fatalf("边界字幕不完整 %v", err)
	}
}
