package text

import "testing"

// TestDetectUTF8WithSingleNUL 验证单个空字节不会导致 UTF-8 被误判。
func TestDetectUTF8WithSingleNUL(t *testing.T) {
	const text = "\x00abc"

	if decoded, encoding, hasBOM := decodeAuto([]byte(text)); decoded != text || encoding != "UTF-8" || hasBOM {
		t.Errorf("decodeAuto(%q) = (%q, %q, %t), want UTF-8 text without BOM", text, decoded, encoding, hasBOM)
	}
}
