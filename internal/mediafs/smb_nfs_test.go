package mediafs

import (
	"github.com/hirochachacha/go-smb2"

	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestRemotePathFormatAndParse(t *testing.T) {
	for _, scheme := range []string{model.SourceWebDAV, model.SourceSMB, model.SourceNFS} {
		encoded := FormatRemotePath(scheme, "src-1", "/Media/葬送的芙莉莲/S01E01.mkv")
		gotScheme, gotID, gotRel, ok := ParseRemotePath(encoded)
		if !ok || gotScheme != scheme || gotID != "src-1" || gotRel != "/Media/葬送的芙莉莲/S01E01.mkv" {
			t.Fatalf("ParseRemotePath(%s) 异常: scheme=%q id=%q rel=%q ok=%v", encoded, gotScheme, gotID, gotRel, ok)
		}
	}
	if IsRemotePath("/Users/wushuo/Downloads/test.mkv") {
		t.Fatalf("本机路径不应被识别为远程路径")
	}
}

func TestParseSMBAndNFSAddresses(t *testing.T) {
	addr, err := parseSMBAddress("192.168.1.10")
	if err != nil || addr != "192.168.1.10:445" {
		t.Fatalf("parseSMBAddress 默认端口异常: %q %v", addr, err)
	}
	addr2, err := parseSMBAddress("smb://nas.local:1445/Media")
	if err != nil || addr2 != "nas.local:1445" {
		t.Fatalf("parseSMBAddress 自定义端口异常: %q %v", addr2, err)
	}

	host, exp, err := parseNFSAddress("192.168.1.20:/volume1/anime")
	if err != nil || host != "192.168.1.20" || exp != "/volume1/anime" {
		t.Fatalf("parseNFSAddress 冒号格式异常: host=%q exp=%q err=%v", host, exp, err)
	}
	host2, exp2, err := parseNFSAddress("nfs://nas.local/export/video")
	if err != nil || host2 != "nas.local" || exp2 != "/export/video" {
		t.Fatalf("parseNFSAddress URL 格式异常: host=%q exp=%q err=%v", host2, exp2, err)
	}

	smbFS, err := NewSMB(model.MediaSource{ID: "s1", Type: model.SourceSMB, URL: "192.168.1.10"})
	if err != nil {
		t.Fatalf("NewSMB: %v", err)
	}
	sh, inner := smbFS.splitSharePath("smb://s1/Media/Anime/01.mkv")
	if sh != "Media" || inner != "Anime/01.mkv" {
		t.Fatalf("splitSharePath 异常: share=%q inner=%q", sh, inner)
	}
}

// TestSMBStreamCloseOnlyFile 无独立会话时只返回底层文件的关闭错误，不触碰共享连接。
func TestSMBStreamCloseOnlyFile(t *testing.T) {
	stream := &smbStreamFile{file: &smb2.File{}}
	if err := stream.Close(); err == nil {
		t.Fatal("无效句柄的关闭错误未返回")
	}
}
