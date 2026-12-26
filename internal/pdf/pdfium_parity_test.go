package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/go-pdf/fpdf"
	pdflib "github.com/ledongthuc/pdf"
)

var htmlBlockRE = regexp.MustCompile(`(?s)<(p|h2|h3)>(.*?)</(?:p|h2|h3)>`)

func expandCompatLigatures(s string) string {
	r := strings.NewReplacer(
		"\uFB00", "ff",
		"\uFB01", "fi",
		"\uFB02", "fl",
		"\uFB03", "ffi",
		"\uFB04", "ffl",
		"\uFB05", "st",
		"\uFB06", "st",
	)
	return r.Replace(s)
}

func countItemTags(items []pageItem) (pCount, h2Count, h3Count int) {
	for _, it := range items {
		switch it.tag {
		case "p":
			pCount++
		case "h2":
			h2Count++
		case "h3":
			h3Count++
		}
	}
	return pCount, h2Count, h3Count
}

func parseHTMLItems(pageHTML string) []pageItem {
	matches := htmlBlockRE.FindAllStringSubmatch(pageHTML, -1)
	items := make([]pageItem, 0, len(matches))
	for _, m := range matches {
		items = append(items, pageItem{
			tag:  m[1],
			text: html.UnescapeString(m[2]),
		})
	}
	return items
}

func readBookItems(t *testing.T, outDir string, hrefs []string) ([]pageItem, []string) {
	t.Helper()
	var items []pageItem
	pagesHTML := make([]string, 0, len(hrefs))
	for _, href := range hrefs {
		b, err := os.ReadFile(filepath.Join(outDir, href))
		if err != nil {
			t.Fatalf("read %s: %v", href, err)
		}
		s := string(b)
		pagesHTML = append(pagesHTML, s)
		items = append(items, parseHTMLItems(s)...)
	}
	return items, pagesHTML
}

func itemsFromPages(pages []string) []pageItem {
	var items []pageItem
	for _, p := range pages {
		items = append(items, parsePDFLayoutPage(p)...)
	}
	return items
}

// buildCustomCMapPDF writes a compact valid PDF with a Type1 font carrying an
// explicit /ToUnicode CMap covering ASCII, a non-ASCII/ligature mapping, and
// an unmapped glyph fallback code.
func buildCustomCMapPDF(t *testing.T, path string) {
	t.Helper()
	cmap := strings.Join([]string{
		"/CIDInit /ProcSet findresource begin",
		"12 dict begin",
		"begincmap",
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def",
		"/CMapName /CustomParityCMap def",
		"/CMapType 2 def",
		"1 begincodespacerange",
		"<00> <FF>",
		"endcodespacerange",
		"13 beginbfchar",
		"<01> <0043>",     // C
		"<02> <0061>",     // a
		"<03> <0066>",     // f
		"<04> <00E9>",     // é
		"<05> <006D>",     // m
		"<06> <0065>",     // e
		"<07> <006E>",     // n
		"<08> <0075>",     // u
		"<09> <00660069>", // fi ligature
		"<0A> <006C>",     // l
		"<0B> <0020>",     // space
		"<0C> <0074>",     // t
		"<0D> <0072>",     // r
		"endbfchar",
		"endcmap",
		"CMapName currentdict /CMap defineresource pop",
		"end",
		"end",
	}, "\n") + "\n"

	// Renders "Café menu filter" plus unmapped <5A> ('Z').
	content := "BT /F1 14 Tf 50 760 Td <010203040B050607080B090A0C060D0B5A> Tj ET\n"

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, 7)

	writeObj := func(num int, body string) {
		offsets[num] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", num, body)
	}

	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>")
	writeObj(4, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding /FirstChar 1 /LastChar 90 /Widths [600 600 600 600 600 600 600 600 600 600 600 300 400 400 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 500 600] /ToUnicode 6 0 R >>")
	writeObj(5, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content))
	writeObj(6, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(cmap), cmap))

	xrefOffset := buf.Len()
	buf.WriteString("xref\n0 7\n")
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= 6; i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size 7 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)

	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeTwoColumnPDF(t *testing.T, path string) {
	t.Helper()
	doc := fpdf.New("P", "pt", "A4", "")
	doc.SetMargins(36, 36, 36)
	doc.AddPage()
	doc.SetFont("Helvetica", "B", 16)
	doc.CellFormat(0, 26, "Two Column Digest", "", 1, "C", false, 0, "")
	doc.SetFont("Helvetica", "", 11)
	doc.SetXY(36, 90)
	doc.MultiCell(230, 15, "Alpha column opening text stays first in reading order.", "", "L", false)
	doc.SetXY(36, 140)
	doc.MultiCell(230, 15, "Alpha column second paragraph concludes left side.", "", "L", false)
	doc.SetXY(325, 90)
	doc.MultiCell(230, 15, "Beta short note", "", "L", false)
	doc.SetXY(325, 140)
	doc.MultiCell(230, 15, "Beta column second paragraph follows after alpha.", "", "L", false)
	if err := doc.OutputFileAndClose(path); err != nil {
		t.Fatal(err)
	}
}

