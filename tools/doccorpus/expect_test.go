package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-pdf/fpdf"
)

func writeSyntheticPDF(t *testing.T, dest string, pages []string) string {
	t.Helper()
	pdf := fpdf.New("P", "pt", "A4", "")
	for _, text := range pages {
		pdf.AddPage()
		pdf.SetFont("Arial", "", 12)
		pdf.MultiCell(0, 18, text, "", "L", false)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(dest), err)
	}
	if err := pdf.OutputFileAndClose(dest); err != nil {
		t.Fatalf("write synthetic pdf %s: %v", dest, err)
	}
	raw, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read synthetic pdf %s: %v", dest, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func TestPDFSnippetsUsesPDFiumAndCapsAtFourPages(t *testing.T) {
	pages := []string{
		"First page prose sentence extracted via embedded PDFium.",
		"Second page prose sentence confirming clean text layer.",
		"Third page prose sentence preserving reading page order.",
		"Fourth page prose sentence inside the four page window.",
		"Fifth page sentinel sentence beyond the four page cap.",
	}
	pdfPath := filepath.Join(t.TempDir(), "five-pages.pdf")
	writeSyntheticPDF(t, pdfPath, pages)

	got, err := pdfSnippets(pdfPath)
	if err != nil {
		t.Fatalf("pdfSnippets failed: %v", err)
	}
	want := pages[:4]
	if !slices.Equal(got, want) {
		t.Fatalf("pdfSnippets() = %#v, want %#v", got, want)
	}
	if slices.Contains(got, pages[4]) {
		t.Fatalf("pdfSnippets() unexpectedly included page 5 sentinel: %#v", got)
	}

	_, err = pdfSnippets(filepath.Join(t.TempDir(), "missing.pdf"))
	if err == nil || !strings.Contains(err.Error(), "pdfium") {
		t.Fatalf("pdfSnippets(missing) err = %v, want error containing \"pdfium\"", err)
	}
}

func TestDraftPDFSetsPDFiumDraftSource(t *testing.T) {
	root := t.TempDir()
	rel := "en/sample.pdf"
	pdfPath := filepath.Join(root, filepath.FromSlash(rel))
	pages := []string{
		"First page prose sentence extracted via embedded PDFium.",
		"Second page prose sentence confirming clean text layer.",
	}
	sum := writeSyntheticPDF(t, pdfPath, pages)

	inv := map[string]inventoryItem{
		rel: {
			Path:      rel,
			SHA256:    sum,
			Pages:     2,
			TextChars: 111,
			TextLayer: "full",
		},
	}
	c := Case{
		ID:       "en-textpdf-sample",
		File:     rel,
		Class:    "text-pdf",
		Language: "en",
		SHA256:   sum,
	}

	e, err := Draft(root, inv, c)
	if err != nil {
		t.Fatalf("Draft failed: %v", err)
	}
	wantSource := "the PDF's own text layer (embedded PDFium)"
	if e.DraftSource != wantSource {
		t.Fatalf("DraftSource = %q, want %q", e.DraftSource, wantSource)
	}
	if len(e.Snippets) != 2 {
		t.Fatalf("len(Snippets) = %d, want 2 (%#v)", len(e.Snippets), e.Snippets)
	}
}
