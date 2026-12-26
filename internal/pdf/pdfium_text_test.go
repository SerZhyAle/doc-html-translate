package pdf

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"doc-html-translate/internal/pdfium"

	"github.com/go-pdf/fpdf"
)

func addSyntheticLine(chars []pdfium.CharBox, text string, x, y, fontSize, advance float64) []pdfium.CharBox {
	curX := x
	for _, r := range text {
		w := advance
		if isCJKNoSpace(r) {
			w = fontSize
		} else if r == ' ' {
			w = fontSize * 0.28
		}
		chars = append(chars, pdfium.CharBox{
			Text:         string(r),
			Left:         curX,
			Right:        curX + w*0.92,
			Bottom:       y,
			Top:          y + fontSize*0.85,
			FontSize:     fontSize,
			RenderedSize: fontSize,
		})
		curX += w
	}
	return chars
}

func addSyntheticCJKWithSpuriousSpaces(chars []pdfium.CharBox, text string, x, y, fontSize float64) []pdfium.CharBox {
	curX := x
	for i, r := range text {
		if i > 0 {
			chars = append(chars, pdfium.CharBox{
				Text:         " ",
				Left:         curX,
				Right:        curX + 0.5,
				Bottom:       y,
				Top:          y + fontSize*0.85,
				FontSize:     fontSize,
				RenderedSize: fontSize,
			})
		}
		w := fontSize
		if !isCJKNoSpace(r) {
			w = fontSize * 0.52
		}
		chars = append(chars, pdfium.CharBox{
			Text:         string(r),
			Left:         curX,
			Right:        curX + w*0.92,
			Bottom:       y,
			Top:          y + fontSize*0.85,
			FontSize:     fontSize,
			RenderedSize: fontSize,
		})
		curX += w
	}
	return chars
}

func TestReconstructLayoutPage_CenteredHeadingsAndParagraphs(t *testing.T) {
	var chars []pdfium.CharBox
	// Centered short heading (h2) on A4 width 595 pt.
	chars = addSyntheticLine(chars, "Chapter One", 250, 760, 16, 8.5)
	// Centered medium heading (10 words -> h3) centered over body column (36..559).
	chars = addSyntheticLine(chars, "A Study of Layout Preservation Across Several Different Page Types", 106, 728, 12, 6.2)
	// Flush-left short ALL-CAPS heading (h2).
	chars = addSyntheticLine(chars, "SECTION ALPHA", 36, 690, 12, 6.2)
	// Paragraph 1 (two wrapped lines reaching near the right margin).
	chars = addSyntheticLine(chars, "First paragraph opening line extends all the way out close to the right margin on this page.", 36, 650, 12, 6.2)
	chars = addSyntheticLine(chars, "Second wrapped line continues the exact same body paragraph cleanly toward the right margin.", 36, 634, 12, 6.2)
	// Paragraph 2 (separated by Y-gap).
	chars = addSyntheticLine(chars, "Another paragraph begins after a larger vertical gap and fills the full text measure cleanly.", 36, 602, 12, 6.2)
	// Paragraph 3 (separated by first-line indent, normal line gap).
	chars = addSyntheticLine(chars, "Indented paragraph starts a fresh block without extra vertical space on this A4 page.", 60, 586, 12, 6.2)
	chars = addSyntheticLine(chars, "Its wrapped continuation returns cleanly to the page left margin for normal reading flow.", 36, 570, 12, 6.2)

	page := &pdfium.StructuredPageText{
		PageWidth:  595,
		PageHeight: 842,
		Chars:      chars,
	}
	layout := reconstructLayoutPage(page)
	items := parsePDFLayoutPage(layout)

	want := []pageItem{
		{text: "Chapter One", tag: "h2"},
		{text: "A Study of Layout Preservation Across Several Different Page Types", tag: "h3"},
		{text: "SECTION ALPHA", tag: "h2"},
		{text: "First paragraph opening line extends all the way out close to the right margin on this page. Second wrapped line continues the exact same body paragraph cleanly toward the right margin.", tag: "p"},
		{text: "Another paragraph begins after a larger vertical gap and fills the full text measure cleanly.", tag: "p"},
		{text: "Indented paragraph starts a fresh block without extra vertical space on this A4 page. Its wrapped continuation returns cleanly to the page left margin for normal reading flow.", tag: "p"},
	}
	if len(items) != len(want) {
		t.Fatalf("got %d items, want %d:\nlayout:\n%s\nitems:\n%#v", len(items), len(want), layout, items)
	}
	for i, w := range want {
		if items[i] != w {
			t.Errorf("item %d = %+v, want %+v", i, items[i], w)
		}
	}
}

