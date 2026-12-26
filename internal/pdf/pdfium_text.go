package pdf

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/pdfium"
	"doc-html-translate/internal/textutil"
)

const (
	pdfiumDefaultFontSize = 12.0
	pdfiumMaxIndentSpaces = 120
	pdfiumMaxColumnDepth  = 3
)

// extractWithPDFium extracts text from pdfPath using the embedded PDFium
// WebAssembly runtime, reconstructing pdftotext -layout semantics for
// parsePDFLayoutPage while preserving pagesFromText image/TOC handling.
func extractWithPDFium(ctx context.Context, pdfPath, outputDir string) (*epub.Book, error) {
	pageTexts, err := extractPDFiumPagesWithLimits(ctx, pdfPath, maxPageSize, maxPDFTextOutput)
	if err != nil {
		return nil, err
	}
	return pagesFromText(ctx, pdfPath, outputDir, pageTexts)
}

func extractPDFiumPagesWithLimits(ctx context.Context, pdfPath string, maxPageBytes, maxTotalBytes int) ([]string, error) {
	pageTexts, _, err := extractPDFiumPagesRange(ctx, pdfPath, 1, 0, maxPageBytes, maxTotalBytes)
	if err != nil {
		return nil, err
	}
	for len(pageTexts) > 0 && strings.TrimSpace(pageTexts[len(pageTexts)-1]) == "" {
		pageTexts = pageTexts[:len(pageTexts)-1]
	}
	if len(pageTexts) == 0 {
		return nil, errPDFNoTextContent
	}
	return pageTexts, nil
}

// extractPDFiumPagesRange extracts layout-reconstructed text for the 1-based inclusive
// page range [firstPage, lastPage] and returns those texts alongside the total document
// page count. Passing firstPage <= 1 starts at page 1; passing lastPage <= 0 or beyond
// pageCount runs through the last page.
func extractPDFiumPagesRange(ctx context.Context, pdfPath string, firstPage, lastPage, maxPageBytes, maxTotalBytes int) ([]string, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}

	doc, err := pdfium.OpenFile(ctx, pdfPath)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = doc.Close() }()

	pageCount, err := doc.PageCount()
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, fmt.Errorf("pdfium page count: %w", err)
	}
	if pageCount == 0 {
		return nil, 0, errPDFNoTextContent
	}

	startIdx := 0
	if firstPage > 1 {
		startIdx = firstPage - 1
	}
	endIdx := pageCount
	if lastPage > 0 && lastPage < endIdx {
		endIdx = lastPage
	}
	if startIdx >= endIdx {
		_ = doc.Close()
		return nil, pageCount, nil
	}

	pageTexts := make([]string, 0, endIdx-startIdx)
	totalBytes := 0
	for pageIdx := startIdx; pageIdx < endIdx; pageIdx++ {
		if err := ctx.Err(); err != nil {
			return nil, pageCount, err
		}

		structured, err := doc.PageTextStructured(pageIdx)
		if err != nil {
			if ctx.Err() != nil {
				return nil, pageCount, ctx.Err()
			}
			return nil, pageCount, fmt.Errorf("pdfium page %d: %w", pageIdx+1, err)
		}

		pageText := reconstructLayoutPageWithLimit(structured, maxPageBytes)
		pageText = textutil.NormalizeLineSeparatorsPreserveFormFeed(pageText)
		if strings.ContainsRune(pageText, '\f') {
			pageText = strings.ReplaceAll(pageText, "\f", "\n")
		}

		totalBytes += len(pageText)
		if maxTotalBytes > 0 && totalBytes > maxTotalBytes {
			if maxTotalBytes >= 1<<20 {
				return nil, pageCount, fmt.Errorf("pdfium: output larger than %d MB", maxTotalBytes>>20)
			}
			return nil, pageCount, fmt.Errorf("pdfium: output larger than %d bytes", maxTotalBytes)
		}

		pageTexts = append(pageTexts, pageText)
	}

	// Release the WASM worker and file handle before pagesFromText invokes pdfcpu.
	_ = doc.Close()
	return pageTexts, pageCount, nil
}

