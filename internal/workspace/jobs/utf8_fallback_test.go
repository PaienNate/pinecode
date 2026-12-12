package jobs

import (
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestUTF8FallbackDecoderPreservesSplitMultiByteUTF8AndDecodesGB18030(t *testing.T) {
	t.Parallel()

	// 1. Split a multi-byte UTF-8 Chinese string right across a 3-byte rune boundary.
	sample := "PINECODE_OK:中文编码测试😀"
	raw := []byte(sample)
	splitAt := len("PINECODE_OK:") + 2 // mid-rune inside '中' (3 bytes)

	var dec utf8FallbackDecoder
	out1 := dec.Decode(raw[:splitAt])
	out2 := dec.Decode(raw[splitAt:])
	rest := dec.Flush()

	got := string(out1) + string(out2) + string(rest)
	if got != sample {
		t.Fatalf("split UTF-8 decoded = %q, want %q", got, sample)
	}

	// 2. Genuine GB18030 bytes decode cleanly to UTF-8.
	gbkBytes, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("中文编码测试"))
	if err != nil {
		t.Fatalf("encode GB18030: %v", err)
	}
	var decGBK utf8FallbackDecoder
	gotGBK := string(decGBK.Decode(gbkBytes)) + string(decGBK.Flush())
	if gotGBK != "中文编码测试" {
		t.Fatalf("GB18030 decoded = %q, want %q", gotGBK, "中文编码测试")
	}
}
