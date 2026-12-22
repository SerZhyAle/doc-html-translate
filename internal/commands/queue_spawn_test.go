package commands

import (
	"bytes"
	"io"
	"path/filepath"
	"testing"
)

// The converter serves `open` only when it was given a way to start the window program (the Store package).
func TestConverterServesOpenOnlyWithQueueSpawn(t *testing.T) {
	var out, errOut bytes.Buffer
	env := Env{Lang: "en", Open: func() (io.Writer, io.Writer) { return &out, &errOut }}
	args := []string{"open", "--in", filepath.Join(t.TempDir(), "missing.epub")}

	if handled, code := Front(args, env); !handled || code != ExitUsage {
		t.Fatalf("unpackaged: handled=%v code=%d, want the refusal %d", handled, code, ExitUsage)
	}
	env.QueueSpawn = func() (SpawnedProcess, error) {
		t.Fatal("a missing document must not start the window")
		return nil, nil
	}
	if handled, code := Front(args, env); !handled || code != ExitNotFound {
		t.Fatalf("packaged: handled=%v code=%d err=%q, want %d", handled, code, errOut.String(), ExitNotFound)
	}
}
