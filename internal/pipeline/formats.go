package pipeline

import (
	"path/filepath"
	"strings"

	"doc-html-translate/internal/comic"
	"doc-html-translate/internal/fdsec"
	"doc-html-translate/internal/img"
	"doc-html-translate/internal/txt"
)

// SupportsImageOCR says which input readers can put images in generated HTML.
// Text and RTF readers produce only text, so selecting -ocr adds no prerequisite for them.
func SupportsImageOCR(ext string) bool {
	if img.IsImage(ext) || comic.IsComic(ext) {
		return true
	}
	switch ext {
	case ".epub", ".pdf", ".mobi", ".azw3", ".fb2", ".md", ".html", ".htm":
		return true
	}
	return false
}

// Convertible says which extensions build converts: exactly the arms of its format switch,
// without the plain-text fallback for an unknown extension. A FileDO secret file is unwrapped
// first, and what comes out is dispatched by this list, so a type that only the fallback would
// swallow (a .docx, a .zip) is refused instead of being read as garbage.
func Convertible(ext string) bool {
	if img.IsImage(ext) || comic.IsComic(ext) {
		return true
	}
	switch ext {
	case ".epub", ".pdf", ".txt", ".md", ".fb2", ".rtf", ".html", ".htm", ".mobi", ".azw3":
		return true
	}
	return false
}

// knownUnsupportedExts lists well-known binary, office, archive, media, font, database, and
// executable extensions that this app does not convert and must never fall back to reading as
// plain text, even when a file's leading bytes happen to look textual.
var knownUnsupportedExts = map[string]bool{
	// Office and rich documents
	".docx": true, ".doc": true, ".docm": true, ".dotx": true, ".dotm": true,
	".xlsx": true, ".xls": true, ".xlsm": true, ".xlsb": true,
	".pptx": true, ".ppt": true, ".pptm": true,
	".odt": true, ".ods": true, ".odp": true, ".odg": true,
	".pages": true, ".numbers": true, ".key": true, ".pub": true, ".vsdx": true,
	".one": true, ".wps": true, ".wpd": true,
	// Unsupported e-book, help, and page-layout formats
	".djvu": true, ".djv": true, ".chm": true, ".lit": true, ".kfx": true,
	".lrf": true, ".pdb": true, ".prc": true, ".xps": true, ".oxps": true,
	".ps": true, ".eps": true,
	// Non-comic archives and disk images
	".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true, ".tgz": true,
	".bz2": true, ".xz": true, ".zst": true, ".lz": true, ".lz4": true, ".cab": true,
	".iso": true, ".img": true, ".dmg": true, ".vhd": true, ".vhdx": true, ".wim": true,
	// Executables, libraries, installers, and bytecode packages
	".exe": true, ".dll": true, ".msi": true, ".msix": true, ".appx": true,
	".sys": true, ".ocx": true, ".scr": true, ".com": true, ".cpl": true,
	".so": true, ".dylib": true, ".apk": true, ".aab": true, ".ipa": true,
	".deb": true, ".rpm": true, ".pkg": true, ".jar": true, ".war": true, ".ear": true,
	".class": true, ".pyc": true, ".pyo": true, ".wasm": true, ".o": true, ".obj": true,
	".a": true, ".lib": true,
	// Audio and video
	".mp3": true, ".wav": true, ".flac": true, ".ogg": true, ".opus": true,
	".aac": true, ".m4a": true, ".wma": true, ".aiff": true, ".mid": true, ".midi": true,
	".mp4": true, ".mkv": true, ".avi": true, ".mov": true, ".wmv": true, ".webm": true,
	".flv": true, ".m4v": true, ".mpg": true, ".mpeg": true, ".3gp": true, ".mts": true, ".vob": true,
	// Design, fonts, databases, unsupported images, and raw binary
	".psd": true, ".psb": true, ".ai": true, ".indd": true, ".xcf": true,
	".sketch": true, ".fig": true, ".blend": true, ".fbx": true, ".stl": true, ".dwg": true,
	".ttf": true, ".otf": true, ".woff": true, ".woff2": true, ".eot": true,
	".sqlite": true, ".sqlite3": true, ".db": true, ".mdb": true, ".accdb": true,
	".lnk": true, ".ico": true, ".cur": true, ".heic": true, ".heif": true, ".avif": true,
	".raw": true, ".cr2": true, ".nef": true, ".arw": true, ".dng": true, ".bin": true,
}

// KnownUnsupportedExtension reports whether ext names a known unsupported binary, office,
// archive, media, or executable format that must never fall back to plain-text conversion.
func KnownUnsupportedExtension(ext string) bool {
	return knownUnsupportedExts[strings.ToLower(ext)]
}

// UnsupportedReason reports why path cannot be converted when its extension is neither
// Convertible nor a FileDO container. It returns a short detail (the rejected extension or
// the detected binary description) and true when the file must be refused, or ("", false)
// for supported formats and unknown-extension text files. Both readiness.Check and the
// conversion pipeline share this rule so pre-flight and conversion never disagree.
func UnsupportedReason(path string) (string, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".txt" {
		if head, err := readHead(path, 4096); err == nil {
			if desc := txt.LooksBinary(head); desc != "" {
				return desc, true
			}
		}
		return "", false
	}
	if Convertible(ext) || fdsec.IsContainer(ext) {
		return "", false
	}
	if KnownUnsupportedExtension(ext) {
		return ext, true
	}
	if head, err := readHead(path, 4096); err == nil {
		if desc := txt.LooksBinary(head); desc != "" {
			return desc, true
		}
	}
	return "", false
}
