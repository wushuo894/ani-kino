package danmaku

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConvertXMLToASSFile(t *testing.T) {
	dir := t.TempDir()
	xmlPath := filepath.Join(dir, "ep01.xml")
	xmlData := `<?xml version="1.0" encoding="UTF-8"?>
<i>
  <d p="12.5,1,25,16777215,1700000000,0,abc,1">前方高能！</d>
  <d p="13.0,5,25,16711680,1700000001,0,def,2">顶部红字弹幕</d>
</i>`
	if err := os.WriteFile(xmlPath, []byte(xmlData), 0o644); err != nil {
		t.Fatal(err)
	}

	assPath, count, err := ConvertXMLToASSFile(xmlPath, dir, Options{FontSize: 38, Opacity: 80})
	if err != nil {
		t.Fatalf("ConvertXMLToASSFile failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 comments, got %d", count)
	}
	raw, err := os.ReadFile(assPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "前方高能！") || !strings.Contains(text, `\c&H0000FF&`) {
		t.Fatalf("unexpected ASS content:\n%s", text)
	}
}
