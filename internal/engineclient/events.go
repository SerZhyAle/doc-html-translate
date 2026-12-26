package engineclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

var (
	errInvalidSchemaVersion     = errors.New("invalid schemaVersion")
	errUnsupportedSchemaVersion = errors.New("unsupported schemaVersion")
)

// StreamEventKind names the six event kinds defined by CLI-EVENT-STREAM 0.27.
type StreamEventKind string

const (
	EventKindRun      StreamEventKind = "run"
	EventKindStep     StreamEventKind = "step"
	EventKindProgress StreamEventKind = "progress"
	EventKindFinding  StreamEventKind = "finding"
	EventKindNote     StreamEventKind = "note"
	EventKindResult   StreamEventKind = "result"
)

// IsKnown reports whether k is one of the six CLI-EVENT-STREAM 0.27 kinds.
func (k StreamEventKind) IsKnown() bool {
	switch k {
	case EventKindRun, EventKindStep, EventKindProgress, EventKindFinding, EventKindNote, EventKindResult:
		return true
	default:
		return false
	}
}

// RunEvent captures safe metadata from a `run` event.
type RunEvent struct {
	Version string
	Command string
	RunID   string
	Origin  string
}

// StepEvent captures the step identifier from a `step` event.
type StepEvent struct {
	Name        string
	description string
}

// ProgressEvent captures counters from a `progress` event. A total of 0 means
// indeterminate (unknown), never 0% (CLI-EVENT-STREAM rule 7,
// WINDOWS-FILE-ENGINE rule 13).
type ProgressEvent struct {
	DoneItems          int64
	TotalItems         int64
	DoneBytes          int64
	TotalBytes         int64
	SpeedBps           float64
	SecondsLeft        *float64
	ItemsIndeterminate bool
	BytesIndeterminate bool
}

// IsIndeterminate reports whether neither items nor bytes has a known total.
func (p ProgressEvent) IsIndeterminate() bool {
	return p.TotalItems <= 0 && p.TotalBytes <= 0
}

// ItemsPercent returns a clamped [0,100] item percentage when TotalItems > 0.
func (p ProgressEvent) ItemsPercent() (float64, bool) {
	if p.TotalItems <= 0 {
		return 0, false
	}
	return clampPercent(float64(p.DoneItems) * 100.0 / float64(p.TotalItems)), true
}

// BytesPercent returns a clamped [0,100] byte percentage when TotalBytes > 0.
func (p ProgressEvent) BytesPercent() (float64, bool) {
	if p.TotalBytes <= 0 {
		return 0, false
	}
	return clampPercent(float64(p.DoneBytes) * 100.0 / float64(p.TotalBytes)), true
}

// Percent returns byte percentage when TotalBytes > 0, else item percentage
// when TotalItems > 0, else (0, false) for indeterminate progress.
func (p ProgressEvent) Percent() (float64, bool) {
	if p.TotalBytes > 0 {
		return p.BytesPercent()
	}
	if p.TotalItems > 0 {
		return p.ItemsPercent()
	}
	return 0, false
}