func TestReconstructLayoutPage_CJKParagraphsAndSpacing(t *testing.T) {
	t.Run("UN resolution layout with spurious CJK spaces", func(t *testing.T) {
		var chars []pdfium.CharBox
		chars = addSyntheticLine(chars, "变革我们的世界：2030 年可持续发展议程", 0, 780, 12, 6.2)
		chars = addSyntheticLine(chars, "人类", 72, 740, 12, 6.2)
		chars = addSyntheticCJKWithSpuriousSpaces(chars, "我们决心消除一切形式和表现的贫困与饥饿，让所有人平等和有尊严地在一", 108, 708, 12)
		chars = addSyntheticCJKWithSpuriousSpaces(chars, "个健康的环境中充分发挥自己的潜能。", 72, 692, 12)
		chars = addSyntheticLine(chars, "地球", 72, 660, 12, 6.2)
		chars = addSyntheticCJKWithSpuriousSpaces(chars, "我们决心阻止地球的退化，包括以可持续的方式进行消费和生产，管理地球", 108, 628, 12)
		chars = addSyntheticCJKWithSpuriousSpaces(chars, "的自然资源，在气候变化问题上立即采取行动，使地球能够满足今世后代的需求。", 72, 612, 12)

		layout := reconstructLayoutPage(&pdfium.StructuredPageText{
			PageWidth:  595,
			PageHeight: 842,
			Chars:      chars,
		})
		items := parsePDFLayoutPage(layout)
		if len(items) != 5 {
			t.Fatalf("got %d items, want 5:\nlayout:\n%s\nitems:\n%#v", len(items), layout, items)
		}
		if items[1].tag != "h2" || items[1].text != "人类" {
			t.Errorf("item 1 = %+v, want h2 人类", items[1])
		}
		if items[2].tag != "p" || strings.Contains(items[2].text, "我们 决心") || !strings.Contains(items[2].text, "我们决心消除一切形式") {
			t.Errorf("item 2 = %+v, want unspaced CJK body paragraph", items[2])
		}
		if items[3].tag != "h2" || items[3].text != "地球" {
			t.Errorf("item 3 = %+v, want h2 地球", items[3])
		}
		if items[4].tag != "p" || strings.Contains(items[4].text, "自然 资源") || !strings.Contains(items[4].text, "我们决心阻止地球的退化") {
			t.Errorf("item 4 = %+v, want unspaced CJK body paragraph", items[4])
		}
	})

	t.Run("pure inset CJK page without column-0 header", func(t *testing.T) {
		var chars []pdfium.CharBox
		chars = addSyntheticLine(chars, "はじめに", 270, 750, 12, 6.2)
		chars = addSyntheticCJKWithSpuriousSpaces(chars, "私たちはすべての人々が健康で安全な環境の中で自らの可能性を十分に発揮", 96, 718, 12)
		chars = addSyntheticCJKWithSpuriousSpaces(chars, "できるように取り組むことを決意します。", 72, 702, 12)

		layout := reconstructLayoutPage(&pdfium.StructuredPageText{
			PageWidth:  595,
			PageHeight: 842,
			Chars:      chars,
		})
		items := parsePDFLayoutPage(layout)
		if len(items) != 2 {
			t.Fatalf("got %d items, want 2:\nlayout:\n%s\nitems:\n%#v", len(items), layout, items)
		}
		if items[0].tag != "h2" || items[0].text != "はじめに" {
			t.Errorf("item 0 = %+v, want h2 はじめに", items[0])
		}
		if items[1].tag != "p" || strings.Contains(items[1].text, "私 たち") {
			t.Errorf("item 1 = %+v, want unspaced Japanese paragraph p", items[1])
		}
	})

	t.Run("mixed CJK digits and spaced Korean Hangul", func(t *testing.T) {
		var chars []pdfium.CharBox
		chars = addSyntheticLine(chars, "2015年9月", 72, 750, 12, 6.2)
		chars = addSyntheticLine(chars, "2015 年 9 月", 72, 720, 12, 6.2)
		chars = addSyntheticLine(chars, "제1조 대한민국은 민주공화국이다", 72, 690, 12, 6.2)

		layout := reconstructLayoutPage(&pdfium.StructuredPageText{
			PageWidth:  595,
			PageHeight: 842,
			Chars:      chars,
		})
		if !strings.Contains(layout, "2015年9月") {
			t.Errorf("expected unspaced mixed token 2015年9月 in:\n%s", layout)
		}
		if !strings.Contains(layout, "2015 年 9 月") {
			t.Errorf("expected spaced mixed token 2015 年 9 月 in:\n%s", layout)
		}
		if !strings.Contains(layout, "제1조 대한민국은 민주공화국이다") {
			t.Errorf("expected spaced Korean Hangul line in:\n%s", layout)
		}
	})
}

