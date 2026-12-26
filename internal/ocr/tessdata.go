package ocr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"doc-html-translate/internal/filedoengine"
	"doc-html-translate/internal/logging"
)

// copyPackFile is replaceable by tests and routes pack staging copies through FileDO.
var copyPackFile = filedoengine.CopyFile

// LangInfo describes a supported OCR language.
type LangInfo struct {
	Code string
	Name string
}

// Available is the catalog of languages the app offers for download. It is the shared
// catalog with the extension's ocr-lang.js LANGS - keep the two in sync (see docs/PARITY.md).
var Available = []LangInfo{
	{"eng", "English"},
	{"rus", "Русский"},
	{"ukr", "Українська"},
	{"jpn", "日本語"},
	{"jpn_vert", "日本語 (縦書き)"},
	{"deu", "Deutsch"},
	{"fra", "Français"},
	{"spa", "Español"},
	{"ita", "Italiano"},
	{"por", "Português"},
	{"pol", "Polski"},
	{"chi_sim", "中文 (简体)"},
	{"chi_tra", "中文 (繁體)"},
	{"kor", "한국어"},
}

// Bundled languages ship with the app so English OCR works offline out of the box.
// The eng.traineddata blob is not committed; every packaging path provisions it into
// <exe>/tessdata at build time through scripts/lib/tessdata.ps1 (the extension's vendored copy,
// or a download from cdnBase), refusing anything but packDigests["eng"]. Both sources are
// tessdata_fast 4.0.0, so the bundled data matches the extension's (see docs/PARITY.md).
var Bundled = []string{"eng"}

// tessdata_fast plain (non-gzipped) files via GitHub raw - no decompression needed.
// Pinned to the 4.0.0 tag so downloaded languages match the extension, which loads
// tessdata_fast 4.0.0 from tesseract.js's CDN (ocr-lang.js CDN_LANG_PATH). Both sides
// must reference the same tessdata version - see docs/PARITY.md ("OCR").
const cdnBase = "https://github.com/tesseract-ocr/tessdata_fast/raw/4.0.0"

// appDirName is the per-user folder the app keeps writable state in - the same name the
// translator's key fallback and the report store use under %LOCALAPPDATA%, so all of the app's
// per-user state sits in one place.
const appDirName = "doc-html-translate"

// userDataDir is where downloads go: a per-user folder that is writable in every build flavour.
// The packaged (MSIX/Store) install directory is read-only, so no pack can be written next to
// the executable there. On Windows os.UserCacheDir is %LOCALAPPDATA%, the translator's precedent.
// A variable so tests can point it at a temp folder.
var userDataDir = func() string {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, appDirName, "tessdata")
}

// bundledDataDir is <exe dir>/tessdata: where the build provisions eng and where earlier versions
// installed downloads. Read-only under MSIX, so the app only ever reads from it.
var bundledDataDir = func() string {
	if dir := runningExecutableDir(); dir != "" {
		return filepath.Join(dir, "tessdata")
	}
	return "tessdata"
}

// UserDataDir is the writable per-user tessdata folder Download installs into.
func UserDataDir() string { return userDataDir() }

// DataDirs lists the tessdata folders the app reads, in lookup order: per-user, then bundled.
func DataDirs() []string {
	user, bundled := userDataDir(), bundledDataDir()
	if filepath.Clean(user) == filepath.Clean(bundled) {
		return []string{user}
	}
	return []string{user, bundled}
}

// DataDirFor returns the one folder to hand Tesseract as --tessdata-dir for lang. Tesseract takes a
// single folder, so rus+eng cannot load when rus was downloaded into the per-user folder and eng is
// bundled next to the exe. A folder that already holds every pack is returned as is; only when both
// hold something is the bundled data copied into the per-user folder (once, a few MB), which then
// holds the union - the script check reads that union too, so it is staged whatever lang asks for.
//
// A failed copy matters only when lang needs the pack it was for. Then the bundled folder is used
// when it can serve lang alone, and otherwise the error names the pack and the cause: without it,
// --tessdata-dir was silently dropped and every image failed with an engine error naming neither.
func DataDirFor(lang string) (string, error) {
	user, bundled := userDataDir(), bundledDataDir()
	dir, failed := stageDataDir(user, bundled)
	if len(failed) == 0 || hasLangFile(dir, lang) {
		return dir, nil
	}
	if hasLangFile(bundled, lang) {
		return bundled, nil
	}
	var errs []error
	for _, code := range strings.Split(lang, "+") {
		if err, ok := failed[strings.TrimSpace(code)]; ok {
			errs = append(errs, fmt.Errorf("the %s language data could not be copied from %s into %s: %w",
				LangLabel(code), bundled, user, err))
		}
	}
	return dir, errors.Join(errs...)
}

