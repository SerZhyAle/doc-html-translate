package pipeline

import (
	"os"
	"path/filepath"
	"testing"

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
	// Supported formats and FileDO containers are never refused here.
	for _, name := range []string{"book.epub", "notes.txt", "secret.fd-sec"} {
		if reason, bad := UnsupportedReason(write(name, []byte("PK\x03\x04bytes"))); bad || reason != "" {
			t.Errorf("%s = (%q, %v), want (\"\", false)", name, reason, bad)
		}
	}
}
