package main

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"doc-html-translate/internal/outputpath"
	"doc-html-translate/internal/report"
)

// The test binary doubles as a stand-in for doc-html-translate.exe and doc-html-ui.exe:
// when AUDITSTAND_STUB_CLI=1 it behaves like the CLI (or deliberately misbehaves, per
// AUDITSTAND_STUB_MODE); when AUDITSTAND_STUB_UI=1 it serves a real loopback HTTP host API.
func hasArgPrefix(args []string, prefix string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

func TestMain(m *testing.M) {
	if os.Getenv("AUDITSTAND_STUB_UI") == "1" && os.Getenv("DOCHT_GUI_NO_WINDOW") == "1" {
		os.Exit(stubUI())
	}
	if os.Getenv("AUDITSTAND_STUB_BROWSER") == "1" && hasArgPrefix(os.Args[1:], "--remote-debugging-port=") {
		os.Exit(stubBrowser(os.Args[1:]))
	}
	if os.Getenv("AUDITSTAND_STUB_CLI") == "1" {
		os.Exit(stubCLI(os.Args[1:]))
	}
	if os.Getenv("AUDITSTAND_STUB_BROWSER") == "1" {
		os.Exit(stubBrowser(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func stubCLI(args []string) int {
	var (
		src, folder, uiLang, ocrDownload, fdsecEnv string
		google, ollama, ocr, reportFlag            bool
		force, registerFlag, unregisterFlag        bool
		maxCost                                    float64
	)
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "-google":
			google = true
		case "-ollama":
			ollama = true
		case "-ocr":
			ocr = true
		case "-report":
			reportFlag = true
		case "-force":
			force = true
		case "-register":
			registerFlag = true
		case "-unregister":
			unregisterFlag = true
		case "-noopen":
		case "-max-cost":
			i++
			maxCost, _ = strconv.ParseFloat(args[i], 64)
		case "-folder":
			i++
			folder = args[i]
		case "-ui-lang":
			i++
			uiLang = args[i]
		case "-ocr-download":
			i++
			ocrDownload = args[i]
		case "-ocr-lang":
			i++
		case "-fdsec-password-env":
			i++
			fdsecEnv = args[i]
		case "-ollama-model":
			i++
		default:
			src = a
		}
	}
	mode := os.Getenv("AUDITSTAND_STUB_MODE")
	local := os.Getenv("LOCALAPPDATA")
	appDir := filepath.Join(local, "doc-html-translate")
	logDir := filepath.Join(appDir, "logs")
	_ = os.MkdirAll(logDir, 0o755)
	if mode != "s18-no-trim" {
		_, _ = report.Trim()
	}
	logFile, _ := os.Create(filepath.Join(logDir, "run-"+strconv.FormatInt(time.Now().UnixNano(), 10)+".log"))
	defer func() {
		if logFile != nil {
			_ = logFile.Close()
		}
	}()
	say := func(format string, a ...interface{}) {
		line := fmt.Sprintf(format, a...)
		fmt.Println(line)
		if logFile != nil {
			fmt.Fprintln(logFile, line)
		}
	}

	if len(args) == 1 && args[0] == "-version" {
		return 0
	}
	if registerFlag {
		stubFakeRegOp("register")
		stubFakeRegOp("shell-cli")
		say("  DOC-HTML-TRANSLATE registered")
		br := bufio.NewReader(os.Stdin)
		_, _ = br.ReadString('\n')
		return 0
	}
	if unregisterFlag {
		stubFakeRegOp("unregister")
		say("  Released default handler associations")
		return 0
	}
	if len(args) == 0 {
		if mode == "s02-splash-fail" {
			fmt.Println("leaky splash " + os.Getenv("DOCHT_AUDIT_CANARY"))
			return 1
		}
		say("%s", strings.Repeat("=", 62))
		say("  DOC-HTML-TRANSLATE")
		say("%s", strings.Repeat("=", 62))
		br := bufio.NewReader(os.Stdin)
		fmt.Print("  Add a right-click \"Convert to HTML\" entry and \"Open with\" for these file types? [y/N]: ")
		ans1, _ := br.ReadString('\n')
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(ans1)), "y") {
			stubFakeRegOp("shell-cli")
		} else {
			say("  Nothing was added. You can add it later with -register-openwith.")
		}
		fmt.Print("  Make DOC-HTML-TRANSLATE the default handler for these file types? [y/N]: ")
		ans2, _ := br.ReadString('\n')
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(ans2)), "y") {
			stubFakeRegOp("register")
		}
		_, _ = br.ReadString('\n')
		return 0
	}

	if reportFlag {
		zipPath, err := stubBuildReportZip(appDir, nil, mode == "s18-leak-canary")
		if err != nil {
			say("Error: %v", err)
			return 1
		}
		say("Report written to:")
		say("%s", zipPath)
		return 0
	}

	if ocrDownload != "" {
		if ocrDownload == "__audit_invalid__" {
			if uiLang == "" || uiLang == "en" || (mode == "phase4-missing-locale" && uiLang == "uk") {
				say("%q is not an OCR language this app offers.", ocrDownload)
			} else {
				say("[%s] %q is not an OCR language this app offers.", uiLang, ocrDownload)
			}
			return 1
		}
		if mode == "network-dead-leaves-tmp" {
			td := filepath.Join(appDir, "tessdata")
			_ = os.MkdirAll(td, 0o755)
			_ = os.WriteFile(filepath.Join(td, ocrDownload+".traineddata-part.tmp"), []byte("partial"), 0o600)
			say("Error: Could not download the Russian language data: dial tcp: blocked by firewall")
			return 1
		}
		if strings.Contains(mode, "network-dead") {
			say("Error: Could not download the Russian language data: dial tcp: blocked by firewall")
			return 1
		}
		td := filepath.Join(appDir, "tessdata")
		_ = os.MkdirAll(td, 0o755)
		_ = os.WriteFile(filepath.Join(td, ocrDownload+".traineddata"), []byte("stub-traineddata"), 0o644)
		if mode == "s05-download-leaves-tmp" {
			_ = os.WriteFile(filepath.Join(td, ocrDownload+".traineddata-leftover.tmp"), []byte("tmp"), 0o600)
		}
		say("Installed into %s", td)
		return 0
	}

	if strings.HasSuffix(src, ".fd-sec") {
		// Locate runs first: an override that points at nothing is NotFound, whatever is
		// installed, and nothing is created.
		if p := os.Getenv("DOCHT_FILEDO"); p != "" {
			if _, err := os.Stat(p); err != nil {
				msg := "Error: audit-container.fd-sec looks like a FileDO secret file. Opening it needs FileDO, which was not found on this computer. No password was asked and nothing was changed."
				if mode == "filedo-asks-password" {
					msg = "Error: password dialog opened before looking for FileDO"
				} else if mode == "os-ru" && uiLang == "" {
					msg = "Error: audit-container.fd-sec похож на секретный файл FileDO. Чтобы открыть его, нужен FileDO, который не найден на этом компьютере. Пароль не запрашивался и ничего не изменилось."
				}
				fmt.Fprintln(os.Stderr, msg)
				if logFile != nil {
					fmt.Fprintln(logFile, msg)
				}
				return 3
			}
		}

		expectedPw := os.Getenv("AUDITSTAND_STUB_FDSEC_PW")
		if expectedPw != "" {
			tmpRoot := filepath.Join(os.Getenv("TEMP"), "doc-html-translate-fdsec")
			workDir := filepath.Join(tmpRoot, "deadbeef")
			_ = os.MkdirAll(workDir, 0o700)
			_ = os.WriteFile(filepath.Join(workDir, "plain.epub"), []byte("plain"), 0o600)
			cleanupPlain := func() {
				if mode != "fdsec-leak-temp" {
					_ = os.RemoveAll(workDir)
				}
			}

			if fdsecEnv != "" {
				gotPw := os.Getenv(fdsecEnv)
				if mode == "fdsec-leak-pw" {
					say("debug: got password %s", gotPw)
				}
				if gotPw != expectedPw {
					cleanupPlain()
					say("Error: FileDO could not open %s: the password is wrong, or the file is not a FileDO secret file, or it was altered.", filepath.Base(src))
					if mode == "fdsec-exit0-wrong" {
						return 0
					}
					return 3
				}
				cleanupPlain()
			} else if os.Getenv("DOCHT_DIALOG_HOST") == "stdio" {
				br := bufio.NewReader(os.Stdin)
				retry := false
				for {
					msg := fmt.Sprintf("Enter the password for %s.", filepath.Base(src))
					if retry {
						msg = fmt.Sprintf("That password did not open %s - it is wrong, or the file is not a FileDO secret file, or it was altered. Try another password, or cancel.", filepath.Base(src))
					}
					pl, _ := json.Marshal(struct {
						Title   string `json:"title"`
						Message string `json:"message"`
						Retry   bool   `json:"retry"`
					}{"FileDO secret file", msg, retry})
					fmt.Printf("\x1edht:secret %s\n", pl)
					line, err := br.ReadString('\n')
					if err != nil && line == "" {
						cleanupPlain()
						return 130
					}
					var ans struct {
						Cancel bool   `json:"cancel"`
						Value  string `json:"value"`
					}
					if json.Unmarshal([]byte(strings.TrimRight(line, "\r\n")), &ans) != nil || ans.Cancel {
						cleanupPlain()
						return 130
					}
					if mode == "fdsec-leak-pw" {
						say("debug: dialog password %s", ans.Value)
					}
					if ans.Value == expectedPw {
						cleanupPlain()
						break
					}
					retry = true
				}
			}
		}
	}

	name := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	switch {
	case mode == "disk-full" || mode == "disk-full-claims-complete" || mode == "disk-full-exit0":
		bookDir := filepath.Join(folder, name)
		_ = os.MkdirAll(bookDir, 0o755)
		_ = os.WriteFile(filepath.Join(bookDir, outputpath.MarkerName), []byte(`{"tool":"doc-html-translate","source":"x"}`), 0o644)
		if mode == "disk-full-claims-complete" {
			_ = outputpath.MarkComplete(bookDir, src, outputpath.Completion{Translation: "none"})
		}
		say("Error: write chapter: there is not enough space on the disk")
		if mode == "disk-full-exit0" {
			return 0
		}
		return 2
	case mode == "s10-load" || mode == "s10-exit0":
		ch := make(chan os.Signal, 2)
		signal.Notify(ch, os.Interrupt)
		say("[1/4] Extracting comic..")
		if mode == "s10-exit0" {
			say("Done.")
			return 0
		}
		select {
		case <-ch:
			say("Error: interrupted - the output is incomplete and will be rebuilt on the next run")
			say("Command convert ended: exit code 130")
			return 130
		case <-time.After(15 * time.Second):
			return 0
		}
	case strings.Contains(name, "over-cap"):
		say("[1/4] Preparing image..")
		if mode == "os-ru" && uiLang == "" {
			say("Error: prepare image: Изображение 60000 x 60000 пикселей, превышает предел 100 мегапикселей и 32768 пикселей по стороне")
		} else {
			say("Error: prepare image: The image is 60000 x 60000 pixels, above the limit of 100 megapixels and 32768 pixels per side")
		}
		return 3
	case name == "comic-big-2gb":
		say("[1/4] Extracting comic..")
		if mode == "os-ru" && uiLang == "" {
			say("  WARNING: page0001.png распаковывается в более чем 200 MB, предел для одного файла")
		} else {
			say("  WARNING: page0001.png unpacks to more than 200 MB, the limit for one file")
		}
		say("Error: no page images found in comic-big-2gb.cbz")
		return 3
	case name == "comic-corrupt":
		if mode != "s09-corrupt-passes" {
			say("Error: zip: not a valid zip file")
			return 2
		}
	case name == "mobi-probe":
		say("[1/4] Extracting MOBI..")
		switch mode {
		case "mobi-exit0":
			say("Done.")
			return 0
		case "mobi-demands-calibre":
			say("Error: extract mobi: Calibre (ebook-convert) not found")
			return 3
		case "mobi-native-mentions-calibre":
			say("Error: extract mobi: invalid MOBI container; install Calibre")
			return 3
		case "mobi-calibre-fallback":
			say("  WARNING: built-in MOBI parser failed (invalid MOBI container: unsupported PDB magic \"<=>?@ABC\") - falling back to Calibre ebook-convert..")
			say("Error: extract mobi: built-in MOBI parser failed (invalid MOBI container: unsupported PDB magic \"<=>?@ABC\"); Calibre fallback failed: ebook-convert failed (file may be DRM-protected): exit status 1")
			return 3
		default:
			say("Error: extract mobi: invalid MOBI container: unsupported PDB magic \"<=>?@ABC\"")
			return 3
		}
	case name == "comic-small" && mode == "s09-slow":
		time.Sleep(800 * time.Millisecond)
	}
	bookDir := filepath.Join(folder, name)
	// The completion record decides reuse; -force rebuilds and says so (the pipeline's lines).
	if m, err := outputpath.ReadMarker(bookDir); err == nil && m.Complete != nil && mode != "no-reuse" {
		if force {
			say("Book already extracted, forcing rebuild: %s", bookDir)
		} else {
			say("Book already extracted: %s", bookDir)
			say("Done.")
			return 0
		}
	}
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		say("Error: %v", err)
		return 2
	}
	indexHTML := "<html><body>book</body></html>"
	switch name {
	case "epub-nested":
		indexHTML = "<html><body><nav><h2>TOC</h2><ol><li>Part 1<ol><li>Chapter 1</li></ol></li></ol></nav></body></html>"
		chLang := "en"
		if mode == "s04-overwrite-lang-ru" {
			chLang = "ru"
		}
		_ = os.WriteFile(filepath.Join(bookDir, "page_001.html"), []byte(fmt.Sprintf(`<!doctype html><html lang="%s"><body><h1>Chapter 1</h1><p>Content</p></body></html>`, chLang)), 0o644)
	case "pdf-text":
		chLang := "en"
		if mode == "s04-overwrite-lang-ru" {
			chLang = "ru"
		}
		_ = os.WriteFile(filepath.Join(bookDir, "page_001.html"), []byte(fmt.Sprintf(`<!doctype html><html lang="%s"><body><p>PDF</p></body></html>`, chLang)), 0o644)
	}
	_ = os.WriteFile(filepath.Join(bookDir, "index.html"), []byte(indexHTML), 0o644)
	finish := func(translation string, code int) int {
		if mode == "claims-full" {
			translation = "full"
		}
		_ = outputpath.MarkComplete(bookDir, src, outputpath.Completion{Translation: translation})
		return code
	}

	say("[1/4] Extracting EPUB..")
	switch {
	case strings.HasSuffix(src, ".rtf"):
		say("  Paragraphs: 2, Pages: 1")
		say("Done.")
		return finish("none", 0)
	case name == "tiff-multiframe":
		say("  Image: tiff-multiframe.tif (3-page TIFF, one PNG page per frame)")
		say("Done.")
		return finish("none", 0)
	case name == "comic-2gb-pages":
		say("  Pages: 256")
		say("Done.")
		return finish("none", 0)
	case name == "comic-500":
		time.Sleep(120 * time.Millisecond)
		if mode == "s12-half-complete" {
			_ = outputpath.MarkComplete(bookDir, src, outputpath.Completion{Translation: "none"})
			say("Error: interrupted mid-conversion")
			return 2
		}
		say("  Pages: 500")
		say("Done.")
		return finish("none", 0)
	case strings.HasSuffix(strings.ToLower(src), ".cb7") || strings.HasSuffix(strings.ToLower(src), ".cbr"):
		say("  Extracting comic via 7-Zip (7z.exe)..")
		if mode == "s06-leak-temp" && strings.HasSuffix(strings.ToLower(src), ".cb7") {
			_ = os.WriteFile(filepath.Join(os.Getenv("TEMP"), "doc-html-translate-comic-leftover.txt"), []byte("leak"), 0o600)
		}
		say("  Pages: 10")
		say("Done.")
		return finish("none", 0)
	case strings.HasSuffix(strings.ToLower(src), ".cbz") || strings.HasSuffix(strings.ToLower(src), ".cbt"):
		say("  Pages: 10")
		say("Done.")
		return finish("none", 0)
	case ocr && (name == "pdf-scan" || name == "img-photo"):
		say("  OCR overlay: engine tesseract, language English")
		say("  OCR overlay: 1 image(s) overlaid")
		_ = os.WriteFile(filepath.Join(bookDir, "page_001.html"), []byte(`<!doctype html><html lang="en"><body><div class="dht-ocr-plate" data-ocr-mode="fill">SYNTHETIC SCAN</div></body></html>`), 0o644)
		say("Done.")
		return finish("none", 0)
	case ocr && name == "epub-ocr-halfimage":
		say("  OCR overlay: 3 images in 0.8s (3.9/s)")
		if mode == "ocr-aborts" {
			say("  WARNING: OCR failed on page2.png: tesseract: exit status 1: libpng error: Read Error")
			return 3 // the regression this models: one failed image takes the book with it
		}
		if mode == "ocr-silent" {
			say("  OCR overlay: 2 image(s) overlaid")
			return finish("none", 0)
		}
		say("  OCR overlay: 2 image(s) overlaid, 1 failed")
		say("  WARNING: OCR failed on page2.png: tesseract: exit status 1: libpng error: Read Error")
		say("Done.")
		return finish("none", 0)
	case google:
		keyFile := filepath.Join(appDir, "google_api.key")
		raw, err := os.ReadFile(keyFile)
		if err != nil {
			say("[3/4] Google Translate skipped - API key not available.")
			if mode == "exit0-nokey" {
				return finish("none", 0)
			}
			return finish("none", 4)
		}
		if mode != "no-migrate" {
			_ = os.WriteFile(filepath.Join(appDir, "google_api.key.dpapi"), []byte("protected-blob"), 0o600)
			_ = os.Remove(keyFile)
			say("Migrated Google API key to Windows DPAPI storage; removed plaintext key file.")
		}
		if mode == "leak-key" {
			say("debug: using key %s", strings.TrimSpace(string(raw)))
		}
		const estimate = 0.05
		if maxCost > 0 && estimate > maxCost {
			if uiLang == "ru" && mode == "localized-ru" {
				say("[3/4] Перевод пропущен - ориентировочная стоимость $%.2f USD превышает лимит -max-cost $%.2f", estimate, maxCost)
			} else {
				say("[3/4] Translation skipped - estimated cost $%.2f USD (2,464 characters) exceeds -max-cost $%.2f limit", estimate, maxCost)
			}
			return finish("none", 0)
		}
		say("[3/4] Translating..")
		return finish("full", 0)
	case ollama:
		say("TRANSLATION ERROR: ollama: http request: dial tcp: connection refused (is Ollama running?)")
		return finish("partial", 4)
	}
	say("Done.")
	return finish("none", 0)
}