type layoutGlyph struct {
	text         string
	left         float64
	right        float64
	top          float64
	bottom       float64
	midY         float64
	fontSize     float64
	origIdx      int
	prevGlyphIdx int
	hadSpace     bool
}

type lineSeg struct {
	glyphs   []layoutGlyph
	left     float64
	right    float64
	top      float64
	bottom   float64
	centerY  float64
	fontSize float64
}

type rawLine struct {
	glyphs      []layoutGlyph
	segs        []lineSeg
	centerY     float64
	top         float64
	bottom      float64
	fontSize    float64
	heightSum   float64
	weightedYS  float64
	weightedFS  float64
	glyphWeight float64
}

type layoutLine struct {
	text        string
	left        float64
	right       float64
	centerY     float64
	fontSize    float64
	spaces      int
	geoCentered bool
}

type layoutColumn struct {
	lines      []layoutLine
	isMultiCol bool
	colIndex   int
	colLeft    float64
}

func reconstructLayoutPage(page *pdfium.StructuredPageText) string {
	return reconstructLayoutPageWithLimit(page, maxPageSize)
}

func reconstructLayoutPageWithLimit(page *pdfium.StructuredPageText, maxBytes int) string {
	if page == nil || len(page.Chars) == 0 {
		return ""
	}

	glyphs := extractLayoutGlyphs(page.Chars)
	if len(glyphs) == 0 {
		return ""
	}

	bodyFontSize := computeBodyFontSize(glyphs)
	rawLines := groupGlyphsIntoLines(glyphs)
	if len(rawLines) == 0 {
		return ""
	}

	contentLeft, contentRight := computeGlyphXBounds(glyphs)
	effPageWidth := page.PageWidth
	if effPageWidth <= 0 {
		effPageWidth = contentRight - contentLeft
	}

	columns := orderColumnRegions(rawLines, effPageWidth, bodyFontSize, 0)
	if len(columns) == 0 {
		return ""
	}

	charPitch := computeCharPitch(glyphs, bodyFontSize, effPageWidth)
	pageBaseLeft := columns[0].colLeft
	for _, col := range columns[1:] {
		if col.colLeft < pageBaseLeft {
			pageBaseLeft = col.colLeft
		}
	}

	// Stage 5: normalize leading spaces per column relative to pageBaseLeft so
	// column 2+ body lines align with column 1 instead of reading as centered.
	pageMinSpaces := -1
	for ci := range columns {
		col := &columns[ci]
		if len(col.lines) == 0 {
			continue
		}
		colShift := 0.0
		if col.isMultiCol && col.colIndex > 0 {
			colShift = col.colLeft - pageBaseLeft
		}
		colLeftMargin, colRightMargin := columnMargins(col.lines)
		colWidth := colRightMargin - colLeftMargin
		baseColSpaces := int(math.Round(math.Max(0, colLeftMargin-colShift) / charPitch))

		for li := range col.lines {
			ln := &col.lines[li]
			effLeft := math.Max(0, ln.left-colShift)
			spaces := int(math.Round(effLeft / charPitch))

			leftGap := ln.left - colLeftMargin
			rightGap := colRightMargin - ln.right
			ln.geoCentered = colWidth > 0 &&
				leftGap >= 0.09*colWidth &&
				rightGap >= 0.06*colWidth &&
				math.Abs(leftGap-rightGap) <= 0.12*colWidth &&
				leftGap > indentThreshold*2

			if ln.geoCentered {
				minCentered := baseColSpaces + headingCenterSpaces + 1
				if spaces < minCentered {
					spaces = minCentered
				}
			}
			if spaces < 0 {
				spaces = 0
			}
			if spaces > pdfiumMaxIndentSpaces {
				spaces = pdfiumMaxIndentSpaces
			}
			ln.spaces = spaces
			if pageMinSpaces < 0 || spaces < pageMinSpaces {
				pageMinSpaces = spaces
			}
		}
	}
	if pageMinSpaces < 0 {
		pageMinSpaces = 0
	}

	// Stage 6: emit blank-line paragraph breaks and obey maxBytes on UTF-8 boundaries.
	var sb strings.Builder
	wroteAny := false
	for _, col := range columns {
		if len(col.lines) == 0 {
			continue
		}
		colLeftMargin, colRightMargin := columnMargins(col.lines)
		colWidth := colRightMargin - colLeftMargin
		medianGap := computeMedianLineGap(col.lines, bodyFontSize)

		lineCentered := make([]bool, len(col.lines))
		for i, ln := range col.lines {
			lineCentered[i] = ln.spaces-pageMinSpaces > headingCenterSpaces || ln.geoCentered
		}

		for i, ln := range col.lines {
			sep := ""
			if wroteAny {
				if i == 0 {
					sep = "\n\n"
				} else {
					prev := col.lines[i-1]
					yBreak := (prev.centerY - ln.centerY) > medianGap*paraGapFactor
					maxFont := math.Max(prev.fontSize, ln.fontSize)
					fontBreak := maxFont > 0 && math.Abs(prev.fontSize-ln.fontSize)/maxFont > 0.20
					centeredBreak := lineCentered[i] != lineCentered[i-1]
					sameIndentContinuation := math.Abs(ln.left-prev.left) <= 2.0 &&
						colWidth > 0 && prev.right >= colRightMargin-0.12*colWidth
					xBreak := !lineCentered[i] && ln.left > colLeftMargin+indentThreshold && !sameIndentContinuation
					capsBreak := isShortAllCaps(prev.text) != isShortAllCaps(ln.text)
					ligatureBreak := isLigaturesArtifact(prev.text) != isLigaturesArtifact(ln.text)
					if yBreak || fontBreak || centeredBreak || xBreak || capsBreak || ligatureBreak {
						sep = "\n\n"
					} else {
						sep = "\n"
					}
				}
			}

			piece := sep + strings.Repeat(" ", ln.spaces) + ln.text
			if maxBytes > 0 && sb.Len()+len(piece) > maxBytes {
				if !wroteAny {
					sb.WriteString(truncateUTF8Bytes(piece, maxBytes))
				}
				return sb.String()
			}
			sb.WriteString(piece)
			wroteAny = true
		}
	}

	return sb.String()
}

