package subtitle

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTranslateSRTAndASSWithMockOpenAI(t *testing.T) {
	var callCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		userMsg := ""
		if len(body.Messages) >= 2 {
			userMsg = body.Messages[1].Content
		}
		var outLines []string
		for _, line := range strings.Split(userMsg, "\n") {
			if strings.HasPrefix(line, "[[") {
				outLines = append(outLines, strings.ReplaceAll(line, "Hello", "你好"))
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{"content": strings.Join(outLines, "\n")},
			}},
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	cacheDir := t.TempDir()

	// 1. 测试 SRT 双语翻译 + 本地缓存命中
	srtPath := filepath.Join(dir, "ep01.srt")
	srtContent := "1\n00:00:01,000 --> 00:00:03,000\nHello world\n\n2\n00:00:04,000 --> 00:00:06,000\nHello anime\n"
	if err := os.WriteFile(srtPath, []byte(srtContent), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := TranslateConfig{
		Provider:   "openai",
		BaseURL:    srv.URL + "/v1",
		Model:      "test-model",
		TargetLang: "简体中文",
		Bilingual:  true,
		CacheDir:   cacheDir,
	}
	outSRT, err := TranslateFile(context.Background(), srtPath, cfg, nil)
	if err != nil {
		t.Fatalf("translate SRT failed: %v", err)
	}
	rawSRT, _ := os.ReadFile(outSRT)
	if !strings.Contains(string(rawSRT), "你好 world\nHello world") {
		t.Fatalf("unexpected bilingual SRT output:\n%s", string(rawSRT))
	}
	prevCalls := callCount
	outSRT2, err := TranslateFile(context.Background(), srtPath, cfg, nil)
	if err != nil || outSRT2 != outSRT || callCount != prevCalls {
		t.Fatalf("expected cache hit without extra API call: calls=%d->%d err=%v", prevCalls, callCount, err)
	}

	// 2. 测试 ASS 保留特效定位前缀与跳过矢量绘图行
	assPath := filepath.Join(dir, "ep01.ass")
	assContent := "[Script Info]\nTitle: Test\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,{\\an8}Hello top\nDialogue: 0,0:00:04.00,0:00:05.00,Sign,,0,0,0,,{\\p1}m 0 0 l 10 10\n"
	if err := os.WriteFile(assPath, []byte(assContent), 0o600); err != nil {
		t.Fatal(err)
	}
	outASS, err := TranslateFile(context.Background(), assPath, cfg, nil)
	if err != nil {
		t.Fatalf("translate ASS failed: %v", err)
	}
	rawASS, _ := os.ReadFile(outASS)
	if !strings.Contains(string(rawASS), "{\\an8}你好 top\\N{\\r\\fs14\\c&HCCCCCC&}Hello top") {
		t.Fatalf("unexpected bilingual ASS output:\n%s", string(rawASS))
	}
	if !strings.Contains(string(rawASS), "{\\p1}m 0 0 l 10 10") {
		t.Fatalf("drawing line should be preserved:\n%s", string(rawASS))
	}
}

func TestCheckAISubtitleCapability(t *testing.T) {
	cap := CheckAISubtitleCapability(t.TempDir())
	if cap.Platform == "" {
		t.Fatalf("expected non-empty platform")
	}
	if cap.Platform == "darwin" && !cap.AppleTranslateSupported {
		t.Fatalf("expected Apple Translation supported on macOS, got: %+v", cap)
	}
}

func TestResolveOpenAIEndpointAndListModels(t *testing.T) {
	if got := resolveOpenAIEndpoint("https://relay.example.com", "/chat/completions"); got != "https://relay.example.com/v1/chat/completions" {
		t.Fatalf("bare host should auto-append /v1: got %s", got)
	}
	if got := resolveOpenAIEndpoint("https://relay.example.com/v1/", "/chat/completions"); got != "https://relay.example.com/v1/chat/completions" {
		t.Fatalf("unexpected /v1 endpoint: got %s", got)
	}
	if got := resolveOpenAIEndpoint("https://relay.example.com/api/v1/chat/completions", "/models"); got != "https://relay.example.com/api/v1/models" {
		t.Fatalf("unexpected /models from full path: got %s", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"id": "gpt-4o-mini"}, {"id": "deepseek-chat"}},
		})
	}))
	defer srv.Close()

	models, err := ListOpenAIModels(context.Background(), srv.URL, "sk-test", "")
	if err != nil || len(models) != 2 || models[0] != "gpt-4o-mini" {
		t.Fatalf("unexpected models: %+v err=%v", models, err)
	}
}
