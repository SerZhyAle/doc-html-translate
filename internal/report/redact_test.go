package report

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/logging"
)

func setAppDir(t *testing.T, dir string) {
	t.Helper()
	saved := appDir
	appDir = func() string { return dir }
	t.Cleanup(func() { appDir = saved })
}

// setHome points both location variables at a temporary profile so the path rules are the
// same on every machine that runs the test.
func setHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	return home
}

func TestRedactRemovesGoogleAPIKeyShapes(t *testing.T) {
	setHome(t)

	secrets := map[string]string{
		"bare":     "using AIzaSyA1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r for translation",
		"key=":     "google_key=AIzaSyA1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r",
		"token:":   "token: abcdefghijklmnopqrstuvwxyz012345",
		"password": "Password hunter2hunter2hunter2hunter2",
		"json":     `{"googleKey":"AIzaSyA1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r"}`,
	}
	for name, in := range secrets {
		got := Redact(in)
		if !strings.Contains(got, "[REDACTED]") {
			t.Errorf("%s: nothing was redacted in %q -> %q", name, in, got)
		}
		for _, leak := range []string{"AIzaSyA1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r", "abcdefghijklmnopqrstuvwxyz012345", "hunter2hunter2hunter2hunter2"} {
			if strings.Contains(got, leak) {
				t.Errorf("%s: secret survived redaction: %q", name, got)
			}
		}
	}
}

func TestRedactStructuredValueVectors(t *testing.T) {
	setHome(t)

	tests := []struct {
		name        string
		input       string
		expectField string
		expectDrop  string
	}{
		{
			name:        "json_access_pin",
			input:       `folderParams={"folders":[{"label":"Family","accessPin":"4821","slideshowInterval":15}]}`,
			expectField: `folderParams={"folders":[{"label":"Family","accessPin":"[REDACTED]","slideshowInterval":15}]}`,
			expectDrop:  `folderParams=[REDACTED]`,
		},
		{
			name:        "query_token",
			input:       `lastOpened=https://media.example.test/play?id=17&token=Zk93mQ&lang=en`,
			expectField: `lastOpened=https://media.example.test/play?id=17&token=[REDACTED]&lang=en`,
			expectDrop:  `lastOpened=[REDACTED]`,
		},
		{
			name:        "connection_string_password",
			input:       `source=Host=nas.example.test;Port=22;User=guest;Password=Hq7-pL2x;Timeout=15`,
			expectField: `source=Host=nas.example.test;Port=22;User=guest;Password=[REDACTED];Timeout=15`,
			expectDrop:  `source=[REDACTED]`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Redact(tc.input)
			if got != tc.expectField && got != tc.expectDrop {
				t.Errorf("Redact(%q) = %q; want field-redacted %q or dropped %q", tc.input, got, tc.expectField, tc.expectDrop)
			}
		})
	}
}

