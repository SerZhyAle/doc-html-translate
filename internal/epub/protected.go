package epub

import (
	"archive/zip"
	"encoding/xml"
	"io"

	"doc-html-translate/internal/i18n"
)

// ErrProtected marks an input locked by DRM or a password: there is nothing readable to
// convert, so the run is refused before anything is unpacked.
var ErrProtected error = protectedError{}

type protectedError struct{}

func (protectedError) Error() string {
	return i18n.S("this file is protected (DRM or a password), so it cannot be converted")
}

// fontObfuscation are the encryption.xml algorithms that only scramble embedded fonts
// (IDPF and Adobe). They are not DRM (docs/PARITY.md "Protected files").
var fontObfuscation = map[string]bool{
	"http://www.idpf.org/2008/embedding": true,
	"http://ns.adobe.com/pdf/enc#RC":     true,
}

// maxEncryptionXML bounds the read of META-INF/encryption.xml.
const maxEncryptionXML = 4 << 20

// ZipEncrypted reports a password-encrypted ZIP entry (general purpose bit 0).
func ZipEncrypted(f *zip.File) bool { return f.Flags&0x1 != 0 }

func checkProtected(files []*zip.File) error {
	for _, f := range files {
		if ZipEncrypted(f) {
			return ErrProtected
		}
		if f.Name != "META-INF/encryption.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue // unreadable: the ordinary extraction reports it
		}
		var doc struct {
			Data []struct {
				Method struct {
					Algorithm string `xml:"Algorithm,attr"`
				} `xml:"EncryptionMethod"`
			} `xml:"EncryptedData"`
		}
		err = xml.NewDecoder(io.LimitReader(rc, maxEncryptionXML)).Decode(&doc)
		_ = rc.Close()
		if err != nil {
			continue
		}
		for _, d := range doc.Data {
			if !fontObfuscation[d.Method.Algorithm] {
				return ErrProtected
			}
		}
	}
	return nil
}
