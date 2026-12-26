package mobi

import (
	"encoding/binary"
	"fmt"
	"html"
	"strconv"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/textutil"
)

const (
	noOffset = uint32(0xffffffff)

	compressionNone     = uint16(1)
	compressionPalmDOC  = uint16(2)
	compressionHuffCDIC = uint16(17480)

	encodingCP1252 = uint32(1252)
	encodingUTF8   = uint32(65001)

	exthFlagBit = uint32(0x40)
)

type palmDOCHeader struct {
	Compression    uint16
	NumTextRecords uint16
	RecordSize     uint16
	Encryption     uint16
}

type mobiHeader struct {
	Magic          string
	Length         uint32
	Type           uint32
	Encoding       uint32
	UID            uint32
	Version        uint32
	TitleOffset    uint32
	TitleLength    uint32
	LocaleRegion   uint8
	LocaleLanguage uint8
	ResourceStart  uint32
	HuffCDIC       uint32
	NumHuffCDIC    uint32
	EXTHFlag       uint32
	TrailingFlags  uint32
	INDX           uint32
	RawTitle       []byte
	Language       string
}

type kf8Header struct {
	ResourceStart uint32
	FDST          uint32
	NumFDST       uint32
	FRAG          uint32
	SKEL          uint32
	Guide         uint32
}

type exthData struct {
	Title                    string
	Publisher                string
	Description              string
	ISBN                     string
	Date                     string
	Rights                   string
	ASIN                     string
	FixedLayout              string
	OriginalResolution       string
	ZeroGutter               string
	ZeroMargin               string
	CoverURI                 string
	RegionMagnification      string
	PageProgressionDirection string

	Creators     []string
	Subjects     []string
	Contributors []string
	SubjectCodes []string
	Sources      []string
	Languages    []string

	Boundary           uint32
	HasBoundary        bool
	NumResources       uint32
	HasNumResources    bool
	CoverOffset        uint32
	HasCoverOffset     bool
	ThumbnailOffset    uint32
	HasThumbnailOffset bool
}

type record0Headers struct {
	palmdoc palmDOCHeader
	mobi    mobiHeader
	exth    *exthData
	kf8     *kf8Header
}

type mobiMetadata struct {
	Identifier   string
	Title        string
	Publisher    string
	Language     string
	Date         string
	Description  string
	Rights       string
	Authors      []string
	Subjects     []string
	Contributors []string
}

type mobiDecoder struct {
	encoding uint32
	codec    *textutil.Codec
}

func newMobiDecoder(encoding uint32) (*mobiDecoder, error) {
	switch encoding {
	case encodingUTF8:
		return &mobiDecoder{encoding: encoding}, nil
	case encodingCP1252:
		codec, ok := textutil.LookupCodec("windows-1252")
		if !ok {
			return nil, fmt.Errorf("%w: windows-1252 codec unavailable", ErrInvalidMOBI)
		}
		return &mobiDecoder{encoding: encoding, codec: codec}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported MOBI text encoding %d", ErrInvalidMOBI, encoding)
	}
}

func (d *mobiDecoder) decode(b []byte) string {
	if d == nil || d.codec == nil {
		return textutil.DecodeUTF8(b)
	}
	return d.codec.Decode(b)
}

