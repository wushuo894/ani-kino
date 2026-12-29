package emby

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestOpenTranscodedPlayback verifies the version, bitrate, playback session and proxy authentication contract.
func TestOpenTranscodedPlayback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("X-Emby-Token") != "token" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		switch r.URL.Path {
		case "/emby/Items/item/PlaybackInfo":
			var body struct {
				MediaSourceID        string
				MaxStreamingBitrate  int64
				StartTimeTicks       *int64
				AudioStreamIndex     int
				EnableDirectPlay     bool
				AllowVideoStreamCopy bool
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.MediaSourceID != "version" ||
				body.MaxStreamingBitrate != 4_000_000 || body.StartTimeTicks == nil || *body.StartTimeTicks != 0 ||
				body.AudioStreamIndex != 2 || body.EnableDirectPlay || body.AllowVideoStreamCopy {
				t.Errorf("invalid transcode request: %+v (%v)", body, err)
			}
			_, _ = w.Write([]byte(`{"PlaySessionId":"server-session","MediaSources":[{"Id":"other","TranscodingUrl":"/Videos/wrong/master.m3u8"},{"Id":"version","TranscodingUrl":"/Videos/item/master.m3u8?MediaSourceId=version","RequiredHttpHeaders":{"X-Playback":"example"}}]}`))
		case "/emby/Sessions/Playing":
			var body struct{ PlayMethod, PlaySessionID string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.PlayMethod != "Transcode" || body.PlaySessionID != "server-session" {
				t.Errorf("incorrect reporting mode: %+v (%v)", body, err)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	src := model.MediaSource{Type: model.SourceEmby, URL: server.URL + "/emby", UserID: "u", Token: "token"}
	client := NewClient(nil)
	audio := 2
	stream, err := client.OpenTranscodedPlayback(context.Background(), src, "item::version", 4_000_000, &audio)
	if err != nil || stream.URL != server.URL+"/emby/Videos/item/master.m3u8?MediaSourceId=version" ||
		stream.SessionID != "server-session" || stream.Headers["X-Emby-Token"] != "token" || stream.Headers["X-Playback"] != "example" {
		t.Fatalf("unexpected transcode response: %+v, %v", stream, err)
	}
	ctx := WithTranscodedPlaybackReport(context.Background())
	if err := client.ReportPlaybackStart(ctx, src, "item::version", stream.SessionID, 53); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"https://other.invalid/video.m3u8", "//other.invalid/video.m3u8", "https://user@emby.invalid/video.m3u8"} {
		if _, err := embyTranscodeURL("https://emby.invalid/emby", raw); err == nil {
			t.Errorf("accepted cross-origin or userinfo URL %q", raw)
		}
	}
}
