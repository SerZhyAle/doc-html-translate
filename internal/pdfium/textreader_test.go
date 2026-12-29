package pdfium

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/klippa-app/go-pdfium/requests"
)

// useCacheAt points the engine cache at base and makes the process count as not elevated.
func useCacheAt(t *testing.T, base string) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", base)
	t.Setenv("XDG_CACHE_HOME", base)
	saved := processElevated
	processElevated = func() bool { return false }
	t.Cleanup(func() { processElevated = saved })
}

func writePDF(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "in.pdf")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// longTextPDF has more characters than fastTextThreshold.
func longTextPDF(t *testing.T) string {
	t.Helper()
	page := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 55)
	pages := make([]string, 12)
	for i := range pages {
		pages[i] = page
	}
	return writePDF(t, buildSyntheticPDF(t, pages))
}

func TestFastAndGuardedEnginesReadTheSameCharacters(t *testing.T) {
	if !fastEngineSupported {
		t.Skip("one engine on this architecture")
	}
	path := longTextPDF(t)
	reader, err := OpenTextFile(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	guard, err := OpenFile(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = guard.Close() }()

	count, err := reader.PageCount()
	if err != nil {
		t.Fatal(err)
	}
	for i := range count {
		got, err := reader.PageChars(i)
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		want, err := guard.structuredText(i, requests.GetPageTextStructuredModeChars)
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("page %d differs between the engines", i)
		}
	}
	if reader.fast == nil {
		t.Fatalf("fast engine not started after %d characters", reader.charSum)
	}
}

func TestTextReaderStopsBetweenPages(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader, err := OpenTextFile(ctx, longTextPDF(t))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		if _, err := reader.PageChars(i); err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
	}
	cancel()
	if _, err := reader.PageChars(10); !errors.Is(err, context.Canceled) {
		t.Fatalf("PageChars after cancel = %v, want context.Canceled", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// endlessParsePDF nests form XObjects ten wide and nine deep: a billion forms to parse.
func endlessParsePDF() []byte {
	const levels = 9
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	stream := func(dict, content string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(content), content)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /XObject << /F 5 0 R >> >> /Contents 4 0 R >>")
	obj(stream("", "/F Do"))
	for level := range levels {
		dict := "/Type /XObject /Subtype /Form /BBox [0 0 200 200]"
		content := "0 0 1 1 re f"
		if level < levels-1 {
			dict += fmt.Sprintf(" /Resources << /XObject << /F %d 0 R >> >>", len(offsets)+2)
			content = strings.Repeat("/F Do ", 10)
		}
		obj(stream(dict, content))
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return buf.Bytes()
}

func TestCancelInterruptsAHangingParse(t *testing.T) {
	path := writePDF(t, endlessParsePDF())
	if out := os.Getenv("DHT_HANG_PDF_OUT"); out != "" {
		if err := os.WriteFile(out, endlessParsePDF(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader, err := OpenTextFile(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()

	const delay = 500 * time.Millisecond
	timer := time.AfterFunc(delay, cancel)
	defer timer.Stop()
	start := time.Now()
	_, err = reader.PageChars(0)
	took := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("PageChars = %v after %v, want context.Canceled", err, took)
	}
	if took < delay || took > delay+2*time.Second {
		t.Fatalf("interrupted after %v, want shortly after %v", took, delay)
	}
}
