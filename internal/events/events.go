// Package events writes the CLI-EVENT-STREAM channel of one headless run (D2HTML-0292): the file the caller
// names with -events, one JSON object per line, appended in one write each. The channel is additive: console
// output, exit code and files are the same with and without it (CLI-EVENT-STREAM rule 1).
package events

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

// SchemaVersion is the envelope version this producer writes (CLI-EVENT-STREAM rule 6).
const SchemaVersion = 1

// Verdicts of the result event (CLI-EVENT-STREAM rule 10).
const (
	VerdictDone    = "Done"
	VerdictFailed  = "Failed"
	VerdictStopped = "Stopped"
)

// Stream is an open channel file. A nil *Stream is a valid no-op stream, so callers never test for the flag.
type Stream struct {
	mu        sync.Mutex
	f         *os.File
	now       func() time.Time
	stage     string
	lastTotal int
	last      time.Time
}

// Open creates path if absent and appends to it otherwise (rule 2). An empty path returns a nil stream.
func Open(path string) (*Stream, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &Stream{f: f, now: time.Now}, nil
}

// Close closes the file; nil-safe.
func (s *Stream) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f != nil {
		_ = s.f.Close()
		s.f = nil
	}
}

func (s *Stream) emitLocked(kind string, data map[string]any) {
	if s.f == nil {
		return
	}
	line, err := json.Marshal(struct {
		SchemaVersion int            `json:"schemaVersion"`
		Kind          string         `json:"kind"`
		Timestamp     string         `json:"timestamp"`
		Data          map[string]any `json:"data,omitempty"`
	}{SchemaVersion, kind, s.now().Format("2006-01-02T15:04:05.000Z07:00"), data})
	if err != nil {
		return
	}
	// One write per event, then flushed to the file before the next one (rule 3).
	_, _ = s.f.Write(append(line, '\n'))
	_ = s.f.Sync()
}

// Run writes the opening event. args are never written: a run's arguments may name a password variable or a
// private path, and the channel is a log (rule 13).
func (s *Stream) Run(version, target string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emitLocked("run", map[string]any{"version": version, "command": "convert", "target": target, "args": []string{}})
}

// Progress records one pipeline progress call: a step event when the stage changes, then a progress event.
// Repeats of the same stage and total closer than 250 ms are dropped unless the stage is finished.
func (s *Stream) Progress(stage string, done, total int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if stage == s.stage && total == s.lastTotal && (total == 0 || done < total) && now.Sub(s.last) < 250*time.Millisecond {
		return
	}
	if stage != s.stage {
		s.emitLocked("step", map[string]any{"name": stage, "description": stage})
	}
	s.stage, s.lastTotal, s.last = stage, total, now
	s.emitLocked("progress", map[string]any{"doneItems": done, "totalItems": total, "message": stage})
}

// Result writes the closing event for a process exit code and whether the caller's stop file ended the run.
func (s *Stream) Result(exitCode int, stopped bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emitLocked("result", map[string]any{"verdict": Verdict(exitCode, stopped)})
}

// Verdict maps this product's exit code onto the contract's verdict. The product keeps its own exit digits
// (rule 12): the result event, not the code, carries the verdict across that seam.
func Verdict(exitCode int, stopped bool) string {
	switch {
	case stopped:
		return VerdictStopped
	case exitCode == 0:
		return VerdictDone
	default:
		return VerdictFailed
	}
}
