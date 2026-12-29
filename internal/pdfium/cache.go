package pdfium

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tetratelabs/wazero"
)

// The engine cache keeps PDFium compiled to machine code between runs (ticket D2HTML-0490): the
// compilation is about two seconds and 300 MB of heap, reading it back is a few milliseconds.
//
// The files are code this process will execute, so:
//   - they live in the user's own data folder, next to the settings;
//   - an elevated process does not touch them: a file any program of the user can write must not
//     run with administrator rights;
//   - each has a SHA-256 beside it, and one that does not match is deleted and compiled again.
//     wazero's own checksum covers the code but not the offsets it is entered by. This catches
//     damage; it is not a defence against the user's own account.
const (
	engineCacheDirName = "pdf-engine-cache"
	engineSealSuffix   = ".sha256"
	engineTempSuffix   = ".tmp"
	// maxEngineFiles bounds the cache: two engines for each of two program versions.
	maxEngineFiles = 4
	// engineTempMaxAge is when an unfinished write is surely nobody's any more.
	engineTempMaxAge = time.Hour
)

var processElevated = processElevatedOS

// engineCacheDir returns the cache folder, or "" when this process must not use one.
func engineCacheDir() string {
	if !fastEngineSupported || processElevated() {
		return "" // an interpreted engine has no machine code to keep
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "doc-html-translate", engineCacheDirName)
}

// openEngineCache returns the cache and its folder, or nil when there is none to use.
func openEngineCache() (wazero.CompilationCache, string) {
	dir := engineCacheDir()
	if dir == "" {
		return nil, ""
	}
	for _, f := range engineFiles(dir) {
		if !sealMatches(f.path) {
			removeEngineFile(f.path)
		}
	}
	cache, err := wazero.NewCompilationCacheWithDir(dir)
	if err != nil {
		return nil, ""
	}
	return cache, dir
}

// sealEngineCache records the checksum of every new engine file and drops the oldest files over
// the bound. It reports whether there was a new one. Best effort: a file left without a checksum is
// compiled again by the next run.
func sealEngineCache(dir string) (added bool) {
	files := engineFiles(dir)
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.After(files[j].modTime) })
	for i, f := range files {
		if i >= maxEngineFiles {
			removeEngineFile(f.path)
			continue
		}
		if _, err := os.Stat(f.path + engineSealSuffix); err == nil {
			continue
		}
		if sum, err := fileSum(f.path); err == nil {
			_ = os.WriteFile(f.path+engineSealSuffix, []byte(sum), 0o600)
			added = true
		}
	}
	return added
}

func discardEngineCache(dir string) {
	for _, f := range engineFiles(dir) {
		removeEngineFile(f.path)
	}
}

type engineFile struct {
	path    string
	modTime time.Time
}

// engineFiles lists the engine files of every wazero version (one subfolder each) and removes
// abandoned temporary files on the way.
func engineFiles(dir string) []engineFile {
	paths, err := filepath.Glob(filepath.Join(dir, "wazero-*", "*"))
	if err != nil {
		return nil
	}
	var out []engineFile
	for _, p := range paths {
		fi, err := os.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() || strings.HasSuffix(p, engineSealSuffix) {
			continue
		}
		if strings.HasSuffix(p, engineTempSuffix) {
			if time.Since(fi.ModTime()) > engineTempMaxAge {
				_ = os.Remove(p)
			}
			continue
		}
		out = append(out, engineFile{path: p, modTime: fi.ModTime()})
	}
	return out
}

func removeEngineFile(path string) {
	_ = os.Remove(path)
	_ = os.Remove(path + engineSealSuffix)
}

func sealMatches(path string) bool {
	want, err := os.ReadFile(path + engineSealSuffix)
	if err != nil {
		return false
	}
	got, err := fileSum(path)
	return err == nil && bytes.Equal(bytes.TrimSpace(want), []byte(got))
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
