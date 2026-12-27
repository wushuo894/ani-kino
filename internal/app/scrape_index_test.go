package app

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store"
)

// 扫描发现阶段已经提交的分集，在数据没有变化时不得被收尾阶段删除重插。
func TestScanKeepsCommittedEpisodes(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		"movie.nfo": "<movie><title>测试电影</title></movie>",
		"movie.mkv": "video",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dbPath := filepath.Join(t.TempDir(), "scan.db")
	db, err := store.Open(dbPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveSource(model.MediaSource{ID: "scan", Name: "测试", Type: model.SourceLocal, LocalPaths: []string{root}}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveSettings(model.AppSettings{EnableSystemNotify: false}); err != nil {
		t.Fatal(err)
	}

	sqlDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	// 第一轮扫描没有旧分集，任何 DELETE 命中都代表写回了刚提交的记录。
	if _, err := sqlDB.Exec(`CREATE TRIGGER reject_episode_rewrite BEFORE DELETE ON local_episodes
		BEGIN SELECT RAISE(ABORT, 'unexpected episode rewrite'); END`); err != nil {
		t.Fatal(err)
	}

	// 测试没有桌面事件循环，用空释放函数替代系统电源锁。
	app := App{store: db, releaseScanAwake: func() {}}
	if err := app.ScanLocalSource("scan"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		prog := app.GetScanProgress("scan")
		if !prog.Running {
			if prog.Stage != "done" || prog.Items != 1 || prog.Episodes != 1 {
				t.Fatalf("扫描结果异常：%+v", prog)
			}
			return
		}
	}
	t.Fatal("扫描未完成")
}