func extractLayoutGlyphs(chars []pdfium.CharBox) []layoutGlyph {
	glyphs := make([]layoutGlyph, 0, len(chars))
	prevNonWSOrigIdx := -1
	pendingSpace := false

	for origIdx, ch := range chars {
		if ch.Text == "" {
			continue
		}
		var kept strings.Builder
		for _, r := range ch.Text {
			if r == '\r' || r == '\n' || r == '\f' || r == '\v' {
				pendingSpace = false
				continue
			}
			if r == '\t' || r == ' ' || r == '\u00A0' || r == '\u3000' || unicode.IsSpace(r) {
				pendingSpace = true
				continue
			}
			if r < 0x20 || r == 0x7F || r == 0xFEFF || r == 0xFFFE || r == 0x200B {
				continue
			}
			kept.WriteRune(r)
		}
		text := kept.String()
		if text == "" {
			continue
		}

		left := math.Min(ch.Left, ch.Right)
		right := math.Max(ch.Left, ch.Right)
		bottom := math.Min(ch.Bottom, ch.Top)
		top := math.Max(ch.Bottom, ch.Top)

		fontSize := ch.RenderedSize
		if fontSize <= 0 {
			fontSize = ch.FontSize
		}
		if fontSize <= 0 && top > bottom {
			fontSize = top - bottom
		}
		if fontSize <= 0 {
			fontSize = pdfiumDefaultFontSize
		}

		glyphs = append(glyphs, layoutGlyph{
			text:         text,
			left:         left,
			right:        right,
			top:          top,
			bottom:       bottom,
			midY:         (top + bottom) / 2,
			fontSize:     fontSize,
			origIdx:      origIdx,
			prevGlyphIdx: prevNonWSOrigIdx,
			hadSpace:     pendingSpace,
		})
		prevNonWSOrigIdx = origIdx
		pendingSpace = false
	}
	return glyphs
}

