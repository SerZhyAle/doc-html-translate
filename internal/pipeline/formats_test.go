package pipeline

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/config"
	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fdsec"
)

func TestSupportsImageOCR(t *testing.T) {
	for _, ext := range []string{".epub", ".pdf", ".mobi", ".azw3", ".fb2", ".md", ".html", ".htm", ".cbz", ".cbr", ".cb7", ".cbt", ".png", ".webp", ".jxl"} {
		if !SupportsImageOCR(ext) {
			t.Errorf("%s can contain images", ext)
		}
	}
	for _, ext := range []string{".txt", ".rtf", ".bin"} {
		if SupportsImageOCR(ext) {
			t.Errorf("%s cannot contain images", ext)
		}
	}
}

func TestConvertible(t *testing.T) {
	for _, ext := range []string{".epub", ".pdf", ".txt", ".md", ".fb2", ".rtf", ".html", ".htm", ".mobi", ".azw3", ".png", ".jpg", ".cbz", ".cbr"} {
		if !Convertible(ext) {
			t.Errorf("%s is converted by build", ext)
		}
	}
	for _, ext := range []string{".docx", ".fd-sec", "", ".zip", ".exe"} {
		if Convertible(ext) {
			t.Errorf("%q is not converted by build", ext)
		}
	}
}

func TestKnownUnsupportedExtension(t *testing.T) {
	for _, ext := range []string{".docx", ".DOCX", ".xlsx", ".pptx", ".odt", ".zip", ".rar", ".7z", ".exe", ".dll", ".djvu", ".mp3", ".mp4", ".bin"} {
		if !KnownUnsupportedExtension(ext) {
			t.Errorf("KnownUnsupportedExtension(%q) = false, want true", ext)
		}
	}
	for _, ext := range []string{".epub", ".pdf", ".txt", ".md", ".fb2", ".rtf", ".html", ".htm", ".mobi", ".azw3", ".cbz", ".cbr", ".cb7", ".cbt", ".png", ".jpg", ".jxl", ".fd-sec", ".dat", ".log", ".ts", ""} {
		if KnownUnsupportedExtension(ext) {
			t.Errorf("KnownUnsupportedExtension(%q) = true, want false", ext)
		}
	}
	for ext := range knownUnsupportedExts {
		if Convertible(ext) || fdsec.IsContainer(ext) {
			t.Errorf("knownUnsupportedExts overlaps supported extension %q", ext)
		}
	}
}

func TestUnsupportedReason(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Known unsupported extensions are refused even when their bytes look like plain text.
	if reason, bad := UnsupportedReason(write("05-unsupported.docx", []byte("plain text inside docx"))); !bad || reason != ".docx" {
		t.Errorf("text-bearing .docx = (%q, %v), want (.docx, true)", reason, bad)
	}
	if reason, bad := UnsupportedReason(write("archive.zip", []byte("PK\x03\x04zip"))); !bad || reason != ".zip" {
		t.Errorf(".zip = (%q, %v), want (.zip, true)", reason, bad)
	}
	// Binary bytes under an unknown extension are refused by LooksBinary.
	if reason, bad := UnsupportedReason(write("mystery.dat", []byte("PK\x03\x04zip"))); !bad || reason == "" {
		t.Errorf("binary .dat = (%q, %v), want non-empty reason and true", reason, bad)
	}
	// Plain text under an unknown extension stays allowed.
	if reason, bad := UnsupportedReason(write("notes.dat", []byte("Plain text notes.\n"))); bad || reason != "" {
		t.Errorf("plain-text .dat = (%q, %v), want (\"\", false)", reason, bad)
	}
	// Binary bytes under .txt are refused by LooksBinary; plain and UTF-16 .txt stay allowed.
	if reason, bad := UnsupportedReason(write("photo.png.txt", []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0})); !bad || reason != "an image" {
		t.Errorf("PNG as .txt = (%q, %v), want (\"an image\", true)", reason, bad)
	}
	if reason, bad := UnsupportedReason(write("prog.exe.txt", []byte{'M', 'Z', 0x90, 0x00, 0x03, 0x00})); !bad || reason != "an executable" {
		t.Errorf("EXE as .txt = (%q, %v), want (\"an executable\", true)", reason, bad)
	}
	if reason, bad := UnsupportedReason(write("utf16bom.txt", []byte{0xFF, 0xFE, 'H', 0, 'i', 0})); bad || reason != "" {
		t.Errorf("UTF-16LE BOM .txt = (%q, %v), want (\"\", false)", reason, bad)
	}
	if reason, bad := UnsupportedReason(write("utf16nobom.txt", []byte{'H', 0, 'e', 0, 'l', 0, 'l', 0, 'o', 0})); bad || reason != "" {
		t.Errorf("BOM-less UTF-16LE .txt = (%q, %v), want (\"\", false)", reason, bad)
	}
	// Supported non-.txt formats and FileDO containers are never refused here.
	for _, name := range []string{"book.epub", "notes.txt", "secret.fd-sec"} {
		if reason, bad := UnsupportedReason(write(name, []byte("PK\x03\x04bytes"))); bad && name != "notes.txt" {
			t.Errorf("%s = (%q, %v), want (\"\", false)", name, reason, bad)
		} else if !bad && name == "notes.txt" {
			t.Errorf("ZIP as notes.txt = (%q, %v), want refusal", reason, bad)
		}
	}
}

