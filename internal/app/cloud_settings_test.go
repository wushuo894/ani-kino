package app

import "testing"

func TestCloudMergeKeepsIndependentThemeAndProxyEdits(t *testing.T) {
	for _, localTheme := range []bool{true, false} {
		name := "local-proxy"
		if localTheme {
			name = "local-theme"
		}
		t.Run(name, func(t *testing.T) {
			a := openLineTestApp(t)
			const target = "test-target"
			base, err := a.store.GetSettings()
			if err != nil {
				t.Fatal(err)
			}
			theme, proxy := base, base
			theme.Theme, theme.AccentColor = "dark", "#123456"
			proxy.ProxyEnabled, proxy.ProxyURL = true, "http://127.0.0.1:8080"
			local, remote := proxy, theme
			if localTheme {
				local, remote = theme, proxy
			}

			// 模拟其中一台设备已保存，另一台设备的更新先到达云端。
			edits := pendingThemeProxyEdits(base, local)
			if err := a.store.SaveSettingsWithCloudEdits(local, target, edits); err != nil {
				t.Fatal(err)
			}
			for _, manual := range []bool{false, true} {
				merged, err := a.mergeCloudAppSettings(remote, target, nil, manual)
				if err != nil {
					t.Fatal(err)
				}
				if merged.Theme != theme.Theme || merged.AccentColor != theme.AccentColor ||
					!merged.ProxyEnabled || merged.ProxyURL != proxy.ProxyURL {
					t.Fatalf("manual=%t: theme=%q, accent=%q, proxyEnabled=%t, proxyURL=%q",
						manual, merged.Theme, merged.AccentColor, merged.ProxyEnabled, merged.ProxyURL)
				}
			}
		})
	}
}