func TestRedactClarificationShapes(t *testing.T) {
	setHome(t)

	tests := []struct {
		name     string
		input    string
		expected string
		leak     string
	}{
		{
			name:     "xtream_live_path",
			input:    "GET /live/john_doe/secretPass123/45678.ts HTTP/1.1",
			expected: "GET /live/[REDACTED]/[REDACTED]/45678.ts HTTP/1.1",
			leak:     "secretPass123",
		},
		{
			name:     "xtream_movie_path",
			input:    "http://iptv.example.com/movie/alice/p@ss/movie.mp4",
			expected: "http://iptv.example.com/movie/[REDACTED]/[REDACTED]/movie.mp4",
			leak:     "alice",
		},
		{
			name:     "signed_cdn_amz",
			input:    "https://s3.example.com/doc.pdf?X-Amz-Signature=abcdef123456&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE&foo=bar",
			expected: "https://s3.example.com/doc.pdf?X-Amz-Signature=[REDACTED]&X-Amz-Credential=[REDACTED]&foo=bar",
			leak:     "abcdef123456",
		},
		{
			name:     "signed_cdn_html_escaped_amp",
			input:    "https://stream.example.com/live.m3u8?wmsAuthSign=token123&amp;hdnts=exp=12345~acl=*&amp;quality=high",
			expected: "https://stream.example.com/live.m3u8?wmsAuthSign=[REDACTED]&amp;hdnts=[REDACTED]&amp;quality=high",
			leak:     "token123",
		},
		{
			name:     "cloudfront_policy_key_pair",
			input:    "https://d111.cloudfront.net/v.mp4?Policy=ey...&Key-Pair-Id=K2JCJMDEHXQW50",
			expected: "https://d111.cloudfront.net/v.mp4?Policy=[REDACTED]&Key-Pair-Id=[REDACTED]",
			leak:     "K2JCJMDEHXQW50",
		},
		{
			name:     "url_userinfo_standard",
			input:    "Connecting to http://admin:mypassword@nas.local/share",
			expected: "Connecting to http://[REDACTED]:[REDACTED]@nas.local/share",
			leak:     "mypassword",
		},
		{
			name:     "url_userinfo_special_chars_in_password",
			input:    "Connecting to http://admin:pass/word?extra#1@nas.local/share",
			expected: "Connecting to http://[REDACTED]@nas.local/share",
			leak:     "pass/word",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Redact(tc.input)
			if strings.Contains(got, tc.leak) {
				t.Errorf("%s: leak %q survived: %q", tc.name, tc.leak, got)
			}
			if !strings.Contains(got, "[REDACTED]") {
				t.Errorf("%s: expected [REDACTED] in %q", tc.name, got)
			}
		})
	}
}

func TestRedactShortensUserProfilePaths(t *testing.T) {
	home := setHome(t)

	in := filepath.Join(home, "Documents", "Books", "War and Peace.epub")
	got := Redact(in)
	if !strings.HasPrefix(got, "%USERPROFILE%") {
		t.Errorf("Redact(%q) = %q, want it to start with %%USERPROFILE%%", in, got)
	}
	if strings.Contains(got, home) {
		t.Errorf("the home directory survived: %q", got)
	}
	if strings.Contains(got, "War and Peace") || !strings.HasSuffix(got, `\<document>.epub`) {
		t.Errorf("the document's own name reached the report, or its format was lost: %q", got)
	}
}

// DIAGNOSTIC-REPORT 8 B: a document file name is user-authored, so the report keeps the format
// (the extension) and the folder's variable, and not the name.
func TestRedactHidesDocumentFileNames(t *testing.T) {
	home := setHome(t)

	in := filepath.Join(home, "Загрузки", "Война и мир.fb2")
	got := Redact(in)
	if strings.Contains(got, "Война") || !strings.HasSuffix(got, `\<document>.fb2`) {
		t.Errorf("a Cyrillic document name survived, or its format was lost: %q", got)
	}
}

func TestRedactPrefersTheMoreSpecificLocation(t *testing.T) {
	home := setHome(t)

	in := filepath.Join(home, "AppData", "Local", "doc-html-translate", "logs", "run-20260729-130509.log")
	got := Redact(in)
	if !strings.HasPrefix(got, "%LOCALAPPDATA%") {
		t.Errorf("Redact(%q) = %q, want it to start with %%LOCALAPPDATA%%", in, got)
	}
}

