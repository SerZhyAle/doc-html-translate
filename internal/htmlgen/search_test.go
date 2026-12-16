package htmlgen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchIndexUsesFinalChapterTextAndOCRPlates(t *testing.T) {
	dir := t.TempDir()
	book := writeTextBook(t, dir, 2)
	if err := InjectNavBars(book, dir, "source.epub"); err != nil {
		t.Fatal(err)
	}
	if page := readFile(t, filepath.Join(dir, "ch_001.html")); !strings.Contains(page, `id="dht-search-button"`) || !strings.Contains(page, `id="dht-search-script"`) {
		t.Fatal("chapter has no search control and runtime")
	}
	chapter := filepath.Join(dir, "ch_002.html")
	content := readFile(t, chapter)
	content = strings.Replace(content, "Text.", `<span class="ocr-plate">مرحبا</span> Translated phrase`, 1)
	if err := os.WriteFile(chapter, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteSearchIndex(book, dir); err != nil {
		t.Fatal(err)
	}
	js := readFile(t, filepath.Join(dir, "dht-search-index.js"))
	const prefix = "window.dhtSearchIndex="
	if !strings.HasPrefix(js, prefix) {
		t.Fatal("missing local script assignment")
	}
	var data struct {
		Pages []struct {
			Href  string   `json:"href"`
			Text  []string `json:"text"`
			Plate []bool   `json:"plate"`
		} `json:"pages"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(js, prefix), ";\n")), &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Pages) != 2 || data.Pages[1].Href != "ch_002.html" {
		t.Fatalf("unexpected pages: %+v", data.Pages)
	}
	joined := strings.Join(data.Pages[1].Text, " ")
	if !strings.Contains(joined, "مرحبا") || !strings.Contains(joined, "Translated phrase") {
		t.Fatalf("final text missing: %q", joined)
	}
	if strings.Contains(joined, "Previous page") || strings.Contains(joined, "Search text") {
		t.Fatalf("reader chrome indexed: %q", joined)
	}
	foundPlate := false
	for i, value := range data.Pages[1].Text {
		if value == "مرحبا" && data.Pages[1].Plate[i] {
			foundPlate = true
		}
	}
	if !foundPlate {
		t.Fatal("OCR text missing plate marker")
	}
}

// INPUT-PARITY section 4: Ctrl+F (Cmd+F on macOS, never with Alt or Shift) opens the reader search
// with its field focused and selected; pressed from inside the field it is left to the browser, so
// its own find bar stays reachable. Esc still closes the panel and hands the focus back.
func TestSearchCtrlFFocusesTheFieldAndPassesThroughFromIt(t *testing.T) {
	dir := t.TempDir()
	book := writeTextBook(t, dir, 2)
	if err := InjectNavBars(book, dir, "source.epub"); err != nil {
		t.Fatal(err)
	}
	page := readFile(t, filepath.Join(dir, "ch_001.html"))
	for _, want := range []string{
		`if(mac)button.title=button.title.replace('Ctrl+F','\u2066⌘+F\u2069');`,
		`e.altKey||e.shiftKey||(mac?!e.metaKey||e.ctrlKey:!e.ctrlKey||e.metaKey)`,
		`e.key==='f'||e.key==='F'||(e.code==='KeyF'&&`,
		// Pass-through branch: the browser's own find bar.
		`if(e.target===input)return;`,
		// Intercept branch: the reader search takes the chord.
		`e.preventDefault();var opening=panel.hidden;`,
		`if(opening){panel.hidden=false;button.setAttribute('aria-expanded','true')}`,
		`input.focus();input.select();`,
		`if(e.key==='Escape'&&!panel.hidden){panel.hidden=true;button.setAttribute('aria-expanded','false');clearMarks();button.focus()}`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("chapter search runtime lacks %q", want)
		}
	}
	if strings.Index(page, `if(e.target===input)return;`) > strings.Index(page, `e.preventDefault();var opening=panel.hidden;`) {
		t.Error("the pass-through check must come before the chord is taken")
	}
}

func TestSearchIndexFlagsOnlyWholeImagePagesWithoutText(t *testing.T) {
	dir := t.TempDir()
	book := writeTextBook(t, dir, 4)
	// ch_001: plain text page (default from writeTextBook)
	// ch_002: illustrated text page (text + image) -> NOT image-only
	ch2 := filepath.Join(dir, "ch_002.html")
	if err := os.WriteFile(ch2, []byte(`<!DOCTYPE html><html><body><p>Chapter with picture.</p><img src="fig.png"></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	// ch_003: whole image-only page without OCR -> imageOnly: true, text: []
	ch3 := filepath.Join(dir, "ch_003.html")
	if err := os.WriteFile(ch3, []byte(`<!DOCTYPE html><html><body><section class="dht-page"><img src="scan.png"></section></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	// ch_004: image page with desktop OCR plate (.ocr-fig / .ocr-box) -> NOT image-only, plate: true
	ch4 := filepath.Join(dir, "ch_004.html")
	if err := os.WriteFile(ch4, []byte(`<!DOCTYPE html><html><body><div class="ocr-fig"><img src="scan2.png"><span class="ocr-box">Recognized line</span></div></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InjectNavBars(book, dir, "mixed.pdf"); err != nil {
		t.Fatal(err)
	}
	if err := WriteSearchIndex(book, dir); err != nil {
		t.Fatal(err)
	}
	js := readFile(t, filepath.Join(dir, "dht-search-index.js"))
	const prefix = "window.dhtSearchIndex="
	var data struct {
		Pages []struct {
			Href      string   `json:"href"`
			Text      []string `json:"text"`
			Plate     []bool   `json:"plate"`
			ImageOnly bool     `json:"imageOnly"`
		} `json:"pages"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(js, prefix), ";\n")), &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Pages) != 4 {
		t.Fatalf("expected 4 pages, got %d", len(data.Pages))
	}
	if data.Pages[0].ImageOnly {
		t.Error("plain text page must not be flagged imageOnly")
	}
	if data.Pages[1].ImageOnly {
		t.Error("illustrated text page must not be flagged imageOnly")
	}
	if !data.Pages[2].ImageOnly {
		t.Error("whole image-only page without OCR must be flagged imageOnly")
	}
	if data.Pages[2].Text == nil || len(data.Pages[2].Text) != 0 {
		t.Errorf("image-only page text must be empty non-nil slice, got %#v", data.Pages[2].Text)
	}
	if data.Pages[3].ImageOnly {
		t.Error("OCR-plated image page must not be flagged imageOnly")
	}
	if len(data.Pages[3].Plate) != 1 || !data.Pages[3].Plate[0] {
		t.Errorf("desktop .ocr-box text must be marked as plate, got %#v", data.Pages[3].Plate)
	}
}
