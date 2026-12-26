// Package browser opens URLs/files in the default system browser.
package browser

import "errors"

// MaxPath is the longest local file path, in UTF-16 code units, that Windows browsers
// (Chrome, Edge) reliably open via file:/// URLs without ERR_FILE_NOT_FOUND: Win32
// MAX_PATH (260) less the terminating NUL.
const MaxPath = 259

// ErrPathTooLong reports that a local path exceeds MaxPath and cannot be opened in the
// browser on Windows.
var ErrPathTooLong = errors.New("path is too long for the browser")