func computeBodyFontSize(glyphs []layoutGlyph) float64 {
	counts := make(map[int]int)
	bestBucket := 0
	bestCount := 0
	for _, g := range glyphs {
		if g.fontSize <= 0 {
			continue
		}
		bucket := int(math.Round(g.fontSize * 2))
		n := utf8.RuneCountInString(g.text)
		counts[bucket] += n
		if counts[bucket] > bestCount || (counts[bucket] == bestCount && bucket < bestBucket) {
			bestCount = counts[bucket]
			bestBucket = bucket
		}
	}
	if bestBucket <= 0 {
		return pdfiumDefaultFontSize
	}
	return float64(bestBucket) / 2.0
}

func computeGlyphXBounds(glyphs []layoutGlyph) (float64, float64) {
	minX := glyphs[0].left
	maxX := glyphs[0].right
	for _, g := range glyphs[1:] {
		if g.left < minX {
			minX = g.left
		}
		if g.right > maxX {
			maxX = g.right
		}
	}
	return minX, maxX
}

func groupGlyphsIntoLines(glyphs []layoutGlyph) []*rawLine {
	sorted := make([]layoutGlyph, len(glyphs))
	copy(sorted, glyphs)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].midY != sorted[j].midY {
			return sorted[i].midY > sorted[j].midY
		}
		if sorted[i].left != sorted[j].left {
			return sorted[i].left < sorted[j].left
		}
		return sorted[i].origIdx < sorted[j].origIdx
	})

	var lines []*rawLine
	for _, g := range sorted {
		bestIdx := -1
		bestDist := math.MaxFloat64
		for i, ln := range lines {
			dist := math.Abs(g.midY - ln.centerY)
			maxFS := math.Max(g.fontSize, ln.fontSize)
			minFS := math.Min(g.fontSize, ln.fontSize)
			tol := math.Max(2.0, maxFS*0.48)
			if dist > tol {
				continue
			}
			if minFS > 0 && maxFS/minFS > 1.5 {
				overlaps := g.top >= ln.bottom && g.bottom <= ln.top
				if !overlaps && dist > minFS*0.65 {
					continue
				}
			}
			if dist < bestDist {
				bestDist = dist
				bestIdx = i
			}
		}

		if bestIdx < 0 {
			w := math.Max(1.0, g.fontSize)
			lines = append(lines, &rawLine{
				glyphs:      []layoutGlyph{g},
				centerY:     g.midY,
				top:         g.top,
				bottom:      g.bottom,
				fontSize:    g.fontSize,
				heightSum:   w,
				weightedYS:  g.midY * w,
				weightedFS:  g.fontSize * w,
				glyphWeight: w,
			})
			continue
		}

		ln := lines[bestIdx]
		ln.glyphs = append(ln.glyphs, g)
		w := math.Max(1.0, g.fontSize)
		ln.heightSum += w
		ln.weightedYS += g.midY * w
		ln.weightedFS += g.fontSize * w
		ln.glyphWeight += w
		ln.centerY = ln.weightedYS / ln.heightSum
		ln.fontSize = ln.weightedFS / ln.glyphWeight
		if g.top > ln.top {
			ln.top = g.top
		}
		if g.bottom < ln.bottom {
			ln.bottom = g.bottom
		}
	}

	sort.Slice(lines, func(i, j int) bool {
		return lines[i].centerY > lines[j].centerY
	})

	for _, ln := range lines {
		ln.glyphs = dedupeLineGlyphs(ln.glyphs)
		ln.segs = splitLineSegments(ln.glyphs, ln.fontSize)
	}

	return lines
}