func TestReconstructLayoutPage_LigatureArtifactFiltering(t *testing.T) {
	var chars []pdfium.CharBox
	chars = addSyntheticLine(chars, "Text of page 2", 36, 750, 12, 6.2)
	chars = addSyntheticLine(chars, "fi fl fi fi fl fi", 36, 734, 12, 6.2)
	chars = addSyntheticLine(chars, "Is it so? I do.", 36, 718, 12, 6.2)
	chars = addSyntheticLine(chars, "if lf if if if if", 36, 702, 12, 6.2)
	chars = addSyntheticLine(chars, "Real prose remains visible here.", 36, 686, 12, 6.2)

	layout := reconstructLayoutPage(&pdfium.StructuredPageText{
		PageWidth:  595,
		PageHeight: 842,
		Chars:      chars,
	})
	items := parsePDFLayoutPage(layout)
	var got []string
	for _, it := range items {
		got = append(got, it.text)
	}
	want := []string{"Text of page 2", "Is it so? I do.", "Real prose remains visible here."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q\nlayout:\n%s", strings.Join(got, "|"), strings.Join(want, "|"), layout)
	}
}

func TestReconstructLayoutPage_MultiColumnOrder(t *testing.T) {
	t.Run("full-width title and two columns", func(t *testing.T) {
		var chars []pdfium.CharBox
		chars = addSyntheticLine(chars, "MAIN REPORT TITLE", 210, 770, 16, 8.5)
		// Left column at X=36..270.
		chars = addSyntheticLine(chars, "Left column first paragraph", 36, 720, 12, 6.2)
		chars = addSyntheticLine(chars, "continues on the second line.", 36, 704, 12, 6.2)
		chars = addSyntheticLine(chars, "Left column second paragraph.", 36, 672, 12, 6.2)
		// Right column at X=320..554.
		chars = addSyntheticLine(chars, "Right column note", 320, 720, 12, 6.2)
		chars = addSyntheticLine(chars, "Right column body sentence", 320, 688, 12, 6.2)
		chars = addSyntheticLine(chars, "wraps cleanly inside column two.", 320, 672, 12, 6.2)
		// Centered heading inside right column.
		chars = addSyntheticLine(chars, "Col Two Head", 396, 640, 12, 6.2)

		layout := reconstructLayoutPage(&pdfium.StructuredPageText{
			PageWidth:  595,
			PageHeight: 842,
			Chars:      chars,
		})
		items := parsePDFLayoutPage(layout)
		if len(items) < 5 {
			t.Fatalf("got %d items, want >=5:\nlayout:\n%s\nitems:\n%#v", len(items), layout, items)
		}
		if items[0].tag != "h2" || items[0].text != "MAIN REPORT TITLE" {
			t.Errorf("item 0 = %+v, want h2 MAIN REPORT TITLE", items[0])
		}
		leftIdx := strings.Index(layout, "Left column second paragraph.")
		rightIdx := strings.Index(layout, "Right column note")
		if leftIdx < 0 || rightIdx < 0 || leftIdx > rightIdx {
			t.Fatalf("expected left column before right column, left=%d right=%d\nlayout:\n%s", leftIdx, rightIdx, layout)
		}
		for _, it := range items {
			if it.text == "Right column note" && it.tag != "p" {
				t.Errorf("right column short line misclassified as %q, want p", it.tag)
			}
			if it.text == "Col Two Head" && it.tag != "h2" {
				t.Errorf("centered right-column heading classified as %q, want h2", it.tag)
			}
		}
	})

	t.Run("staggered-baseline two columns", func(t *testing.T) {
		var chars []pdfium.CharBox
		chars = addSyntheticLine(chars, "Left stagger line one", 36, 720, 12, 6.2)
		chars = addSyntheticLine(chars, "Right stagger line one", 320, 712, 12, 6.2)
		chars = addSyntheticLine(chars, "Left stagger line two", 36, 704, 12, 6.2)
		chars = addSyntheticLine(chars, "Right stagger line two", 320, 696, 12, 6.2)

		layout := reconstructLayoutPage(&pdfium.StructuredPageText{
			PageWidth:  595,
			PageHeight: 842,
			Chars:      chars,
		})
		l2 := strings.Index(layout, "Left stagger line two")
		r1 := strings.Index(layout, "Right stagger line one")
		if l2 < 0 || r1 < 0 || l2 > r1 {
			t.Fatalf("expected staggered left column before right column, l2=%d r1=%d\nlayout:\n%s", l2, r1, layout)
		}
	})

	t.Run("single column with running header and footer is not split", func(t *testing.T) {
		var chars []pdfium.CharBox
		chars = addSyntheticLine(chars, "Running Header", 36, 790, 10, 5.2)
		chars = addSyntheticLine(chars, "A/RES/70/1", 490, 790, 10, 5.2)
		chars = addSyntheticLine(chars, "This is a normal single-column body line spanning across the whole page width.", 36, 740, 12, 6.2)
		chars = addSyntheticLine(chars, "This is a second single-column body line continuing right below the first one.", 36, 724, 12, 6.2)
		chars = addSyntheticLine(chars, "2/32", 36, 40, 10, 5.2)
		chars = addSyntheticLine(chars, "15-16301 (C)", 480, 40, 10, 5.2)

		layout := reconstructLayoutPage(&pdfium.StructuredPageText{
			PageWidth:  595,
			PageHeight: 842,
			Chars:      chars,
		})
		if !strings.Contains(layout, "Running Header") || !strings.Contains(layout, "A/RES/70/1") {
			t.Fatalf("lost running header:\n%s", layout)
		}
		headerLine := strings.Split(layout, "\n")[0]
		if !strings.Contains(headerLine, "Running Header") || !strings.Contains(headerLine, "A/RES/70/1") {
			t.Errorf("running header was unexpectedly split across lines:\n%s", layout)
		}
	})
}

