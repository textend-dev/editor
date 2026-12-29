package text

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
)

const (
	utf8BOM    = "\xef\xbb\xbf"
	utf16LEBOM = "\xff\xfe"
	utf16BEBOM = "\xfe\xff"
)

// EncodingInfo 保存编码名称、别名、编解码器和 BOM 预设。
type EncodingInfo struct {
	ID          string
	Description string
	Aliases     []string
	BOM         bool
	codec       encoding.Encoding
}

var encodingRegistry = buildEncodingRegistry()

func buildEncodingRegistry() []EncodingInfo {
	// 文档单独保存 BOM，只有 UTF-8 额外提供带 BOM 的保存预设。
	entries := []EncodingInfo{
		{ID: "UTF-8", Description: "Unicode", Aliases: []string{"utf8"}, codec: unicode.UTF8},
		{ID: "UTF-8 BOM", Description: "Unicode", Aliases: []string{"utf8-bom", "utf-8 with bom"}, BOM: true},
		{ID: "UTF-16 BE", Description: "Unicode", Aliases: []string{"utf-16be", "utf16be"}, codec: unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)},
		{ID: "UTF-16 LE", Description: "Unicode", Aliases: []string{"utf-16le", "utf16le", "utf-16"}, codec: unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)},
	}
	add := func(description string, codecs ...encoding.Encoding) {
		for _, codec := range codecs {
			entries = append(entries, legacyEncoding(codec, description))
		}
	}
	add("Simplified Chinese", simplifiedchinese.All...)
	add("Traditional Chinese", traditionalchinese.All...)
	add("Japanese", japanese.All...)
	add("Korean", korean.All...)

	for _, codec := range charmap.All {
		switch codec {
		case charmap.XUserDefined, charmap.ISO8859_6E, charmap.ISO8859_6I, charmap.ISO8859_8E, charmap.ISO8859_8I:
			// 排除网页私用区映射和仅指定文字方向的重复变体。
			continue
		case charmap.CodePage852, charmap.ISO8859_2, charmap.Windows1250:
			add("Central European", codec)
		case charmap.ISO8859_3:
			add("South European", codec)
		case charmap.ISO8859_4, charmap.ISO8859_13, charmap.Windows1257:
			add("Baltic", codec)
		case charmap.CodePage855, charmap.CodePage866, charmap.ISO8859_5, charmap.KOI8R,
			charmap.KOI8U, charmap.MacintoshCyrillic, charmap.Windows1251:
			add("Cyrillic", codec)
		case charmap.ISO8859_6, charmap.Windows1256:
			add("Arabic", codec)
		case charmap.ISO8859_7, charmap.Windows1253:
			add("Greek", codec)
		case charmap.CodePage862, charmap.ISO8859_8, charmap.Windows1255:
			add("Hebrew", codec)
		case charmap.ISO8859_9, charmap.Windows1254:
			add("Turkish", codec)
		case charmap.CodePage865, charmap.ISO8859_10:
			add("Nordic", codec)
		case charmap.ISO8859_14:
			add("Celtic", codec)
		case charmap.ISO8859_16:
			add("Southeast European", codec)
		case charmap.Windows874:
			add("Thai", codec)
		case charmap.Windows1258:
			add("Vietnamese", codec)
		default:
			add("Western", codec)
		}
	}
	slices.SortFunc(entries, func(a, b EncodingInfo) int { return strings.Compare(a.ID, b.ID) })
	return entries
}

// MIME 只支持按完整名称查询。常用别名还要支持输入片段时筛选。
var encodingAliases = map[encoding.Encoding][]string{
	traditionalchinese.Big5:    {"big5-hkscs", "cn-big5", "xx-big5"},
	simplifiedchinese.GB18030:  {"gb2312", "chinese"},
	simplifiedchinese.GBK:      {"cp936", "ms936", "windows-936"},
	simplifiedchinese.HZGB2312: {"hz-gb2312"},
	japanese.ShiftJIS:          {"shift_jis", "sjis", "ms_kanji", "cp932"},
	japanese.EUCJP:             {"eucjp"},
	korean.EUCKR:               {"euckr", "ks_c_5601-1987", "cp949"},
	charmap.ISO8859_1:          {"latin1", "cp819"},
	charmap.ISO8859_2:          {"latin2"},
	charmap.ISO8859_15:         {"latin9"},
	charmap.KOI8R:              {"koi8r"},
	charmap.KOI8U:              {"koi8u"},
	charmap.Macintosh:          {"macroman"},
	charmap.MacintoshCyrillic:  {"x-mac-cyrillic", "maccyrillic"},
	charmap.Windows1252:        {"ansi"},
}