func dedupeLineGlyphs(glyphs []layoutGlyph) []layoutGlyph {
	sort.Slice(glyphs, func(i, j int) bool {
		if glyphs[i].left != glyphs[j].left {
			return glyphs[i].left < glyphs[j].left
		}
		return glyphs[i].origIdx < glyphs[j].origIdx
	})
	out := make([]layoutGlyph, 0, len(glyphs))
	for _, curr := range glyphs {
		if len(out) > 0 {
			prev := out[len(out)-1]
			refSize := math.Max(4.0, math.Min(prev.fontSize, curr.fontSize))
			prevW := math.Max(0, prev.right-prev.left)
			dupX := math.Min(0.10*refSize, 0.35*prevW)
			if prevW == 0 {
				dupX = 0.08 * refSize
			}
			if curr.text == prev.text &&
				math.Abs(curr.left-prev.left) < dupX &&
				math.Abs(curr.midY-prev.midY) < 0.15*refSize {
				continue
			}
		}
		out = append(out, curr)
	}
	return out
}

func splitLineSegments(glyphs []layoutGlyph, lineFontSize float64) []lineSeg {
	if len(glyphs) == 0 {
		return nil
	}
	segGap := math.Max(1.4*lineFontSize, 12.0)
	var segs []lineSeg
	start := 0
	for i := 1; i < len(glyphs); i++ {
		if glyphs[i].left-glyphs[i-1].right > segGap {
			segs = append(segs, makeLineSeg(glyphs[start:i]))
			start = i
		}
	}
	segs = append(segs, makeLineSeg(glyphs[start:]))
	return segs
}

func makeLineSeg(glyphs []layoutGlyph) lineSeg {
	minL, maxR := glyphs[0].left, glyphs[0].right
	minB, maxT := glyphs[0].bottom, glyphs[0].top
	sumY, sumFS, count := 0.0, 0.0, 0.0
	for _, g := range glyphs {
		if g.left < minL {
			minL = g.left
		}
		if g.right > maxR {
			maxR = g.right
		}
		if g.bottom < minB {
			minB = g.bottom
		}
		if g.top > maxT {
			maxT = g.top
		}
		sumY += g.midY
		sumFS += g.fontSize
		count++
	}
	cp := make([]layoutGlyph, len(glyphs))
	copy(cp, glyphs)
	return lineSeg{
		glyphs:   cp,
		left:     minL,
		right:    maxR,
		top:      maxT,
		bottom:   minB,
		centerY:  sumY / count,
		fontSize: sumFS / count,
	}
}

func makeRawLineFromSegs(segs []lineSeg) *rawLine {
	if len(segs) == 0 {
		return nil
	}
	var glyphs []layoutGlyph
	minB, maxT := segs[0].bottom, segs[0].top
	sumY, sumFS, count := 0.0, 0.0, 0.0
	for _, s := range segs {
		glyphs = append(glyphs, s.glyphs...)
		if s.bottom < minB {
			minB = s.bottom
		}
		if s.top > maxT {
			maxT = s.top
		}
		w := float64(len(s.glyphs))
		sumY += s.centerY * w
		sumFS += s.fontSize * w
		count += w
	}
	return &rawLine{
		glyphs:   glyphs,
		segs:     segs,
		centerY:  sumY / count,
		top:      maxT,
		bottom:   minB,
		fontSize: sumFS / count,
	}
}

