package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// removeSetup points the per-user tessdata folder at a temp root holding one downloaded pack, and
// returns that root so a test can prove the file came and went.
func removeSetup(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	// os.UserCacheDir reads these; the per-user tessdata folder lands under root.
	t.Setenv("XDG_CACHE_HOME", root)
	t.Setenv("LocalAppData", root)
	t.Setenv("HOME", root)
	dir := filepath.Join(root, "doc-html-translate", "tessdata")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rus.traineddata"), []byte("rus"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func postOCRRemove(t *testing.T, body string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	handleOCRRemove(rec, httptest.NewRequest(http.MethodPost, "/api/ocr-remove", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (body %s)", err, rec.Body.String())
	}
	return resp
}

// The removal endpoint is the download endpoint's inverse and answers with the same shape: a
// downloaded pack is deleted, while bundled, unknown and traversal codes are refused with a cause
// the page words itself and the file is left in place.
func TestHandleOCRRemoveDeletesDownloadedPack(t *testing.T) {
	root := removeSetup(t)
	pack := filepath.Join(root, "doc-html-translate", "tessdata", "rus.traineddata")

	resp := postOCRRemove(t, `{"lang":"rus","uiLang":"en"}`)
	if resp["ok"] != true {
		t.Fatalf("response = %v, want ok", resp)
	}
	if _, err := os.Stat(pack); !os.IsNotExist(err) {
		t.Errorf("the removed pack's file is still there (%v)", err)
	}
}

func TestHandleOCRRemoveRefusesBundledAndUnknown(t *testing.T) {
	// Every subtest points the per-user folder at a temp root: without this the handler would act
	// on the real machine's tessdata (the ocrdownload_test.go precedent).
	removeSetup(t)

	for _, tc := range []struct {
		body string
		lang string
		want string
	}{
		{`{"lang":"eng","uiLang":"de"}`, "eng", "bundled"},
		{`{"lang":"../../x","uiLang":"de"}`, "../../x", "lang"},
		{`{"lang":"xyz","uiLang":"de"}`, "xyz", "lang"},
	} {
		resp := postOCRRemove(t, tc.body)
		if resp["ok"] == true {
			t.Errorf("%s: response = %v, want a refusal", tc.lang, resp)
		}
		if resp["cause"] != tc.want {
			t.Errorf("%s: cause = %v, want %q", tc.lang, resp["cause"], tc.want)
		}
		if s, _ := resp["error"].(string); !strings.Contains(s, "keine OCR-Sprache") && tc.want == "lang" {
			t.Errorf("%s: error = %q, want a refusal in German", tc.lang, s)
		}
	}

	// A pack that is not installed is a "missing" answer, not a failure (removeSetup only installs rus).
	resp := postOCRRemove(t, `{"lang":"jpn","uiLang":"en"}`)
	if resp["ok"] == true || resp["cause"] != "missing" {
		t.Errorf("not-installed pack: response = %v, want ok:false cause:missing", resp)
	}
}