func legacyEncoding(codec encoding.Encoding, description string) EncodingInfo {
	info := EncodingInfo{Description: description, codec: codec, Aliases: encodingAliases[codec]}

	// Macintosh Cyrillic 没有 IANA 登记名。
	if codec == charmap.MacintoshCyrillic {
		info.ID = "Mac Cyrillic"
		return info
	}
	name, err := ianaindex.MIME.Name(codec)

	if err != nil {
		panic(fmt.Errorf("encoding name for %v: %w", codec, err))
	}
	info.ID = name

	switch {
	case strings.HasPrefix(name, "windows-"):
		number := strings.TrimPrefix(name, "windows-")
		info.ID = "Windows-" + number
		info.Aliases = append(info.Aliases, "cp"+number)
	case strings.HasPrefix(name, "IBM"):
		number := strings.TrimPrefix(name, "IBM")
		info.Aliases = []string{"cp" + number}
		if short := strings.TrimLeft(number, "0"); short != number {
			info.Aliases = append(info.Aliases, "cp"+short)
		}
	case strings.HasPrefix(name, "ISO-8859-"):
		info.Aliases = append(info.Aliases, "iso8859-"+strings.TrimPrefix(name, "ISO-8859-"))
	case codec == charmap.Macintosh:
		info.ID = "Macintosh"
	case codec == japanese.ShiftJIS:
		info.ID = "Shift-JIS"
	}
	return info
}

// Encodings 返回按字母序排列的只读编码注册表，调用方不得修改。
func Encodings() []EncodingInfo {
	return encodingRegistry
}

// FindEncoding 按 ID 或别名查找编码。
func FindEncoding(name string) (EncodingInfo, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	codec, _ := ianaindex.MIME.Encoding(name)

	for _, info := range encodingRegistry {
		if strings.EqualFold(info.ID, name) || slices.Contains(info.Aliases, name) || (codec != nil && info.codec == codec) {
			return info, true
		}
	}
	return EncodingInfo{}, false
}

// MatchesAlias 用完整 IANA 名称或常用别名的片段筛选编码。filter 已转为小写。
func (info EncodingInfo) MatchesAlias(filter string) bool {
	codec, _ := ianaindex.MIME.Encoding(filter)
	return codec != nil && codec == info.codec || slices.ContainsFunc(info.Aliases, func(alias string) bool {
		return strings.Contains(alias, filter)
	})
}

// EncodingLabel 返回状态栏和选择器中显示的编码名称。
func EncodingLabel(doc *Document) string {
	if doc == nil {
		return "UTF-8"
	}
	if doc.Encoding == "UTF-8" && doc.BOM {
		return "UTF-8 BOM"
	}
	return doc.Encoding
}

// decodeAuto 根据 BOM 和正文识别 UTF-8 或 UTF-16。无法识别时用 ISO-8859-1 逐字节映射。
func decodeAuto(data []byte) (text, encodingID string, hasBOM bool) {
	switch {
	case bytes.HasPrefix(data, []byte(utf8BOM)):
		encodingID = "UTF-8"
	case bytes.HasPrefix(data, []byte(utf16LEBOM)):
		encodingID = "UTF-16 LE"
	case bytes.HasPrefix(data, []byte(utf16BEBOM)):
		encodingID = "UTF-16 BE"
	default:
		// 合法的 UTF-8 字节也可能符合无 BOM UTF-16 的交错 NUL 模式。
		isValidUTF8 := utf8.Valid(data)
		encodingID = detectUTF16NoBOM(data, isValidUTF8)

		if encodingID == "" && isValidUTF8 {
			return string(data), "UTF-8", false
		}
	}
	if info, ok := FindEncoding(encodingID); ok {
		if decoded, hasBOM, err := decodeWith(info, data); err == nil {
			return decoded, info.ID, hasBOM
		}
	}
	// ISO-8859-1 能解码任意字节。
	decoded, _ := charmap.ISO8859_1.NewDecoder().Bytes(data)
	return string(decoded), "ISO-8859-1", false
}

