package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/scraper"
	"github.com/wushuo894/ani-kino/internal/source/local"
)

// TestDirectoryEpisodeGroup 模拟自动发现、明确绑定、恢复默认与缺失目录文件。
func TestDirectoryEpisodeGroup(t *testing.T) {
	dir := t.TempDir()
	src := &model.MediaSource{ID: "test", Type: model.SourceLocal, LocalPaths: []string{dir}}
	item := model.MediaItem{MediaType: model.MediaSeries, DirPath: dir}
	name := filepath.Join(dir, model.EpisodeGroupFilename)
	raw := `{"groups":[{"order":0,"episodes":[{"name":"特别篇"}]}]}`
	if err := os.WriteFile(name, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		id                   string
		locked, manual, read bool
	}{
		{"", false, false, true}, {"", true, false, false}, {"", false, true, false},
		{"https://raw.githubusercontent.com/example/repo/main/group.json", false, false, false},
		{model.LocalEpisodeGroupID, true, true, true},
	} {
		item.MetadataLocked, item.EpisodeGroupID = test.locked, test.id
		data, err := resolveEpisodeGroup(t.Context(), src, item, nil, nil, test.manual)
		if err != nil || test.read != (string(data) == raw) {
			t.Fatalf("%+v: %s %v", test, data, err)
		}
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveEpisodeGroup(t.Context(), src, item, nil, nil, true); err == nil {
		t.Fatal("missing group file was ignored")
	}
}

// TestEpisodeGroupOriginalNumbers 确认切换剧集组时，绝对顺序与特殊篇章编号从文件恢复，ID 不变。
func TestEpisodeGroupOriginalNumbers(t *testing.T) {
	eps := []model.EpisodeItem{
		{ID: "a", FilePath: "root/Season 04 [篇章]/[花物语]/EP31.mkv", Season: 1, Episode: 2},
		{ID: "b", FilePath: "root/Season 04 [篇章]/S00E01.mkv", Season: 1, Episode: 7},
	}
	local.RestoreSourceNumbers("root", eps)
	if eps[0].Season != 4 || eps[0].Episode != 31 || eps[1].Season != 0 || eps[1].Episode != 1 || eps[0].ID != "a" {
		t.Fatalf("wrong numbers: %+v", eps)
	}
}

// TestEpisodeGroupLocalDirectory 只接受已配置媒体目录内的普通文件。
func TestEpisodeGroupLocalDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "物语系列")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	src := &model.MediaSource{ID: "test", Type: model.SourceLocal, LocalPaths: []string{root}}
	outside := t.TempDir()
	if data, err := readGroupFile(t.Context(), src, outside, nil, nil); err == nil || data != nil || strings.Contains(err.Error(), outside) {
		t.Fatalf("未拒绝媒体库外目录或显示了目录名: %v", err)
	}
	if data, err := readGroupFile(t.Context(), src, dir, nil, nil); err != nil || data != nil {
		t.Fatalf("缺少文件时应保留正常刮削流程: %v", err)
	}
	target := filepath.Join(dir, "fixture.json")
	if err := os.WriteFile(target, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, model.EpisodeGroupFilename)); err != nil {
		t.Skip(err)
	}
	if _, err := readGroupFile(t.Context(), src, dir, nil, nil); err == nil {
		t.Fatal("只应读取普通文件")
	}
}

// groupFixtureFS 复用 WebDAV 的路径处理，记录读取参数，无需连接远程服务器。
type groupFixtureFS struct {
	*mediafs.WebDAVFS
	limit   int64
	path    string
	readErr error
}

// ReadFilePrefix 记录调用方传入的字节上限和规范路径。
func (f *groupFixtureFS) ReadFilePrefix(_ context.Context, p string, limit int64) ([]byte, error) {
	f.path, f.limit = p, limit
	return []byte("{}"), f.readErr
}

// TestEpisodeGroupRemoteDirectory 验证播放源、清单路径和限量读取，保留大小写不同的合法文件名。
func TestEpisodeGroupRemoteDirectory(t *testing.T) {
	src := &model.MediaSource{ID: "test", Type: model.SourceWebDAV, URL: "https://media.example", LocalPaths: []string{"/shows"}}
	web, err := mediafs.NewWebDAV(*src)
	if err != nil {
		t.Fatal(err)
	}
	fs := &groupFixtureFS{WebDAVFS: web}
	dir := mediafs.FormatRemotePath(src.Type, src.ID, "/shows/物语系列")
	name := "EpisodeGroup.json"
	target := fs.Join(dir, name)
	hint := &local.ScrapeHint{GroupFile: mediafs.Entry{Name: name, Path: target}}
	for _, other := range []string{
		mediafs.FormatRemotePath(src.Type, "other", "/shows/物语系列"),
		mediafs.FormatRemotePath(src.Type, src.ID, "/other"),
		fs.Join(dir, "child"),
	} {
		if _, err := readGroupFile(t.Context(), src, other, fs, hint); err == nil || fs.limit != 0 {
			t.Fatalf("远程目录与清单不一致时不应读取文件: %v", err)
		}
	}
	data, err := readGroupFile(t.Context(), src, dir, fs, hint)
	if err != nil || string(data) != "{}" || fs.path != target || fs.limit != scraper.MaxEpisodeGroupJSONSize+1 {
		t.Fatalf("读取参数异常: %v %d %v", fs.path, fs.limit, err)
	}
	fs.readErr = errors.New("fixture-private-path")
	if _, err := readGroupFile(t.Context(), src, dir, fs, hint); err == nil || strings.Contains(err.Error(), "fixture-private") {
		t.Fatalf("应只显示读取错误类别: %v", err)
	}
}