func TestRedactProfilePathEncodings(t *testing.T) {
	home := filepath.Join(t.TempDir(), "Audit User")
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	slash := filepath.ToSlash(home)
	filePath := slash
	if !strings.HasPrefix(filePath, "/") {
		filePath = "/" + filePath
	}
	paths := map[string]string{
		"native":        filepath.Join(home, "Books", "novel.epub"),
		"json escaped":  strings.ReplaceAll(home, `\`, `\\`) + `\\Books\\novel.epub`,
		"forward slash": slash + "/Books/novel.epub",
		"file URL":      (&url.URL{Scheme: "file", Path: filePath + "/Books/novel.epub"}).String(),
	}
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			got := Redact(path)
			if !strings.Contains(got, "%USERPROFILE%") || !strings.Contains(got, "<document>.epub") || strings.Contains(got, "novel") {
				t.Errorf("Redact(%q) = %q", path, got)
			}
			if strings.Contains(got, "Audit User") || strings.Contains(got, "Audit%20User") {
				t.Errorf("profile name survived redaction: %q", got)
			}
		})
	}
}

func TestRedactCatalogVectorFileIfAvailable(t *testing.T) {
	setHome(t)
	catalog := os.Getenv("SZA_CONTRACTS_ROOT")
	if catalog == "" {
		catalog = os.Getenv("SZA_CONTRACTS_CATALOG")
	}
	if catalog == "" {
		// Read catalog path if AGENTS.md mentions one
		agents, err := os.ReadFile(filepath.Join("..", "..", "AGENTS.md"))
		if err == nil {
			for _, line := range strings.Split(string(agents), "\n") {
				if strings.Contains(line, "The shared contracts catalog is at `") {
					parts := strings.Split(line, "`")
					if len(parts) >= 2 {
						catalog = parts[1]
						break
					}
				}
			}
		}
	}
	if catalog == "" {
		t.Skip("contracts catalog not configured")
	}
	vectorPath := filepath.Join(catalog, "diagnostic-report", "reference", "redaction-structured-value.txt")
	data, err := os.ReadFile(vectorPath)
	if err != nil {
		t.Skipf("catalog vector file not found at %q: %v", vectorPath, err)
	}

	var input, field, drop string
	total, matched := 0, 0
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "INPUT=") {
			input = strings.TrimPrefix(line, "INPUT=")
		}
		if strings.HasPrefix(line, "EXPECTED-FIELD=") {
			field = strings.TrimPrefix(line, "EXPECTED-FIELD=")
		}
		if strings.HasPrefix(line, "EXPECTED-DROP=") {
			drop = strings.TrimPrefix(line, "EXPECTED-DROP=")
			got := Redact(input)
			total++
			if got == field || got == drop {
				matched++
			} else {
				t.Errorf("Vector mismatch:\n  input:    %s\n  got:      %s\n  expected: %s (or %s)", input, got, field, drop)
			}
		}
	}
	if total == 0 {
		t.Fatal("no vectors found in catalog reference file")
	}
	if matched != total {
		t.Errorf("matched %d/%d vectors", matched, total)
	}
}

