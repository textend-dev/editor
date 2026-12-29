package text

import "testing"

func TestEncodingRegistry(t *testing.T) {
	const sample = "Textend\r\nA\nB\r"
	previous := ""

	for _, info := range Encodings() {
		if info.ID <= previous {
			t.Fatalf("编码顺序错误或重复：%q, %q", previous, info.ID)
		}
		previous = info.ID

		for _, name := range append([]string{info.ID}, info.Aliases...) {
			if got, ok := FindEncoding(name); !ok || got.ID != info.ID {
				t.Errorf("FindEncoding(%q) = %q, want %q", name, got.ID, info.ID)
			}
		}
		data, err := encodeText([]byte(sample), info.ID, false)

		if err != nil {
			t.Fatalf("%s: %v", info.ID, err)
		}
		if got, hasBOM, err := Decode(info.ID, data); err != nil || got != sample || hasBOM != info.BOM {
			t.Errorf("%s: decoded %q, BOM %t, error %v", info.ID, got, hasBOM, err)
		}
	}
}

func TestIBMCodePageAliases(t *testing.T) {
	for _, tc := range []struct{ id, padded, short string }{
		{"IBM037", "cp037", "cp37"},
		{"IBM00858", "cp00858", "cp858"},
		{"IBM01140", "cp01140", "cp1140"},
	} {
		info, ok := FindEncoding(tc.id)

		if !ok {
			t.Fatal(tc.id)
		}
		for _, alias := range []string{tc.padded, tc.short} {
			for n := 1; n <= len(alias); n++ {
				if !info.MatchesAlias(alias[:n]) {
					t.Errorf("%s 未匹配 %q", tc.id, alias[:n])
				}
			}
		}
	}
}

func TestLegacyEncodings(t *testing.T) {
	for _, tc := range []struct{ name, id, encoded, decoded string }{
		{"csISOLatin1", "ISO-8859-1", "\x80", "\u0080"},
		{"ANSI", "Windows-1252", "\x80", "€"},
		{"CP1253", "Windows-1253", "\xc1", "Α"},
		{"CP866", "IBM866", "\x80", "А"},
		{"x-mac-cyrillic", "Mac Cyrillic", "\x80", "А"},
		{"gb2312", "GB18030", "\xd6\xd0", "中"},
		{"HZ-GB2312", "HZ-GB-2312", "~{VP~}!", "中!"},
		{"ISO-2022-JP", "ISO-2022-JP", "\x1b$BF|\x1b(B", "日"},
	} {
		info, ok := FindEncoding(tc.name)

		if !ok || info.ID != tc.id {
			t.Fatalf("FindEncoding(%q) = %q, want %q", tc.name, info.ID, tc.id)
		}
		if got, _, err := Decode(tc.name, []byte(tc.encoded)); got != tc.decoded || err != nil {
			t.Errorf("Decode(%q) = %q, %v", tc.name, got, err)
		}
		if got, err := encodeText([]byte(tc.decoded), tc.id, false); string(got) != tc.encoded || err != nil {
			t.Errorf("encodeText(%q) = %x, %v", tc.id, got, err)
		}
	}
}

func TestDetectUTF8WithSingleNUL(t *testing.T) {
	const text = "\x00abc"

	if decoded, encoding, hasBOM := decodeAuto([]byte(text)); decoded != text || encoding != "UTF-8" || hasBOM {
		t.Errorf("decodeAuto(%q) = (%q, %q, %t), want UTF-8 text without BOM", text, decoded, encoding, hasBOM)
	}
}
