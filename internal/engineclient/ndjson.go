package engineclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const (
	// NDJSONSchemaVersion is the wire schemaVersion for Tier B resident stdio
	// NDJSON frames (WINDOWS-FILE-ENGINE rule 9, E5).
	NDJSONSchemaVersion = 1
	// DefaultMaxNDJSONLineBytes caps a single NDJSON response line before `\n`.
	DefaultMaxNDJSONLineBytes = 16 * 1024 * 1024
)

// NDJSONFrameKind names the request and response frame kinds on the Tier B
// resident stdio NDJSON wire (WINDOWS-FILE-ENGINE rule 9).
type NDJSONFrameKind string

const (
	FrameKindCall   NDJSONFrameKind = "call"
	FrameKindCancel NDJSONFrameKind = "cancel"
	FrameKindEvent  NDJSONFrameKind = "event"
	FrameKindResult NDJSONFrameKind = "result"
)

// IsKnownResponse reports whether k is one of the two known response frame
// kinds (`event` or `result`).
func (k NDJSONFrameKind) IsKnownResponse() bool {
	return k == FrameKindEvent || k == FrameKindResult
}

// NDJSONCallFrame is the Tier B request frame initiating one engine call.
type NDJSONCallFrame struct {
	SchemaVersion int             `json:"schemaVersion"`
	Kind          NDJSONFrameKind `json:"kind"`
	RequestID     string          `json:"requestId"`
	Argv          []string        `json:"argv"`
	WorkingDir    string          `json:"workingDir,omitempty"`
	StreamEvents  bool            `json:"streamEvents,omitempty"`
	TimeoutMs     int64           `json:"timeoutMs,omitempty"`
}

// NDJSONCancelFrame is the Tier B request frame requesting in-band cancellation.
type NDJSONCancelFrame struct {
	SchemaVersion int             `json:"schemaVersion"`
	Kind          NDJSONFrameKind `json:"kind"`
	RequestID     string          `json:"requestId"`
}

// NDJSONFrame is one decoded Tier B response frame. Unknown frame kinds are
// returned with Kind preserved and nil Event/Result so callers can skip them.
type NDJSONFrame struct {
	SchemaVersion int
	Kind          NDJSONFrameKind
	RequestID     string
	Event         *StreamEvent
	Result        *Response
}

// NDJSONProtocolError reports a malformed Tier B frame or an invalid /
// higher-MAJOR schemaVersion. Error never leaks raw JSON, paths, or prose.
type NDJSONProtocolError struct {
	Code           string
	SchemaVersion  int
	SchemaMismatch bool
	Err            error
}

// Error returns a sanitized token-only error string.
func (e *NDJSONProtocolError) Error() string {
	if e == nil {
		return ""
	}
	code := SanitizeDiagnosticToken(e.Code)
	if code == "" {
		code = "ndjson-protocol-error"
	}
	return "engineclient: " + code
}

