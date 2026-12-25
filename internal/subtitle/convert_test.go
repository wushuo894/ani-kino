package subtitle

import (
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