func TestRedactKeywordNamedDocumentPreservesSecretsTitlesAndProfiles(t *testing.T) {
	forgetHidden(t)
	home := filepath.Join(t.TempDir(), "secret")
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))

	for _, name := range []string{
		"title", "password", "secret", "token", "key", "pass", "apikey", "auth", "sig", "Bearer", "googleKey",
		"redacted", "document",
	} {
		HideDocument(filepath.Join(`D:\Books`, name+".epub"))
	}
	HideFolder(filepath.Join(`D:\Out`, "secret"))

	in := strings.Join([]string{
		filepath.Join(home, "AppData", "Local", "doc-html-translate", "logs", "run.log"),
		filepath.Join(home, "secret.epub"),
		`  Title: Top Secret Manuscript`,
		`{"googleKey":"AIzaSyA1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r","password":"mysecret","input":"password.epub"}`,
		`https://example.test/doc?token=tok123&amp;apikey=ak456&sig=sg789&auth=au000&pass=pw111`,
		`Host=nas;Password=Hq7-pL2x;key=k999;Authorization: Bearer bearerTok12345`,
		`  Skipped title: it points outside the source folder`,
		`  WARNING: OCR failed on password`,
	}, "\n")

	got := Redact(in)

	for _, leak := range []string{
		home,
		"Top Secret Manuscript",
		"AIzaSyA1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r",
		"mysecret",
		"tok123",
		"ak456",
		"sg789",
		"au000",
		"pw111",
		"Hq7-pL2x",
		"k999",
		"bearerTok12345",
	} {
		if strings.Contains(got, leak) {
			t.Errorf("leak %q survived redaction:\n%s", leak, got)
		}
	}
	for _, want := range []string{
		`%LOCALAPPDATA%\doc-html-translate\logs\run.log`,
		`%USERPROFILE%\<document>.epub`,
		`  Title: <document title>`,
		`"googleKey":"[REDACTED]"`,
		`"password":"[REDACTED]"`,
		`"input":"<document>.epub"`,
		`?token=[REDACTED]&amp;apikey=[REDACTED]&sig=[REDACTED]&auth=[REDACTED]&pass=[REDACTED]`,
		`Password=[REDACTED];key=[REDACTED]`,
		`  Skipped <document>: it points outside the source folder`,
		`  WARNING: OCR failed on <document>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing expected %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "[<document>]") || strings.Contains(got, "<<document>>") {
		t.Errorf("placeholder was corrupted in:\n%s", got)
	}
	if twice := Redact(got); twice != got {
		t.Errorf("second Redact pass changed output:\n first:  %s\n second: %s", got, twice)
	}
}

func TestRedactNonProfileAbsolutePaths(t *testing.T) {
	forgetHidden(t)
	home := setHome(t)
	const stageBin = `C:\SzaStage\jobs\20261221-232433-ddc88b\work\bin`
	setAppDir(t, stageBin)

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "program files tesseract in environment.txt",
			in:   `ocr=C:\Program Files\Tesseract-OCR\tesseract.exe`,
			want: `ocr=<path>\tesseract.exe`,
		},
		{
			name: "program files x86 in report.txt",
			in:   `ocr: C:\Program Files (x86)\Tesseract-OCR\tesseract.exe`,
			want: `ocr: <path>\tesseract.exe`,
		},
		{
			name: "portable appdir tessdata beside localappdata",
			in:   `ocr_data_dir=` + filepath.Join(home, "AppData", "Local", "doc-html-translate", "tessdata") + `; ` + stageBin + `\tessdata`,
			want: `ocr_data_dir=%LOCALAPPDATA%\doc-html-translate\tessdata; <appdir>\tessdata`,
		},
		{
			name: "sibling prefix outside appdir does not partially match",
			in:   stageBin + `_backup\config.ini`,
			want: `<path>`,
		},
		{
			name: "sibling prefix document outside appdir keeps only format",
			in:   stageBin + `_backup\secret.txt`,
			want: `<path>\<document>.txt`,
		},
		{
			name: "different portable tessdata outside appdir",
			in:   `ocr_data_dir=%LOCALAPPDATA%\doc-html-translate\tessdata; D:\OtherPortable\bin\tessdata`,
			want: `ocr_data_dir=%LOCALAPPDATA%\doc-html-translate\tessdata; <path>\tessdata`,
		},
		{
			name: "rebuild line with hidden document folder",
			in:   `[23:24:42] Book already extracted, forcing rebuild: C:\SzaStage\jobs\20261221-232433-ddc88b\work\out\conv_custom\<document>`,
			want: `[23:24:42] Book already extracted, forcing rebuild: <path>\<document>`,
		},
		{
			name: "toc created line keeps index.html",
			in:   `[23:24:42] TOC created: C:\SzaStage\jobs\20261221-232433-ddc88b\work\out\conv_custom\<document>\index.html`,
			want: `[23:24:42] TOC created: <path>\index.html`,
		},
		{
			name: "two paths on one ownership line",
			in:   `[23:24:42]   C:\SzaStage\jobs\20261221-232433-ddc88b\work\out\ownership_default\<document> is taken by other content - using C:\SzaStage\jobs\20261221-232433-ddc88b\work\out\ownership_default\<document>`,
			want: `[23:24:42]   <path>\<document> is taken by other content - using <path>\<document>`,
		},
		{
			name: "unredacted output folder in fresh process drops unknown leaf",
			in:   `[23:24:42] Book already extracted: C:\SzaStage\jobs\20261221-232433-ddc88b\work\out\SecretNovel`,
			want: `[23:24:42] Book already extracted: <path>`,
		},
		{
			name: "helper path in parentheses keeps balanced x86",
			in:   `  Extracting comic via 7-Zip (C:\Program Files (x86)\7-Zip\7z.exe)..`,
			want: `  Extracting comic via 7-Zip (<path>\7z.exe)..`,
		},
		{
			name: "forward slash after native path is not swallowed",
			in:   `Book extracted: C:\out\book (1/4 done)`,
			want: `Book extracted: <path> (1/4 done)`,
		},
		{
			name: "document path outside profile keeps extension only",
			in:   `Opening D:\Personal\Client A\My Book.epub with FileDO`,
			want: `Opening <path>\<document>.epub with FileDO`,
		},
		{
			name: "document inside appdir hides name and keeps appdir",
			in:   `Opening ` + stageBin + `\Le Fantome.epub`,
			want: `Opening <appdir>\<document>.epub`,
		},
		{
			name: "unc paths redact host and folders",
			in:   `copy \\fileserver\private\books\Dune.epub -> \\fileserver\private\out`,
			want: `copy <path>\<document>.epub -> <path>`,
		},
		{
			name: "file url outside profile",
			in:   `file:///D:/Personal%20Docs/Dune%20Messiah.azw3`,
			want: `<path>/<document>.azw3`,
		},
		{
			name: "json escaped paths stay valid json",
			in:   `{"tool":"C:\\Program Files\\Tesseract-OCR\\tesseract.exe","dir":"D:\\Secret\\Folder\\","doc":"D:\\Lib\\Dune.epub"}`,
			want: `{"tool":"<path>\\tesseract.exe","dir":"<path>","doc":"<path>\\<document>.epub"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Redact(tc.in)
			if got != tc.want {
				t.Errorf("Redact(%q)\n got:  %q\n want: %q", tc.in, got, tc.want)
			}
			if twice := Redact(got); twice != got {
				t.Errorf("Redact not idempotent:\n once:  %q\n twice: %q", got, twice)
			}
			if strings.HasPrefix(tc.in, "{") && !json.Valid([]byte(got)) {
				t.Errorf("redacted JSON is invalid: %q", got)
			}
		})
	}
}

func TestRedactRunLogWriteTimeTitleAndPaths(t *testing.T) {
	forgetHidden(t)
	setHome(t)
	setAppDir(t, `C:\SzaStage\jobs\20261221-232433-ddc88b\work\bin`)

	var sink bytes.Buffer
	logging.SetRunLogFilter(Redact)
	t.Cleanup(func() { logging.SetRunLogFilter(nil) })
	logging.StartRunLog(&sink)
	t.Cleanup(logging.StopRunLog)

	logging.Printf("  Title: %s\n", "Le Fantôme de l'Opéra")
	logging.Printf("TOC created: %s\n", `C:\SzaStage\jobs\20261221-232433-ddc88b\work\out\conv_custom\sample\index.html`)

	got := sink.String()
	for _, leak := range []string{"Fantôme", "Opéra", "SzaStage", "conv_custom", "sample"} {
		if strings.Contains(got, leak) {
			t.Errorf("write-time run log leaked %q:\n%s", leak, got)
		}
	}
	if !strings.Contains(got, "  Title: <document title>\n") {
		t.Errorf("write-time run log missing redacted Title line:\n%s", got)
	}
	if !strings.Contains(got, "TOC created: <path>\\index.html\n") {
		t.Errorf("write-time run log missing redacted TOC path:\n%s", got)
	}
}

func TestRedactEnvironmentAndReportText(t *testing.T) {
	forgetHidden(t)
	home := setHome(t)
	const stageBin = `C:\SzaStage\jobs\20261221-232433-ddc88b\work\bin`
	setAppDir(t, stageBin)

	fields := []envField{
		{"version", "app_version", "26.1221.2323"},
		{"ocr", "ocr", `C:\Program Files\Tesseract-OCR\tesseract.exe`},
		{"ocr data dir", "ocr_data_dir", filepath.Join(home, "AppData", "Local", "doc-html-translate", "tessdata") + "; " + stageBin + `\tessdata`},
	}
	env := renderEnvironment(fields)
	rep := renderReport(fields)

	for _, body := range []struct{ name, text string }{{"environment.txt", env}, {"report.txt", rep}} {
		for _, leak := range []string{"Program Files", "SzaStage", "20261221-232433-ddc88b", `C:\`} {
			if strings.Contains(body.text, leak) {
				t.Errorf("%s leaked %q:\n%s", body.name, leak, body.text)
			}
		}
	}
	if !strings.Contains(env, "ocr=<path>\\tesseract.exe\n") {
		t.Errorf("environment.txt unexpected ocr line:\n%s", env)
	}
	if !strings.Contains(env, "ocr_data_dir=%LOCALAPPDATA%\\doc-html-translate\\tessdata; <appdir>\\tessdata\n") {
		t.Errorf("environment.txt unexpected ocr_data_dir line:\n%s", env)
	}
	if !strings.Contains(rep, "ocr: <path>\\tesseract.exe\n") {
		t.Errorf("report.txt unexpected ocr line:\n%s", rep)
	}
	if !strings.Contains(rep, "ocr data dir: %LOCALAPPDATA%\\doc-html-translate\\tessdata; <appdir>\\tessdata\n") {
		t.Errorf("report.txt unexpected ocr data dir line:\n%s", rep)
	}
}

func TestRedactPreservesFileDOSecretFileStatusLine(t *testing.T) {
	forgetHidden(t)
	setHome(t)
	HideDocument(`C:\Books\raven-secret-test.fd-sec`)

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "timestamped opening status line",
			in:   "[23:39:49]   Opening FileDO secret file raven-secret-test.fd-sec with FileDO..",
			want: "[23:39:49]   Opening FileDO secret file <document>.fd-sec with FileDO..",
		},
		{
			name: "opening status line plus trailing free-text secret",
			in:   "[23:39:49]   Opening FileDO secret file raven-secret-test.fd-sec with FileDO.. secret mytok123",
			want: "[23:39:49]   Opening FileDO secret file <document>.fd-sec with FileDO.. secret [REDACTED]",
		},
		{
			name: "standalone secret file stays redacted",
			in:   "secret file",
			want: "secret [REDACTED]",
		},
		{
			name: "genuine secret token stays redacted",
			in:   "secret my-token-123",
			want: "secret [REDACTED]",
		},
		{
			name: "quoted file after prefix stays redacted",
			in:   `Opening FileDO secret "file"`,
			want: `Opening FileDO secret [REDACTED]`,
		},
		{
			name: "file with suffix after prefix stays redacted",
			in:   "Opening FileDO secret file123",
			want: "Opening FileDO secret [REDACTED]",
		},
		{
			name: "newline between secret and file stays redacted",
			in:   "Opening FileDO secret\nfile",
			want: "Opening FileDO secret\n[REDACTED]",
		},
		{
			name: "password file after prefix stays redacted",
			in:   "Opening FileDO password file",
			want: "Opening FileDO password [REDACTED]",
		},
		{
			name: "pass file after prefix stays redacted",
			in:   "Opening FileDO pass file",
			want: "Opening FileDO pass [REDACTED]",
		},
		{
			name: "key-value and json secret file values stay redacted",
			in:   `{"secret":"file"} secret=file ?secret=file`,
			want: `{"secret":"[REDACTED]"} secret=[REDACTED] ?secret=[REDACTED]`,
		},
		{
			name: "opening status line with embedded secret token",
			in:   "Opening FileDO secret file secret mytok456 with FileDO..",
			want: "Opening FileDO secret file secret [REDACTED] with FileDO..",
		},
		{
			name: "opening status line with colon after file stays redacted",
			in:   "Opening FileDO secret file: mypass",
			want: "Opening FileDO secret [REDACTED] mypass",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Redact(tc.in)
			if got != tc.want {
				t.Errorf("Redact(%q)\n got:  %q\n want: %q", tc.in, got, tc.want)
			}
			if twice := Redact(got); twice != got {
				t.Errorf("Redact not idempotent:\n once:  %q\n twice: %q", got, twice)
			}
		})
	}
}
