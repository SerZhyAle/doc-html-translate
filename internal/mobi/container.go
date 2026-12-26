package mobi

import (
	"errors"
	"fmt"
	"io"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/limits"
)

type mobiContainer struct {
	pdb           *pdbFile
	start         int
	resourceStart uint32
	isKF8         bool
	palmdoc       palmDOCHeader
	mobi          mobiHeader
	exth          *exthData
	kf8           *kf8Header
	dec           *mobiDecoder
	huff          *huffDecoder
	maxRecordOut  int
}

func openContainerPath(path string) (*mobiContainer, error) {
	p, err := openPDBPath(path)
	if err != nil {
		return nil, err
	}
	c, err := initContainer(p)
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	return c, nil
}

func openContainer(ra io.ReaderAt, size int64, closer io.Closer) (*mobiContainer, error) {
	p, err := openPDB(ra, size, closer)
	if err != nil {
		return nil, err
	}
	c, err := initContainer(p)
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	return c, nil
}

func buildContainer(p *pdbFile, start int, resourceStart uint32, isKF8 bool, hdr *record0Headers) (*mobiContainer, error) {
	c := &mobiContainer{
		pdb:           p,
		start:         start,
		resourceStart: resourceStart,
		isKF8:         isKF8,
		palmdoc:       hdr.palmdoc,
		mobi:          hdr.mobi,
		exth:          hdr.exth,
		kf8:           hdr.kf8,
		maxRecordOut:  maxDecompressedRecordBytes,
	}

	dec, err := newMobiDecoder(c.mobi.Encoding)
	if err != nil {
		return nil, err
	}
	c.dec = dec

	switch c.palmdoc.Compression {
	case compressionNone, compressionPalmDOC:
	case compressionHuffCDIC:
		huff, err := newHuffDecoder(c.mobi.HuffCDIC, c.mobi.NumHuffCDIC, c.loadRecord, c.maxRecordOut)
		if err != nil {
			return nil, err
		}
		c.huff = huff
	default:
		return nil, fmt.Errorf("%w: unsupported PalmDOC compression type %d", ErrInvalidMOBI, c.palmdoc.Compression)
	}

	return c, nil
}

func initContainer(p *pdbFile) (*mobiContainer, error) {
	rec0, err := p.loadRecord(0)
	if err != nil {
		return nil, err
	}
	hdr, err := parseRecord0Headers(rec0)
	if err != nil {
		return nil, err
	}

	// Combo MOBI6/KF8 files point EXTH 121 at the KF8 header record.
	if hdr.mobi.Version < 8 && hdr.exth != nil && hdr.exth.HasBoundary && hdr.exth.Boundary < noOffset {
		boundary := int(hdr.exth.Boundary)
		if recB, err := p.loadRecord(boundary); err == nil {
			kf8Hdr, err := parseRecord0Headers(recB)
			if err != nil {
				if errors.Is(err, epub.ErrProtected) {
					return nil, err
				}
				// Non-DRM invalid KF8 boundary: fall back to MOBI6 headers.
			} else if c, err := buildContainer(p, boundary, hdr.mobi.ResourceStart, true, kf8Hdr); err == nil {
				return c, nil
			} else if errors.Is(err, epub.ErrProtected) {
				return nil, err
			}
			// Non-DRM KF8 open failure: fall back to MOBI6 container at record 0.
		}
	}

	return buildContainer(p, 0, hdr.mobi.ResourceStart, hdr.mobi.Version >= 8, hdr)
}

func initContainerMOBI6(p *pdbFile) (*mobiContainer, error) {
	rec0, err := p.loadRecord(0)
	if err != nil {
		return nil, err
	}
	hdr, err := parseRecord0Headers(rec0)
	if err != nil {
		return nil, err
	}
	return buildContainer(p, 0, hdr.mobi.ResourceStart, false, hdr)
}

func (c *mobiContainer) Close() error {
	if c == nil || c.pdb == nil {
		return nil
	}
	return c.pdb.Close()
}

func (c *mobiContainer) loadRecord(index int) ([]byte, error) {
	return c.pdb.loadRecord(c.start + index)
}

func (c *mobiContainer) loadMagic(index int) (string, error) {
	return c.pdb.loadMagic(c.start + index)
}

func (c *mobiContainer) loadTextRecord(index int) ([]byte, error) {
	raw, err := c.loadRecord(index + 1)
	if err != nil {
		return nil, err
	}
	trimmed := stripTrailingEntries(raw, c.mobi.TrailingFlags)
	switch c.palmdoc.Compression {
	case compressionNone:
		if c.maxRecordOut > 0 && len(trimmed) > c.maxRecordOut {
			return nil, limits.EntryTooLarge(fmt.Sprintf("uncompressed text record %d", index), int64(c.maxRecordOut))
		}
		return trimmed, nil
	case compressionPalmDOC:
		return decompressPalmDOC(trimmed, c.maxRecordOut)
	case compressionHuffCDIC:
		return c.huff.decompress(trimmed)
	default:
		return nil, fmt.Errorf("%w: unsupported compression %d", ErrInvalidMOBI, c.palmdoc.Compression)
	}
}

func (c *mobiContainer) loadResource(index int) ([]byte, error) {
	if c.resourceStart == noOffset {
		return nil, fmt.Errorf("%w: MOBI has no resource table", ErrInvalidMOBI)
	}
	buf, err := c.pdb.loadRecord(int(c.resourceStart) + index)
	if err != nil {
		return nil, err
	}
	if len(buf) >= 4 {
		switch string(buf[0:4]) {
		case "FONT":
			return decodeFontRecord(buf, c.maxRecordOut)
		case "VIDE", "AUDI":
			if len(buf) >= 12 {
				return buf[12:], nil
			}
			return nil, fmt.Errorf("%w: truncated %s resource header", ErrInvalidMOBI, string(buf[0:4]))
		}
	}
	return buf, nil
}

func (c *mobiContainer) parseNCX() ([]ncxItem, error) {
	if c.mobi.INDX == noOffset {
		return nil, nil
	}
	return parseNCX(int(c.mobi.INDX), c.loadRecord, c.dec)
}

func (c *mobiContainer) metadata() mobiMetadata {
	return buildMetadata(c.mobi, c.exth, c.dec)
}

func (c *mobiContainer) coverOffset() (int, bool) {
	if c.exth == nil {
		return 0, false
	}
	if c.exth.HasCoverOffset && c.exth.CoverOffset < noOffset {
		return int(c.exth.CoverOffset), true
	}
	if c.exth.HasThumbnailOffset && c.exth.ThumbnailOffset < noOffset {
		return int(c.exth.ThumbnailOffset), true
	}
	return 0, false
}

func (c *mobiContainer) loadCover() ([]byte, bool, error) {
	off, ok := c.coverOffset()
	if !ok {
		return nil, false, nil
	}
	data, err := c.loadResource(off)
	if err != nil {
		return nil, true, err
	}
	return data, true, nil
}

func (c *mobiContainer) decode(b []byte) string {
	return c.dec.decode(b)
}