func orderColumnRegions(lines []*rawLine, pageWidth, bodyFontSize float64, depth int) []layoutColumn {
	if len(lines) == 0 {
		return nil
	}
	if depth >= pdfiumMaxColumnDepth || len(lines) < 4 {
		return []layoutColumn{buildLayoutColumn(lines, false, 0)}
	}

	contentLeft, contentRight := math.MaxFloat64, -math.MaxFloat64
	type interval struct{ l, r float64 }
	var intervals []interval
	var candidates []float64

	minGutterWidth := math.Max(1.2*bodyFontSize, 10.0)
	for _, ln := range lines {
		for si, s := range ln.segs {
			if s.left < contentLeft {
				contentLeft = s.left
			}
			if s.right > contentRight {
				contentRight = s.right
			}
			intervals = append(intervals, interval{s.left, s.right})
			if si > 0 {
				prev := ln.segs[si-1]
				if s.left-prev.right >= minGutterWidth {
					candidates = append(candidates, (prev.right+s.left)/2)
				}
			}
		}
	}
	if len(intervals) == 0 || contentRight <= contentLeft {
		return nil
	}

	effWidth := pageWidth
	if effWidth <= 0 {
		effWidth = contentRight - contentLeft
	}
	minColWidth := math.Max(0.15*effWidth, 5.0*bodyFontSize)

	// Add uncovered gaps from the merged X-interval projection to catch staggered baselines.
	sort.Slice(intervals, func(i, j int) bool {
		if intervals[i].l != intervals[j].l {
			return intervals[i].l < intervals[j].l
		}
		return intervals[i].r < intervals[j].r
	})
	curR := intervals[0].r
	for _, iv := range intervals[1:] {
		if iv.l-curR >= minGutterWidth {
			candidates = append(candidates, (curR+iv.l)/2)
		}
		if iv.r > curR {
			curR = iv.r
		}
	}

	lo := contentLeft + minColWidth
	hi := contentRight - minColWidth
	bestSplit := 0.0
	bestScore := -1
	bestBoth := false
	found := false

	for _, splitX := range candidates {
		if splitX < lo || splitX > hi {
			continue
		}
		nonCrossing := 0
		leftCount := 0
		rightCount := 0
		for _, ln := range lines {
			crosses := false
			hasL := false
			hasR := false
			for _, s := range ln.segs {
				if s.left < splitX-1.0 && s.right > splitX+1.0 {
					crosses = true
					break
				}
				if s.right <= splitX+1.0 {
					hasL = true
				}
				if s.left >= splitX-1.0 {
					hasR = true
				}
			}
			if !crosses && (hasL || hasR) {
				nonCrossing++
				if hasL {
					leftCount++
				}
				if hasR {
					rightCount++
				}
			}
		}
		both := leftCount >= 2 && rightCount >= 2
		if !found ||
			(both && !bestBoth) ||
			(both == bestBoth && nonCrossing > bestScore) {
			bestSplit = splitX
			bestScore = nonCrossing
			bestBoth = both
			found = true
		}
	}

	if !found || !bestBoth {
		return []layoutColumn{buildLayoutColumn(lines, false, 0)}
	}

	var result []layoutColumn
	var band []*rawLine
	anySplit := false

	flushBand := func() {
		if len(band) == 0 {
			return
		}
		var leftLines, rightLines []*rawLine
		leftMinL, leftMaxR := math.MaxFloat64, -math.MaxFloat64
		rightMinL, rightMaxR := math.MaxFloat64, -math.MaxFloat64
		for _, ln := range band {
			var lSegs, rSegs []lineSeg
			for _, s := range ln.segs {
				if s.right <= bestSplit+1.0 {
					lSegs = append(lSegs, s)
					if s.left < leftMinL {
						leftMinL = s.left
					}
					if s.right > leftMaxR {
						leftMaxR = s.right
					}
				} else if s.left >= bestSplit-1.0 {
					rSegs = append(rSegs, s)
					if s.left < rightMinL {
						rightMinL = s.left
					}
					if s.right > rightMaxR {
						rightMaxR = s.right
					}
				}
			}
			if len(lSegs) > 0 {
				leftLines = append(leftLines, makeRawLineFromSegs(lSegs))
			}
			if len(rSegs) > 0 {
				rightLines = append(rightLines, makeRawLineFromSegs(rSegs))
			}
		}

		leftSpan := leftMaxR - leftMinL
		rightSpan := rightMaxR - rightMinL
		actualGutter := rightMinL - leftMaxR
		if len(leftLines) >= 2 && len(rightLines) >= 2 &&
			leftSpan >= minColWidth && rightSpan >= minColWidth &&
			actualGutter >= minGutterWidth {
			anySplit = true
			lCols := orderColumnRegions(leftLines, effWidth, bodyFontSize, depth+1)
			for i := range lCols {
				lCols[i].isMultiCol = true
				lCols[i].colIndex = i
			}
			rCols := orderColumnRegions(rightLines, effWidth, bodyFontSize, depth+1)
			for i := range rCols {
				rCols[i].isMultiCol = true
				rCols[i].colIndex = len(lCols) + i
			}
			result = append(result, lCols...)
			result = append(result, rCols...)
		} else {
			result = append(result, buildLayoutColumn(band, false, 0))
		}
		band = nil
	}

	for _, ln := range lines {
		barrier := false
		for _, s := range ln.segs {
			if s.left < bestSplit-1.0 && s.right > bestSplit+1.0 {
				barrier = true
				break
			}
		}
		if barrier {
			flushBand()
			result = append(result, buildLayoutColumn([]*rawLine{ln}, false, 0))
		} else {
			band = append(band, ln)
		}
	}
	flushBand()

	if !anySplit {
		return []layoutColumn{buildLayoutColumn(lines, false, 0)}
	}
	return result
}