// Unwrap returns the underlying error, if any.
func (e *NDJSONProtocolError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// IsSchemaMismatch reports whether the error was caused by a non-integer or
// unsupported/higher-MAJOR schemaVersion (refused as Not proven without partial
// execution).
func (e *NDJSONProtocolError) IsSchemaMismatch() bool {
	return e != nil && e.SchemaMismatch
}

// IsMalformed reports whether the error represents corrupt/truncated/invalid
// NDJSON framing (eligible for transparent Tier A downgrade before mutation).
func (e *NDJSONProtocolError) IsMalformed() bool {
	return e != nil && !e.SchemaMismatch
}

// MarshalCallFrame encodes a schemaVersion 1 `call` NDJSON request frame
// terminated with `\n`.
func MarshalCallFrame(reqID string, argv []string, workDir string, streamEvents bool, timeoutMs int64) ([]byte, error) {
	reqID = strings.TrimSpace(reqID)
	if reqID == "" {
		return nil, &NDJSONProtocolError{Code: "ndjson-request-id-empty"}
	}
	if len(argv) == 0 {
		return nil, &NDJSONProtocolError{Code: "ndjson-argv-empty"}
	}
	frame := NDJSONCallFrame{
		SchemaVersion: NDJSONSchemaVersion,
		Kind:          FrameKindCall,
		RequestID:     reqID,
		Argv:          append([]string(nil), argv...),
		WorkingDir:    strings.TrimSpace(workDir),
		StreamEvents:  streamEvents,
	}
	if timeoutMs > 0 {
		frame.TimeoutMs = timeoutMs
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return nil, &NDJSONProtocolError{Code: "ndjson-marshal-failed", Err: err}
	}
	return append(data, '\n'), nil
}

// MarshalCancelFrame encodes a schemaVersion 1 `cancel` NDJSON request frame
// terminated with `\n`.
func MarshalCancelFrame(reqID string) ([]byte, error) {
	reqID = strings.TrimSpace(reqID)
	if reqID == "" {
		return nil, &NDJSONProtocolError{Code: "ndjson-request-id-empty"}
	}
	frame := NDJSONCancelFrame{
		SchemaVersion: NDJSONSchemaVersion,
		Kind:          FrameKindCancel,
		RequestID:     reqID,
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return nil, &NDJSONProtocolError{Code: "ndjson-marshal-failed", Err: err}
	}
	return append(data, '\n'), nil
}

type rawNDJSONFrame struct {
	SchemaVersion json.RawMessage `json:"schemaVersion"`
	Kind          string          `json:"kind"`
	RequestID     string          `json:"requestId"`
	Event         json.RawMessage `json:"event"`
}

// ParseNDJSONFrame decodes one complete Tier B response line per
// WINDOWS-FILE-ENGINE rule 9 and E5. Unknown members and unknown frame kinds
// are ignored; non-integer or higher-MAJOR schemaVersion values return an
// *NDJSONProtocolError with SchemaMismatch=true.
func ParseNDJSONFrame(line []byte) (NDJSONFrame, error) {
	trimmed := bytes.TrimPrefix(line, []byte{0xEF, 0xBB, 0xBF})
	trimmed = bytes.TrimSpace(trimmed)
	if len(trimmed) == 0 {
		return NDJSONFrame{}, &NDJSONProtocolError{Code: "ndjson-empty"}
	}

	var raw rawNDJSONFrame
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return NDJSONFrame{}, &NDJSONProtocolError{
			Code: "ndjson-invalid-json",
			Err:  err,
		}
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return NDJSONFrame{}, &NDJSONProtocolError{
			Code: "ndjson-invalid-json",
			Err:  err,
		}
	}

	ver, ok := parseStrictIntSchemaVersion(raw.SchemaVersion)
	if !ok {
		return NDJSONFrame{}, &NDJSONProtocolError{
			Code:           "ndjson-schema-invalid",
			SchemaMismatch: true,
			Err:            errInvalidSchemaVersion,
		}
	}
	if ver != NDJSONSchemaVersion {
		return NDJSONFrame{}, &NDJSONProtocolError{
			Code:           "ndjson-schema-unsupported",
			SchemaVersion:  ver,
			SchemaMismatch: true,
			Err:            errUnsupportedSchemaVersion,
		}
	}

	normKind := strings.ToLower(strings.TrimSpace(raw.Kind))
	if normKind == "" {
		return NDJSONFrame{}, &NDJSONProtocolError{Code: "ndjson-kind-missing"}
	}

	frame := NDJSONFrame{
		SchemaVersion: ver,
		Kind:          NDJSONFrameKind(normKind),
		RequestID:     strings.TrimSpace(raw.RequestID),
	}

	switch frame.Kind {
	case FrameKindEvent:
		evBytes := bytes.TrimSpace(raw.Event)
		if len(evBytes) == 0 || bytes.Equal(evBytes, []byte("null")) {
			return NDJSONFrame{}, &NDJSONProtocolError{Code: "ndjson-event-missing"}
		}
		ev, err := ParseEventLine(evBytes)
		if err != nil {
			var epe *EventProtocolError
			if errors.As(err, &epe) && epe != nil {
				if errors.Is(epe, errInvalidSchemaVersion) || errors.Is(epe, errUnsupportedSchemaVersion) {
					return NDJSONFrame{}, &NDJSONProtocolError{
						Code:           epe.Code,
						SchemaVersion:  epe.SchemaVersion,
						SchemaMismatch: true,
						Err:            err,
					}
				}
			}
			return NDJSONFrame{}, &NDJSONProtocolError{
				Code: "ndjson-event-invalid",
				Err:  err,
			}
		}
		frame.Event = &ev
		return frame, nil

	case FrameKindResult:
		resp, err := ParseResponse(trimmed)
		if err != nil {
			return NDJSONFrame{}, &NDJSONProtocolError{
				Code: "ndjson-result-invalid",
				Err:  err,
			}
		}
		frame.Result = resp
		return frame, nil

	default:
		// Unknown response frame kinds are ignored without error (rule 9, section 3).
		return frame, nil
	}
}

