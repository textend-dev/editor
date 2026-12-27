package text

import "testing"

func TestDetectUTF8WithSingleNUL(t *testing.T) {
	const text = "\x00abc"

	if decoded, encoding, hasBOM := decodeAuto([]byte(text)); decoded != text || encoding != "UTF-8" || hasBOM {
		t.Errorf("decodeAuto(%q) = (%q, %q, %t), want UTF-8 text without BOM", text, decoded, encoding, hasBOM)
	}
}
