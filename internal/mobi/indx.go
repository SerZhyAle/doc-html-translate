package mobi

import (
	"encoding/binary"
	"fmt"
	"math/bits"

	"doc-html-translate/internal/limits"
)

const (
	maxNCXDepth     = 64
	maxIndexEntries = limits.MaxArchiveEntries * 4
)

type indxHeader struct {
	Magic      string
	Length     uint32
	Type       uint32
	IDXT       uint32
	NumRecords uint32
	Encoding   uint32
	Language   uint32
	Total      uint32
	ORDT       uint32
	LIGT       uint32
	NumLIGT    uint32
	NumCNCX    uint32
}

type tagxEntry struct {
	Tag       uint8
	NumValues uint8
	BitMask   uint8
	End       uint8
}

type indxEntry struct {
	Name string
	Tags map[uint8][]uint32
}

type indexData struct {
	Table []indxEntry
	CNCX  map[uint32]string
}

type ncxItem struct {
	Index           int
	Offset          uint32
	HasOffset       bool
	Size            uint32
	HasSize         bool
	Label           string
	HeadingLevel    uint32
	HasHeadingLevel bool
	Pos             []uint32
	Parent          int
	FirstChild      int
	LastChild       int
	Children        []ncxItem
}

func parseINDXHeader(buf []byte, primary bool) (indxHeader, error) {
	minLen := 28
	if primary {
		minLen = 56
	}
	if len(buf) < minLen || string(buf[0:4]) != "INDX" {
		return indxHeader{}, fmt.Errorf("%w: invalid INDX header", ErrInvalidMOBI)
	}
	hdr := indxHeader{
		Magic:      string(buf[0:4]),
		Length:     binary.BigEndian.Uint32(buf[4:8]),
		Type:       binary.BigEndian.Uint32(buf[8:12]),
		IDXT:       binary.BigEndian.Uint32(buf[20:24]),
		NumRecords: binary.BigEndian.Uint32(buf[24:28]),
	}
	if primary {
		hdr.Encoding = binary.BigEndian.Uint32(buf[28:32])
		hdr.Language = binary.BigEndian.Uint32(buf[32:36])
		hdr.Total = binary.BigEndian.Uint32(buf[36:40])
		hdr.ORDT = binary.BigEndian.Uint32(buf[40:44])
		hdr.LIGT = binary.BigEndian.Uint32(buf[44:48])
		hdr.NumLIGT = binary.BigEndian.Uint32(buf[48:52])
		hdr.NumCNCX = binary.BigEndian.Uint32(buf[52:56])
	}
	return hdr, nil
}

