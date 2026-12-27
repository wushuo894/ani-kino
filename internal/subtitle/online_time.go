package subtitle

import (
	"strconv"
	"strings"
	"time"
)

// ResultTimes 兼容内置字幕源和插件的发布时间字段，单条时间异常不影响整组搜索结果。
type ResultTimes struct {
	PublishTime any `json:"publish_time"`
	Publish     any `json:"publishTime"`
	UploadAt    any `json:"uploaded_at"`
	UpdateAt    any `json:"updated_at"`
	Update      any `json:"updateTime"`
	PublishedAt any `json:"publishedAt"`
	Published   any `json:"published_at"`
	UploadTime  any `json:"upload_time"`
	UploadedAt  any `json:"uploadedAt"`
	Upload      any `json:"uploadTime"`
	CreatedAt   any `json:"createdAt"`
	CreateTime  any `json:"create_time"`
	Created     any `json:"created_at"`
	Create      any `json:"createTime"`
	UpdatedAt   any `json:"updatedAt"`
	UpdateTime  any `json:"update_time"`
	Timestamp   any `json:"timestamp"`
	Time        any `json:"time"`
	Date        any `json:"date"`
}

// UnixMillis 优先使用发布或上传时间，再回退到创建、更新时间。未知时间不伪造为当前时间。
func (r ResultTimes) UnixMillis() int64 {
	for _, value := range []any{r.PublishedAt, r.Published, r.PublishTime, r.Publish, r.UploadedAt, r.UploadAt, r.UploadTime, r.Upload, r.CreatedAt, r.CreateTime, r.Created, r.Create, r.UpdatedAt, r.UpdateAt, r.UpdateTime, r.Update, r.Timestamp, r.Time, r.Date} {
		var n int64
		switch v := value.(type) {
		case float64:
			n = int64(v)
		case string:
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			n, _ = strconv.ParseInt(v, 10, 64)
			if n == 0 {
				for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02"} {
					if t, err := time.ParseInLocation(layout, v, time.Local); err == nil && t.UnixMilli() > 0 {
						return t.UnixMilli()
					}
				}
			}
		}
		// 兼容 Unix 秒和毫秒，排除年份、时长等短数值。
		if n >= 100_000_000 && n < 10_000_000_000 {
			return n * 1000
		}
		if n >= 100_000_000_000 && n < 10_000_000_000_000 {
			return n
		}
	}
	return 0
}