// mobiLangTable maps MOBI primary locale language codes and shifted region
// indices to BCP-47 tags, derived from foliate-js mobi.js (MIT).
var mobiLangTable = map[uint8][]string{
	1: {"ar", "ar-SA", "ar-IQ", "ar-EG", "ar-LY", "ar-DZ", "ar-MA", "ar-TN", "ar-OM",
		"ar-YE", "ar-SY", "ar-JO", "ar-LB", "ar-KW", "ar-AE", "ar-BH", "ar-QA"},
	2: {"bg"}, 3: {"ca"}, 4: {"zh", "zh-TW", "zh-CN", "zh-HK", "zh-SG"}, 5: {"cs"},
	6: {"da"}, 7: {"de", "de-DE", "de-CH", "de-AT", "de-LU", "de-LI"}, 8: {"el"},
	9: {"en", "en-US", "en-GB", "en-AU", "en-CA", "en-NZ", "en-IE", "en-ZA",
		"en-JM", "", "en-BZ", "en-TT", "en-ZW", "en-PH"},
	10: {"es", "es-ES", "es-MX", "", "es-GT", "es-CR", "es-PA", "es-DO",
		"es-VE", "es-CO", "es-PE", "es-AR", "es-EC", "es-CL", "es-UY", "es-PY",
		"es-BO", "es-SV", "es-HN", "es-NI", "es-PR"},
	11: {"fi"}, 12: {"fr", "fr-FR", "fr-BE", "fr-CA", "fr-CH", "fr-LU", "fr-MC"},
	13: {"he"}, 14: {"hu"}, 15: {"is"}, 16: {"it", "it-IT", "it-CH"},
	17: {"ja"}, 18: {"ko"}, 19: {"nl", "nl-NL", "nl-BE"}, 20: {"no", "nb", "nn"},
	21: {"pl"}, 22: {"pt", "pt-BR", "pt-PT"}, 23: {"rm"}, 24: {"ro"}, 25: {"ru"},
	26: {"hr", "", "sr"}, 27: {"sk"}, 28: {"sq"}, 29: {"sv", "sv-SE", "sv-FI"},
	30: {"th"}, 31: {"tr"}, 32: {"ur"}, 33: {"id"}, 34: {"uk"}, 35: {"be"},
	36: {"sl"}, 37: {"et"}, 38: {"lv"}, 39: {"lt"}, 41: {"fa"}, 42: {"vi"},
	43: {"hy"}, 44: {"az"}, 45: {"eu"}, 46: {"hsb"}, 47: {"mk"}, 48: {"st"},
	49: {"ts"}, 50: {"tn"}, 52: {"xh"}, 53: {"zu"}, 54: {"af"}, 55: {"ka"},
	56: {"fo"}, 57: {"hi"}, 58: {"mt"}, 59: {"se"}, 62: {"ms"}, 63: {"kk"},
	65: {"sw"}, 67: {"uz", "", "uz-UZ"}, 68: {"tt"}, 69: {"bn"}, 70: {"pa"},
	71: {"gu"}, 72: {"or"}, 73: {"ta"}, 74: {"te"}, 75: {"kn"}, 76: {"ml"},
	77: {"as"}, 78: {"mr"}, 79: {"sa"}, 82: {"cy", "cy-GB"}, 83: {"gl", "gl-ES"},
	87: {"kok"}, 97: {"ne"}, 98: {"fy"},
}

func resolveMobiLocale(langCode, regionCode uint8) string {
	entries, ok := mobiLangTable[langCode]
	if !ok || len(entries) == 0 {
		return ""
	}
	subIdx := int(regionCode >> 2)
	tag := entries[0]
	if subIdx >= 0 && subIdx < len(entries) && entries[subIdx] != "" {
		tag = entries[subIdx]
	}
	return textutil.NormalizeLangTag(tag)
}

func readU32Or(buf []byte, limit, offset int, def uint32) uint32 {
	if offset < 0 || offset+4 > limit || offset+4 > len(buf) {
		return def
	}
	return binary.BigEndian.Uint32(buf[offset : offset+4])
}

func readBigEndianUint(data []byte) (uint32, bool) {
	switch len(data) {
	case 4:
		return binary.BigEndian.Uint32(data), true
	case 2:
		return uint32(binary.BigEndian.Uint16(data)), true
	case 1:
		return uint32(data[0]), true
	default:
		return 0, false
	}
}

