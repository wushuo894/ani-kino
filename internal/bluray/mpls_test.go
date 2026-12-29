package bluray

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

func buildTestMPLS(items []PlayItem) []byte {
	// 40 字节头 + 10 字节 PlayList 头 + 每个 PlayItem 22 字节（2 字节长度 + 20 字节内容）
	var buf bytes.Buffer
	buf.WriteString("MPLS0200")
	_ = binary.Write(&buf, binary.BigEndian, uint32(40)) // playlistStart
	_ = binary.Write(&buf, binary.BigEndian, uint32(0))  // markStart
	buf.Write(make([]byte, 24))                          // padding 到 40 字节

	plLen := uint32(6 + len(items)*22)
	_ = binary.Write(&buf, binary.BigEndian, plLen)
	_ = binary.Write(&buf, binary.BigEndian, uint16(0))
	_ = binary.Write(&buf, binary.BigEndian, uint16(len(items)))
	_ = binary.Write(&buf, binary.BigEndian, uint16(0))

	for _, it := range items {
		_ = binary.Write(&buf, binary.BigEndian, uint16(20))
		name := it.ClipName
		for len(name) < 5 {
			name += " "
		}
		buf.WriteString(name[:5])
		buf.WriteString("M2TS")
		buf.Write([]byte{0, 0, 0})
		_ = binary.Write(&buf, binary.BigEndian, it.InTime)
		_ = binary.Write(&buf, binary.BigEndian, it.OutTime)
	}
	return buf.Bytes()
}

func TestParseMPLSAndSelectMainPlaylist(t *testing.T) {
	shortRaw := buildTestMPLS([]PlayItem{
		{ClipName: "00001", InTime: 45000, OutTime: 45000 * 61}, // 60s
	})
	mainRaw := buildTestMPLS([]PlayItem{
		{ClipName: "00010", InTime: 45000, OutTime: 45000 * 3601}, // 3600s
		{ClipName: "00011", InTime: 45000, OutTime: 45000 * 1801}, // 1800s
	})

	pl1, err := ParseMPLS("00001.mpls", shortRaw)
	if err != nil {
		t.Fatalf("解析短 MPLS 失败: %v", err)
	}
	pl2, err := ParseMPLS("00800.mpls", mainRaw)
	if err != nil {
		t.Fatalf("解析主 MPLS 失败: %v", err)
	}
	if len(pl2.Items) != 2 || pl2.Items[0].ClipName != "00010" || pl2.Items[1].ClipName != "00011" {
		t.Fatalf("PlayItem 解析异常: %+v", pl2.Items)
	}
	if pl2.DurationSec < 5399 || pl2.DurationSec > 5401 {
		t.Fatalf("总时长计算异常: %f", pl2.DurationSec)
	}

	best, ok := SelectMainPlaylist([]Playlist{pl1, pl2})
	if !ok || best.Name != "00800.mpls" {
		t.Fatalf("应选中 00800.mpls 作为主正片，实际: %+v", best)
	}
}

// TestParseMPLSChapters 验证章节相对正片起点，而非蓝光剪辑的绝对 PTS。
func TestParseMPLSChapters(t *testing.T) {
	raw := buildTestMPLS([]PlayItem{{ClipName: "00001", InTime: 45000 * 600, OutTime: 45000 * 620}})
	binary.BigEndian.PutUint32(raw[12:16], uint32(len(raw)))
	marks := make([]byte, 6+14*2)
	binary.BigEndian.PutUint32(marks[:4], uint32(len(marks)-4))
	binary.BigEndian.PutUint16(marks[4:6], 2)
	marks[7], marks[21] = 1, 1
	binary.BigEndian.PutUint32(marks[10:14], 45000*600)
	binary.BigEndian.PutUint32(marks[24:28], 45000*609)
	pl, err := ParseMPLS("00001.mpls", append(raw, marks...))
	if err != nil || len(pl.ChapterTimes) != 2 || pl.ChapterTimes[0] != 0 || pl.ChapterTimes[1] != 9 {
		t.Fatalf("章节时间错误：%v %v", pl.ChapterTimes, err)
	}
}

func TestConcatStreamReadAndSeek(t *testing.T) {
	part1 := []byte("HELLO-BLURAY-")
	part2 := []byte("SEAMLESS-STREAM-123456")
	want := append(append([]byte{}, part1...), part2...)

	st, err := newConcatStream([]segment{
		{reader: bytes.NewReader(part1), size: int64(len(part1))},
		{reader: bytes.NewReader(part2), size: int64(len(part2))},
	}, 120, "00800.mpls")
	if err != nil {
		t.Fatalf("构造拼接流失败: %v", err)
	}
	defer st.Close()

	got, err := io.ReadAll(st)
	if err != nil {
		t.Fatalf("读取拼接流失败: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("拼接内容不匹配: got %q, want %q", string(got), string(want))
	}

	// 跨边界 Seek 测试
	pos, err := st.Seek(int64(len(part1)-3), io.SeekStart)
	if err != nil || pos != int64(len(part1)-3) {
		t.Fatalf("Seek 失败: pos=%d err=%v", pos, err)
	}
	tail, err := io.ReadAll(st)
	if err != nil {
		t.Fatalf("Seek 后读取失败: %v", err)
	}
	if string(tail) != "AY-SEAMLESS-STREAM-123456" {
		t.Fatalf("Seek 后内容不匹配: %q", string(tail))
	}
}