func buildLayoutColumn(lines []*rawLine, isMultiCol bool, colIndex int) layoutColumn {
	out := make([]layoutLine, 0, len(lines))
	colLeft := math.MaxFloat64
	for _, ln := range lines {
		if len(ln.glyphs) == 0 {
			continue
		}
		glyphs := make([]layoutGlyph, len(ln.glyphs))
		copy(glyphs, ln.glyphs)
		sort.Slice(glyphs, func(i, j int) bool {
			if glyphs[i].left != glyphs[j].left {
				return glyphs[i].left < glyphs[j].left
			}
			return glyphs[i].origIdx < glyphs[j].origIdx
		})

		text := strings.TrimSpace(buildLineText(glyphs))
		if text == "" {
			continue
		}
		left, right := computeGlyphXBounds(glyphs)
		if left < colLeft {
			colLeft = left
		}
		out = append(out, layoutLine{
			text:     text,
			left:     left,
			right:    right,
			centerY:  ln.centerY,
			fontSize: ln.fontSize,
		})
	}
	if colLeft == math.MaxFloat64 {
		colLeft = 0
	}
	return layoutColumn{
		lines:      out,
		isMultiCol: isMultiCol,
		colIndex:   colIndex,
		colLeft:    colLeft,
	}
}

func buildLineText(glyphs []layoutGlyph) string {
	hasExplicitSpaces := false
	for _, g := range glyphs {
		if g.hadSpace {
			hasExplicitSpaces = true
			break
		}
	}
	var sb strings.Builder
	for i, curr := range glyphs {
		if i > 0 {
			prev := glyphs[i-1]
			gap := curr.left - prev.right
			refSize := math.Max(4.0, math.Min(prev.fontSize, curr.fontSize))
			explicitSpace := curr.hadSpace && curr.prevGlyphIdx == prev.origIdx
			prevR := lastRune(prev.text)
			currR := firstRune(curr.text)
			prevCJK := isCJKNoSpace(prevR)
			currCJK := isCJKNoSpace(currR)
			prevHangul := unicode.Is(unicode.Hangul, prevR)
			currHangul := unicode.Is(unicode.Hangul, currR)

			needSpace := false
			switch {
			case prevCJK && currCJK:
				needSpace = gap >= 0.85*refSize
			case prevCJK || currCJK:
				needSpace = (explicitSpace && gap >= 0.08*refSize) || gap >= 0.26*refSize
			case prevHangul || currHangul:
				// Hangul uses explicit word spaces; ink-box side bearings between adjacent
				// syllables inside one word can exceed 0.26*refSize, so only break on an
				// explicit space or a wide visual gap.
				needSpace = (explicitSpace && gap >= 0.05*refSize) || gap >= 0.50*refSize
			default:
				implicitGap := 0.26 * refSize
				if hasExplicitSpaces {
					// When the glyph stream carries explicit space characters, moderate
					// gaps without a space come from glyph side bearings (e.g. "1"+"4",
					// punctuation) rather than omitted word breaks.
					implicitGap = 0.42 * refSize
				}
				needSpace = (explicitSpace && gap > -0.10*refSize) || gap >= implicitGap
			}
			if needSpace {
				sb.WriteByte(' ')
			}
		}
		sb.WriteString(curr.text)
	}
	return sb.String()
}

