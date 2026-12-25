package player

import "testing"

func TestPickBestSubtitleID_ExternalSCBeatsInternalJP(t *testing.T) {
	tracks := []mpvTrackItem{
		{ID: 1, Type: "sub", Title: "日本語", Lang: "jpn", Selected: true, External: false},
		{ID: 2, Type: "sub", Title: "简体中文 (ASS)", Lang: "chi", Selected: false, External: true},
		{ID: 3, Type: "sub", Title: "Danmaku", Lang: "", Selected: false, External: true},
	}
	chosen, cur := pickBestSubtitleID(tracks, "zho,chi,chs,sc,zh")
	if cur != 1 || chosen != 2 {
		t.Fatalf("expected external SC sub (id=2) to override default JP (id=1), got chosen=%d cur=%d", chosen, cur)
	}
}

func TestPickBestSubtitleID_SCBeatsTCAndExternalBeatsInternal(t *testing.T) {
	tracks := []mpvTrackItem{
		{ID: 1, Type: "sub", Title: "繁日双语", Lang: "chi", Selected: true, External: false},
		{ID: 2, Type: "sub", Title: "简日双语", Lang: "chi", Selected: false, External: false},
		{ID: 3, Type: "sub", Title: "简日双语", Lang: "chi", Selected: false, External: true},
	}
	chosen, _ := pickBestSubtitleID(tracks, "zho,chi,chs,sc,zh")
	if chosen != 3 {
		t.Fatalf("expected external SC (id=3) to win over internal SC/TC, got chosen=%d", chosen)
	}
}

func TestPickBestSubtitleID_NoFalsePositiveShortToken(t *testing.T) {
	tracks := []mpvTrackItem{
		{ID: 1, Type: "sub", Title: "Audio Description", Lang: "eng", Selected: true, External: false},
		{ID: 2, Type: "sub", Title: "中文字幕.sc.ass", Lang: "", Selected: false, External: true},
	}
	chosen, _ := pickBestSubtitleID(tracks, "zho,chi,chs,sc,zh")
	if chosen != 2 {
		t.Fatalf("expected id=2 to win without 'Description' matching 'sc', got chosen=%d", chosen)
	}
}

func TestPickBestSubtitleID_FansubJPSCAndCMN(t *testing.T) {
	tracks := []mpvTrackItem{
		{ID: 1, Type: "sub", Title: "日本語", Lang: "jpn", Selected: true, External: false},
		{ID: 2, Type: "sub", Title: "[LoliHouse] EP01.jptc.ass", Lang: "cmn_Hant", Selected: false, External: true},
		{ID: 3, Type: "sub", Title: "[LoliHouse] EP01.jpsc.ass", Lang: "zh_CN", Selected: false, External: true},
	}
	chosen, _ := pickBestSubtitleID(tracks, "chs,sc,zh-hans,zho,chi,zh")
	if chosen != 3 {
		t.Fatalf("expected jpsc/zh_CN track (id=3) to win, got chosen=%d", chosen)
	}
}
