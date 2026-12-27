package subtitle

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestXunleiResultTimes 校验秒、毫秒以及缺失时间并存时的在线字幕解析。
func TestXunleiResultTimes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[
			{"name":"a","file_size":"131072","download_count":72,"score":8.5,"url":"https://example.org/a","create_time":1700000000},
			{"name":"b","size":"unknown","url":"https://example.org/b","upload_time":"1710000000000"},
			{"name":"c","url":"https://example.org/c","time":"invalid"}
		]}`))
	}))
	defer srv.Close()
	p := &XunleiProvider{apiBase: srv.URL}
	items, err := p.Search(context.Background(), OnlineSearchRequest{Query: "片名 · 副标题"})
	if err != nil || len(items) != 3 || items[0].PublishedAt != 1700000000000 || items[1].PublishedAt != 1710000000000 || items[2].PublishedAt != 0 {
		t.Fatalf("时间解析异常：%+v %v", items, err)
	}
	if items[0].FileSize != 131072 || items[0].Downloads != 72 || items[0].Score != 8.5 || items[1].FileSize != 0 {
		t.Fatalf("字幕大小、评分或下载次数解析异常：%+v", items)
	}
}
