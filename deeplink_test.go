package main

import "testing"

func TestParseDeepLink(t *testing.T) {
	t.Run("play_url", func(t *testing.T) {
		raw := "anikino://play?url=http%3A%2F%2F127.0.0.1%3A7789%2Fapi%2Ffile%3Ffilename%3Dabc&title=%E8%8A%99%E8%8E%89%E8%8E%B2&sub=http%3A%2F%2F127.0.0.1%3A7789%2Fsub.ass&pos=92.5"
		act, err := ParseDeepLink(raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if act.Action != "play" {
			t.Fatalf("expected action play, got %q", act.Action)
		}
		if act.URL != "http://127.0.0.1:7789/api/file?filename=abc" {
			t.Fatalf("unexpected url: %q", act.URL)
		}
		if act.Title != "芙莉莲" || act.SubURL != "http://127.0.0.1:7789/sub.ass" || act.StartSec != 92.5 {
			t.Fatalf("unexpected parsed fields: %+v", act)
		}
	})

	t.Run("open_item", func(t *testing.T) {
		raw := "anikino://open?source=anirss&item=ani-001&episode=3&autoplay=1"
		act, err := ParseDeepLink(raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if act.Action != "open" || act.Source != "anirss" || act.ItemID != "ani-001" || act.Episode != 3 || !act.Autoplay {
			t.Fatalf("unexpected parsed open action: %+v", act)
		}
	})

	t.Run("invalid", func(t *testing.T) {
		if _, err := ParseDeepLink("anikino://play"); err == nil {
			t.Fatal("expected error for missing url")
		}
		if _, err := ParseDeepLink("https://example.com"); err == nil {
			t.Fatal("expected error for non-anikino scheme")
		}
	})
}
