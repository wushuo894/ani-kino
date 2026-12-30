package app

import "testing"

func TestParseDeepLink(t *testing.T) {
	t.Run("play_url", func(t *testing.T) {
		raw := "anikino://play?url=http%3A%2F%2F127.0.0.1%3A7789%2Fapi%2Ffile%3Ffilename%3Dabc&title=%E8%8A%99%E8%8E%89%E8%8E%B2&sub=http%3A%2F%2F127.0.0.1%3A7789%2Fsub.ass&pos=92.5&preset=anime4k-hq"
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
		if act.Title != "芙莉莲" || act.SubURL != "http://127.0.0.1:7789/sub.ass" || act.StartSec != 92.5 || act.Preset != "anime4k-hq" {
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

	t.Run("open_bangumi", func(t *testing.T) {
		raw := "anikino://open?bangumiId=400602"
		act, err := ParseDeepLink(raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if act.Action != "open" || act.BangumiID != 400602 || act.TMDBID != 0 || act.Episode != 0 || act.StartSec != 0 {
			t.Fatalf("unexpected bangumi open action: %+v", act)
		}
	})

	t.Run("open_tmdb_season_episode_pos", func(t *testing.T) {
		raw := "anikino://open?tmdbId=209867&type=series&season=1&episode=7&pos=532"
		act, err := ParseDeepLink(raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if act.Action != "open" || act.TMDBID != 209867 || act.MediaType != "series" || act.Season != 1 || act.Episode != 7 || act.StartSec != 532 {
			t.Fatalf("unexpected tmdb open action: %+v", act)
		}
	})

	t.Run("search", func(t *testing.T) {
		raw := "anikino://search?q=%E8%8A%99%E8%8E%89%E8%8E%B2"
		act, err := ParseDeepLink(raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if act.Action != "search" || act.Query != "芙莉莲" {
			t.Fatalf("unexpected search action: %+v", act)
		}
	})

	t.Run("go_tab", func(t *testing.T) {
		for _, target := range []string{"home", "library", "favorites", "history", "sources", "settings", "plugins", "downloads"} {
			act, err := ParseDeepLink("anikino://go/" + target)
			if err != nil {
				t.Fatalf("go/%s failed: %v", target, err)
			}
			if act.Action != "go" || act.Target != target {
				t.Fatalf("unexpected go action for %s: %+v", target, act)
			}
		}
	})

	t.Run("plugin_install_id_and_url", func(t *testing.T) {
		actID, err := ParseDeepLink("anikino://plugin/install?id=ani-kino-plugin-bangumi")
		if err != nil {
			t.Fatalf("plugin id failed: %v", err)
		}
		if actID.Action != "plugin_install" || actID.PluginID != "ani-kino-plugin-bangumi" {
			t.Fatalf("unexpected plugin id action: %+v", actID)
		}

		actURL, err := ParseDeepLink("anikino://plugin/install?url=https%3A%2F%2Fexample.com%2Fdemo.akpkg")
		if err != nil {
			t.Fatalf("plugin url failed: %v", err)
		}
		if actURL.Action != "plugin_install" || actURL.PluginURL != "https://example.com/demo.akpkg" || actURL.URL != "" {
			t.Fatalf("unexpected plugin url action: %+v", actURL)
		}

		if _, err := ParseDeepLink("anikino://plugin/install?url=file:///etc/passwd"); err == nil {
			t.Fatal("expected error for non-http plugin url")
		}
	})

	t.Run("source_add_prefills_credentials", func(t *testing.T) {
		raw := "anikino://source/add?id=emby-home-01&type=emby&name=HomeEmby&url=https%3A%2F%2Femby.example.com&username=demo&password=%20test%2B%26%20&apiKey=demo-key&X-Plex-Token=demo-token"
		act, err := ParseDeepLink(raw)
		if err != nil {
			t.Fatalf("source add failed: %v", err)
		}
		if act.Action != "source_add" || act.SourceID != "emby-home-01" || act.SourceType != "emby" || act.SourceName != "HomeEmby" || act.SourceURL != "https://emby.example.com" || act.Username != "demo" || act.SourcePassword != " test+& " ||
			act.SourceAPIKey != "demo-key" || act.SourceToken != "demo-token" || act.URL != "" {
			t.Fatalf("unexpected source add action: %+v", act)
		}

		actAlias, err := ParseDeepLink("anikino://source/add?sourceId=anirss-main&type=anirss")
		if err != nil || actAlias.SourceID != "anirss-main" {
			t.Fatalf("sourceId alias failed: %+v, err=%v", actAlias, err)
		}

		if _, err := ParseDeepLink("anikino://source/add?id=bad/id&type=emby"); err == nil {
			t.Fatal("expected error for invalid source id")
		}
	})

	t.Run("open_distinguishes_specials_from_missing_season", func(t *testing.T) {
		for _, query := range []string{"&season=0", "&s=0", ""} {
			act, err := ParseDeepLink("anikino://open?item=demo&episode=1" + query)
			if err != nil || act.Season != 0 || act.HasSeason != (query != "") {
				t.Fatalf("unexpected season for %q: %+v, %v", query, act, err)
			}
		}
	})

	t.Run("control_commands", func(t *testing.T) {
		actToggle, err := ParseDeepLink("anikino://control/toggle")
		if err != nil || actToggle.Action != "control" || actToggle.Command != "toggle" {
			t.Fatalf("unexpected toggle action: %+v, err=%v", actToggle, err)
		}

		actSeek, err := ParseDeepLink("anikino://control/seek?delta=-15")
		if err != nil || !actSeek.HasDelta || actSeek.Delta != -15 {
			t.Fatalf("unexpected seek action: %+v, err=%v", actSeek, err)
		}

		actVol, err := ParseDeepLink("anikino://control/volume?value=80")
		if err != nil || !actVol.HasValue || actVol.Value != 80 {
			t.Fatalf("unexpected volume action: %+v, err=%v", actVol, err)
		}

		if _, err := ParseDeepLink("anikino://control/seek"); err == nil {
			t.Fatal("expected error for seek without pos or delta")
		}
	})

	t.Run("invalid", func(t *testing.T) {
		if _, err := ParseDeepLink("anikino://play"); err == nil {
			t.Fatal("expected error for missing url")
		}
		if _, err := ParseDeepLink("https://example.com"); err == nil {
			t.Fatal("expected error for non-anikino scheme")
		}
		if _, err := ParseDeepLink("anikino://go/unknown"); err == nil {
			t.Fatal("expected error for unknown go target")
		}
	})
}