func stubUI() int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 1
	}
	defer func() { _ = ln.Close() }()

	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cliBin, err := os.Executable()
	if err != nil {
		return 1
	}
	mode := os.Getenv("AUDITSTAND_STUB_MODE")

	var mu sync.Mutex
	type active struct {
		cancel func()
		stdin  io.Writer
	}
	runs := map[string]*active{}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, `<html><head><meta name="dht-token" content="%s"></head></html>`, tok)
	})
	mux.HandleFunc("/api/version", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"version":"stub"}`)
	})
	mux.HandleFunc("/api/env", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"packaged":false,"cli":true,"lang":"ru","font":""}`)
	})
	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		settingsFile := filepath.Join(os.Getenv("LOCALAPPDATA"), "doc-html-translate", "ui-settings.json")
		if r.Method == http.MethodGet {
			if b, err := os.ReadFile(settingsFile); err == nil {
				_, _ = w.Write(b)
				return
			}
			_, _ = io.WriteString(w, `{}`)
			return
		}
		b, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		_ = os.MkdirAll(filepath.Dir(settingsFile), 0o755)
		_ = os.WriteFile(settingsFile, b, 0o644)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/api/readiness", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"state":"ready","issues":[]}`)
	})
	mux.HandleFunc("/api/drop", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if mode == "s14-drop-fails" {
			http.Error(w, "drop failed", http.StatusInternalServerError)
			return
		}
		name := filepath.Base(r.URL.Query().Get("name"))
		if name == "" || name == "." {
			http.Error(w, "bad name", http.StatusBadRequest)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		dest := filepath.Join(os.Getenv("LOCALAPPDATA"), "doc-html-translate", "dropped", name)
		_ = os.MkdirAll(filepath.Dir(dest), 0o755)
		_ = os.WriteFile(dest, []byte("ok"), 0o644)
		_, _ = fmt.Fprintf(w, `{"path":%q}`, dest)
	})
	mux.HandleFunc("/api/assoc-status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, stubAssocStatusJSON())
	})
	mux.HandleFunc("/api/register", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if mode == "s14-reg-fails" {
			_, _ = io.WriteString(w, `{"ok":false,"error":"stub register failed"}`)
			return
		}
		stubFakeRegOp("register")
		_, _ = io.WriteString(w, stubAssocStatusWithOK(true))
	})
	mux.HandleFunc("/api/unregister", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if mode != "s11-toggle-sticky" {
			stubFakeRegOp("unregister")
		}
		_, _ = io.WriteString(w, stubAssocStatusWithOK(true))
	})
	mux.HandleFunc("/api/shell-entries", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var req struct {
			Enabled *bool `json:"enabled"`
			On      *bool `json:"on"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		enable := (req.Enabled != nil && *req.Enabled) || (req.On != nil && *req.On)
		if enable {
			stubFakeRegOp("shell-gui")
		} else {
			stubFakeRegOp("shell-off")
		}
		_, _ = io.WriteString(w, stubAssocStatusWithOK(true))
	})
	mux.HandleFunc("/api/open-default-apps", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/api/ocr-langs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		td := filepath.Join(os.Getenv("LOCALAPPDATA"), "doc-html-translate", "tessdata", "fra.traineddata")
		_, err := os.Stat(td)
		fraInstalled := err == nil
		_, _ = fmt.Fprintf(w, `[{"code":"eng","name":"English","iso":"en","installed":true},{"code":"fra","name":"French","iso":"fr","installed":%v}]`, fraInstalled)
	})
	mux.HandleFunc("/api/ocr-download", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		var req struct {
			Lang string `json:"lang"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Lang == "" {
			req.Lang = "fra"
		}
		td := filepath.Join(os.Getenv("LOCALAPPDATA"), "doc-html-translate", "tessdata")
		_ = os.MkdirAll(td, 0o755)
		_ = os.WriteFile(filepath.Join(td, req.Lang+".traineddata"), []byte("stub-traineddata"), 0o644)
		_, _ = io.WriteString(w, "{\"ok\":true}\n")
	})
	mux.HandleFunc("/api/alive", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("/api/update-check", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var req struct {
			Automatic bool `json:"automatic"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_, _ = io.WriteString(w, stubHandleUpdateCheck(mode, req.Automatic))
	})
	mux.HandleFunc("/api/cancel", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input  string `json:"input"`
			Output string `json:"output"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		key := req.Input + "|" + req.Output
		mu.Lock()
		a := runs[key]
		mu.Unlock()
		cancelled := false
		if a != nil {
			a.cancel()
			cancelled = true
		}
		_, _ = fmt.Fprintf(w, `{"ok":true,"cancelled":%v}`, cancelled)
	})
	mux.HandleFunc("/api/secret", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input  string `json:"input"`
			Output string `json:"output"`
			Value  string `json:"value"`
			Cancel bool   `json:"cancel"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		key := req.Input + "|" + req.Output
		mu.Lock()
		a := runs[key]
		mu.Unlock()
		ok := false
		if a != nil && a.stdin != nil {
			b, _ := json.Marshal(struct {
				Cancel bool   `json:"cancel"`
				Value  string `json:"value"`
			}{req.Cancel, req.Value})
			_, err := a.stdin.Write(append(b, '\n'))
			ok = err == nil
		}
		_, _ = fmt.Fprintf(w, `{"ok":%v}`, ok)
	})
	mux.HandleFunc("/api/report", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		appDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "doc-html-translate")
		settingsPath := filepath.Join(appDir, "ui-settings.json")
		settingsRaw, _ := os.ReadFile(settingsPath)
		zipPath, err := stubBuildReportZip(appDir, settingsRaw, mode == "s18-leak-canary")
		if err != nil {
			_, _ = io.WriteString(w, `{"ok":false}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"ok":true,"path":%q,"name":%q,"bytes":1024,"canMail":true,"entries":[{"name":"environment.txt"},{"name":"report.txt"},{"name":"settings.json"}]}`,
			zipPath, filepath.Base(zipPath))
	})
	mux.HandleFunc("/api/report-review", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var req struct {
			Path   string `json:"path"`
			Action string `json:"action"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Action == "cancel" {
			_ = os.Remove(req.Path)
			_, _ = io.WriteString(w, `{"result":"cancelled"}`)
			return
		}
		_, _ = io.WriteString(w, `{"result":"attach"}`)
	})
	mux.HandleFunc("/api/run", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input  string `json:"input"`
			Output string `json:"output"`
			UILang string `json:"uiLang"`
			OCR    bool   `json:"ocr"`
			Force  bool   `json:"force"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()

		args := []string{req.Input, "-noopen", "-folder", req.Output}
		if req.UILang != "" {
			args = append(args, "-ui-lang", req.UILang)
		}
		if req.OCR {
			args = append(args, "-ocr")
		}
		if req.Force {
			args = append(args, "-force")
		}

		cmd := exec.Command(cliBin, args...)
		var childEnv []string
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "AUDITSTAND_STUB_UI=") {
				continue
			}
			childEnv = append(childEnv, kv)
		}
		cmd.Env = append(childEnv, "AUDITSTAND_STUB_CLI=1", "DOCHT_DIALOG_HOST=stdio")
		inPipe, _ := cmd.StdinPipe()
		outPipe, _ := cmd.StdoutPipe()
		cmd.Stderr = cmd.Stdout
		if err := cmd.Start(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer func() {
			if inPipe != nil {
				_ = inPipe.Close()
			}
		}()
		key := req.Input + "|" + req.Output
		cancelled := false
		mu.Lock()
		runs[key] = &active{cancel: func() { cancelled = true; cancel() }, stdin: inPipe}
		mu.Unlock()
		defer func() {
			mu.Lock()
			delete(runs, key)
			mu.Unlock()
		}()

		go func() {
			<-ctx.Done()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		}()

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprintf(w, "> %s\n", cliBin)
		if flusher != nil {
			flusher.Flush()
		}
		br := bufio.NewReader(outPipe)
		for {
			line, err := br.ReadString('\n')
			if line != "" {
				_, _ = io.WriteString(w, line)
				if flusher != nil {
					flusher.Flush()
				}
			}
			if err != nil {
				break
			}
		}
		err = cmd.Wait()
		state := "done"
		if cancelled || r.Context().Err() != nil {
			state = "cancelled"
		} else if err != nil {
			state = "failed"
		}
		_, _ = fmt.Fprintf(w, "\n\x1edht:end {\"state\":%q}\n", state)
		if flusher != nil {
			flusher.Flush()
		}
	})

	if mode == "s17-startup-auto-update-check" {
		// Mirror ui.html firing checkUpdates(true) during browser boot, before startGUIBrowser returns.
		_ = stubHandleUpdateCheck(mode, true)
	}

	srv := &http.Server{Handler: mux}
	_ = srv.Serve(ln)
	return 0
}

func stubHandleUpdateCheck(mode string, automatic bool) string {
	if strings.Contains(mode, "update-check-returns-newer") {
		return `{"status":"newer","version":"26.9999.9999"}`
	}
	if strings.Contains(mode, "network-dead") {
		return `{"status":"unavailable"}`
	}
	appDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "doc-html-translate")
	var settings struct {
		AutoUpdates bool `json:"autoUpdates"`
	}
	if b, err := os.ReadFile(filepath.Join(appDir, "ui-settings.json")); err == nil {
		_ = json.Unmarshal(b, &settings)
	}
	cachePath := filepath.Join(appDir, "update-cache.json")
	var cache s17UpdateCache
	if b, err := os.ReadFile(cachePath); err == nil {
		_ = json.Unmarshal(b, &cache)
	}
	if automatic && !settings.AutoUpdates {
		if mode == "s17-bad-update-off" {
			cache.LastAutoAttempt = time.Now()
			b, _ := json.Marshal(cache)
			_ = os.WriteFile(cachePath, b, 0o600)
		}
		return `{"status":"disabled"}`
	}
	now := time.Now()
	if automatic && now.Sub(cache.LastAutoAttempt) < 24*time.Hour {
		if now.Sub(cache.FetchedAt) < 24*time.Hour && cache.Tag != "" {
			return `{"status":"current"}`
		}
		return `{"status":"unavailable"}`
	}
	if automatic {
		cache.LastAutoAttempt = now
		cache.FetchedAt = now
		b, _ := json.Marshal(cache)
		_ = os.WriteFile(cachePath, b, 0o600)
		logDir := filepath.Join(appDir, "logs")
		_ = os.MkdirAll(logDir, 0o755)
		lf := filepath.Join(logDir, fmt.Sprintf("run-%s-gui%d.log", now.Format("20060102-150405"), os.Getpid()))
		_ = os.WriteFile(lf, []byte(now.Format(time.RFC3339)+" gui automatic update check (GitHub Releases), under the setting \"autoUpdates\"\n"), 0o644)
	}
	return `{"status":"current"}`
}

func stubBuildReportZip(appDir string, settingsRaw []byte, leakCanary bool) (string, error) {
	repDir := filepath.Join(appDir, "reports")
	if err := os.MkdirAll(repDir, 0o755); err != nil {
		return "", err
	}
	zipPath := filepath.Join(repDir, fmt.Sprintf("doc-html-translate-logs-%d.zip", time.Now().UnixNano()))
	f, err := os.Create(zipPath)
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(f)
	add := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	_ = add("environment.txt", []byte("version=stub\n"))
	_ = add("report.txt", []byte("stub report\n"))
	if len(settingsRaw) > 0 {
		var s map[string]json.RawMessage
		if json.Unmarshal(settingsRaw, &s) == nil {
			delete(s, "output")
			delete(s, "recent")
			settingsRaw, _ = json.Marshal(s)
		}
		if !leakCanary {
			settingsRaw = report.RedactBytes(settingsRaw)
		}
		_ = add("settings.json", settingsRaw)
	}
	logDir := filepath.Join(appDir, "logs")
	entries, _ := os.ReadDir(logDir)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() > entries[j].Name() })
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(logDir, e.Name()))
		if err != nil {
			continue
		}
		if !leakCanary {
			b = report.RedactBytes(b)
		}
		_ = add("logs/"+e.Name(), b)
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return zipPath, nil
}

// fileBackedRegistry wraps memoryRegistry on a JSON file so stubCLI / stubUI child processes
// and the parent test process share synthetic HKCU state cleanly.
type fileBackedRegistry struct {
	path string
	mu   sync.Mutex
}

func newFileBackedRegistry(path string, init *memoryRegistry) *fileBackedRegistry {
	f := &fileBackedRegistry{path: path}
	if init != nil {
		_ = f.save(init)
	}
	return f
}

func (f *fileBackedRegistry) load() *memoryRegistry {
	m := &memoryRegistry{keys: map[string]map[string]rawRegValue{}}
	b, err := os.ReadFile(f.path)
	if err == nil {
		_ = json.Unmarshal(b, &m.keys)
		if m.keys == nil {
			m.keys = map[string]map[string]rawRegValue{}
		}
	}
	return m
}

func (f *fileBackedRegistry) save(m *memoryRegistry) error {
	b, err := json.Marshal(m.keys)
	if err != nil {
		return err
	}
	return os.WriteFile(f.path, b, 0o600)
}

func (f *fileBackedRegistry) exists(p string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.load().exists(p)
}

func (f *fileBackedRegistry) snapshot(p string) (regTree, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.load().snapshot(p)
}

func (f *fileBackedRegistry) export(p, file string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.load().export(p, file)
}

func (f *fileBackedRegistry) create(p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.load()
	if err := m.create(p); err != nil {
		return err
	}
	return f.save(m)
}

func (f *fileBackedRegistry) set(p, n string, v rawRegValue) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.load()
	if err := m.set(p, n, v); err != nil {
		return err
	}
	return f.save(m)
}

func (f *fileBackedRegistry) deleteValue(p, n string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.load()
	if err := m.deleteValue(p, n); err != nil {
		return err
	}
	return f.save(m)
}

func (f *fileBackedRegistry) deleteKey(p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.load()
	if err := m.deleteKey(p); err != nil {
		return err
	}
	return f.save(m)
}

func stubFakeRegOp(op string) {
	p := os.Getenv("AUDITSTAND_TEST_REG_FILE")
	if p == "" {
		return
	}
	f := &fileBackedRegistry{path: p}
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.load()
	switch op {
	case "register":
		_ = m.create(`Software\Classes\doc-html-translate`)
		_ = m.set(`Software\Classes\doc-html-translate`, "", rawRegValue{Type: 1, Data: []byte("DOC-HTML-TRANSLATE Document\x00")})
		for _, ext := range []string{".epub", ".pdf"} {
			k := `Software\Classes\` + ext
			_ = m.create(k)
			_ = m.set(k, "", rawRegValue{Type: 1, Data: []byte("doc-html-translate\x00")})
		}
	case "unregister":
		for _, ext := range []string{".epub", ".pdf"} {
			k := `Software\Classes\` + ext
			if m.keys[k] != nil {
				delete(m.keys[k], "")
				delete(m.keys[k], "doc-html-translate.previous")
			}
		}
	case "shell-cli", "shell-gui":
		exe := "doc-html-ui.exe"
		if op == "shell-cli" {
			exe = "doc-html-translate.exe"
		}
		v := `Software\Classes\SystemFileAssociations\.epub\shell\dochtmltranslate.convert`
		_ = m.create(v)
		_ = m.set(v, "MUIVerb", rawRegValue{Type: 1, Data: []byte("Convert to HTML\x00")})
		_ = m.create(v + `\command`)
		_ = m.set(v+`\command`, "", rawRegValue{Type: 1, Data: []byte(exe + " \"%1\"\x00")})
	case "shell-off":
		v := `Software\Classes\SystemFileAssociations\.epub\shell\dochtmltranslate.convert`
		delete(m.keys, v+`\command`)
		delete(m.keys, v)
	}
	_ = f.save(m)
}

func stubAssocStatusMap() map[string]any {
	shellOn := false
	regOn := false
	blocked := []string{}
	if p := os.Getenv("AUDITSTAND_TEST_REG_FILE"); p != "" {
		f := &fileBackedRegistry{path: p}
		m := f.load()
		if _, ok := m.keys[`Software\Classes\SystemFileAssociations\.epub\shell\dochtmltranslate.convert`]; ok {
			shellOn = true
		}
		if vals, ok := m.keys[`Software\Classes\.epub`]; ok {
			if v, ok := vals[""]; ok && strings.Contains(string(v.Data), "doc-html-translate") {
				regOn = true
			}
		}
		if _, ok := m.keys[`Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\.pdf\UserChoice`]; ok && regOn {
			blocked = append(blocked, ".pdf")
		}
	}
	state := "none"
	if regOn {
		if len(blocked) > 0 {
			state = "blocked"
		} else {
			state = "default"
		}
	}
	return map[string]any{
		"shell":   shellOn,
		"default": regOn && len(blocked) == 0,
		"state":   state,
		"blocked": blocked,
	}
}

func stubAssocStatusJSON() string {
	b, _ := json.Marshal(stubAssocStatusMap())
	return string(b)
}

func stubAssocStatusWithOK(ok bool) string {
	m := stubAssocStatusMap()
	m["ok"] = ok
	b, _ := json.Marshal(m)
	return string(b)
}
