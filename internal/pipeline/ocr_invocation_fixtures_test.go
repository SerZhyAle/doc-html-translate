package pipeline

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"doc-html-translate/internal/config"
	"doc-html-translate/internal/logging"
	"doc-html-translate/internal/outputpath"
	"doc-html-translate/internal/translator"

	"github.com/go-pdf/fpdf"
)

const fixtureVersion = "26.1212.0000"

var fixedFixtureTime = time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)

// TestOCRInvocationRecordFixtures builds and verifies the OCR-INVOCATION 1.3 item I
// (.doc-html-translate.json) reference fixtures across every supported format class and item D
// outcome on synthetic inputs (no licensed media). Set DOCHT_TEST_RECORD_FIXTURES to a directory
// path to regenerate the pinned JSON fixtures and PROVENANCE.md.
func TestOCRInvocationRecordFixtures(t *testing.T) {
	prevVer := logging.AppVersion
	logging.AppVersion = fixtureVersion
	defer func() { logging.AppVersion = prevVer }()

	type fixtureCase struct {
		file string
		run  func(t *testing.T) outputpath.Marker
	}

	buildAndRead := func(t *testing.T, inputPath string, configure func(*config.Config), hook func(*Runner), wantExit int) outputpath.Marker {
		t.Helper()
		s := newPipelineSandbox(t)
		outFolder := filepath.Join(t.TempDir(), "out")
		cfg := s.config(inputPath)
		cfg.OutputFolder = outFolder
		cfg.SinglePage = true
		if configure != nil {
			configure(&cfg)
		}
		r := s.runner(cfg)
		if hook != nil {
			hook(&r)
		}
		code, err := r.Run()
		if code != wantExit {
			t.Fatalf("%s: exit=%d (err=%v), want %d", filepath.Base(inputPath), code, err, wantExit)
		}
		target, err := outputpath.Resolve(inputPath, outFolder)
		if err != nil {
			t.Fatalf("resolve output: %v", err)
		}
		m, err := outputpath.ReadMarker(target.Dir)
		if err != nil {
			t.Fatalf("read marker: %v", err)
		}
		return normalizeFixtureMarker(m, filepath.Base(inputPath))
	}

	cases := []fixtureCase{
		{
			file: "epub-basepath.json",
			run: func(t *testing.T) outputpath.Marker {
				in := writeSyntheticEPUB(t, filepath.Join(t.TempDir(), "book.epub"))
				return buildAndRead(t, in, nil, nil, ExitOK)
			},
		},
		{
			file: "pdf-native.json",
			run: func(t *testing.T) outputpath.Marker {
				in := writeSyntheticPDF(t, filepath.Join(t.TempDir(), "native.pdf"), false)
				return buildAndRead(t, in, nil, nil, ExitOK)
			},
		},
		{
			file: "pdf-scanned.json",
			run: func(t *testing.T) outputpath.Marker {
				in := writeSyntheticPDF(t, filepath.Join(t.TempDir(), "scanned.pdf"), true)
				return buildAndRead(t, in, func(c *config.Config) {
					c.OCR = true
				}, nil, ExitOK)
			},
		},
		{
			file: "comic-cbz.json",
			run: func(t *testing.T) outputpath.Marker {
				in := writeSyntheticCBZ(t, filepath.Join(t.TempDir(), "comic.cbz"))
				return buildAndRead(t, in, nil, nil, ExitOK)
			},
		},
		{
			file: "plain-txt.json",
			run: func(t *testing.T) outputpath.Marker {
				in := filepath.Join(t.TempDir(), "notes.txt")
				writeFile(t, in, "First paragraph.\n\nSecond paragraph.\n")
				return buildAndRead(t, in, nil, nil, ExitOK)
			},
		},
		{
			file: "still-image.json",
			run: func(t *testing.T) outputpath.Marker {
				in := writeSyntheticPNG(t, filepath.Join(t.TempDir(), "photo.png"))
				return buildAndRead(t, in, nil, nil, ExitOK)
			},
		},
		{
			file: "outcome-converted.json",
			run: func(t *testing.T) outputpath.Marker {
				in := filepath.Join(t.TempDir(), "book.txt")
				writeFile(t, in, "Paragraph one.\n\nParagraph two.\n")
				return buildAndRead(t, in, nil, nil, ExitOK)
			},
		},
		{
			file: "outcome-translated-full.json",
			run: func(t *testing.T) outputpath.Marker {
				in := filepath.Join(t.TempDir(), "book.txt")
				writeFile(t, in, "Paragraph one.\n\nParagraph two.\n")
				return buildAndRead(t, in, func(c *config.Config) {
					c.NoTranslate = false
					c.UseOllama = true
					c.SinglePage = false
				}, func(r *Runner) {
					r.engines.ollama = func(config.Config) translator.Client { return &stubEngine{} }
				}, ExitOK)
			},
		},
		{
			file: "outcome-translated-partial.json",
			run: func(t *testing.T) outputpath.Marker {
				in := fivePageBook(t)
				return buildAndRead(t, in, func(c *config.Config) {
					c.NoTranslate = false
					c.UseOllama = true
					c.SinglePage = false
				}, func(r *Runner) {
					r.engines.ollama = func(config.Config) translator.Client { return &stubEngine{failOn: 3} }
				}, ExitAPI)
			},
		},
		{
			file: "outcome-skipped-max-cost.json",
			run: func(t *testing.T) outputpath.Marker {
				in := fivePageBook(t)
				return buildAndRead(t, in, func(c *config.Config) {
					c.NoTranslate = false
					c.UseGoogle = true
					c.MaxCost = 0.0001
				}, func(r *Runner) {
					r.engines.googleKey = func() (string, error) { return "test-key", nil }
					r.engines.google = func(string) translator.Client { return sandboxEngine{} }
				}, ExitOK)
			},
		},
		{
			file: "outcome-interrupted.json",
			run: func(t *testing.T) outputpath.Marker {
				s := newPipelineSandbox(t)
				in := fivePageBook(t)
				outFolder := filepath.Join(t.TempDir(), "out")
				cfg := s.config(in)
				cfg.OutputFolder = outFolder
				cfg.NoTranslate = false
				cfg.UseOllama = true
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				r := s.runner(cfg)
				r.engines.ollama = func(config.Config) translator.Client {
					return &stubEngine{cancelOn: 1, cancel: cancel}
				}
				code, _ := r.RunContext(ctx)
				if code != ExitInterrupted {
					t.Fatalf("interrupted run exit=%d, want %d", code, ExitInterrupted)
				}
				target, err := outputpath.Resolve(in, outFolder)
				if err != nil {
					t.Fatal(err)
				}
				m, err := outputpath.ReadMarker(target.Dir)
				if err != nil {
					t.Fatal(err)
				}
				return normalizeFixtureMarker(m, filepath.Base(in))
			},
		},
	}

	recordDir := strings.TrimSpace(os.Getenv("DOCHT_TEST_RECORD_FIXTURES"))
	refDir := filepath.Join("testdata", "ocr-invocation-v1.3")
	if recordDir != "" {
		if err := os.MkdirAll(recordDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	hashes := make(map[string]string, len(cases))
	names := make([]string, 0, len(cases))
	for _, tc := range cases {
		names = append(names, tc.file)
		t.Run(tc.file, func(t *testing.T) {
			m := tc.run(t)
			got, err := json.MarshalIndent(m, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			sum := sha256.Sum256(got)
			hashes[tc.file] = hex.EncodeToString(sum[:])

			if recordDir != "" {
				if err := os.WriteFile(filepath.Join(recordDir, tc.file), got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(filepath.Join(refDir, tc.file))
			if err != nil {
				t.Fatalf("missing pinned fixture %s: %v", tc.file, err)
			}
			if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), got) {
				t.Fatalf("fixture %s drifted:\nwant:\n%s\ngot:\n%s", tc.file, want, got)
			}
		})
	}

	if recordDir != "" {
		sort.Strings(names)
		var prov strings.Builder
		prov.WriteString("# OCR-INVOCATION 1.3 record fixtures\n\n")
		prov.WriteString("Generated by `TestOCRInvocationRecordFixtures` on synthetic inputs (no licensed media).\n\n")
		_, _ = fmt.Fprintf(&prov, "- **Producer:** `doc-html-translate` (`%s`)\n", fixtureVersion)
		prov.WriteString("- **Regenerate:**\n\n```powershell\n$env:DOCHT_TEST_RECORD_FIXTURES = 'testdata/ocr-invocation-v1.3'\ngo test -tags nodynamic ./internal/pipeline -run TestOCRInvocationRecordFixtures -count=1\nRemove-Item Env:DOCHT_TEST_RECORD_FIXTURES\n```\n\n")
		prov.WriteString("## Files and SHA-256\n\n| File | SHA-256 |\n| --- | --- |\n")
		for _, n := range names {
			_, _ = fmt.Fprintf(&prov, "| `%s` | `%s` |\n", n, hashes[n])
		}
		if err := os.WriteFile(filepath.Join(recordDir, "PROVENANCE.md"), []byte(prov.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func normalizeFixtureMarker(m outputpath.Marker, baseName string) outputpath.Marker {
	m.Source = `C:\synthetic\` + baseName
	m.SourceModTime = fixedFixtureTime
	m.Created = fixedFixtureTime
	if m.Complete != nil {
		c := *m.Complete
		c.Completed = fixedFixtureTime
		m.Complete = &c
	}
	return m
}

func writeZipEntries(t *testing.T, path string, entries []struct{ name, body string }) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.Modified = fixedFixtureTime
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeSyntheticEPUB(t *testing.T, path string) string {
	t.Helper()
	return writeZipEntries(t, path, []struct{ name, body string }{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`},
		{"OEBPS/content.opf", `<?xml version="1.0" encoding="utf-8"?><package xmlns="http://www.idpf.org/2007/opf" version="2.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Synthetic Book</dc:title><dc:language>en</dc:language></metadata><manifest><item id="ch1" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="ch1"/></spine></package>`},
		{"OEBPS/ch1.xhtml", `<!DOCTYPE html><html lang="en"><head><title>Ch1</title></head><body><p>Hello EPUB.</p></body></html>`},
	})
}

func writeSyntheticPNG(t *testing.T, path string) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 240, G: 240, B: 240, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeSyntheticCBZ(t *testing.T, path string) string {
	t.Helper()
	pngPath := writeSyntheticPNG(t, filepath.Join(t.TempDir(), "001.png"))
	data, err := os.ReadFile(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	return writeZipEntries(t, path, []struct{ name, body string }{
		{"001.png", string(data)},
	})
}

func writeSyntheticPDF(t *testing.T, path string, withImage bool) string {
	t.Helper()
	doc := fpdf.New("P", "mm", "A4", "")
	doc.SetCreationDate(fixedFixtureTime)
	doc.AddPage()
	if withImage {
		imgPath := writeSyntheticPNG(t, filepath.Join(t.TempDir(), "scan.png"))
		doc.ImageOptions(imgPath, 20, 30, 60, 0, false, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")
	} else {
		doc.SetFont("Helvetica", "", 12)
		doc.Text(20, 30, "Synthetic native PDF text.")
	}
	if err := doc.OutputFileAndClose(path); err != nil {
		t.Fatal(err)
	}
	return path
}
