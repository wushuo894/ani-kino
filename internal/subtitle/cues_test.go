package subtitle

import (
	"strings"
	"testing"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

func TestDecodeSubtitleBytesAndParseMultiEncoding(t *testing.T) {
	t.Run("GBK_SRT自动转码", func(t *testing.T) {
		srt := "1\r\n00:00:01,000 --> 00:00:04,500\r\n今天天气真不错，一起去看番吧！\r\n"
		gbkBytes, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(srt))
		if err != nil {
			t.Fatal(err)
		}
		cues, err := ParseTextCues(gbkBytes)
		if err != nil {
			t.Fatalf("ParseTextCues(GBK) failed: %v", err)
		}
		if len(cues) != 1 || !strings.Contains(cues[0].Text, "今天天气真不错") {
			t.Fatalf("unexpected GBK cues: %+v", cues)
		}
	})

	t.Run("Big5_SRT自动转码", func(t *testing.T) {
		srt := "1\n00:00:02,000 --> 00:00:05,000\n繁體中文字幕測試，請多指教！\n"
		big5Bytes, err := traditionalchinese.Big5.NewEncoder().Bytes([]byte(srt))
		if err != nil {
			t.Fatal(err)
		}
		cues, err := ParseTextCues(big5Bytes)
		if err != nil {
			t.Fatalf("ParseTextCues(Big5) failed: %v", err)
		}
		if len(cues) != 1 || !strings.Contains(cues[0].Text, "繁體中文字幕測試") {
			t.Fatalf("unexpected Big5 cues: %+v", cues)
		}
	})

	t.Run("ShiftJIS_SRT自动转码", func(t *testing.T) {
		srt := "1\n00:00:03,000 --> 00:00:06,000\nおはようございます、アニメを見ましょう！\n"
		sjisBytes, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte(srt))
		if err != nil {
			t.Fatal(err)
		}
		cues, err := ParseTextCues(sjisBytes)
		if err != nil {
			t.Fatalf("ParseTextCues(Shift-JIS) failed: %v", err)
		}
		if len(cues) != 1 || !strings.Contains(cues[0].Text, "おはようございます") {
			t.Fatalf("unexpected Shift-JIS cues: %+v", cues)
		}
	})
}
