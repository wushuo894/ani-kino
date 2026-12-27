package subtitle

import (
	"archive/zip"
	"bytes"
	"testing"
)

func buildTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := fw.Write([]byte(body)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestExtractBestSubtitleFromZIP_MatchesCurrentEpisodeAndWordBoundary(t *testing.T) {
	pack := buildTestZip(t, map[string]string{
		"Show.S01E01.chs.ass": "ep1-chs",
		"Show.S01E07.cht.ass": "ep7-cht",
		"Show.S01E07.chs.ass": "ep7-chs",
		"Show.S02E07.chs.ass": "s2-ep7-chs",
		"Show.S01E08.chs.ass": "ep8-chs",
	})

	raw, ext, err := extractBestSubtitleFromZIP(pack, OnlineDownloadHint{Season: 1, Episode: 7})
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if ext != "ass" || string(raw) != "ep7-chs" {
		t.Fatalf("expected ep7-chs (.ass), got %q (.%s)", string(raw), ext)
	}

	// 验证 "script" / "disc" 不会因为包含 "sc" 子串而被误判为简体中文
	boundaryPack := buildTestZip(t, map[string]string{
		"Show.S01E07.script_en.ass": "en-script",
		"Show.S01E07.zh.ass":        "zh-sub",
	})
	raw2, _, err := extractBestSubtitleFromZIP(boundaryPack, OnlineDownloadHint{Season: 1, Episode: 7})
	if err != nil {
		t.Fatalf("extract boundaryPack failed: %v", err)
	}
	if string(raw2) != "zh-sub" {
		t.Fatalf("expected zh-sub over script_en, got %q", string(raw2))
	}
}