func TestReconstructLayoutPage_MaxPageSizeCap(t *testing.T) {
	var chars []pdfium.CharBox
	chars = addSyntheticLine(chars, "我们决心消除一切形式和表现的贫困与饥饿", 0, 750, 12, 6.2)
	chars = addSyntheticLine(chars, "Second line should be dropped under cap", 0, 720, 12, 6.2)
	page := &pdfium.StructuredPageText{PageWidth: 595, PageHeight: 842, Chars: chars}

	capped := reconstructLayoutPageWithLimit(page, 20)
	if len(capped) > 20 {
		t.Fatalf("len(capped) = %d, want <= 20", len(capped))
	}
	if !utf8.ValidString(capped) {
		t.Fatalf("capped output is invalid UTF-8: %q", capped)
	}
	if len(capped) == 0 {
		t.Fatal("expected non-empty truncated output")
	}
}

func TestReconstructLayoutPage_EmptyAndWhitespaceOnly(t *testing.T) {
	if got := reconstructLayoutPage(nil); got != "" {
		t.Fatalf("nil page = %q, want empty", got)
	}
	if got := reconstructLayoutPage(&pdfium.StructuredPageText{PageWidth: 595, PageHeight: 842}); got != "" {
		t.Fatalf("empty chars = %q, want empty", got)
	}
	ws := []pdfium.CharBox{
		{Text: " ", Left: 10, Right: 14, Top: 100, Bottom: 88, FontSize: 12},
		{Text: "\t", Left: 14, Right: 20, Top: 100, Bottom: 88, FontSize: 12},
		{Text: "\u200b", Left: 20, Right: 20, Top: 100, Bottom: 88, FontSize: 12},
		{Text: "\n", Left: 20, Right: 20, Top: 100, Bottom: 88, FontSize: 12},
	}
	if got := reconstructLayoutPage(&pdfium.StructuredPageText{PageWidth: 595, PageHeight: 842, Chars: ws}); got != "" {
		t.Fatalf("whitespace-only chars = %q, want empty", got)
	}
}

