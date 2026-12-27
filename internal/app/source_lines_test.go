package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestProbeSourceLine_EmbyPublicInfo(t *testing.T) {
	fastSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/System/Info/Public" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ServerName":"Fast"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer fastSrv.Close()

	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(40 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer slowSrv.Close()

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer errSrv.Close()

	src := model.MediaSource{
		ID:   "emby-1",
		Type: model.SourceEmby,
		Lines: []model.SourceLine{
			{ID: "l-err", Name: "故障线路", URL: errSrv.URL},
			{ID: "l-slow", Name: "较慢线路", URL: slowSrv.URL},
			{ID: "l-fast", Name: "最快线路", URL: fastSrv.URL},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rErr := probeSourceLine(ctx, src, src.Lines[0])
	if rErr.OK {
		t.Fatalf("expected 502 line to fail, got ok=%v", rErr.OK)
	}
	rSlow := probeSourceLine(ctx, src, src.Lines[1])
	rFast := probeSourceLine(ctx, src, src.Lines[2])
	if !rSlow.OK || !rFast.OK {
		t.Fatalf("expected slow & fast lines ok, got slow=%+v fast=%+v", rSlow, rFast)
	}
	if rFast.LatencyMs > rSlow.LatencyMs {
		t.Fatalf("expected fast (%dms) <= slow (%dms)", rFast.LatencyMs, rSlow.LatencyMs)
	}
}