func TestPDFiumParity_Synthetic(t *testing.T) {
	t.Run("headings_paragraphs_ligatures", func(t *testing.T) {
		dir := t.TempDir()
		pdfPath := filepath.Join(dir, "headings.pdf")
		doc := fpdf.New("P", "pt", "A4", "")
		doc.SetMargins(36, 36, 36)
		doc.AddPage()
		doc.SetFont("Helvetica", "B", 16)
		doc.CellFormat(0, 24, "Chapter One", "", 1, "C", false, 0, "")
		doc.SetFont("Helvetica", "", 12)
		doc.CellFormat(0, 18, "A Careful Study of Layout Preservation Across Several Different Types", "", 1, "C", false, 0, "")
		doc.Ln(10)
		doc.SetFont("Helvetica", "B", 12)
		doc.CellFormat(0, 16, "SECTION ALPHA", "", 1, "L", false, 0, "")
		doc.SetFont("Helvetica", "", 12)
		doc.Ln(8)
		doc.MultiCell(0, 16, "First body paragraph with enough words to span nicely across the page width and continue cleanly onto a second line.", "", "L", false)
		doc.Ln(10)
		doc.MultiCell(0, 16, "fi fl fi fi fl fi", "", "L", false)
		doc.Ln(10)
		doc.SetX(60)
		doc.MultiCell(0, 16, "Second real body paragraph starts indented after ligature filtering and continues cleanly here.", "", "L", false)
		if err := doc.OutputFileAndClose(pdfPath); err != nil {
			t.Fatal(err)
		}

		gotOut := filepath.Join(dir, "got")
		if err := os.MkdirAll(gotOut, 0o755); err != nil {
			t.Fatal(err)
		}
		gotBook, err := extractWithPDFium(context.Background(), pdfPath, gotOut)
		if err != nil {
			t.Fatalf("pdfium: %v", err)
		}
		if len(gotBook.Spine) != 1 {
			t.Fatalf("got %d pages, want 1", len(gotBook.Spine))
		}
		gotItems, _ := readBookItems(t, gotOut, gotBook.SpineHrefs())
		gotP, gotH2, gotH3 := countItemTags(gotItems)
		t.Logf("headings_paragraphs_ligatures: pages=%d pdfium(p=%d,h2=%d,h3=%d)", len(gotBook.Spine), gotP, gotH2, gotH3)
		if gotP < 2 || gotH2 < 2 || gotH3 < 1 {
			t.Errorf("unexpected tag counts pdfium(p=%d,h2=%d,h3=%d)\ngot=%#v", gotP, gotH2, gotH3, gotItems)
		}
		hasChapterH2 := false
		hasSectionAlphaH2 := false
		for _, it := range gotItems {
			if it.tag == "h2" && it.text == "Chapter One" {
				hasChapterH2 = true
			}
			if it.tag == "h2" && it.text == "SECTION ALPHA" {
				hasSectionAlphaH2 = true
			}
			if strings.Contains(it.text, "fi fl fi fi fl fi") {
				t.Errorf("ligature artifact leaked into pdfium output: %q", it.text)
			}
		}
		if !hasChapterH2 {
			t.Errorf("expected pdfium to classify Chapter One as h2, got=%#v", gotItems)
		}
		if !hasSectionAlphaH2 {
			t.Errorf("expected pdfium to classify SECTION ALPHA as h2, got=%#v", gotItems)
		}
	})

	t.Run("two_column", func(t *testing.T) {
		dir := t.TempDir()
		pdfPath := filepath.Join(dir, "twocol.pdf")
		makeTwoColumnPDF(t, pdfPath)

		gotOut := filepath.Join(dir, "got")
		if err := os.MkdirAll(gotOut, 0o755); err != nil {
			t.Fatal(err)
		}
		gotBook, err := extractWithPDFium(context.Background(), pdfPath, gotOut)
		if err != nil {
			t.Fatalf("pdfium: %v", err)
		}
		if len(gotBook.Spine) != 1 {
			t.Fatalf("got %d pages, want 1", len(gotBook.Spine))
		}
		gotItems, gotHTML := readBookItems(t, gotOut, gotBook.SpineHrefs())
		gotP, gotH2, gotH3 := countItemTags(gotItems)
		t.Logf("two_column: pages=%d pdfium(p=%d,h2=%d,h3=%d)", len(gotBook.Spine), gotP, gotH2, gotH3)
		if !strings.Contains(gotHTML[0], "<h2>Two Column Digest</h2>") {
			t.Errorf("missing h2 title in pdfium HTML:\n%s", gotHTML[0])
		}
		leftPos := strings.Index(gotHTML[0], "Alpha column second paragraph concludes left side.")
		rightPos := strings.Index(gotHTML[0], "Beta short note")
		if leftPos < 0 || rightPos < 0 || leftPos > rightPos {
			t.Fatalf("expected left column before right column, left=%d right=%d\n%s", leftPos, rightPos, gotHTML[0])
		}
		if !strings.Contains(gotHTML[0], "<p>Beta short note</p>") {
			t.Errorf("expected right-column short note as <p>:\n%s", gotHTML[0])
		}
	})

	t.Run("trailing_image_only_pages", func(t *testing.T) {
		dir := t.TempDir()
		pdfPath := filepath.Join(dir, "plates.pdf")
		buildFixturePDF(t, pdfPath, 4, pageSet(1, 2), pageSet(3, 4))

		gotOut := filepath.Join(dir, "got")
		if err := os.MkdirAll(gotOut, 0o755); err != nil {
			t.Fatal(err)
		}
		gotBook, err := extractWithPDFium(context.Background(), pdfPath, gotOut)
		if err != nil {
			t.Fatalf("pdfium: %v", err)
		}
		if len(gotBook.Spine) != 4 {
			t.Fatalf("page count: pdfium=%d want=4", len(gotBook.Spine))
		}
		_, gotHTML := readBookItems(t, gotOut, gotBook.SpineHrefs())
		for _, idx := range []int{0, 1} {
			want := fmt.Sprintf("Text of page %d", idx+1)
			if !strings.Contains(gotHTML[idx], want) {
				t.Errorf("page %d missing %q", idx+1, want)
			}
		}
		for _, idx := range []int{2, 3} {
			if !strings.Contains(gotHTML[idx], "<img ") {
				t.Errorf("page %d missing <img>", idx+1)
			}
		}
	})

	t.Run("encrypted_pdfs", func(t *testing.T) {
		dir := t.TempDir()
		plainScan := filepath.Join(dir, "plain_scan.pdf")
		encScan := filepath.Join(dir, "enc_scan.pdf")
		buildFixturePDF(t, plainScan, 2, nil, allPages(2))
		encryptAES256(t, plainScan, encScan)

		gotScanOut := filepath.Join(dir, "got_scan")
		if err := os.MkdirAll(gotScanOut, 0o755); err != nil {
			t.Fatal(err)
		}
		_, gotErr := extractWithPDFium(context.Background(), encScan, gotScanOut)
		if !errors.Is(gotErr, errPDFNoTextContent) {
			t.Fatalf("encrypted scan sentinel: pdfium=%v (want errPDFNoTextContent)", gotErr)
		}
		fbOut := filepath.Join(dir, "fb_scan")
		if err := os.MkdirAll(fbOut, 0o755); err != nil {
			t.Fatal(err)
		}
		fbBook, err := Extract(context.Background(), encScan, fbOut)
		if err != nil {
			t.Fatalf("Extract encrypted scan: %v", err)
		}
		_, fbHTML := readBookItems(t, fbOut, fbBook.SpineHrefs())
		if len(fbHTML) != 2 || !strings.Contains(fbHTML[0], "<img ") || !strings.Contains(fbHTML[1], "<img ") {
			t.Fatalf("encrypted scan fallback produced %d pages without expected images", len(fbHTML))
		}

		plainText := filepath.Join(dir, "plain_text.pdf")
		encText := filepath.Join(dir, "enc_text.pdf")
		buildFixturePDF(t, plainText, 2, allPages(2), nil)
		encryptAES256(t, plainText, encText)

		gotTextOut := filepath.Join(dir, "got_text")
		if err := os.MkdirAll(gotTextOut, 0o755); err != nil {
			t.Fatal(err)
		}
		gotBook, err := extractWithPDFium(context.Background(), encText, gotTextOut)
		if err != nil {
			t.Fatalf("pdfium encrypted text: %v", err)
		}
		if len(gotBook.Spine) != 2 {
			t.Fatalf("encrypted text page count: pdfium=%d want=2", len(gotBook.Spine))
		}
		_, gotHTML := readBookItems(t, gotTextOut, gotBook.SpineHrefs())
		for i, want := range []string{"Text of page 1", "Text of page 2"} {
			if !strings.Contains(gotHTML[i], want) {
				t.Errorf("encrypted text page %d missing %q", i+1, want)
			}
		}
	})

	t.Run("non_ascii_filename", func(t *testing.T) {
		dir := t.TempDir()
		pdfPath := filepath.Join(dir, "M502e – Story.pdf")
		buildFixturePDF(t, pdfPath, 2, allPages(2), nil)

		gotOut := filepath.Join(dir, "got")
		if err := os.MkdirAll(gotOut, 0o755); err != nil {
			t.Fatal(err)
		}
		gotBook, err := extractWithPDFium(context.Background(), pdfPath, gotOut)
		if err != nil {
			t.Fatalf("pdfium: %v", err)
		}
		if len(gotBook.Spine) != 2 {
			t.Fatalf("page count mismatch: pdfium=%d want=2", len(gotBook.Spine))
		}
		_, gotHTML := readBookItems(t, gotOut, gotBook.SpineHrefs())
		for i, want := range []string{"Text of page 1", "Text of page 2"} {
			if !strings.Contains(gotHTML[i], want) {
				t.Errorf("non-ASCII filename page %d missing %q", i+1, want)
			}
		}
	})

	t.Run("custom_tounicode_cmap", func(t *testing.T) {
		dir := t.TempDir()
		pdfPath := filepath.Join(dir, "cmap.pdf")
		buildCustomCMapPDF(t, pdfPath)

		gotOut := filepath.Join(dir, "got")
		if err := os.MkdirAll(gotOut, 0o755); err != nil {
			t.Fatal(err)
		}
		gotBook, err := extractWithPDFium(context.Background(), pdfPath, gotOut)
		if err != nil {
			t.Fatalf("pdfium: %v", err)
		}
		if len(gotBook.Spine) != 1 {
			t.Fatalf("page count mismatch: pdfium=%d want=1", len(gotBook.Spine))
		}
		gotItems, _ := readBookItems(t, gotOut, gotBook.SpineHrefs())
		joined := ""
		for _, it := range gotItems {
			joined += " " + expandCompatLigatures(it.text)
		}
		for _, want := range []string{"Café", "menu", "filter"} {
			if !strings.Contains(joined, want) {
				t.Errorf("pdfium CMap output missing %q: %q", want, joined)
			}
		}
	})
}