// isCJKNoSpace reports whether r belongs to a script written without inter-word
// spaces (Han, Hiragana, Katakana, CJK punctuation, fullwidth/halfwidth forms).
// Korean Hangul is intentionally excluded because Korean uses spaces between words.
func isCJKNoSpace(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		(r >= 0x3001 && r <= 0x303F) ||
		(r >= 0xFF01 && r <= 0xFF60) ||
		(r >= 0xFF61 && r <= 0xFF9F) ||
		(r >= 0xFFE0 && r <= 0xFFE6)
}

func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

func lastRune(s string) rune {
	r, _ := utf8.DecodeLastRuneInString(s)
	return r
}

func computeCharPitch(glyphs []layoutGlyph, bodyFontSize, pageWidth float64) float64 {
	var widths []float64
	loFS := bodyFontSize * 0.85
	hiFS := bodyFontSize * 1.15
	for _, g := range glyphs {
		if g.fontSize < loFS || g.fontSize > hiFS {
			continue
		}
		if utf8.RuneCountInString(g.text) != 1 {
			continue
		}
		r := firstRune(g.text)
		if isCJKNoSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		w := g.right - g.left
		if w > 0 {
			widths = append(widths, w)
		}
	}

	pitch := 0.52 * bodyFontSize
	if len(widths) > 0 {
		sort.Float64s(widths)
		pitch = widths[(len(widths)-1)/2]
		minP := 0.45 * bodyFontSize
		maxP := 0.62 * bodyFontSize
		if pitch < minP {
			pitch = minP
		} else if pitch > maxP {
			pitch = maxP
		}
	}
	floor := math.Max(2.0, pageWidth/160.0)
	if pitch < floor {
		pitch = floor
	}
	return pitch
}

func columnMargins(lines []layoutLine) (float64, float64) {
	if len(lines) == 0 {
		return 0, 0
	}
	lefts := make([]float64, len(lines))
	rights := make([]float64, len(lines))
	for i, ln := range lines {
		lefts[i] = ln.left
		rights[i] = ln.right
	}
	sort.Float64s(lefts)
	sort.Float64s(rights)
	leftIdx := len(lefts) / 4
	rightIdx := (len(rights) * 3) / 4
	if rightIdx >= len(rights) {
		rightIdx = len(rights) - 1
	}
	return lefts[leftIdx], rights[rightIdx]
}

func computeMedianLineGap(lines []layoutLine, bodyFontSize float64) float64 {
	var sameFontGaps []float64
	var allGaps []float64
	for i := 1; i < len(lines); i++ {
		g := lines[i-1].centerY - lines[i].centerY
		if g <= 0 {
			continue
		}
		allGaps = append(allGaps, g)
		maxFS := math.Max(lines[i-1].fontSize, lines[i].fontSize)
		if maxFS > 0 && math.Abs(lines[i-1].fontSize-lines[i].fontSize)/maxFS <= 0.15 {
			sameFontGaps = append(sameFontGaps, g)
		}
	}
	if len(sameFontGaps) > 0 {
		sort.Float64s(sameFontGaps)
		return pickLineSpacing(sameFontGaps, bodyFontSize)
	}
	if len(allGaps) > 0 {
		sort.Float64s(allGaps)
		return pickLineSpacing(allGaps, bodyFontSize)
	}
	return math.Max(medianGapFallback, bodyFontSize*1.2)
}

func pickLineSpacing(sortedGaps []float64, bodyFontSize float64) float64 {
	median := sortedGaps[(len(sortedGaps)-1)/2]
	if len(sortedGaps) >= 3 && bodyFontSize > 0 {
		p25 := sortedGaps[len(sortedGaps)/4]
		if p25 >= bodyFontSize*0.95 && p25 <= bodyFontSize*1.8 && median > p25*paraGapFactor {
			return p25
		}
	}
	return median
}

func isShortAllCaps(text string) bool {
	words := scriptWords(text)
	if words == 0 || words > headingShortWords {
		return false
	}
	return strings.ToUpper(text) == text && text != strings.ToLower(text)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