func clampPercent(pct float64) float64 {
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

// FindingEvent captures structured non-prose fields from a `finding` event.
type FindingEvent struct {
	Type   string
	Code   string
	Counts map[string]int64
}

// ResultEvent captures the verdict and structured outputs of a `result` event.
type ResultEvent struct {
	Verdict   Verdict
	Numbers   map[string]any
	FilesLeft []string
	Reports   []string
}

// StreamEvent is one parsed CLI-EVENT-STREAM 0.27 line.
type StreamEvent struct {
	SchemaVersion int
	Kind          StreamEventKind
	Timestamp     time.Time
	Run           *RunEvent
	Step          *StepEvent
	Progress      *ProgressEvent
	Finding       *FindingEvent
	Result        *ResultEvent
}

// EventProtocolError reports a malformed event line or an invalid/unsupported
// schemaVersion. Error never leaks raw event text or user paths.
type EventProtocolError struct {
	Code          string
	SchemaVersion int
	Err           error
}

// Error returns a sanitized token-only description.
func (e *EventProtocolError) Error() string {
	if e == nil {
		return ""
	}
	code := SanitizeDiagnosticToken(e.Code)
	if code == "" {
		code = "event-protocol-error"
	}
	return "engineclient: " + code
}

// Unwrap returns the underlying decode error, if any.
func (e *EventProtocolError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type rawStreamEvent struct {
	SchemaVersion json.RawMessage `json:"schemaVersion"`
	Kind          string          `json:"kind"`
	Timestamp     string          `json:"timestamp"`
	Data          json.RawMessage `json:"data"`
}

type rawRunData struct {
	Version string `json:"version"`
	Command string `json:"command"`
	RunID   string `json:"runId"`
	Origin  string `json:"origin"`
}

type rawStepData struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type rawProgressData struct {
	DoneItems   int64    `json:"doneItems"`
	TotalItems  int64    `json:"totalItems"`
	DoneBytes   int64    `json:"doneBytes"`
	TotalBytes  int64    `json:"totalBytes"`
	SpeedBps    float64  `json:"speedBps"`
	SecondsLeft *float64 `json:"secondsLeft"`
}

type rawFindingDetails struct {
	Code string `json:"reason"`
}

type rawFindingData struct {
	Type    string          `json:"type"`
	Details json.RawMessage `json:"details"`
}

type rawResultData struct {
	Verdict   string         `json:"verdict"`
	Numbers   map[string]any `json:"numbers"`
	FilesLeft []string       `json:"filesLeft"`
	Reports   []string       `json:"reports"`
}

// ParseEventLine parses one complete JSON Lines event record per
// CLI-EVENT-STREAM 0.27. Unknown fields and unknown kinds are ignored without
// error; non-integer or higher-MAJOR schemaVersion values are refused with
// *EventProtocolError.
func ParseEventLine(line []byte) (StreamEvent, error) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return StreamEvent{}, &EventProtocolError{Code: "event-json-invalid"}
	}

	var env rawStreamEvent
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return StreamEvent{}, &EventProtocolError{
			Code: "event-json-invalid",
			Err:  err,
		}
	}

	ver, ok := parseStrictIntSchemaVersion(env.SchemaVersion)
	if !ok {
		return StreamEvent{}, &EventProtocolError{
			Code: "event-schema-invalid",
			Err:  errInvalidSchemaVersion,
		}
	}
	if ver != 1 {
		return StreamEvent{}, &EventProtocolError{
			Code:          "event-schema-unsupported",
			SchemaVersion: ver,
			Err:           errUnsupportedSchemaVersion,
		}
	}

	ev := StreamEvent{
		SchemaVersion: ver,
		Kind:          StreamEventKind(strings.TrimSpace(env.Kind)),
	}
	if ts := strings.TrimSpace(env.Timestamp); ts != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			ev.Timestamp = parsed
		}
	}

	if len(bytes.TrimSpace(env.Data)) == 0 || bytes.Equal(bytes.TrimSpace(env.Data), []byte("null")) {
		return ev, nil
	}

	switch ev.Kind {
	case EventKindRun:
		var d rawRunData
		if json.Unmarshal(env.Data, &d) == nil {
			ev.Run = &RunEvent{
				Version: d.Version,
				Command: d.Command,
				RunID:   d.RunID,
				Origin:  d.Origin,
			}
		}
	case EventKindStep:
		var d rawStepData
		if json.Unmarshal(env.Data, &d) == nil {
			ev.Step = &StepEvent{
				Name:        d.Name,
				description: d.Description,
			}
		}
	case EventKindProgress:
		var d rawProgressData
		if json.Unmarshal(env.Data, &d) == nil {
			ev.Progress = &ProgressEvent{
				DoneItems:          d.DoneItems,
				TotalItems:         d.TotalItems,
				DoneBytes:          d.DoneBytes,
				TotalBytes:         d.TotalBytes,
				SpeedBps:           d.SpeedBps,
				SecondsLeft:        d.SecondsLeft,
				ItemsIndeterminate: d.TotalItems <= 0,
				BytesIndeterminate: d.TotalBytes <= 0,
			}
		}
	case EventKindFinding:
		var d rawFindingData
		if json.Unmarshal(env.Data, &d) == nil {
			fe := &FindingEvent{Type: d.Type}
			if dt := bytes.TrimSpace(d.Details); len(dt) > 0 && !bytes.Equal(dt, []byte("null")) {
				var fd rawFindingDetails
				if json.Unmarshal(dt, &fd) == nil {
					fe.Code = strings.TrimSpace(fd.Code)
				}
				var rawMap map[string]any
				dec := json.NewDecoder(bytes.NewReader(dt))
				dec.UseNumber()
				if dec.Decode(&rawMap) == nil {
					fe.Counts = extractSafeIntMap(rawMap)
				}
			}
			ev.Finding = fe
		}
	case EventKindResult:
		var d rawResultData
		dec := json.NewDecoder(bytes.NewReader(env.Data))
		dec.UseNumber()
		if dec.Decode(&d) == nil {
			ev.Result = &ResultEvent{
				Verdict:   Verdict(strings.TrimSpace(d.Verdict)),
				Numbers:   d.Numbers,
				FilesLeft: d.FilesLeft,
				Reports:   d.Reports,
			}
		}
	case EventKindNote:
		// Note prose is intentionally not retained or forwarded (rule 18).
	default:
		// Unknown event kinds are kept with ev.Kind intact and ignored (rule 8).
	}

	return ev, nil
}

