package scraper

import (
	"github.com/wushuo894/ani-kino/internal/source/local"
	"os"
	"path/filepath"
	"testing"
)

// 在临时目录验证作品级 NFO 回写不会重建作品和单集身份。
func TestScanAfterNFOExport(t *testing.T) {
	for _, name := range []string{"Dune (2021).mkv", "Show S01E01.mkv"} {
		dir := filepath.Join(t.TempDir(), "Example")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
		scan := func() *local.ScanResult {
			r, err := local.ScanDirsWithOptions("s", []string{dir}, local.ScanOptions{IncludeUnscraped: true}, nil)
			if err != nil || len(r.Items) != 1 {
				t.Fatalf("扫描失败 %v %v", r, err)
			}
			return r
		}
		before := scan()
		item := before.Items[0]
		item.TMDBID = 123
		if err := WriteLocalNFO(item); err != nil {
			t.Fatal(err)
		}
		after := scan()
		if after.Items[0].ID != item.ID || after.Items[0].TMDBID != 123 || after.Episodes[item.ID][0].ID != before.Episodes[item.ID][0].ID {
			t.Fatalf("作品身份发生变化 %s", name)
		}
	}
}
