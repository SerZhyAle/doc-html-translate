package fsutil

import (
	"archive/zip"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func testNoSpaceErrnos() []syscall.Errno {
	if runtime.GOOS == "windows" {
		return []syscall.Errno{39, 112}
	}
	return []syscall.Errno{syscall.ENOSPC}
}

func testDeviceIOErrnos() []syscall.Errno {
	if runtime.GOOS == "windows" {
		return []syscall.Errno{20, 21, 27, 30, 31, 55, 433, 1006, 1117}
	}
	return []syscall.Errno{syscall.EIO, syscall.ENXIO, syscall.ENODEV}
}

func testWriteOnlyErrnos() []syscall.Errno {
	if runtime.GOOS == "windows" {
		return []syscall.Errno{5, 19, 29}
	}
	return []syscall.Errno{syscall.EROFS, syscall.EACCES, syscall.EPERM}
}

func TestIsNoSpace(t *testing.T) {
	for _, en := range testNoSpaceErrnos() {
		wrapped := fmt.Errorf("write page: %w", &os.PathError{Op: "write", Path: "x", Err: en})
		if !IsNoSpace(wrapped) {
			t.Errorf("IsNoSpace(%d) = false, want true", en)
		}
		if !IsWriteIOError(wrapped) {
			t.Errorf("IsWriteIOError(%d) = false, want true", en)
		}
		if IsReadIOError(wrapped) {
			t.Errorf("IsReadIOError(%d) = true, want false", en)
		}
	}
	for _, err := range []error{nil, os.ErrPermission, errors.New("disk full"), zip.ErrChecksum, io.ErrUnexpectedEOF} {
		if IsNoSpace(err) {
			t.Errorf("IsNoSpace(%v) = true, want false", err)
		}
	}
}

func TestIsReadIOErrorVsCorruption(t *testing.T) {
	for _, en := range testDeviceIOErrnos() {
		wrapped := fmt.Errorf("read page: %w", &os.PathError{Op: "read", Path: "src.cbz", Err: en})
		if !IsReadIOError(wrapped) {
			t.Errorf("IsReadIOError(%d) = false, want true", en)
		}
		if !IsWriteIOError(wrapped) {
			t.Errorf("IsWriteIOError(%d) = false, want true", en)
		}
	}
	corruption := []error{
		nil,
		zip.ErrChecksum,
		zip.ErrFormat,
		zip.ErrAlgorithm,
		flate.CorruptInputError(7),
		io.EOF,
		io.ErrUnexpectedEOF,
		os.ErrNotExist,
		errors.New("corrupt header"),
	}
	for _, err := range corruption {
		if IsReadIOError(err) {
			t.Errorf("IsReadIOError(%v) = true, want false", err)
		}
		if IsWriteIOError(err) {
			t.Errorf("IsWriteIOError(%v) = true, want false", err)
		}
	}
}

func TestIsWriteIOErrorPermissionsAndReadOnly(t *testing.T) {
	if !IsWriteIOError(os.ErrPermission) {
		t.Error("IsWriteIOError(os.ErrPermission) = false, want true")
	}
	for _, en := range testWriteOnlyErrnos() {
		wrapped := &os.PathError{Op: "open", Path: "out.jpg", Err: en}
		if !IsWriteIOError(wrapped) {
			t.Errorf("IsWriteIOError(%d) = false, want true", en)
		}
		if IsReadIOError(wrapped) {
			t.Errorf("IsReadIOError(%d) = true, want false", en)
		}
	}
}

func TestIOErrorFormattingAndUnwrap(t *testing.T) {
	cause := &os.PathError{Op: "write", Path: "x", Err: testNoSpaceErrnos()[0]}
	werr := NewWriteIOError(filepath.Join("out", "dir"), cause)
	if !errors.Is(werr, cause) {
		t.Fatal("Write IOError must unwrap to cause")
	}
	if !IsNoSpace(werr) {
		t.Fatal("IsNoSpace must unwrap IOError")
	}
	if !strings.Contains(werr.Error(), "write error on ") {
		t.Fatalf("unexpected write error text: %q", werr.Error())
	}

	rerr := NewReadIOError(filepath.Join("src", "book.cbz"), cause)
	if rerr.Kind != IOKindRead || !errors.Is(rerr, cause) {
		t.Fatalf("unexpected read IOError: %+v", rerr)
	}
	if !strings.Contains(rerr.Error(), "read error on ") {
		t.Fatalf("unexpected read error text: %q", rerr.Error())
	}

	empty := &IOError{Kind: IOKindWrite, Err: errors.New("boom")}
	if !strings.Contains(empty.Error(), "output") {
		t.Fatalf("empty target write error = %q", empty.Error())
	}
	emptyRead := &IOError{Kind: IOKindRead, Err: errors.New("boom")}
	if !strings.Contains(emptyRead.Error(), "source") {
		t.Fatalf("empty target read error = %q", emptyRead.Error())
	}
}

func TestFormatLocationHelpers(t *testing.T) {
	if FormatLocation("") != "" || FormatVolume("  ") != "" || FormatDiskAndPath("") != "" {
		t.Fatal("empty paths must format to empty string")
	}
	if runtime.GOOS == "windows" {
		if got := FormatVolume(`E:\Comics\out`); got != `E:\` {
			t.Errorf("FormatVolume subfolder = %q, want E:\\", got)
		}
		if got := FormatLocation(`E:`); got != `E:\` {
			t.Errorf("FormatLocation drive = %q, want E:\\", got)
		}
		if got := FormatDiskAndPath(`E:\Comics\out`); got != `E:\ (E:\Comics\out)` {
			t.Errorf("FormatDiskAndPath subfolder = %q", got)
		}
		if got := FormatDiskAndPath(`E:\`); got != `E:\` {
			t.Errorf("FormatDiskAndPath root = %q, want E:\\", got)
		}
		if got := FormatVolume(`\\nas\comics\vol1`); got != `\\nas\comics` {
			t.Errorf("FormatVolume UNC = %q, want \\\\nas\\comics", got)
		}
		if got := FormatDiskAndPath(`\\nas\comics\vol1`); got != `\\nas\comics (\\nas\comics\vol1)` {
			t.Errorf("FormatDiskAndPath UNC = %q", got)
		}
		return
	}
	if got := FormatDiskAndPath("/mnt/usb/comics"); got != "/mnt/usb/comics" {
		t.Errorf("FormatDiskAndPath unix = %q", got)
	}
}
