package ocr

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// packFixture is the body the test server serves for rus, with its digest pinned in place of the
// real one - the download path is under test, not the upstream bytes.
var packFixture = []byte(strings.Repeat("fake traineddata ", 4096))

// dataDirs points both tessdata layers at fresh temp folders for one test.
func dataDirs(t *testing.T) (user, bundled string) {
	t.Helper()
	root := t.TempDir()
	user, bundled = filepath.Join(root, "user", "tessdata"), filepath.Join(root, "exe", "tessdata")
	savedUser, savedBundled := userDataDir, bundledDataDir
	userDataDir = func() string { return user }
	bundledDataDir = func() string { return bundled }
	t.Cleanup(func() { userDataDir, bundledDataDir = savedUser, savedBundled })
	return user, bundled
}

// packServer serves body for every request and pins rus to fixture's digest. It returns a counter
// of the requests it saw.
func packServer(t *testing.T, body []byte, handler http.HandlerFunc) *atomic.Int32 {
	t.Helper()
	var hits atomic.Int32
	if handler == nil {
		handler = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)

	sum := sha256.Sum256(packFixture)
	savedBase, savedClient, savedDigests := downloadBase, downloadClient, packDigests
	downloadBase, downloadClient = srv.URL, srv.Client()
	packDigests = map[string]packDigest{"rus": {int64(len(packFixture)), hex.EncodeToString(sum[:])}}
	t.Cleanup(func() { downloadBase, downloadClient, packDigests = savedBase, savedClient, savedDigests })
	return &hits
}

// listTree names every file under root, so a test can say "nothing was written" exactly.
func listTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func TestEveryCataloguePackHasADigest(t *testing.T) {
	for _, l := range Available {
		d, ok := packDigests[l.Code]
		if !ok || d.size <= 0 || len(d.sha256) != 64 {
			t.Errorf("%s: no usable pinned digest (%+v)", l.Code, d)
		}
		if got := PackSize(l.Code); got != d.size {
			t.Errorf("PackSize(%q) = %d, want %d", l.Code, got, d.size)
		}
	}
	if got := PackSize("unknown_code"); got != 0 {
		t.Errorf("PackSize(unknown_code) = %d, want 0", got)
	}
}

// Done criterion 1: the code is a URL path and a file name, so a code outside the catalogue must
// be refused before anything reaches the network or the disk.
func TestDownloadRefusesTraversalCode(t *testing.T) {
	user, _ := dataDirs(t)
	hits := packServer(t, packFixture, nil)
	root := filepath.Dir(filepath.Dir(user))

	for _, code := range []string{"../../x", "..\\..\\x", "rus/../../x", "x", ""} {
		err := Download(code)
		if !errors.Is(err, ErrUnknownLang) {
			t.Errorf("Download(%q) = %v, want ErrUnknownLang", code, err)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("a refused code reached the server %d times", hits.Load())
	}
	if files := listTree(t, root); len(files) != 0 {
		t.Errorf("a refused code wrote files: %v", files)
	}
}

// Done criterion 2: two simultaneous requests for one pack end with one valid pack and no temp
// file; the second waits for the first and finds the pack installed.
func TestConcurrentDownloadsInstallOnePack(t *testing.T) {
	user, _ := dataDirs(t)
	hits := packServer(t, packFixture, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(50 * time.Millisecond) // keep the first transfer open while the second arrives
		_, _ = w.Write(packFixture)
	})

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = Download("rus")
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("download %d: %v", i, err)
		}
	}
	if err := verifyPack(langFile(user, "rus"), packDigests["rus"]); err != nil {
		t.Errorf("installed pack does not verify: %v", err)
	}
	if files := listTree(t, user); len(files) != 1 {
		t.Errorf("want exactly the pack in the folder, got %v", files)
	}
	if hits.Load() != 1 {
		t.Errorf("server hit %d times, want 1 - the second request should find the pack installed", hits.Load())
	}
}