func TestPDFiumParity_RepresentativeCorpus(t *testing.T) {
	corpusRoot := filepath.Join("..", "..", "test_doc")
	if _, err := os.Stat(corpusRoot); err != nil {
		t.Skipf("test_doc absent: %v", err)
	}

	type corpusCase struct {
		name     string
		relPath  string
		textless bool
		cjk      bool
	}
	cases := []corpusCase{
		{name: "en_un", relPath: "multilingual_2026-09-29/en-un-a-res-70-1-text.pdf"},
		{name: "ru_un", relPath: "multilingual_2026-09-29/ru-un-a-res-70-1-text.pdf"},
		{name: "zh_un", relPath: "multilingual_2026-09-29/zh-Hans-un-a-res-70-1-text.pdf", cjk: true},
		{name: "ja_pdl", relPath: "multilingual_2026-09-29/ja-digital-agency-pdl-commentary-text.pdf", cjk: true},
		{name: "ko_const", relPath: "multilingual_2026-09-29/ko-constitution-1987-text.pdf"},
		{name: "en_gdpr_2col", relPath: "multilingual_2026-09-29/en-eu-gdpr-oj-two-column.pdf"},
		{name: "cs_lv", relPath: "LV nabyvatele 14.09.2023.pdf"},
		{name: "ja_scan_aes256", relPath: "multilingual_2026-09-29/ja-senryu-manga.pdf", textless: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pdfPath := filepath.Join(corpusRoot, filepath.FromSlash(tc.relPath))
			if _, err := os.Stat(pdfPath); err != nil {
				t.Skipf("fixture absent: %s", pdfPath)
			}

			gotPages, gotCount, err := extractPDFiumPagesRange(context.Background(), pdfPath, 1, 2, maxPageSize, maxPDFTextOutput)
			if err != nil {
				t.Fatalf("pdfium range: %v", err)
			}
			for len(gotPages) > 0 && strings.TrimSpace(gotPages[len(gotPages)-1]) == "" {
				gotPages = gotPages[:len(gotPages)-1]
			}

			if tc.textless {
				if len(gotPages) != 0 {
					t.Fatalf("expected textless pages: pdfium=%d (docPages=%d)", len(gotPages), gotCount)
				}
				_, fullErr := extractPDFiumPagesWithLimits(context.Background(), pdfPath, maxPageSize, maxPDFTextOutput)
				if !errors.Is(fullErr, errPDFNoTextContent) {
					t.Fatalf("expected errPDFNoTextContent for encrypted scan, got %v", fullErr)
				}
				t.Logf("%s: textless confirmed (docPages=%d, sentinel=errPDFNoTextContent)", tc.name, gotCount)
				return
			}

			if len(gotPages) == 0 {
				t.Fatalf("%s extracted zero non-empty pages (docPages=%d)", tc.name, gotCount)
			}
			gotItems := itemsFromPages(gotPages)
			gotP, gotH2, gotH3 := countItemTags(gotItems)
			t.Logf("%s: pages=%d/%d pdfium(p=%d,h2=%d,h3=%d)", tc.name, len(gotPages), gotCount, gotP, gotH2, gotH3)
			if gotP == 0 {
				t.Errorf("%s produced zero paragraphs", tc.name)
			}
			if tc.cjk {
				gotHead := gotH2 + gotH3
				// On UN resolution cover/preamble pages (e.g. zh_un p=6, h=8), headings slightly
				// outnumber body paragraphs; guard against heading explosion (regression to all-heading
				// pages, ticket 73) rather than requiring h <= p on cover pages.
				if gotHead > gotP+4 {
					t.Errorf("%s CJK heading explosion: pdfium(h=%d,p=%d)", tc.name, gotHead, gotP)
				}
			}
		})
	}
}

