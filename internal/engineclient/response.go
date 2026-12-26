package engineclient

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strconv"
	"strings"
)

// UndoInfo captures structured undo metadata parsed from either the nested
// `undo` object emitted by cmd/filedo/json_answer.go or the flat
// `undoAvailable`/`undoRunId` fields named in WINDOWS-FILE-ENGINE rule 15.
type UndoInfo struct {
	Available bool
	RunID     string
	Storage   string
	Command   string
}

// ResponseItem represents one structured item entry in an APP-COMMANDS 0.14
// response (`items[]`).
type ResponseItem struct {
	Kind    string `json:"kind"`
	Path    string `json:"path,omitempty"`
	NewPath string `json:"newPath,omitempty"`
	Policy  string `json:"policy,omitempty"`
	Code    string `json:"reason,omitempty"`
	Retries int    `json:"retries,omitempty"`
}

// Response is the parsed APP-COMMANDS 0.14 one-line JSON answer returned by
// `filedo.exe --json`. Raw English `message` prose is stored unexported so
// callers cannot accidentally forward it into logs or user surfaces
// (WINDOWS-FILE-ENGINE rules 16, 18).
type Response struct {
	SchemaVersion int
	Command       string
	Status        string
	Verdict       Verdict
	ExitCode      int
	Reason        string
	HasMessage    bool
	rawMessage    string
	ElapsedMs     int64
	Numbers       map[string]any
	Items         []ResponseItem
	MoreItems     int
	Data          map[string]any
	UndoAvailable bool
	UndoRunID     string
	Undo          *UndoInfo
	FailedList    string
	ClashList     string
	FailedItems   []string
	ClashItems    []string
	FilesLeft     []string
	Reports       []string
}

type rawResponse struct {
	SchemaVersion json.RawMessage `json:"schemaVersion"`
	Command       string          `json:"command"`
	Status        string          `json:"status"`
	Verdict       string          `json:"verdict"`
	ExitCode      int             `json:"exitCode"`
	Reason        string          `json:"reason"`
	Message       string          `json:"message"`
	ElapsedMs     int64           `json:"elapsedMs"`
	Numbers       map[string]any  `json:"numbers"`
	Items         []ResponseItem  `json:"items"`
	MoreItems     int             `json:"moreItems"`
	Data          map[string]any  `json:"data"`
	Undo          json.RawMessage `json:"undo"`
	UndoAvailable *bool           `json:"undoAvailable"`
	UndoRunID     json.RawMessage `json:"undoRunId"`
	FailedList    json.RawMessage `json:"failedList"`
	ClashList     json.RawMessage `json:"clashList"`
	FilesLeft     []string        `json:"filesLeft"`
	Reports       []string        `json:"reports"`
}

type rawUndoObject struct {
	Available *bool           `json:"available"`
	RunID     json.RawMessage `json:"runId"`
	Storage   string          `json:"storage"`
	Command   string          `json:"command"`
}

// ParseResponse decodes a single APP-COMMANDS 0.14 JSON response object.
// Leading UTF-8 BOM and surrounding whitespace are trimmed; trailing tokens
// and non-integer or unsupported schemaVersion values fail with
// FallbackInvalidOutput.
func ParseResponse(raw []byte) (*Response, error) {
	trimmed := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	trimmed = bytes.TrimSpace(trimmed)
	if len(trimmed) == 0 {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Code: "response-json",
		}
	}

	var env rawResponse
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Code: "response-json",
			Err:  err,
		}
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Code: "response-json",
			Err:  err,
		}
	}

	ver, err := parseStrictIntOne(env.SchemaVersion)
	if err != nil {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Code: "response-schema-unsupported",
			Err:  err,
		}
	}

	resp := &Response{
		SchemaVersion: ver,
		Command:       strings.TrimSpace(env.Command),
		Status:        strings.TrimSpace(env.Status),
		Verdict:       Verdict(strings.TrimSpace(env.Verdict)),
		ExitCode:      env.ExitCode,
		Reason:        strings.TrimSpace(env.Reason),
		HasMessage:    strings.TrimSpace(env.Message) != "",
		rawMessage:    env.Message,
		ElapsedMs:     env.ElapsedMs,
		Numbers:       env.Numbers,
		Items:         env.Items,
		MoreItems:     env.MoreItems,
		Data:          env.Data,
		FilesLeft:     env.FilesLeft,
		Reports:       env.Reports,
	}

	populateUndo(resp, env.Undo, env.UndoAvailable, env.UndoRunID)
	populateListField(env.FailedList, env.Data, "failedList", &resp.FailedList, &resp.FailedItems)
	populateListField(env.ClashList, env.Data, "clashList", &resp.ClashList, &resp.ClashItems)

	return resp, nil
}

// OutcomeSummary converts r into the minimal safe summary used by
// ClassifyOutcome and DiagnosticRecord.
func (r *Response) OutcomeSummary() OutcomeSummary {
	if r == nil {
		return OutcomeSummary{}
	}
	return OutcomeSummary{
		Command:       r.Command,
		Status:        r.Status,
		Verdict:       r.Verdict,
		ExitCode:      r.ExitCode,
		Reason:        r.Reason,
		SchemaVersion: r.SchemaVersion,
	}
}