func parseRecord0Headers(buf []byte) (*record0Headers, error) {
	if len(buf) < 24 {
		return nil, fmt.Errorf("%w: record 0 too short for MOBI header (%d bytes)", ErrInvalidMOBI, len(buf))
	}
	magic := string(buf[16:20])
	if magic != "MOBI" {
		return nil, fmt.Errorf("%w: missing MOBI header magic (got %q)", ErrInvalidMOBI, magic)
	}

	palmdoc := palmDOCHeader{
		Compression:    binary.BigEndian.Uint16(buf[0:2]),
		NumTextRecords: binary.BigEndian.Uint16(buf[8:10]),
		RecordSize:     binary.BigEndian.Uint16(buf[10:12]),
		Encryption:     binary.BigEndian.Uint16(buf[12:14]),
	}
	if palmdoc.Encryption != 0 {
		return nil, epub.ErrProtected
	}

	mobiLen := binary.BigEndian.Uint32(buf[20:24])
	headerEnd64 := uint64(16) + uint64(mobiLen)
	if headerEnd64 > uint64(len(buf)) {
		headerEnd64 = uint64(len(buf))
	}
	headerEnd := int(headerEnd64)

	mobi := mobiHeader{
		Magic:         magic,
		Length:        mobiLen,
		Type:          readU32Or(buf, headerEnd, 24, 0),
		Encoding:      readU32Or(buf, headerEnd, 28, encodingUTF8),
		UID:           readU32Or(buf, headerEnd, 32, 0),
		Version:       readU32Or(buf, headerEnd, 36, 0),
		TitleOffset:   readU32Or(buf, headerEnd, 84, 0),
		TitleLength:   readU32Or(buf, headerEnd, 88, 0),
		ResourceStart: readU32Or(buf, headerEnd, 108, noOffset),
		HuffCDIC:      readU32Or(buf, headerEnd, 112, noOffset),
		NumHuffCDIC:   readU32Or(buf, headerEnd, 116, 0),
		EXTHFlag:      readU32Or(buf, headerEnd, 128, 0),
		TrailingFlags: readU32Or(buf, headerEnd, 240, 0),
		INDX:          readU32Or(buf, headerEnd, 244, noOffset),
	}
	if 94 < headerEnd {
		mobi.LocaleRegion = buf[94]
	}
	if 95 < headerEnd {
		mobi.LocaleLanguage = buf[95]
	}
	mobi.Language = resolveMobiLocale(mobi.LocaleLanguage, mobi.LocaleRegion)

	if mobi.TitleLength > 0 && uint64(mobi.TitleOffset)+uint64(mobi.TitleLength) <= uint64(len(buf)) {
		start := int(mobi.TitleOffset)
		end := start + int(mobi.TitleLength)
		mobi.RawTitle = make([]byte, end-start)
		copy(mobi.RawTitle, buf[start:end])
	}

	var exth *exthData
	if mobi.EXTHFlag&exthFlagBit != 0 {
		exthStart64 := uint64(16) + uint64(mobi.Length)
		if exthStart64 >= uint64(len(buf)) {
			return nil, fmt.Errorf("%w: EXTH flag set but header length %d exceeds record size %d", ErrInvalidMOBI, exthStart64, len(buf))
		}
		dec, err := newMobiDecoder(mobi.Encoding)
		if err != nil {
			return nil, err
		}
		exth, err = parseEXTH(buf[int(exthStart64):], dec)
		if err != nil {
			return nil, err
		}
	}

	var kf8 *kf8Header
	if mobi.Version >= 8 {
		kf8 = &kf8Header{
			ResourceStart: readU32Or(buf, headerEnd, 108, noOffset),
			FDST:          readU32Or(buf, headerEnd, 192, noOffset),
			NumFDST:       readU32Or(buf, headerEnd, 196, 0),
			FRAG:          readU32Or(buf, headerEnd, 248, noOffset),
			SKEL:          readU32Or(buf, headerEnd, 252, noOffset),
			Guide:         readU32Or(buf, headerEnd, 260, noOffset),
		}
	}

	return &record0Headers{
		palmdoc: palmdoc,
		mobi:    mobi,
		exth:    exth,
		kf8:     kf8,
	}, nil
}