// APP-BEHAVIOUR rule 3: the GUI shows real progress and can cancel. Progress ends at the pack's
// size, and a cancel mid-transfer returns the context's error and leaves nothing behind.
func TestDownloadContextReportsProgressAndCancels(t *testing.T) {
	t.Run("progress", func(t *testing.T) {
		dataDirs(t)
		packServer(t, packFixture, nil)
		var last, total int64
		err := DownloadContext(context.Background(), "rus", func(done, all int64) { last, total = done, all })
		if err != nil {
			t.Fatal(err)
		}
		if last != int64(len(packFixture)) || total != int64(len(packFixture)) {
			t.Errorf("last progress = %d of %d, want %d of %d", last, total, len(packFixture), len(packFixture))
		}
	})
	t.Run("cancel", func(t *testing.T) {
		user, _ := dataDirs(t)
		ctx, cancel := context.WithCancel(context.Background())
		packServer(t, nil, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(packFixture[:1024])
			w.(http.Flusher).Flush()
			cancel()
			time.Sleep(200 * time.Millisecond)
			_, _ = w.Write(packFixture[1024:])
		})
		err := DownloadContext(ctx, "rus", nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("DownloadContext = %v, want context.Canceled", err)
		}
		if files := listTree(t, user); len(files) != 0 {
			t.Errorf("a cancelled download left files behind: %v", files)
		}
	})
}

func TestDownloadRefusesChecksumMismatch(t *testing.T) {
	user, _ := dataDirs(t)
	altered := append([]byte(nil), packFixture...)
	altered[100] ^= 0xff
	packServer(t, altered, nil)

	if err := Download("rus"); !errors.Is(err, ErrPackMismatch) {
		t.Fatalf("Download = %v, want ErrPackMismatch", err)
	}
	if files := listTree(t, user); len(files) != 0 {
		t.Errorf("a refused pack left files behind: %v", files)
	}
}

func TestDownloadRefusesOversizeBody(t *testing.T) {
	for name, chunked := range map[string]bool{"with length": false, "chunked": true} {
		t.Run(name, func(t *testing.T) {
			user, _ := dataDirs(t)
			big := append(append([]byte(nil), packFixture...), make([]byte, 1<<20)...)
			packServer(t, big, func(w http.ResponseWriter, _ *http.Request) {
				if chunked {
					w.(http.Flusher).Flush() // no Content-Length: the bound has to hold while reading
				}
				_, _ = w.Write(big)
			})
			if err := Download("rus"); !errors.Is(err, ErrPackMismatch) {
				t.Fatalf("Download = %v, want ErrPackMismatch", err)
			}
			if files := listTree(t, user); len(files) != 0 {
				t.Errorf("an oversize body left files behind: %v", files)
			}
		})
	}
}

