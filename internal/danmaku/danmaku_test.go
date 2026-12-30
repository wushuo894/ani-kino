package danmaku

import (
	"os"
	"path/filepath"
	"testing"
)

// TestParseXMLFile 验证 Canvas 使用的 XML 时间、类型和颜色仍能读出。
func TestParseXMLFile(t *testing.T) {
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

	comments, err := ParseXMLFile(xmlPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 ||
		comments[0] != (Comment{TimeSec: 12.5, Mode: 1, Color: 16777215, Text: "前方高能！"}) ||
		comments[1] != (Comment{TimeSec: 13, Mode: 5, Color: 16711680, Text: "顶部红字弹幕"}) {
		t.Fatalf("unexpected XML comments: %+v", comments)
	}
}