// EventTailer tails a `--events` JSON Lines file by byte offset. It never
// advances past an incomplete final line without a terminating `\n`
// (CLI-EVENT-STREAM rule 4).
type EventTailer struct {
	mu          sync.Mutex
	path        string
	offset      int64
	protocolErr error
}

// NewEventTailer returns a tailer starting at byte offset 0.
func NewEventTailer(path string) *EventTailer {
	return &EventTailer{path: path}
}

// Offset returns the current committed byte offset after the last complete `\n`.
func (t *EventTailer) Offset() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.offset
}

// ProtocolError returns the first EventProtocolError encountered while tailing, if any.
func (t *EventTailer) ProtocolError() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.protocolErr
}

// Poll reads newly appended complete lines from the events file. Missing files
// return nil, nil. An incomplete trailing line without `\n` leaves Offset
// unchanged so it will be re-read on the next Poll.
func (t *EventTailer) Poll() ([]StreamEvent, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.path == "" {
		return nil, nil
	}
	f, err := os.Open(t.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	if t.offset > 0 {
		if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
			return nil, err
		}
	}
	buf, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	if len(buf) == 0 {
		return nil, nil
	}

	lastNL := bytes.LastIndexByte(buf, '\n')
	if lastNL < 0 {
		// Incomplete write in progress; do not advance offset (rule 4).
		return nil, nil
	}

	complete := buf[:lastNL+1]
	t.offset += int64(len(complete))

	var events []StreamEvent
	lines := bytes.Split(complete, []byte{'\n'})
	for _, rawLine := range lines {
		line := bytes.TrimSpace(bytes.TrimRight(rawLine, "\r"))
		if len(line) == 0 {
			continue
		}
		ev, parseErr := ParseEventLine(line)
		if parseErr != nil {
			if t.protocolErr == nil {
				t.protocolErr = parseErr
			}
			return events, parseErr
		}
		events = append(events, ev)
	}
	return events, nil
}

// CrossCheckVerdict enforces CLI-EVENT-STREAM rules 10, 11, and 15 between the
// `result` event verdict and the process exit code. A recorded defect (`Failed`
// with 1, 20, or 21) outranks cancellation; any disagreement becomes
// `Not proven`.
func CrossCheckVerdict(eventVerdict Verdict, exitCode int, verb string, cancelRequested bool) Verdict {
	_ = cancelRequested
	normVerb := normalizeOpName(verb)
	switch eventVerdict {
	case VerdictFailed:
		if exitCode == 1 || exitCode == 20 || exitCode == 21 {
			return VerdictFailed
		}
		return VerdictNotProven
	case VerdictPassed, VerdictDone:
		if exitCode == 0 {
			return eventVerdict
		}
		return VerdictNotProven
	case VerdictStopped:
		if exitCode == 16 || (exitCode == 0 && normVerb == "reveal") {
			return VerdictStopped
		}
		return VerdictNotProven
	case VerdictNotProven:
		if exitCode == 2 || (exitCode >= 10 && exitCode <= 15) || (exitCode >= 22 && exitCode <= 24) {
			return VerdictNotProven
		}
		return VerdictNotProven
	default:
		return VerdictNotProven
	}
}