func TestExtractWithPDFium_HeadingsParagraphsAndLigatures(t *testing.T) {
	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "book.pdf")
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	doc := fpdf.New("P", "pt", "A4", "")
	doc.SetMargins(36, 36, 36)
	doc.AddPage()
	doc.SetFont("Helvetica", "B", 16)
	doc.CellFormat(0, 24, "Chapter One", "", 1, "C", false, 0, "")
	doc.SetFont("Helvetica", "", 12)
	doc.CellFormat(0, 18, "A Careful Study of Layout Preservation Across Several Different Types", "", 1, "C", false, 0, "")
	doc.Ln(10)
	doc.MultiCell(0, 16, "First body paragraph with enough words to span nicely across the page width and continue cleanly onto a second line.", "", "L", false)
	doc.Ln(10)
	doc.MultiCell(0, 16, "fi fl fi fi fl fi", "", "L", false)
	doc.Ln(10)
	doc.MultiCell(0, 16, "Second real body paragraph remains present after ligature filtering.", "", "L", false)
	if err := doc.OutputFileAndClose(pdfPath); err != nil {
		t.Fatal(err)
	}

	book, err := extractWithPDFium(context.Background(), pdfPath, outDir)
	if err != nil {
		t.Fatalf("extractWithPDFium: %v", err)
	}
	if len(book.Spine) != 1 {
		t.Fatalf("got %d pages, want 1", len(book.Spine))
	}
	htmlBytes, err := os.ReadFile(filepath.Join(outDir, book.Manifest[0].Href))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	if !strings.Contains(html, "<h2>Chapter One</h2>") {
		t.Errorf("missing h2 Chapter One in:\n%s", html)
	}
	if !strings.Contains(html, "<h3>A Careful Study of Layout Preservation Across Several Different Types</h3>") {
		t.Errorf("missing h3 heading in:\n%s", html)
	}
	if strings.Contains(html, "fi fl fi fi fl fi") {
		t.Errorf("ligature artifact leaked into HTML:\n%s", html)
	}
	if !strings.Contains(html, "<p>Second real body paragraph remains present after ligature filtering.</p>") {
		t.Errorf("missing second paragraph in:\n%s", html)
	}
}

func TestExtractWithPDFium_MultiColumn(t *testing.T) {
	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "twocol.pdf")
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	doc := fpdf.New("P", "pt", "A4", "")
	doc.SetMargins(36, 36, 36)
	doc.AddPage()
	doc.SetFont("Helvetica", "B", 16)
	doc.CellFormat(0, 26, "Two Column Digest", "", 1, "C", false, 0, "")
	doc.SetFont("Helvetica", "", 11)
	// Left column.
	doc.SetXY(36, 90)
	doc.MultiCell(230, 15, "Alpha column opening text stays first in reading order.", "", "L", false)
	doc.SetXY(36, 140)
	doc.MultiCell(230, 15, "Alpha column second paragraph concludes left side.", "", "L", false)
	// Right column.
	doc.SetXY(325, 90)
	doc.MultiCell(230, 15, "Beta short note", "", "L", false)
	doc.SetXY(325, 140)
	doc.MultiCell(230, 15, "Beta column second paragraph follows after alpha.", "", "L", false)
	if err := doc.OutputFileAndClose(pdfPath); err != nil {
		t.Fatal(err)
	}

	book, err := extractWithPDFium(context.Background(), pdfPath, outDir)
	if err != nil {
		t.Fatalf("extractWithPDFium: %v", err)
	}
	htmlBytes, err := os.ReadFile(filepath.Join(outDir, book.Manifest[0].Href))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	if !strings.Contains(html, "<h2>Two Column Digest</h2>") {
		t.Errorf("missing h2 title in:\n%s", html)
	}
	leftPos := strings.Index(html, "Alpha column second paragraph concludes left side.")
	rightPos := strings.Index(html, "Beta short note")
	if leftPos < 0 || rightPos < 0 || leftPos > rightPos {
		t.Fatalf("expected left column before right column, left=%d right=%d\n%s", leftPos, rightPos, html)
	}
	if !strings.Contains(html, "<p>Beta short note</p>") {
		t.Errorf("right column short note was not rendered as <p>:\n%s", html)
	}
}