// A pack another process finished installing is accepted without a second transfer.
func TestDownloadAcceptsAnInstalledVerifiedPack(t *testing.T) {
	user, _ := dataDirs(t)
	hits := packServer(t, packFixture, nil)
	if err := os.MkdirAll(user, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(langFile(user, "rus"), packFixture, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Download("rus"); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 0 {
		t.Errorf("an installed, verified pack was downloaded again")
	}
}

func TestDownloadRemovesOnlyStaleTemps(t *testing.T) {
	user, _ := dataDirs(t)
	packServer(t, packFixture, nil)
	if err := os.MkdirAll(user, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(user, "deu.traineddata-123.tmp")
	live := filepath.Join(user, "deu.traineddata-456.tmp")
	for _, p := range []string{stale, live} {
		if err := os.WriteFile(p, []byte("partial"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * staleTmpAge)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	if err := Download("rus"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("a day-old temp file was not cleaned up")
	}
	if _, err := os.Stat(live); err != nil {
		t.Error("a young temp file - possibly another process's transfer - was removed")
	}
}

// The per-user folder is looked up first and the bundled one still counts; when the requested
// languages are split across the two, Tesseract gets one folder that holds both.
func TestLayeredDataDirs(t *testing.T) {
	user, bundled := dataDirs(t)
	if err := os.MkdirAll(bundled, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(langFile(bundled, "eng"), []byte("eng data"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := DataDirs(); len(got) != 2 || got[0] != user || got[1] != bundled {
		t.Errorf("DataDirs = %v, want [user bundled]", got)
	}
	// Only bundled data: an existing install keeps working from next to the exe, nothing copied.
	if got, err := DataDirFor("eng"); err != nil || got != bundled {
		t.Errorf("DataDirFor with only bundled data = %q (%v), want %q", got, err, bundled)
	}
	if _, err := os.Stat(user); !os.IsNotExist(err) {
		t.Error("the per-user folder was created although nothing needed it")
	}

	if err := os.MkdirAll(user, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(langFile(user, "rus"), []byte("rus data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(Installed(), ","); got != "eng,rus" {
		t.Errorf("Installed = %q, want eng,rus", got)
	}
	if !IsInstalled("eng") || !IsInstalled("rus") || IsInstalled("deu") {
		t.Error("IsInstalled does not see both layers")
	}
	dir, err := DataDirFor("rus+eng")
	if err != nil || dir != user || !hasLangFile(dir, "rus+eng") {
		t.Errorf("DataDirFor = %q (%v), want the per-user folder holding rus+eng", dir, err)
	}
	if files := listTree(t, user); len(files) != 2 {
		t.Errorf("staging left extra files: %v", files)
	}
}

func TestDownloadErrorsAreLocalized(t *testing.T) {
	err := CheckLang("xx")
	if got := ErrorText(err, "ru"); !strings.Contains(got, "не язык OCR") {
		t.Errorf("ru text = %q", got)
	}
	if got := ErrorText(err, "en"); !strings.Contains(got, `"xx" is not an OCR language`) || !strings.Contains(got, "rus") {
		t.Errorf("en text = %q", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Ticket D2HTML-0401: an expired or not-yet-valid certificate (such as from a wrong system clock)
// adds a hint to check the computer's date and time, while keeping the original error wrapped.
// Other transport or certificate errors keep the plain message.
func TestDownloadExpiredCertificateMentionsClock(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantHint bool
	}{
		{
			name: "expired cert",
			err: &url.Error{
				Op:  "Get",
				URL: "https://example.invalid/rus.traineddata",
				Err: &tls.CertificateVerificationError{
					Err: x509.CertificateInvalidError{Reason: x509.Expired, Detail: "current time is outside valid range"},
				},
			},
			wantHint: true,
		},
		{
			name: "other cert error",
			err: &url.Error{
				Op:  "Get",
				URL: "https://example.invalid/rus.traineddata",
				Err: &tls.CertificateVerificationError{
					Err: x509.CertificateInvalidError{Reason: x509.IncompatibleUsage},
				},
			},
			wantHint: false,
		},
		{
			name:     "network error",
			err:      fmt.Errorf("dial tcp: connection refused"),
			wantHint: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDirs(t)
			savedClient, savedDigests := downloadClient, packDigests
			downloadClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, tc.err
			})}
			packDigests = map[string]packDigest{"rus": {10, strings.Repeat("a", 64)}}
			t.Cleanup(func() { downloadClient, packDigests = savedClient, savedDigests })

			err := Download("rus")
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			en := ErrorText(err, "en")
			ru := ErrorText(err, "ru")
			uk := ErrorText(err, "uk")
			if tc.wantHint {
				if !strings.Contains(en, "date and time") {
					t.Errorf("en message missing clock hint: %q", en)
				}
				if !strings.Contains(ru, "дату и время") {
					t.Errorf("ru message missing clock hint: %q", ru)
				}
				if !strings.Contains(uk, "дату й час") {
					t.Errorf("uk message missing clock hint: %q", uk)
				}
				var certErr x509.CertificateInvalidError
				if !errors.As(err, &certErr) || certErr.Reason != x509.Expired {
					t.Errorf("wrapped error lost x509.CertificateInvalidError: %v", err)
				}
			} else {
				if strings.Contains(en, "date and time") {
					t.Errorf("unexpected clock hint in en message: %q", en)
				}
			}
		})
	}
}

// Ticket E0147: `ocr download` answers whether it made a request. With the verified pack in the per-user folder the
// answer is "no" and the transport is never touched: the server fails the test on any request.
func TestEnsureInstalledFetchesNothingWhenThePackIsThere(t *testing.T) {
	user, _ := dataDirs(t)
	hits := packServer(t, packFixture, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("an installed, verified pack reached the network")
		http.Error(w, "must not be asked", http.StatusInternalServerError)
	})
	if err := os.MkdirAll(user, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(langFile(user, "rus"), packFixture, 0o644); err != nil {
		t.Fatal(err)
	}
	fetched, err := EnsureInstalled(context.Background(), "rus", nil)
	if err != nil {
		t.Fatal(err)
	}
	if fetched || hits.Load() != 0 {
		t.Errorf("fetched = %v after %d requests, want false after none", fetched, hits.Load())
	}
	if files := listTree(t, user); len(files) != 1 {
		t.Errorf("want exactly the pack that was there, got %v", files)
	}
}

// With no pack the answer is "yes", after exactly one request, and the second call finds the pack and asks nobody.
func TestEnsureInstalledFetchesOnceAndSaysSo(t *testing.T) {
	user, _ := dataDirs(t)
	hits := packServer(t, packFixture, nil)

	fetched, err := EnsureInstalled(context.Background(), "rus", nil)
	if err != nil || !fetched {
		t.Fatalf("first call: fetched = %v, err = %v, want true and nil", fetched, err)
	}
	if err := verifyPack(langFile(user, "rus"), packDigests["rus"]); err != nil {
		t.Errorf("installed pack does not verify: %v", err)
	}
	fetched, err = EnsureInstalled(context.Background(), "rus", nil)
	if err != nil || fetched {
		t.Errorf("second call: fetched = %v, err = %v, want false and nil", fetched, err)
	}
	if hits.Load() != 1 {
		t.Errorf("requests = %d, want 1", hits.Load())
	}
}

// A code outside the catalogue is refused with the catalogue's own error and nothing was fetched.
func TestEnsureInstalledRefusesAnUnknownCode(t *testing.T) {
	dataDirs(t)
	hits := packServer(t, packFixture, nil)
	fetched, err := EnsureInstalled(context.Background(), "../../x", nil)
	if !errors.Is(err, ErrUnknownLang) || fetched || hits.Load() != 0 {
		t.Errorf("fetched = %v, err = %v, requests = %d, want false, ErrUnknownLang, 0", fetched, err, hits.Load())
	}
}

// Done criterion: Remove deletes a downloaded catalogue pack and only that - a bundled pack and the
// copy of it DataDirFor stages into the per-user folder are refused and left in place.
func TestRemoveDeletesDownloadedPack(t *testing.T) {
	user, _ := dataDirs(t)
	if err := os.MkdirAll(user, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(langFile(user, "rus"), []byte("rus"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !CanRemove("rus") {
		t.Error("CanRemove(rus) = false with the pack in the per-user folder")
	}
	if err := Remove("rus"); err != nil {
		t.Fatalf("Remove(rus) = %v", err)
	}
	if _, err := os.Stat(langFile(user, "rus")); !os.IsNotExist(err) {
		t.Errorf("the removed pack's file is still there (%v)", err)
	}
	if CanRemove("rus") {
		t.Error("CanRemove(rus) = true after removal")
	}
	if got := IsInstalled("rus"); got {
		t.Errorf("IsInstalled(rus) = %v after removal", got)
	}
}

// Done criterion: bundled eng and traversal/unknown codes are refused, and nothing is written.
func TestRemoveRefusesBundledAndUnknown(t *testing.T) {
	user, bundled := dataDirs(t)
	for _, dir := range []string{user, bundled} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The bundled pack staged into the per-user folder by DataDirFor must survive a removal request.
	if err := os.WriteFile(langFile(bundled, "eng"), []byte("eng"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(langFile(user, "eng"), []byte("staged eng"), 0o644); err != nil {
		t.Fatal(err)
	}

	if !IsBundled("eng") || IsBundled("rus") {
		t.Errorf("IsBundled(eng) = %v, IsBundled(rus) = %v, want true, false", IsBundled("eng"), IsBundled("rus"))
	}
	err := Remove("eng")
	if !errors.Is(err, ErrBundledLang) {
		t.Errorf("Remove(eng) = %v, want ErrBundledLang", err)
	}
	if got := ErrorText(err, "en"); !strings.Contains(got, "cannot be removed") {
		t.Errorf("ErrorText of a bundled refusal = %q", got)
	}
	for _, code := range []string{"../../x", "..\\..\\x", "x", "", "script/Cyrillic"} {
		if err := Remove(code); !errors.Is(err, ErrUnknownLang) {
			t.Errorf("Remove(%q) = %v, want ErrUnknownLang", code, err)
		}
	}
	for _, p := range []string{langFile(user, "eng"), langFile(bundled, "eng")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s did not survive the refusals: %v", p, err)
		}
	}
}

// CanRemove answers for the per-user folder only: a pack beside the exe is installed but never
// removable, and an unknown code never qualifies even with a file in place.
func TestCanRemoveOnlyUserDirPacks(t *testing.T) {
	user, bundled := dataDirs(t)
	for _, dir := range []string{user, bundled} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(langFile(bundled, "rus"), []byte("rus"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsInstalled("rus") && CanRemove("rus") {
		t.Error("CanRemove(rus) = true for a pack that lives only beside the exe")
	}
	if err := os.WriteFile(langFile(user, "rus"), []byte("rus"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !CanRemove("rus") {
		t.Error("CanRemove(rus) = false with the pack in the per-user folder")
	}
	if CanRemove("../../x") || CanRemove("xyz") || CanRemove("") {
		t.Error("CanRemove accepts a non-catalogue code")
	}
}
