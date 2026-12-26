package pipeline

import (
	"archive/zip"
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/logging"
)

func makePipelineValidPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makePipelineCBZ(t *testing.T, path string, entries map[string][]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestComicSkippedPagesConsoleAndHTML(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	validPNG := makePipelineValidPNG(t)
	truncatedPNG := validPNG[:len(validPNG)-12]
	validJPG := []byte{0xFF, 0xD8, 'O', 'K', 0xFF, 0xD9}

	cases := []struct {
		name       string
		lang       string
		singlePage bool
		entries    map[string][]byte
		wantLog    string
		noticeFile string
		wantNotice string
	}{
		{
			name: "multi-page en",
			lang: "en",
			entries: map[string][]byte{
				"page1.png": validPNG,
				"page2.png": truncatedPNG,
				"page3.jpg": validJPG,
			},
			wantLog:    "Skipped unreadable or incomplete pages (1): page2.png",
			noticeFile: "index.html",
			wantNotice: "Missing pages (1):",
		},
		{
			name:       "single-page ru",
			lang:       "ru",
			singlePage: true,
			entries: map[string][]byte{
				"page1.png": validPNG,
				"page2.png": truncatedPNG,
				"page3.jpg": validJPG,
			},
			wantLog:    "Пропущены нечитаемые или неполные страницы (1): page2.png",
			noticeFile: "index.html",
			wantNotice: "Пропущенные страницы (1):",
		},
		{
			name: "single surviving page uk",
			lang: "uk",
			entries: map[string][]byte{
				"page1.png": validPNG,
				"page2.png": truncatedPNG,
			},
			wantLog:    "Пропущено нечитані або неповні сторінки (1): page2.png",
			noticeFile: "page_001.html",
			wantNotice: "Пропущені сторінки (1):",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newPipelineSandbox(t)
			i18n.SetLanguage(tc.lang)
			cbzPath := filepath.Join(s.dir, "sample.cbz")
			makePipelineCBZ(t, cbzPath, tc.entries)

			var logBuf bytes.Buffer
			logging.StartRunLog(&logBuf)
			defer logging.StopRunLog()

			cfg := s.config(cbzPath)
			cfg.SinglePage = tc.singlePage
			cfg.UILang = tc.lang
			code, err := s.run(cfg)
			if code != ExitOK || err != nil {
				t.Fatalf("run = (%d, %v), want (0, nil)", code, err)
			}
			if !strings.Contains(logBuf.String(), tc.wantLog) {
				t.Errorf("console log missing %q:\n%s", tc.wantLog, logBuf.String())
			}
			outDir := s.outputDir(cbzPath)
			raw, err := os.ReadFile(filepath.Join(outDir, tc.noticeFile))
			if err != nil {
				t.Fatalf("read %s: %v", tc.noticeFile, err)
			}
			htmlOut := string(raw)
			if !strings.Contains(htmlOut, `class="dht-missing-pages"`) ||
				!strings.Contains(htmlOut, tc.wantNotice) ||
				!strings.Contains(htmlOut, "page2.png") {
				t.Errorf("%s missing expected notice (%q + page2.png)", tc.noticeFile, tc.wantNotice)
			}
			if tc.noticeFile == "page_001.html" {
				stub, err := os.ReadFile(filepath.Join(outDir, "index.html"))
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(stub), "dht-missing-pages") {
					t.Error("redirect index.html must not carry dht-missing-pages")
				}
			}
			if _, err := os.Stat(filepath.Join(outDir, "page_002.png")); err == nil {
				t.Error("truncated partial file page_002.png remained in output dir")
			}
		})
	}
}
