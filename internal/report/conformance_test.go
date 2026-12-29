package report

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"doc-html-translate/internal/logging"
)

// catalogVector reads one DIAGNOSTIC-REPORT reference file. The catalog lives outside the
// repository, so without SZA_CONTRACTS_ROOT the test says why it did not run; with it, a
// missing or foreign file is a failure.
func catalogVector(t *testing.T, name string, into any) {
	t.Helper()
	root := os.Getenv("SZA_CONTRACTS_ROOT")
	if root == "" {
		t.Skip("SZA_CONTRACTS_ROOT is not set: the catalog vectors were not replayed")
	}
	data, err := os.ReadFile(filepath.Join(root, "diagnostic-report", "reference", name))
	if err != nil {
		t.Fatalf("catalog vector: %v", err)
	}
	var head struct{ Contract string }
	if err := json.Unmarshal(data, &head); err != nil || head.Contract != "DIAGNOSTIC-REPORT" {
		t.Fatalf("%s is not a DIAGNOSTIC-REPORT vector: %q, %v", name, head.Contract, err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
}

// writtenToRunLog returns what the run log stores when input arrives one line per write.
func writtenToRunLog(input string) string {
	var sink bytes.Buffer
	capped := CapRunLog(&sink)
	logging.SetRunLogFilter(RunLogFilter())
	logging.StartRunLog(capped)
	defer func() {
		logging.StopRunLog()
		logging.SetRunLogFilter(nil)
	}()
	for _, line := range strings.SplitAfter(input+"\n", "\n") {
		if line != "" {
			logging.RunLogf("%s", line)
		}
	}
	capped.Finish()
	return sink.String()
}

// exportedLog builds an archive over one stored run log and returns that log as packed.
func exportedLog(t *testing.T, stored string) string {
	t.Helper()
	if err := os.MkdirAll(LogsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := RunLogPath(time.Date(2026, 12, 27, 10, 15, 0, 0, time.UTC), 1)
	if err := os.WriteFile(logPath, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	path, _, err := Build(buildOpts())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	packed, ok := entries(t, path)["logs/"+filepath.Base(logPath)]
	if !ok {
		t.Fatal("the archive holds no session log")
	}
	return packed
}

func TestCatalogRedactionLines(t *testing.T) {
	var vector struct {
		Cases []struct {
			ID, Input     string
			Secrets, Keep []string
		}
	}
	catalogVector(t, "redaction-lines.json", &vector)
	if len(vector.Cases) == 0 {
		t.Fatal("no redaction cases")
	}
	forgetHidden(t)
	setHome(t)
	setAppDir(t, `C:\SzaStage\work\bin`)

	for _, c := range vector.Cases {
		t.Run(c.ID, func(t *testing.T) {
			stored := writtenToRunLog(c.Input)
			for stage, got := range map[string]string{
				"redact":            Redact(c.Input),
				"split run log":     stored,
				"export of the log": exportedLog(t, stored),
				"export of raw log": exportedLog(t, c.Input),
			} {
				for _, secret := range c.Secrets {
					if strings.Contains(got, secret) {
						t.Errorf("%s: secret %q survived in %q", stage, secret, got)
					}
				}
				end := strings.TrimSpace(got)
				droppedWhole := len(c.Secrets) > 0 && (strings.HasSuffix(end, "[REDACTED]") || strings.HasPrefix(end, "[Diag]"))
				for _, keep := range c.Keep {
					if !droppedWhole && !strings.Contains(got, keep) {
						t.Errorf("%s: %q was lost from %q", stage, keep, got)
					}
				}
			}
		})
	}
}

// The product has no environment.txt reader, so the vector's readerCases have nothing to bind.
func TestCatalogEnvironmentLines(t *testing.T) {
	var vector struct {
		LinePattern       string
		ForbiddenPatterns []string
	}
	catalogVector(t, "environment-text.json", &vector)
	if vector.LinePattern == "" || len(vector.ForbiddenPatterns) == 0 {
		t.Fatal("no producer rules")
	}
	setHome(t)

	hostile := renderEnvironment([]envField{
		{"ocr", "ocr", `C:\Users\jdoe\AppData\Local\Programs\Tesseract-OCR\tesseract.exe`},
		{"ocr data dir", "ocr_data_dir", `C:/Users/jdoe/tessdata; /data/user/0/com.example.product/files`},
	})
	line := regexp.MustCompile(vector.LinePattern)
	for _, env := range []string{Environment("26.1227.1015", false) + leftOutLine(3), hostile} {
		for _, got := range strings.Split(strings.TrimSuffix(env, "\n"), "\n") {
			if !line.MatchString(got) {
				t.Errorf("line %q does not match %s", got, vector.LinePattern)
			}
			for _, forbidden := range vector.ForbiddenPatterns {
				if regexp.MustCompile(forbidden).MatchString(got) {
					t.Errorf("line %q matches the forbidden %s", got, forbidden)
				}
			}
		}
	}
}

func TestCatalogArchiveLayout(t *testing.T) {
	var vector struct {
		NamePattern              string
		ValidNames, InvalidNames []string
		RequiredAnyOf            []string
		Markers                  []struct{ ID, Pattern, Sample string }
	}
	catalogVector(t, "archive-layout.json", &vector)
	if vector.NamePattern == "" || len(vector.RequiredAnyOf) == 0 {
		t.Fatal("no layout rules")
	}
	setHome(t)

	name := regexp.MustCompile(vector.NamePattern)
	at := time.Date(2026, 12, 27, 10, 15, 0, 0, time.UTC)
	for _, n := range append([]string{archiveName("", at), archiveName("26.1227.1015", at)}, vector.ValidNames...) {
		if !name.MatchString(n) {
			t.Errorf("name %q does not match %s", n, vector.NamePattern)
		}
	}
	for _, n := range vector.InvalidNames {
		if name.MatchString(n) {
			t.Errorf("invalid name %q matches %s", n, vector.NamePattern)
		}
	}

	exportedLog(t, "[10:15:00] started\n")
	path, _, err := Build(buildOpts())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !name.MatchString(filepath.Base(path)) {
		t.Errorf("built name %q does not match %s", filepath.Base(path), vector.NamePattern)
	}
	packed := entries(t, path)
	required := false
	for _, n := range vector.RequiredAnyOf {
		if _, ok := packed[n]; ok {
			required = true
		}
	}
	if !required {
		t.Errorf("none of %v at the archive root", vector.RequiredAnyOf)
	}

	var compacted bytes.Buffer
	capped := CapRunLog(&compacted)
	capped.headLeft = 0
	_, _ = capped.Write(make([]byte, runLogTailBytes+1))
	capped.Finish()
	written := map[string]string{"compacted": compacted.String(), "omitted": omittedMarker(20971520)}
	checked := 0
	for _, m := range vector.Markers {
		line, ok := written[m.ID]
		if !ok {
			continue // redaction-timeout: the redactor has no time budget and writes no such marker
		}
		checked++
		got := strings.TrimSuffix(Redact(line), "\n")
		if !regexp.MustCompile(m.Pattern).MatchString(got) {
			t.Errorf("%s marker %q does not match %s", m.ID, got, m.Pattern)
		}
	}
	if checked != len(written) {
		t.Errorf("checked %d of %d markers the product writes", checked, len(written))
	}
}

// Shapes beside the catalog's: what a quoted or multi-line secret leaves behind, and what stays.
func TestRedactMultilineAndQuotedSecrets(t *testing.T) {
	setHome(t)

	for in, want := range map[string]string{
		`password="hunter two 9x" retry=0`:       `password="[REDACTED]" retry=0`,
		`password='hunter two 9x' retry=0`:       `password='[REDACTED]' retry=0`,
		`password="hunter two 9x`:                `password="[REDACTED]"`,
		`Password "hunter two 9x" retry=0`:       `Password [REDACTED] retry=0`,
		`msg="password=\"hunter two\" x"`:        `msg="password=\"[REDACTED]\" x"`,
		`{"pairingCode":731904,"n":1}`:           `{"pairingCode":"[REDACTED]","n":1}`,
		`{"oldCertFingerprint":"AB 12","n":1}`:   `{"oldCertFingerprint":"[REDACTED]","n":1}`,
		`file:///C:/Users/jdoe/Videos/a.mp4`:     `%USERPROFILE%/Videos/a.mp4`,
		`file:///data/user/0/com.example/x.db`:   `file://<path>/x.db`,
		`ftp://o'brien:Qz81xw@host/a`:            `ftp://[REDACTED]@host/a`,
		`open C:\Users\jdoe\Books\Dune.epub`:     `open %USERPROFILE%\Books\<document>.epub`,
		"-----BEGIN RSA PRIVATE KEY-----\nabc\n": "[REDACTED]\n",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q)\n got:  %q\n want: %q", in, got, want)
		}
		if got := Redact(want); got != want {
			t.Errorf("second pass changed %q to %q", want, got)
		}
	}
}

func TestRunLogFilterPrivateKeyBlocks(t *testing.T) {
	setHome(t)

	filter := RunLogFilter()
	var got strings.Builder
	for _, line := range []string{
		"a -----BEGIN PRIVATE KEY----- body -----END PRIVATE KEY----- b\n",
		"between\n",
		"-----BEGIN PRIVATE KEY-----\n",
		"body\n",
		"-----END PRIVATE KEY----- tail\n",
		"after\n",
	} {
		got.WriteString(filter(line))
	}
	if want := "a [REDACTED] b\nbetween\n[REDACTED]\n tail\nafter\n"; got.String() != want {
		t.Errorf("filtered = %q, want %q", got.String(), want)
	}

	// A block that never ends does not silence the log for good.
	filter("-----BEGIN PRIVATE KEY-----\n")
	for i := 1; i < maxOpenKeyWrites; i++ {
		if out := filter("body\n"); out != "" {
			t.Fatalf("write %d of an open block reached the log: %q", i, out)
		}
	}
	if out := filter("back\n"); out != "back\n" {
		t.Errorf("after the bound the log got %q", out)
	}
}