// SafeCounts extracts integer-valued entries from r.Numbers whose keys satisfy
// SanitizeDiagnosticToken. String and path values are omitted.
func (r *Response) SafeCounts() map[string]int64 {
	if r == nil {
		return nil
	}
	return extractSafeIntMap(r.Numbers)
}

func extractSafeIntMap(src map[string]any) map[string]int64 {
	if len(src) == 0 {
		return nil
	}
	var out map[string]int64
	for k, v := range src {
		if SanitizeDiagnosticToken(k) == "" {
			continue
		}
		n, ok := asWholeInt64(v)
		if !ok {
			continue
		}
		if out == nil {
			out = make(map[string]int64)
		}
		out[k] = n
	}
	return out
}

func asWholeInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case json.Number:
		s := strings.TrimSpace(x.String())
		if s == "" || strings.ContainsAny(s, ".eE") {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	case int:
		return int64(x), true
	case int64:
		return x, true
	case int32:
		return int64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x {
			return 0, false
		}
		if x < float64(math.MinInt64) || x >= 9223372036854775808.0 {
			return 0, false
		}
		return int64(x), true
	default:
		return 0, false
	}
}

func parseStrictIntSchemaVersion(raw json.RawMessage) (int, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return 0, false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(string(trimmed))
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseStrictIntOne(raw json.RawMessage) (int, error) {
	v, ok := parseStrictIntSchemaVersion(raw)
	if !ok {
		return 0, errInvalidSchemaVersion
	}
	if v != 1 {
		return v, errUnsupportedSchemaVersion
	}
	return v, nil
}

func parseRunIDRaw(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return strings.TrimSpace(s)
		}
		return ""
	}
	var n int64
	if json.Unmarshal(trimmed, &n) == nil {
		if n == 0 {
			return ""
		}
		return i64toa(n)
	}
	return ""
}

func parseRunIDAny(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		s := strings.TrimSpace(x.String())
		if s == "" || s == "0" || strings.ContainsAny(s, ".eE") {
			return ""
		}
		if _, err := strconv.ParseInt(s, 10, 64); err == nil {
			return s
		}
		return ""
	case int64:
		if x == 0 {
			return ""
		}
		return i64toa(x)
	case int:
		if x == 0 {
			return ""
		}
		return itoa(x)
	case float64:
		if n, ok := asWholeInt64(x); ok && n != 0 {
			return i64toa(n)
		}
		return ""
	default:
		return ""
	}
}

func populateUndo(resp *Response, topUndo json.RawMessage, topAvail *bool, topRunID json.RawMessage) {
	var info UndoInfo
	hasUndo := false

	applyObj := func(raw []byte) {
		var u rawUndoObject
		if json.Unmarshal(raw, &u) != nil {
			return
		}
		hasUndo = true
		if u.Available != nil {
			info.Available = *u.Available
		}
		if id := parseRunIDRaw(u.RunID); id != "" {
			info.RunID = id
		}
		if u.Storage != "" {
			info.Storage = u.Storage
		}
		if u.Command != "" {
			info.Command = u.Command
		}
	}

	if resp.Data != nil {
		if rawDataUndo, ok := resp.Data["undo"]; ok {
			if m, ok := rawDataUndo.(map[string]any); ok {
				hasUndo = true
				if av, ok := m["available"].(bool); ok {
					info.Available = av
				}
				if id := parseRunIDAny(m["runId"]); id != "" {
					info.RunID = id
				}
				if st, ok := m["storage"].(string); ok && st != "" {
					info.Storage = st
				}
				if cmd, ok := m["command"].(string); ok && cmd != "" {
					info.Command = cmd
				}
			}
		}
		if av, ok := resp.Data["undoAvailable"].(bool); ok {
			hasUndo = true
			info.Available = av
		}
		if id := parseRunIDAny(resp.Data["undoRunId"]); id != "" {
			hasUndo = true
			info.RunID = id
		}
	}

	if trimmed := bytes.TrimSpace(topUndo); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		applyObj(trimmed)
	}
	if topAvail != nil {
		hasUndo = true
		info.Available = *topAvail
	}
	if id := parseRunIDRaw(topRunID); id != "" {
		hasUndo = true
		info.RunID = id
	}

	if hasUndo {
		resp.Undo = &info
		resp.UndoAvailable = info.Available
		resp.UndoRunID = info.RunID
	}
}

func populateListField(topRaw json.RawMessage, data map[string]any, key string, pathOut *string, itemsOut *[]string) {
	applyRaw := func(raw json.RawMessage) bool {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return false
		}
		if trimmed[0] == '"' {
			var s string
			if json.Unmarshal(trimmed, &s) == nil {
				*pathOut = s
				return true
			}
		}
		if trimmed[0] == '[' {
			var list []string
			if json.Unmarshal(trimmed, &list) == nil {
				*itemsOut = list
				return true
			}
		}
		return false
	}

	if applyRaw(topRaw) {
		return
	}
	if data == nil {
		return
	}
	v, ok := data[key]
	if !ok || v == nil {
		return
	}
	switch x := v.(type) {
	case string:
		*pathOut = x
	case []string:
		*itemsOut = append([]string(nil), x...)
	case []any:
		list := make([]string, 0, len(x))
		for _, elem := range x {
			if s, ok := elem.(string); ok {
				list = append(list, s)
			}
		}
		*itemsOut = list
	}
}