// stageDataDir picks the folder DataDirFor starts from and stages the bundled packs into the
// per-user one when both hold something, returning each pack whose copy failed.
func stageDataDir(user, bundled string) (string, map[string]error) {
	userPacks := packsIn(user)
	if len(userPacks) == 0 {
		if len(packsIn(bundled)) > 0 {
			return bundled, nil
		}
		return user, nil
	}
	if filepath.Clean(user) == filepath.Clean(bundled) {
		return user, nil
	}
	have := make(map[string]bool, len(userPacks))
	for _, c := range userPacks {
		have[c] = true
	}
	var failed map[string]error
	for _, c := range packsIn(bundled) {
		if have[c] {
			continue
		}
		if err := copyInto(user, langFile(bundled, c)); err != nil {
			logging.RunLogf("OCR: could not stage %s into %s: %v\n", filepath.Base(langFile(bundled, c)), user, err)
			if failed == nil {
				failed = map[string]error{}
			}
			failed[c] = err
		}
	}
	return user, failed
}

func langFile(dir, code string) string { return filepath.Join(dir, code+".traineddata") }

// packsIn lists the language codes that have a traineddata file in dir.
func packsIn(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if code, ok := strings.CutSuffix(e.Name(), ".traineddata"); ok {
			out = append(out, code)
		}
	}
	return out
}

