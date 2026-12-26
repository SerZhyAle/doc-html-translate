package mobi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"doc-html-translate/internal/limits"
)

const (
	pdbHeaderSize      = 78
	pdbRecordEntrySize = 8
	pdbMagicOffset     = 60
	pdbMagicLen        = 8
	bookMobiMagic      = "BOOKMOBI"
)

// ErrInvalidMOBI marks a malformed or non-BOOKMOBI PalmDB/MOBI container.
var ErrInvalidMOBI = errors.New("invalid MOBI container")

type pdbHeader struct {
	Name       string
	Type       string
	Creator    string
	NumRecords uint16
}

type pdbRecordRange struct {
	Start int64
	End   int64
}

type pdbFile struct {
	ra        io.ReaderAt
	size      int64
	header    pdbHeader
	offsets   []pdbRecordRange
	closer    io.Closer
	recordCap int64
}

// isMOBIMagic reports whether ra has at least a full PDB header and carries
// the BOOKMOBI type+creator magic at byte offset 60.
func isMOBIMagic(ra io.ReaderAt, size int64) bool {
	if ra == nil || size < pdbHeaderSize {
		return false
	}
	var magic [pdbMagicLen]byte
	if _, err := io.ReadFull(io.NewSectionReader(ra, pdbMagicOffset, pdbMagicLen), magic[:]); err != nil {
		return false
	}
	return string(magic[:]) == bookMobiMagic
}

// openPDBPath opens a PDB/MOBI file from disk and parses its header and record table.
func openPDBPath(path string) (*pdbFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	p, err := openPDB(f, fi.Size(), f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return p, nil
}

// openPDB parses a PalmDB header and record-offset table with strict bounds and
// internal/limits budget checks before allocating record buffers.
func openPDB(ra io.ReaderAt, size int64, closer io.Closer) (*pdbFile, error) {
	if ra == nil {
		return nil, fmt.Errorf("%w: nil reader", ErrInvalidMOBI)
	}
	if size < pdbHeaderSize {
		return nil, fmt.Errorf("%w: file too short (%d bytes)", ErrInvalidMOBI, size)
	}
	if err := limits.CheckArchive(0, uint64(size)); err != nil {
		return nil, err
	}

	var hdr [pdbHeaderSize]byte
	if _, err := io.ReadFull(io.NewSectionReader(ra, 0, pdbHeaderSize), hdr[:]); err != nil {
		return nil, fmt.Errorf("read PDB header: %w", err)
	}

	header := pdbHeader{
		Name:       string(bytes.TrimRight(hdr[0:32], "\x00")),
		Type:       string(hdr[60:64]),
		Creator:    string(hdr[64:68]),
		NumRecords: binary.BigEndian.Uint16(hdr[76:78]),
	}
	if header.Type+header.Creator != bookMobiMagic {
		return nil, fmt.Errorf("%w: unsupported PDB magic %q", ErrInvalidMOBI, header.Type+header.Creator)
	}
	if header.NumRecords == 0 {
		return nil, fmt.Errorf("%w: PDB has zero records", ErrInvalidMOBI)
	}
	if err := limits.CheckArchive(int(header.NumRecords), uint64(size)); err != nil {
		return nil, err
	}

	tableSize := int64(header.NumRecords) * pdbRecordEntrySize
	tableEnd := int64(pdbHeaderSize) + tableSize
	if tableEnd > size {
		return nil, fmt.Errorf("%w: truncated PDB record table (need %d bytes, have %d)", ErrInvalidMOBI, tableEnd, size)
	}

	tableBuf := make([]byte, int(tableSize))
	if _, err := io.ReadFull(io.NewSectionReader(ra, pdbHeaderSize, tableSize), tableBuf); err != nil {
		return nil, fmt.Errorf("read PDB record table: %w", err)
	}

	starts := make([]int64, int(header.NumRecords))
	for i := range starts {
		starts[i] = int64(binary.BigEndian.Uint32(tableBuf[i*pdbRecordEntrySize : i*pdbRecordEntrySize+4]))
	}

	offsets := make([]pdbRecordRange, len(starts))
	for i, start := range starts {
		end := size
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		if start < tableEnd || start > size || end < start || end > size {
			return nil, fmt.Errorf("%w: invalid PDB record %d range [%d, %d) (table ends %d, size %d)",
				ErrInvalidMOBI, i, start, end, tableEnd, size)
		}
		offsets[i] = pdbRecordRange{Start: start, End: end}
	}

	return &pdbFile{
		ra:        ra,
		size:      size,
		header:    header,
		offsets:   offsets,
		closer:    closer,
		recordCap: limits.MaxTextInputBytes,
	}, nil
}

func (p *pdbFile) Close() error {
	if p == nil || p.closer == nil {
		return nil
	}
	err := p.closer.Close()
	p.closer = nil
	return err
}

func (p *pdbFile) numRecords() int {
	if p == nil {
		return 0
	}
	return len(p.offsets)
}

func (p *pdbFile) loadRecord(index int) ([]byte, error) {
	if index < 0 || index >= len(p.offsets) {
		return nil, fmt.Errorf("%w: record index %d out of range [0, %d)", ErrInvalidMOBI, index, len(p.offsets))
	}
	r := p.offsets[index]
	length := r.End - r.Start
	if length < 0 {
		return nil, fmt.Errorf("%w: negative record %d length %d", ErrInvalidMOBI, index, length)
	}
	if p.recordCap > 0 && length > p.recordCap {
		return nil, limits.EntryTooLarge(fmt.Sprintf("PDB record %d", index), p.recordCap)
	}
	buf := make([]byte, int(length))
	if length == 0 {
		return buf, nil
	}
	if _, err := io.ReadFull(io.NewSectionReader(p.ra, r.Start, length), buf); err != nil {
		return nil, fmt.Errorf("read PDB record %d: %w", index, err)
	}
	return buf, nil
}

func (p *pdbFile) loadMagic(index int) (string, error) {
	if index < 0 || index >= len(p.offsets) {
		return "", fmt.Errorf("%w: record index %d out of range [0, %d)", ErrInvalidMOBI, index, len(p.offsets))
	}
	r := p.offsets[index]
	n := r.End - r.Start
	if n > 4 {
		n = 4
	}
	if n <= 0 {
		return "", nil
	}
	var magic [4]byte
	if _, err := io.ReadFull(io.NewSectionReader(p.ra, r.Start, n), magic[:n]); err != nil {
		return "", fmt.Errorf("read PDB record %d magic: %w", index, err)
	}
	return string(magic[:n]), nil
}
