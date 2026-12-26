package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/i18n"
)

func testNoSpaceCode() syscall.Errno {
	if runtime.GOOS == "windows" {
		return syscall.Errno(112)
	}
	return syscall.ENOSPC
}

func testDevNotExistCode() syscall.Errno {
	if runtime.GOOS == "windows" {
		return syscall.Errno(55)
	}
	return syscall.EIO
}

func TestComicFatalIOErrorReturnsExit2LocalizedNoCompletion(t *testing.T) {
	origExtract := comicExtractFn
	origLang := i18n.Language()
	t.Cleanup(func() {
		comicExtractFn = origExtract
		i18n.SetLanguage(origLang)
	})

	s := newPipelineSandbox(t)
	cbzPath := s.input("issue.cbz", "PK\x03\x04stub")
	outDir := s.outputDir(cbzPath)

	cases := []struct {
		name     string
		lang     string
		makeErr  func() error
		wantPart []string
		wantDisk string
	}{
		{
			name: "disk full en",
			lang: "en",
			makeErr: func() error {
				return fsutil.NewWriteIOError(outDir, &os.PathError{Op: "write", Path: outDir, Err: testNoSpaceCode()})
			},
			wantPart: []string{"full", "free space"},
			wantDisk: fsutil.FormatDiskAndPath(outDir),
		},
		{
			name: "disk full ru",
			lang: "ru",
			makeErr: func() error {
				return fsutil.NewWriteIOError(outDir, &os.PathError{Op: "write", Path: outDir, Err: testNoSpaceCode()})
			},
			wantPart: []string{"заполнен"},
			wantDisk: fsutil.FormatDiskAndPath(outDir),
		},
		{
			name: "source detached uk",
			lang: "uk",
			makeErr: func() error {
				return fsutil.NewReadIOError(cbzPath, &os.PathError{Op: "read", Path: cbzPath, Err: testDevNotExistCode()})
			},
			wantPart: []string{"диск підключено"},
			wantDisk: fsutil.FormatLocation(cbzPath),
		},
		{
			name: "write permission en",
			lang: "en",
			makeErr: func() error {
				return fsutil.NewWriteIOError(outDir, os.ErrPermission)
			},
			wantPart: []string{"cannot write output to", "permissions"},
			wantDisk: fsutil.FormatLocation(outDir),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i18n.SetLanguage(tc.lang)
			comicExtractFn = func(context.Context, string, string) (*epub.Book, error) {
				return nil, tc.makeErr()
			}
			code, err := s.run(s.config(cbzPath))
			if code != ExitIOError {
				t.Fatalf("code = %d, want ExitIOError (%d); err = %v", code, ExitIOError, err)
			}
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantDisk) {
				t.Errorf("err = %q, want disk/path %q", err.Error(), tc.wantDisk)
			}
			for _, part := range tc.wantPart {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("err = %q, want substring %q", err.Error(), part)
				}
			}
			var ioErr *fsutil.IOError
			if !errors.As(err, &ioErr) {
				t.Errorf("err %v must unwrap to *fsutil.IOError", err)
			}
			if rec := s.record(cbzPath); rec != nil {
				t.Fatalf("completion record written after fatal I/O error: %+v", rec)
			}
			if s.exists(filepath.Join(outDir, "index.html")) {
				t.Fatalf("index.html left behind after fatal I/O error in %s", outDir)
			}
			if s.exists(outDir) {
				t.Fatalf("created output dir %s was not cleaned up after fatal I/O error", outDir)
			}
		})
	}
}

func TestExtractFailedDistinguishesIOErrorFromParseAndCancel(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })
	i18n.SetLanguage("en")

	parseErr := errors.New("corrupt archive")
	code, err := extractFailed(context.Background(), parseErr)
	if code != ExitParse || !errors.Is(err, parseErr) {
		t.Fatalf("parse error = (%d, %v), want (%d, parseErr)", code, err, ExitParse)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code, _ = extractFailed(ctx, fsutil.NewReadIOError("x.cbz", testDevNotExistCode()))
	if code != ExitInterrupted {
		t.Fatalf("cancelled error code = %d, want %d", code, ExitInterrupted)
	}
}