// copyInto copies src into dir under its own name, routing through FileDO first and
// falling back to a unique temp file and rename only on *filedoengine.FallbackErr
// (WINDOWS-FILE-ENGINE rule 16).
func copyInto(dir, src string) error {
	dst := filepath.Join(dir, filepath.Base(src))
	if st, err := os.Lstat(dst); err == nil && st.IsDir() {
		return fmt.Errorf("destination %s is a directory", dst)
	}
	if err := copyPackFile(context.Background(), src, dst); err == nil {
		return nil
	} else {
		var fb *filedoengine.FallbackErr
		if !errors.As(err, &fb) {
			return filedoengine.LocalizeOpErr(err)
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(dir, filepath.Base(src)+"-*.tmp")
	if err != nil {
		return err
	}
	_, err = io.Copy(tmp, in)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// Installed lists the language codes present in any tessdata folder the app reads.
func Installed() []string {
	seen := map[string]bool{}
	var out []string
	for _, dir := range DataDirs() {
		for _, c := range packsIn(dir) {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	sort.Strings(out)
	return out
}

// IsInstalled reports whether a language's data is present in any tessdata folder the app reads.
func IsInstalled(code string) bool {
	for _, dir := range DataDirs() {
		if _, err := os.Stat(langFile(dir, code)); err == nil {
			return true
		}
	}
	return false
}

// IsBundled reports whether a language's data ships with the app, so it never needs a download
// and never has a copy worth removing. Only these packs may sit in the read-only bundled folder.
func IsBundled(code string) bool {
	return slices.Contains(Bundled, code)
}

// CanRemove reports whether the GUI may offer removing a language's data: a catalogue pack that is
// not bundled and whose file is in the per-user folder - the one place Remove deletes from. A pack
// that lives only beside the exe (or is not installed at all) is never removable, so the bundled
// data staged into the per-user folder by DataDirFor is left alone: Tesseract reads that union.
func CanRemove(code string) bool {
	if IsBundled(code) || CheckLang(code) != nil {
		return false
	}
	if _, err := os.Stat(langFile(userDataDir(), code)); err != nil {
		return false
	}
	return true
}

// iso2tess maps the ISO-639-1 codes the app's -src flag takes to the catalog's Tesseract names.
// Only catalog languages are listed: a -src the catalog cannot read (nl, tr, ar, cs, hi..) derives
// no pack, because the advice to download it would then be refused by CheckLang.
var iso2tess = map[string]string{
	"en": "eng", "ru": "rus", "uk": "ukr", "de": "deu", "fr": "fra",
	"es": "spa", "it": "ita", "pt": "por", "pl": "pol", "ja": "jpn",
	"zh": "chi_sim", "ko": "kor",
}

// region2tess overrides the plain language mapping for the subtags that name a different
// catalogue pack: the traditional script and the regions that print it (zh-Hant, zh-TW,
// zh-HK, zh-MO) select chi_tra, whose data reads those forms - plain zh stays chi_sim,
// which is what the subtag-less code means in BCP-47. Consulted before the base-subtag
// fallback, so zh-TW is not folded back to zh.
var region2tess = map[string]string{
	"zh-hant": "chi_tra", "zh-tw": "chi_tra", "zh-hk": "chi_tra", "zh-mo": "chi_tra",
}

// TessLang derives the OCR language from a -src code (OCR-INVOCATION: derive from -src, else eng).
// A region subtag names the same pack as its language (pt-BR is por, zh-CN is chi_sim) except
// where the subtag names a script the base pack cannot read (zh-TW, zh-Hant are chi_tra), a
// catalog Tesseract name passes as is, and anything else - a language the catalog does not
// offer - gives eng, so the script check still gets its chance to correct it. A "+"-joined
// value keeps the parts that derive a pack.
func TessLang(code string) string {
	var out []string
	for _, part := range strings.Split(strings.ToLower(code), "+") {
		if t := catalogLang(strings.TrimSpace(part)); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return "eng"
	}
	return strings.Join(out, "+")
}

// catalogLang maps one code to its catalog pack, or "" when the catalog has none.
func catalogLang(code string) string {
	if t, ok := iso2tess[code]; ok {
		return t
	}
	norm := strings.ReplaceAll(code, "_", "-")
	if t, ok := region2tess[norm]; ok {
		return t
	}
	if base, _, ok := strings.Cut(norm, "-"); ok {
		if t, ok := iso2tess[base]; ok {
			return t
		}
	}
	if CheckLang(code) == nil {
		return code
	}
	return ""
}

// MissingAdvice says how to get the data for codes the engine cannot load. Only a catalog code is
// offered to -ocr-download, which refuses every other; a code outside the catalog is said to have
// no download here rather than sending the reader to a command that will fail.
func MissingAdvice(missing []string) string {
	const other = "choose another language with -ocr-lang (-ocr-langs lists them)"
	for _, code := range missing {
		if CheckLang(code) == nil {
			return fmt.Sprintf("Install it with -ocr-download %s, or %s", code, other)
		}
	}
	return "This app offers no download for it; install it into Tesseract's own data folder, or " + other
}

// ISOFor is the reverse of TessLang: the ISO-639-1 code that selects a Tesseract
// language, or "" when none maps to it. The GUI uses it to keep the OCR language
// following the -src language instead of duplicating the mapping in JavaScript.
func ISOFor(tess string) string {
	for iso, t := range iso2tess {
		if t == tess {
			return iso
		}
	}
	return ""
}

// LangName returns the display name for a code, or the code itself if unknown.
func LangName(code string) string {
	for _, l := range Available {
		if l.Code == code {
			return l.Name
		}
	}
	return code
}

// LangLabel renders a "+"-joined language string for a reader: each code keeps its
// traineddata name and gains the catalog's display name where there is one, so a line about
// "rus" also says Russian. The code stays first because it is what the user has to type back.
func LangLabel(lang string) string {
	codes := strings.Split(lang, "+")
	parts := make([]string, 0, len(codes))
	for _, c := range codes {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if name := LangName(c); name != c {
			c += " (" + name + ")"
		}
		parts = append(parts, c)
	}
	if len(parts) == 0 {
		return lang
	}
	return strings.Join(parts, " + ")
}
