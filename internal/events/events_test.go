package events

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStreamWritesOneJSONLinePerEvent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ev.jsonl")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { clock = clock.Add(time.Second); return clock }
	s.Run("1", "a.epub")
	s.Progress("extracting", 0, 0)
	s.Progress("ocr", 1, 3)
	s.Progress("ocr", 3, 3)
	s.Result(0, false)
	s.Close()

	f, _ := os.Open(path)
	defer f.Close()
	var kinds []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var ev struct {
			SchemaVersion int            `json:"schemaVersion"`
			Kind          string         `json:"kind"`
			Timestamp     string         `json:"timestamp"`
			Data          map[string]any `json:"data"`
		}
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		if ev.SchemaVersion != 1 || ev.Timestamp == "" {
			t.Fatalf("envelope: %q", sc.Text())
		}
		kinds = append(kinds, ev.Kind)
	}
	want := []string{"run", "step", "progress", "step", "progress", "progress", "result"}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("kinds = %v, want %v", kinds, want)
		}
	}
}

func TestNilStreamIsNoOp(t *testing.T) {
	s, err := Open("")
	if s != nil || err != nil {
		t.Fatal("empty path must give a nil stream")
	}
	s.Run("1", "x")
	s.Progress("a", 0, 0)
	s.Result(1, false)
	s.Close()
}

func TestVerdict(t *testing.T) {
	for _, c := range []struct {
		code    int
		stopped bool
		want    string
	}{{0, false, VerdictDone}, {3, false, VerdictFailed}, {16, true, VerdictStopped}} {
		if got := Verdict(c.code, c.stopped); got != c.want {
			t.Errorf("Verdict(%d,%v) = %s, want %s", c.code, c.stopped, got, c.want)
		}
	}
}

func TestWatchStopCancelsWithCause(t *testing.T) {
	stop := filepath.Join(t.TempDir(), "stop")
	ctx, end := WatchStop(context.Background(), stop)
	defer end()
	if err := os.WriteFile(stop, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("stop file not detected")
	}
	if !Stopped(ctx) {
		t.Fatal("cause must be ErrStopRequested")
	}
}