func TestExtractWithPDFium_TextlessAndEncryptedScan(t *testing.T) {
	t.Run("plain scanned PDF returns errPDFNoTextContent", func(t *testing.T) {
		dir := t.TempDir()
		pdfPath := filepath.Join(dir, "scan.pdf")
		buildFixturePDF(t, pdfPath, 2, nil, allPages(2))
		outDir := filepath.Join(dir, "out")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := extractWithPDFium(context.Background(), pdfPath, outDir)
		if !errors.Is(err, errPDFNoTextContent) {
			t.Fatalf("got err=%v, want errPDFNoTextContent", err)
		}
	})

	t.Run("AES-256 encrypted scan returns errPDFNoTextContent and falls back to images", func(t *testing.T) {
		dir := t.TempDir()
		plain := filepath.Join(dir, "plain.pdf")
		enc := filepath.Join(dir, "enc_scan.pdf")
		buildFixturePDF(t, plain, 2, nil, allPages(2))
		encryptAES256(t, plain, enc)

		outDir := filepath.Join(dir, "out")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := extractWithPDFium(context.Background(), enc, outDir)
		if !errors.Is(err, errPDFNoTextContent) {
			t.Fatalf("got err=%v, want errPDFNoTextContent", err)
		}
		book, fbErr := imageOnlyFallback(context.Background(), true, enc, outDir, err)
		if fbErr != nil {
			t.Fatalf("imageOnlyFallback: %v", fbErr)
		}
		if len(book.Spine) != 2 {
			t.Fatalf("got %d fallback pages, want 2", len(book.Spine))
		}
	})

	t.Run("trailing image-only page is preserved", func(t *testing.T) {
		dir := t.TempDir()
		pdfPath := filepath.Join(dir, "plates.pdf")
		buildFixturePDF(t, pdfPath, 3, pageSet(1, 2), pageSet(3))
		outDir := filepath.Join(dir, "out")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
		book, err := extractWithPDFium(context.Background(), pdfPath, outDir)
		if err != nil {
			t.Fatalf("extractWithPDFium: %v", err)
		}
		hrefs := book.SpineHrefs()
		if len(hrefs) != 3 {
			t.Fatalf("got %d pages, want 3", len(hrefs))
		}
		lastHTML, err := os.ReadFile(filepath.Join(outDir, hrefs[2]))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(lastHTML), "<img ") {
			t.Fatalf("trailing page 3 missing image:\n%s", lastHTML)
		}
	})
}

func TestExtractWithPDFium_CancellationAndOutputCap(t *testing.T) {
	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "sample.pdf")
	createTestPDF(t, pdfPath, []string{
		"First page content for cancellation and output cap testing.",
		"Second page content pushes output over a tiny byte cap.",
	})
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := extractWithPDFium(canceled, pdfPath, outDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled extractWithPDFium = %v, want context.Canceled", err)
	}

	if _, err := extractPDFiumPagesWithLimits(context.Background(), pdfPath, maxPageSize, 16); err == nil || !strings.Contains(err.Error(), "output larger than") {
		t.Fatalf("capped extractPDFiumPagesWithLimits = %v, want output cap error", err)
	}
}
