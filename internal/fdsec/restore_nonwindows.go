//go:build !windows

package fdsec

import (
	"context"
	"path/filepath"
)

func restoreModern(_ context.Context, _ resolvedFileDO, container, _, _ string, secret []byte) (string, error) {
	clear(secret)
	return "", &Error{Class: Failed, Name: filepath.Base(container)}
}