func parseIndexData(indxIndex int, loadRecord func(int) ([]byte, error), fallbackDec *mobiDecoder) (*indexData, error) {
	primaryRec, err := loadRecord(indxIndex)
	if err != nil {
		return nil, fmt.Errorf("load primary INDX record %d: %w", indxIndex, err)
	}
	hdr, err := parseINDXHeader(primaryRec, true)
	if err != nil {
		return nil, err
	}
	if err := limits.CheckArchive(int(hdr.NumRecords), 0); err != nil {
		return nil, err
	}
	if err := limits.CheckArchive(int(hdr.NumCNCX), 0); err != nil {
		return nil, err
	}

	var dec *mobiDecoder
	if hdr.Encoding == encodingUTF8 || hdr.Encoding == encodingCP1252 {
		dec, err = newMobiDecoder(hdr.Encoding)
		if err != nil {
			return nil, err
		}
	} else if fallbackDec != nil {
		dec = fallbackDec
	} else {
		dec = &mobiDecoder{encoding: encodingUTF8}
	}

	if hdr.Length > uint32(len(primaryRec)) {
		return nil, fmt.Errorf("%w: INDX header length %d exceeds record length %d", ErrInvalidMOBI, hdr.Length, len(primaryRec))
	}
	tagxBuf := primaryRec[int(hdr.Length):]
	if len(tagxBuf) < 12 || string(tagxBuf[0:4]) != "TAGX" {
		return nil, fmt.Errorf("%w: invalid TAGX section", ErrInvalidMOBI)
	}
	tagxLen := binary.BigEndian.Uint32(tagxBuf[4:8])
	numControlBytes := int(binary.BigEndian.Uint32(tagxBuf[8:12]))
	if tagxLen < 12 || (tagxLen-12)%4 != 0 || tagxLen > uint32(len(tagxBuf)) {
		return nil, fmt.Errorf("%w: invalid TAGX length %d (available %d)", ErrInvalidMOBI, tagxLen, len(tagxBuf))
	}
	numTags := int((tagxLen - 12) / 4)
	tagTable := make([]tagxEntry, numTags)
	for i := 0; i < numTags; i++ {
		base := 12 + i*4
		tagTable[i] = tagxEntry{
			Tag:       tagxBuf[base],
			NumValues: tagxBuf[base+1],
			BitMask:   tagxBuf[base+2],
			End:       tagxBuf[base+3],
		}
	}

	cncx := make(map[uint32]string)
	for i := uint32(0); i < hdr.NumCNCX; i++ {
		recIdx := indxIndex + int(hdr.NumRecords) + int(i) + 1
		rec, err := loadRecord(recIdx)
		if err != nil {
			return nil, fmt.Errorf("load CNCX record %d: %w", recIdx, err)
		}
		recordOffset := i * 0x10000
		for pos := 0; pos < len(rec); {
			if rec[pos] == 0 {
				allZero := true
				for _, b := range rec[pos:] {
					if b != 0 {
						allZero = false
						break
					}
				}
				if allZero {
					break
				}
			}
			entryIdx := uint32(pos)
			valLen, vLenBytes, err := readVarLen(rec, pos)
			if err != nil {
				return nil, fmt.Errorf("parse CNCX record %d at %d: %w", recIdx, pos, err)
			}
			pos += vLenBytes
			if uint64(pos)+uint64(valLen) > uint64(len(rec)) {
				return nil, fmt.Errorf("%w: truncated CNCX string in record %d at %d", ErrInvalidMOBI, recIdx, pos)
			}
			cncx[recordOffset+entryIdx] = dec.decode(rec[pos : pos+int(valLen)])
			pos += int(valLen)
		}
	}

	var table []indxEntry
	for i := uint32(0); i < hdr.NumRecords; i++ {
		recIdx := indxIndex + 1 + int(i)
		rec, err := loadRecord(recIdx)
		if err != nil {
			return nil, fmt.Errorf("load secondary INDX record %d: %w", recIdx, err)
		}
		subHdr, err := parseINDXHeader(rec, false)
		if err != nil {
			return nil, err
		}
		for j := uint32(0); j < subHdr.NumRecords; j++ {
			if len(table) >= maxIndexEntries {
				return nil, limits.EntryTooLarge("INDX entries", maxIndexEntries)
			}
			offPos := uint64(subHdr.IDXT) + 4 + 2*uint64(j)
			if offPos+2 > uint64(len(rec)) {
				return nil, fmt.Errorf("%w: INDX IDXT entry %d out of bounds", ErrInvalidMOBI, j)
			}
			entryOff := int(binary.BigEndian.Uint16(rec[int(offPos) : int(offPos)+2]))
			if entryOff >= len(rec) {
				return nil, fmt.Errorf("%w: INDX entry %d offset %d out of bounds", ErrInvalidMOBI, j, entryOff)
			}
			nameLen := int(rec[entryOff])
			if entryOff+1+nameLen > len(rec) {
				return nil, fmt.Errorf("%w: INDX entry %d name truncated", ErrInvalidMOBI, j)
			}
			name := string(rec[entryOff+1 : entryOff+1+nameLen])

			startPos := entryOff + 1 + nameLen
			pos := startPos + numControlBytes
			if pos > len(rec) {
				return nil, fmt.Errorf("%w: INDX entry %d control bytes out of bounds", ErrInvalidMOBI, j)
			}

			type decodedTag struct {
				tag        uint8
				numValues  uint8
				valueCount uint32
				valueBytes uint32
				hasBytes   bool
			}
			var decodedTags []decodedTag
			ctrlIdx := 0
			for _, te := range tagTable {
				if te.End&1 != 0 {
					ctrlIdx++
					continue
				}
				if te.BitMask == 0 {
					continue
				}
				if ctrlIdx >= numControlBytes || startPos+ctrlIdx >= len(rec) {
					return nil, fmt.Errorf("%w: INDX entry %d control byte index %d out of bounds", ErrInvalidMOBI, j, ctrlIdx)
				}
				val := rec[startPos+ctrlIdx] & te.BitMask
				if val == te.BitMask {
					if bits.OnesCount8(te.BitMask) > 1 {
						vb, n, err := readVarLen(rec, pos)
						if err != nil {
							return nil, fmt.Errorf("INDX entry %d tag %d byte length: %w", j, te.Tag, err)
						}
						decodedTags = append(decodedTags, decodedTag{
							tag:        te.Tag,
							numValues:  te.NumValues,
							valueBytes: vb,
							hasBytes:   true,
						})
						pos += n
					} else {
						decodedTags = append(decodedTags, decodedTag{
							tag:        te.Tag,
							numValues:  te.NumValues,
							valueCount: 1,
						})
					}
				} else {
					shift := bits.TrailingZeros8(te.BitMask)
					decodedTags = append(decodedTags, decodedTag{
						tag:        te.Tag,
						numValues:  te.NumValues,
						valueCount: uint32(val >> shift),
					})
				}
			}

			tagMap := make(map[uint8][]uint32, len(decodedTags))
			for _, dt := range decodedTags {
				var values []uint32
				if !dt.hasBytes {
					total := int(dt.valueCount) * int(dt.numValues)
					for k := 0; k < total; k++ {
						v, n, err := readVarLen(rec, pos)
						if err != nil {
							return nil, fmt.Errorf("INDX entry %d tag %d value: %w", j, dt.tag, err)
						}
						values = append(values, v)
						pos += n
					}
				} else {
					var read uint32
					for read < dt.valueBytes {
						v, n, err := readVarLen(rec, pos)
						if err != nil {
							return nil, fmt.Errorf("INDX entry %d tag %d value bytes: %w", j, dt.tag, err)
						}
						values = append(values, v)
						pos += n
						read += uint32(n)
					}
				}
				tagMap[dt.tag] = values
			}
			table = append(table, indxEntry{
				Name: name,
				Tags: tagMap,
			})
		}
	}

	return &indexData{
		Table: table,
		CNCX:  cncx,
	}, nil
}