func TestPipelineRefusesBinaryTxt(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"pdf.txt", []byte("%PDF-1.7\n%binary\n"), "a PDF"},
		{"epub.txt", []byte("PK\x03\x04rest"), "a ZIP archive"},
		{"exe.txt", []byte{'M', 'Z', 0x90, 0x00, 0x03, 0x00}, "an executable"},
		{"bin.txt", []byte{0x00, 0x01, 0x02, 0x00, 'x', 'y', 'z'}, "binary data"},
		{"png.txt", []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 1, 2}, "an image"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := filepath.Join(dir, tc.name)
			if err := os.WriteFile(in, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, "out-"+tc.name)
			code, err := NewRunner(config.Config{
				InputFile:    in,
				OutputFolder: out,
				NoOpen:       true,
				NoTranslate:  true,
			}).Run()
			if code != ExitParse {
				t.Errorf("exit code = %d, want %d (err=%v)", code, ExitParse, err)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want substring %q", err, tc.want)
			}
		})
	}

	// Plain text, UTF-16 BOM, and BOM-less UTF-16 .txt still convert with ExitOK.
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"utf16le-bom.txt", []byte{0xFF, 0xFE, 'H', 0, 'e', 0, 'l', 0, 'l', 0, 'o', 0}},
		{"utf16le-nobom.txt", []byte{'H', 0, 'e', 0, 'l', 0, 'l', 0, 'o', 0, ' ', 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := filepath.Join(dir, tc.name)
			if err := os.WriteFile(in, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, "out-"+tc.name)
			code, err := NewRunner(config.Config{
				InputFile:    in,
				OutputFolder: out,
				NoOpen:       true,
				NoTranslate:  true,
			}).Run()
			if code != ExitOK || err != nil {
				t.Errorf("valid %s failed: code=%d err=%v", tc.name, code, err)
			}
		})
	}
}

func TestPipelineMOBIProtected(t *testing.T) {
	// Minimal PalmDB ("BOOKMOBI") with a 24-byte Record 0 carrying "MOBI" magic and encryption=2.
	const hdrSize = 78
	const recEntrySize = 8
	rec0 := make([]byte, 24)
	binary.BigEndian.PutUint16(rec0[12:14], 2) // encrypted (DRM)
	copy(rec0[16:20], "MOBI")
	binary.BigEndian.PutUint32(rec0[20:24], 8)

	pdb := make([]byte, hdrSize+recEntrySize+len(rec0))
	copy(pdb[0:32], "DRMBook")
	copy(pdb[60:68], "BOOKMOBI")
	binary.BigEndian.PutUint16(pdb[76:78], 1)
	binary.BigEndian.PutUint32(pdb[hdrSize:hdrSize+4], hdrSize+recEntrySize)
	copy(pdb[hdrSize+recEntrySize:], rec0)

	dir := t.TempDir()
	for _, ext := range []string{".mobi", ".azw3"} {
		t.Run(ext, func(t *testing.T) {
			in := filepath.Join(dir, "protected"+ext)
			if err := os.WriteFile(in, pdb, 0o600); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, "out"+ext)
			code, err := NewRunner(config.Config{
				InputFile:    in,
				OutputFolder: out,
				NoOpen:       true,
				NoTranslate:  true,
			}).Run()
			if code != ExitParse {
				t.Fatalf("exit code = %d, want %d (err=%v)", code, ExitParse, err)
			}
			if !errors.Is(err, epub.ErrProtected) {
				t.Fatalf("err = %v, want errors.Is(epub.ErrProtected)", err)
			}
			if err.Error() != epub.ErrProtected.Error() {
				t.Fatalf("err = %q, want unwrapped %q", err.Error(), epub.ErrProtected.Error())
			}
			if entries, readErr := os.ReadDir(out); readErr != nil && !os.IsNotExist(readErr) {
				t.Fatalf("read output folder %s: %v", out, readErr)
			} else if len(entries) != 0 {
				t.Fatalf("expected empty/removed output folder %s, found %d entries", out, len(entries))
			}
		})
	}
}
