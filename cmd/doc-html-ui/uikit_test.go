package main

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var vendoredUIKitFiles = []string{
	"tokens.css",
	"glyphs.css",
	"sza-uikit.css",
	"sza-uikit.js",
	"sza-uikit.mjs",
	"VERSION.json",
	"LICENSE.txt",
	"COVERAGE.md",
}

func TestUIKitRouteServesEmbeddedSet(t *testing.T) {
	srv, _ := guardedServer(t)

	for _, c := range []struct {
		path, ctype string
	}{
		{"/uikit/tokens.css", "text/css"},
		{"/uikit/glyphs.css", "text/css"},
		{"/uikit/sza-uikit.css", "text/css"},
		{"/uikit/sza-uikit.js", "text/javascript"},
		{"/uikit/sza-uikit.mjs", "text/javascript"},
		{"/uikit/VERSION.json", "application/json"},
		{"/uikit/LICENSE.txt", "text/plain"},
		{"/uikit/COVERAGE.md", "text/markdown"},
	} {
		resp, err := http.Get(srv.URL + c.path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(body) == 0 {
			t.Errorf("GET %s = %d (%d bytes)", c.path, resp.StatusCode, len(body))
			continue
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, c.ctype) {
			t.Errorf("GET %s Content-Type = %q, want prefix %q", c.path, ct, c.ctype)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
			resp.Header.Get("Referrer-Policy") != "no-referrer" ||
			resp.Header.Get("X-Frame-Options") != "DENY" {
			t.Errorf("GET %s lacks security headers", c.path)
		}
	}

	for _, p := range []string{"/uikit/", "/uikit/../ui.html", "/uikit/missing.css"} {
		resp, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("GET %s = 200, want refusal", p)
		}
	}

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/uikit/tokens.css", strings.NewReader("x"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Error("POST /uikit/tokens.css succeeded; want method not allowed")
	}
}

func TestUIKitVendoredMetadataAndCrossEditionIdentity(t *testing.T) {
	guiDir := "uikit"
	extDir := filepath.Join("..", "..", "extension", "src", "uikit")

	rawVer, err := os.ReadFile(filepath.Join(guiDir, "VERSION.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ver struct {
		Library           string `json:"library"`
		Version           string `json:"version"`
		TokenSource       string `json:"tokenSource"`
		GoverningContract string `json:"governingContract"`
	}
	if err := json.Unmarshal(rawVer, &ver); err != nil {
		t.Fatalf("VERSION.json invalid JSON: %v", err)
	}
	if ver.Library != "Sza.UiKit.Web" || ver.Version != "0.1.0" ||
		ver.TokenSource != "Sza.UiKit 0.3.0" || ver.GoverningContract != "PAGE-STYLE 3.15" {
		t.Fatalf("unexpected VERSION.json metadata: %+v", ver)
	}

	for _, name := range vendoredUIKitFiles {
		guiBytes, err := os.ReadFile(filepath.Join(guiDir, name))
		if err != nil {
			t.Fatalf("gui uikit/%s: %v", name, err)
		}
		extBytes, err := os.ReadFile(filepath.Join(extDir, name))
		if err != nil {
			t.Fatalf("ext uikit/%s: %v", name, err)
		}
		if sha256.Sum256(guiBytes) != sha256.Sum256(extBytes) {
			t.Errorf("uikit/%s differs between cmd/doc-html-ui and extension/src", name)
		}
		if strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".mjs") || strings.HasSuffix(name, ".css") {
			text := string(guiBytes)
			for _, bad := range []string{"eval(", "new Function(", "http://", "https://", "fetch("} {
				if strings.Contains(text, bad) {
					t.Errorf("uikit/%s contains forbidden pattern %q", name, bad)
				}
			}
		}
	}
}

func TestUIHTMLIntegratesUIKit(t *testing.T) {
	if !strings.Contains(uiHTML, `<html lang="en" translate="no" data-uk-profile="compact">`) {
		t.Error(`ui.html does not set translate="no" and data-uk-profile="compact" on <html>`)
	}
	tokIdx := strings.Index(uiHTML, `<link rel="stylesheet" href="/uikit/tokens.css">`)
	glyIdx := strings.Index(uiHTML, `<link rel="stylesheet" href="/uikit/glyphs.css">`)
	cssIdx := strings.Index(uiHTML, `<link rel="stylesheet" href="/uikit/sza-uikit.css">`)
	styleIdx := strings.Index(uiHTML, `<style>`)
	if tokIdx < 0 || glyIdx <= tokIdx || cssIdx <= glyIdx || styleIdx <= cssIdx {
		t.Error("ui.html stylesheet link order must be tokens.css < glyphs.css < sza-uikit.css < <style>")
	}
	i18nIdx := strings.Index(uiHTML, `<script src="/i18n.js"></script>`)
	helpIdx := strings.Index(uiHTML, `<script src="/help.js"></script>`)
	kitIdx := strings.Index(uiHTML, `<script src="/uikit/sza-uikit.js"></script>`)
	if i18nIdx < 0 || helpIdx <= i18nIdx || kitIdx <= helpIdx {
		t.Error("ui.html script order must keep /i18n.js first, then /help.js, then /uikit/sza-uikit.js")
	}
	for _, want := range []string{
		"--uk-scale: var(--s);",
		"syncUiKitStrings(lang);",
		"window.SzaUiKit.setTheme(themePref)",
		`html[data-uk-profile="ordinary"]`,
		`html[data-input="touch"]`,
		"uk-shell",
		"uk-rail",
		"uk-nav-row",
		"uk-page-header",
		"uk-group",
		"uk-row",
		"uk-check",
		"uk-checkbox",
		"uk-btn",
		"uk-btn-primary",
		"uk-btn-destructive",
		"<sza-dialog",
		"uk-dialog",
		"uk-answer-row",
		"uk-notice",
		"uk-notice-error",
		"uk-notice-info",
		"#F0F0F0",
		"#202020",
		"#0078D7",
		"#0067C0",
		"#B22222",
		"#FF8C82",
	} {
		if !strings.Contains(uiHTML, want) {
			t.Errorf("ui.html missing %q", want)
		}
	}
}