// detectUTF16NoBOM 用奇偶位 NUL 字节比例检测无 BOM 的 UTF-16 文本。
func detectUTF16NoBOM(data []byte, isValidUTF8 bool) string {
	if len(data) < 4 || len(data)%2 != 0 {
		return ""
	}
	sample := data

	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	pairs := len(sample) / 2
	evenZero, oddZero := 0, 0

	for offset := 0; offset < len(sample); offset += 2 {
		if sample[offset] == 0 {
			evenZero++
		}
		if sample[offset+1] == 0 {
			oddZero++
		}
	}
	minimumZeros := (pairs + 1) / 2

	if isValidUTF8 {
		// 单个 NUL 无法证明字节交错，继续按 UTF-8 读取。
		minimumZeros = max(2, minimumZeros)
	}
	if oddZero >= minimumZeros && evenZero == 0 {
		return "UTF-16 LE"
	}
	if evenZero >= minimumZeros && oddZero == 0 {
		return "UTF-16 BE"
	}
	return ""
}

// decodeWith 按指定编码解码，只消费一个匹配的 BOM，并报告它是否存在。
func decodeWith(info EncodingInfo, data []byte) (string, bool, error) {
	var hasBOM bool

	switch info.ID {
	case "UTF-8", "UTF-8 BOM":
		data, hasBOM = bytes.CutPrefix(data, []byte(utf8BOM))
		return string(data), hasBOM, nil
	case "UTF-16 LE":
		data, hasBOM = bytes.CutPrefix(data, []byte(utf16LEBOM))
	case "UTF-16 BE":
		data, hasBOM = bytes.CutPrefix(data, []byte(utf16BEBOM))
	}
	decoded, err := info.codec.NewDecoder().Bytes(data)

	if err != nil {
		return "", false, fmt.Errorf("document: decode as %s: %w", info.ID, err)
	}
	return string(decoded), hasBOM, nil
}

// preset 将选择器项转换为文档保存时使用的编码名和 BOM。
func (info EncodingInfo) preset() (string, bool) {
	if info.ID == "UTF-8 BOM" {
		return "UTF-8", true
	}
	return info.ID, info.BOM
}

// encodeText 将保留了逐行行尾的 UTF-8 文本编码为写盘字节。
func encodeText(text []byte, encodingID string, hasBOM bool) ([]byte, error) {
	info, ok := FindEncoding(encodingID)

	if !ok {
		return nil, fmt.Errorf("document: unsupported encoding %q", encodingID)
	}
	switch info.ID {
	case "UTF-8", "UTF-8 BOM":
		if hasBOM || info.BOM {
			return append([]byte(utf8BOM), text...), nil
		}
		return text, nil
	default:
		encoded, err := info.codec.NewEncoder().Bytes(text)

		if err != nil {
			return nil, fmt.Errorf("document: encode as %s: %w", info.ID, err)
		}
		if hasBOM {
			switch info.ID {
			case "UTF-16 LE":
				return append([]byte(utf16LEBOM), encoded...), nil
			case "UTF-16 BE":
				return append([]byte(utf16BEBOM), encoded...), nil
			}
		}
		return encoded, nil
	}
}

// Decode 按指定编码解码正文，并报告是否含有 BOM。
func Decode(encodingID string, data []byte) (string, bool, error) {
	info, ok := FindEncoding(encodingID)

	if !ok {
		return "", false, fmt.Errorf("document: unsupported encoding %q", encodingID)
	}
	return decodeWith(info, data)
}