// NDJSONReader reads NDJSON frames from an io.Reader across arbitrary chunk
// boundaries without losing partial lines.
type NDJSONReader struct {
	r            io.Reader
	maxLineBytes int
	buf          []byte
	scratch      [4096]byte
	pendingErr   error
	bomChecked   bool
}

// NewNDJSONReader constructs a chunk-safe NDJSONReader. When maxLineBytes <= 0,
// DefaultMaxNDJSONLineBytes is used.
func NewNDJSONReader(r io.Reader, maxLineBytes int) *NDJSONReader {
	if maxLineBytes <= 0 {
		maxLineBytes = DefaultMaxNDJSONLineBytes
	}
	return &NDJSONReader{
		r:            r,
		maxLineBytes: maxLineBytes,
	}
}

// ReadFrame returns the next complete non-empty NDJSON frame. Blank lines are
// skipped. A truncated non-empty trailing buffer at EOF returns an
// *NDJSONProtocolError with Code "ndjson-truncated".
func (nr *NDJSONReader) ReadFrame() (NDJSONFrame, error) {
	if nr == nil || nr.r == nil {
		return NDJSONFrame{}, io.EOF
	}
	for {
		if idx := bytes.IndexByte(nr.buf, '\n'); idx >= 0 {
			rawLine := nr.buf[:idx]
			line := make([]byte, len(rawLine))
			copy(line, rawLine)
			// Compact remaining buffered bytes in place so memory stays bounded.
			remaining := copy(nr.buf, nr.buf[idx+1:])
			nr.buf = nr.buf[:remaining]

			if !nr.bomChecked {
				nr.bomChecked = true
				line = bytes.TrimPrefix(line, []byte{0xEF, 0xBB, 0xBF})
			}
			line = bytes.TrimRight(line, "\r")
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			return ParseNDJSONFrame(line)
		}

		if len(nr.buf) > nr.maxLineBytes {
			return NDJSONFrame{}, &NDJSONProtocolError{Code: "ndjson-line-too-long"}
		}

		if nr.pendingErr != nil {
			err := nr.pendingErr
			nr.pendingErr = nil
			if errors.Is(err, io.EOF) {
				rem := bytes.TrimSpace(bytes.TrimRight(nr.buf, "\r"))
				if !nr.bomChecked {
					nr.bomChecked = true
					rem = bytes.TrimSpace(bytes.TrimPrefix(rem, []byte{0xEF, 0xBB, 0xBF}))
				}
				nr.buf = nr.buf[:0]
				if len(rem) > 0 {
					return NDJSONFrame{}, &NDJSONProtocolError{Code: "ndjson-truncated"}
				}
				return NDJSONFrame{}, io.EOF
			}
			return NDJSONFrame{}, err
		}

		n, err := nr.r.Read(nr.scratch[:])
		if n > 0 {
			nr.buf = append(nr.buf, nr.scratch[:n]...)
		}
		if err != nil {
			nr.pendingErr = err
		}
	}
}