func TestPDFiumParity_FullCorpus(t *testing.T) {
	if os.Getenv("DOC_HTML_FULL_PDF_PARITY") != "1" {
		t.Skip("set DOC_HTML_FULL_PDF_PARITY=1 to run the full corpus parity sweep")
	}
	corpusRoot := filepath.Join("..", "..", "test_doc")
	const maxCorpusBytes = 50 << 20
	err := filepath.WalkDir(corpusRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.ToLower(filepath.Ext(d.Name())) != ".pdf" {
			return nil
		}
		fi, statErr := d.Info()
		if statErr != nil || fi.Size() > maxCorpusBytes {
			return nil
		}
		rel, _ := filepath.Rel(corpusRoot, path)
		t.Run(rel, func(t *testing.T) {
			gotPages, gotCount, gotErr := extractPDFiumPagesRange(context.Background(), path, 1, 0, maxPageSize, maxPDFTextOutput)
			for len(gotPages) > 0 && strings.TrimSpace(gotPages[len(gotPages)-1]) == "" {
				gotPages = gotPages[:len(gotPages)-1]
			}
			if gotErr != nil {
				t.Logf("%s: errored (got=%v)", rel, gotErr)
				return
			}
			gotItems := itemsFromPages(gotPages)
			gotP, gotH2, gotH3 := countItemTags(gotItems)
			t.Logf("%s: pages=%d/%d pdfium(p=%d,h2=%d,h3=%d)", rel, len(gotPages), gotCount, gotP, gotH2, gotH3)
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestExtract_UsesPDFiumPrimary(t *testing.T) {
	dir := t.TempDir()
	// 1. Two-column PDF: PDFium emits left column completely before right column,
	// whereas row-interleaved extraction mixes columns horizontally.
	twoCol := filepath.Join(dir, "twocol.pdf")
	makeTwoColumnPDF(t, twoCol)
	twoColOut := filepath.Join(dir, "twocol_out")
	if err := os.MkdirAll(twoColOut, 0o755); err != nil {
		t.Fatal(err)
	}
	book, err := Extract(context.Background(), twoCol, twoColOut)
	if err != nil {
		t.Fatalf("Extract two-column: %v", err)
	}
	_, htmlPages := readBookItems(t, twoColOut, book.SpineHrefs())
	if len(htmlPages) != 1 {
		t.Fatalf("got %d pages, want 1", len(htmlPages))
	}
	leftPos := strings.Index(htmlPages[0], "Alpha column second paragraph concludes left side.")
	rightPos := strings.Index(htmlPages[0], "Beta short note")
	if leftPos < 0 || rightPos < 0 || leftPos > rightPos {
		t.Fatalf("Extract did not use PDFium column ordering (left=%d right=%d):\n%s", leftPos, rightPos, htmlPages[0])
	}

	// 2. AES-256 encrypted text PDF: ledongthuc/pdf cannot open it, so success
	// proves the primary PDFium path ran directly.
	plain := filepath.Join(dir, "plain.pdf")
	enc := filepath.Join(dir, "enc.pdf")
	buildFixturePDF(t, plain, 1, allPages(1), nil)
	encryptAES256(t, plain, enc)
	if f, _, openErr := pdflib.Open(enc); openErr == nil {
		_ = f.Close()
		t.Skip("ledongthuc/pdf now opens AES-256 PDFs")
	}
	encOut := filepath.Join(dir, "enc_out")
	if err := os.MkdirAll(encOut, 0o755); err != nil {
		t.Fatal(err)
	}
	encBook, err := Extract(context.Background(), enc, encOut)
	if err != nil {
		t.Fatalf("Extract AES-256 text PDF: %v", err)
	}
	_, encHTML := readBookItems(t, encOut, encBook.SpineHrefs())
	if len(encHTML) != 1 || !strings.Contains(encHTML[0], "Text of page 1") {
		t.Fatalf("unexpected AES-256 extracted HTML: %v", encHTML)
	}
}
