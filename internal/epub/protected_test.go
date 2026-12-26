package epub

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProtectedEPUBIsRefused(t *testing.T) {
	enc := func(alg string) string {
		return `<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#">` +
			`<enc:EncryptedData><enc:EncryptionMethod Algorithm="` + alg + `"/></enc:EncryptedData></encryption>`
	}
	for _, c := range []struct {
		name  string
		xml   string
		flags uint16
		want  bool
	}{
		{"drm", enc("http://www.w3.org/2001/04/xmlenc#aes128-cbc"), 0, true},
		{"idpf font", enc("http://www.idpf.org/2008/embedding"), 0, false},
		{"adobe font", enc("http://ns.adobe.com/pdf/enc#RC"), 0, false},
		{"zip password", "", 1, true},
	} {
		src := filepath.Join(t.TempDir(), "b.epub")
		f, err := os.Create(src)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		e, err := w.CreateHeader(&zip.FileHeader{Name: "META-INF/encryption.xml", Flags: c.flags})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = e.Write([]byte(c.xml))
		if err := errors.Join(w.Close(), f.Close()); err != nil {
			t.Fatal(err)
		}
		out := t.TempDir()
		_, err = Extract(src, out)
		if got := errors.Is(err, ErrProtected); got != c.want {
			t.Errorf("%s: protected = %v (err %v), want %v", c.name, got, err, c.want)
		}
		if left, _ := os.ReadDir(out); c.want && len(left) != 0 {
			t.Errorf("%s: refused book left %d entries", c.name, len(left))
		}
	}
}