func parseNCX(indxIndex int, loadRecord func(int) ([]byte, error), fallbackDec *mobiDecoder) ([]ncxItem, error) {
	data, err := parseIndexData(indxIndex, loadRecord, fallbackDec)
	if err != nil {
		return nil, err
	}

	items := make([]ncxItem, len(data.Table))
	for i, row := range data.Table {
		it := ncxItem{
			Index:      i,
			Parent:     -1,
			FirstChild: -1,
			LastChild:  -1,
		}
		if vals := row.Tags[1]; len(vals) > 0 {
			it.Offset = vals[0]
			it.HasOffset = true
		}
		if vals := row.Tags[2]; len(vals) > 0 {
			it.Size = vals[0]
			it.HasSize = true
		}
		if vals := row.Tags[3]; len(vals) > 0 {
			it.Label = data.CNCX[vals[0]]
		}
		if vals := row.Tags[4]; len(vals) > 0 {
			it.HeadingLevel = vals[0]
			it.HasHeadingLevel = true
		}
		if vals := row.Tags[6]; len(vals) > 0 {
			it.Pos = append([]uint32(nil), vals...)
		}
		if vals := row.Tags[21]; len(vals) > 0 {
			it.Parent = int(vals[0])
		}
		if vals := row.Tags[22]; len(vals) > 0 {
			it.FirstChild = int(vals[0])
		}
		if vals := row.Tags[23]; len(vals) > 0 {
			it.LastChild = int(vals[0])
		}
		items[i] = it
	}

	childrenByParent := make(map[int][]int)
	for _, it := range items {
		if it.Parent >= 0 {
			childrenByParent[it.Parent] = append(childrenByParent[it.Parent], it.Index)
		}
	}

	var build func(idx int, depth int, active map[int]bool) ncxItem
	build = func(idx int, depth int, active map[int]bool) ncxItem {
		node := items[idx]
		if node.FirstChild < 0 || depth >= maxNCXDepth || active[idx] {
			return node
		}
		active[idx] = true
		for _, childIdx := range childrenByParent[idx] {
			if active[childIdx] {
				continue
			}
			node.Children = append(node.Children, build(childIdx, depth+1, active))
		}
		delete(active, idx)
		return node
	}

	hasLevel := false
	for _, it := range items {
		if it.HasHeadingLevel {
			hasLevel = true
			break
		}
	}

	var roots []ncxItem
	for _, it := range items {
		isRoot := false
		if hasLevel {
			isRoot = it.HasHeadingLevel && it.HeadingLevel == 0
		} else {
			isRoot = it.Parent < 0
		}
		if isRoot {
			roots = append(roots, build(it.Index, 0, make(map[int]bool)))
		}
	}
	return roots, nil
}