func parseEXTH(buf []byte, dec *mobiDecoder) (*exthData, error) {
	if len(buf) < 12 {
		return nil, fmt.Errorf("%w: EXTH header too short (%d bytes)", ErrInvalidMOBI, len(buf))
	}
	if string(buf[0:4]) != "EXTH" {
		return nil, fmt.Errorf("%w: invalid EXTH magic %q", ErrInvalidMOBI, string(buf[0:4]))
	}
	count := binary.BigEndian.Uint32(buf[8:12])
	if int(count) > limits.MaxArchiveEntries {
		return nil, limits.CheckArchive(int(count), 0)
	}
	if uint64(count)*8 > uint64(len(buf)-12) {
		return nil, fmt.Errorf("%w: EXTH record count %d exceeds buffer (%d bytes)", ErrInvalidMOBI, count, len(buf)-12)
	}

	out := &exthData{}
	offset := 12
	for i := uint32(0); i < count; i++ {
		if offset+8 > len(buf) {
			return nil, fmt.Errorf("%w: truncated EXTH record %d header", ErrInvalidMOBI, i)
		}
		recType := binary.BigEndian.Uint32(buf[offset : offset+4])
		recLen := binary.BigEndian.Uint32(buf[offset+4 : offset+8])
		if recLen < 8 || uint64(offset)+uint64(recLen) > uint64(len(buf)) {
			return nil, fmt.Errorf("%w: invalid EXTH record %d length %d at offset %d", ErrInvalidMOBI, i, recLen, offset)
		}
		data := buf[offset+8 : offset+int(recLen)]
		switch recType {
		case 100:
			out.Creators = append(out.Creators, dec.decode(data))
		case 101:
			out.Publisher = dec.decode(data)
		case 103:
			out.Description = dec.decode(data)
		case 104:
			out.ISBN = dec.decode(data)
		case 105:
			out.Subjects = append(out.Subjects, dec.decode(data))
		case 106:
			out.Date = dec.decode(data)
		case 108:
			out.Contributors = append(out.Contributors, dec.decode(data))
		case 109:
			out.Rights = dec.decode(data)
		case 110:
			out.SubjectCodes = append(out.SubjectCodes, dec.decode(data))
		case 112:
			out.Sources = append(out.Sources, dec.decode(data))
		case 113:
			out.ASIN = dec.decode(data)
		case 121:
			if v, ok := readBigEndianUint(data); ok {
				out.Boundary = v
				out.HasBoundary = true
			}
		case 122:
			out.FixedLayout = dec.decode(data)
		case 125:
			if v, ok := readBigEndianUint(data); ok {
				out.NumResources = v
				out.HasNumResources = true
			}
		case 126:
			out.OriginalResolution = dec.decode(data)
		case 127:
			out.ZeroGutter = dec.decode(data)
		case 128:
			out.ZeroMargin = dec.decode(data)
		case 129:
			out.CoverURI = dec.decode(data)
		case 132:
			out.RegionMagnification = dec.decode(data)
		case 201:
			if v, ok := readBigEndianUint(data); ok {
				out.CoverOffset = v
				out.HasCoverOffset = true
			}
		case 202:
			if v, ok := readBigEndianUint(data); ok {
				out.ThumbnailOffset = v
				out.HasThumbnailOffset = true
			}
		case 503:
			out.Title = dec.decode(data)
		case 524:
			out.Languages = append(out.Languages, dec.decode(data))
		case 527:
			out.PageProgressionDirection = dec.decode(data)
		}
		offset += int(recLen)
	}
	return out, nil
}

func buildMetadata(mobi mobiHeader, exth *exthData, dec *mobiDecoder) mobiMetadata {
	meta := mobiMetadata{
		Identifier: strconv.FormatUint(uint64(mobi.UID), 10),
	}
	if exth != nil && exth.Title != "" {
		meta.Title = html.UnescapeString(exth.Title)
	} else {
		meta.Title = html.UnescapeString(dec.decode(mobi.RawTitle))
	}

	if exth != nil {
		for _, author := range exth.Creators {
			meta.Authors = append(meta.Authors, html.UnescapeString(author))
		}
		meta.Publisher = html.UnescapeString(exth.Publisher)
		meta.Date = exth.Date
		meta.Description = html.UnescapeString(exth.Description)
		for _, subj := range exth.Subjects {
			meta.Subjects = append(meta.Subjects, html.UnescapeString(subj))
		}
		meta.Rights = html.UnescapeString(exth.Rights)
		meta.Contributors = append(meta.Contributors, exth.Contributors...)
		for _, rawLang := range exth.Languages {
			if norm := textutil.NormalizeLangTag(rawLang); norm != "" {
				meta.Language = norm
				break
			}
		}
	}
	if meta.Language == "" {
		meta.Language = textutil.NormalizeLangTag(mobi.Language)
	}
	return meta
}
