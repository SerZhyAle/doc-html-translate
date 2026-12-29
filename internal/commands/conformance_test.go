package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func readCommandVectors(t *testing.T, name string, dest any) {
	t.Helper()
	root := os.Getenv("SZA_CONTRACTS_ROOT")
	if root == "" {
		root = os.Getenv("SZA_CONTRACTS_CATALOG")
	}
	if root == "" {
		t.Skip("set SZA_CONTRACTS_ROOT to replay APP-COMMANDS vectors")
	}
	data, err := os.ReadFile(filepath.Join(root, "app-commands", "vectors", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, dest); err != nil {
		t.Fatal(err)
	}
}

func TestAppCommandsGrammar(t *testing.T) {
	var vectors struct {
		Manifest Manifest
		Cases    []struct {
			Name, Outcome, Command, Reason string
			Argv, Values                   []string
			Options                        map[string][]any
			Legacy                         bool
			ExitCode                       int
		}
	}
	readCommandVectors(t, "command-line", &vectors)
	m := &vectors.Manifest
	// The catalog uses bare values. The product marks their destination
	// explicitly, so bind the default verb's path before calling Parse.
	for i := range m.Commands {
		c := &m.Commands[i]
		if c.DefaultFor == m.Exe && len(c.Args) == 1 && c.Args[0].Kind == "path" {
			c.Args[0].Positional = true
		}
	}
	if len(vectors.Cases) < 28 {
		t.Fatal("incomplete command-line vectors")
	}
	for _, tc := range vectors.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			cmd, rest, legacy, problem := m.resolveLine(tc.Argv, m.Exe)
			var inv *Invocation
			if problem == nil && cmd != nil {
				inv, problem = Parse(cmd, rest)
			}
			if problem != nil {
				if tc.Outcome != "refused" || problem.Reason != tc.Reason || tc.ExitCode != ExitUsage {
					t.Fatalf("refused with %s/%d, want %s %s/%d", problem.Reason, ExitUsage, tc.Outcome, tc.Reason, tc.ExitCode)
				}
				return
			}
			if inv == nil || tc.Outcome != "parsed" || cmd.Name != tc.Command || legacy != tc.Legacy {
				t.Fatalf("got command %v, legacy %t, want %s %s legacy %t", cmd, legacy, tc.Outcome, tc.Command, tc.Legacy)
			}
			var values []string
			if pos := cmd.positional(); pos != nil {
				values = inv.Options[pos.Name]
				delete(inv.Options, pos.Name)
			}
			want := make(map[string][]string)
			for key, entries := range tc.Options {
				for _, v := range entries {
					want[key] = append(want[key], fmt.Sprint(v))
				}
			}
			if !reflect.DeepEqual(inv.Options, want) || !slices.Equal(values, tc.Values) {
				t.Fatalf("got %v %q, want %v %q", inv.Options, values, want, tc.Values)
			}
		})
	}
}

func TestAppCommandsWire(t *testing.T) {
	var vectors struct {
		RequestCases []struct {
			Name, Request, ResponseLine string
			Response                    Response
		}
		Readings []struct {
			Name, SentRequestID, ReceivedLine string
			ExitCode                          int
		}
	}
	readCommandVectors(t, "request-response", &vectors)
	if len(vectors.RequestCases) < 13 || len(vectors.Readings) < 8 {
		t.Fatal("incomplete wire vectors")
	}
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range vectors.RequestCases {
		t.Run(tc.Name, func(t *testing.T) {
			var req Request
			err := json.Unmarshal([]byte(tc.Request), &req)
			want := tc.Response
			if want.RequestID != "" {
				if err != nil || req.RequestID != want.RequestID || req.Command != want.Command {
					t.Fatalf("request %v, error %v", req, err)
				}
				// Unknown members may be dropped, but every known request field must survive.
				var input, output map[string]any
				if err := json.Unmarshal([]byte(tc.Request), &input); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(encodeCompact(req), &output); err != nil {
					t.Fatal(err)
				}
				delete(input, "addedLater")
				if !reflect.DeepEqual(input, output) {
					t.Fatalf("request changed: %v vs %v", input, output)
				}
			}
			// Run only the launcher's own verbs and protocol refusals. The
			// other operations belong to the example app, so replay their
			// replies through our writer and reader without executing them.
			var line []byte
			if want.RequestID == "" || want.Reason == ReasonUnknownVerb || want.Reason == ReasonSchema || req.Command == "status" || req.Command == "show" {
				line, _ = HandlePipeRequest(context.Background(), m, &stubInstanceHandler{}, "en", []byte(tc.Request))
			} else {
				var reply Response
				if err := json.Unmarshal([]byte(tc.ResponseLine), &reply); err != nil {
					t.Fatal(err)
				}
				reply.Verdict = ""
				line = encodePipeResponse("en", reply)
			}
			var got Response
			if err := json.Unmarshal(line, &got); err != nil {
				t.Fatal(err)
			}
			if got.SchemaVersion != want.SchemaVersion || got.RequestID != want.RequestID || got.Command != want.Command ||
				got.Status != want.Status || got.ExitCode != want.ExitCode || got.Reason != want.Reason || got.Verdict != want.Verdict {
				t.Fatalf("got %+v, want %+v", got, want)
			}
			if len(want.Data) > 0 {
				var actual, expected any
				if json.Unmarshal(got.Data, &actual) != nil || json.Unmarshal(want.Data, &expected) != nil || !reflect.DeepEqual(actual, expected) {
					t.Errorf("data = %s, want %s", got.Data, want.Data)
				}
			}
		})
	}
	for _, tc := range vectors.Readings {
		t.Run(tc.Name, func(t *testing.T) {
			r := decodePipeResponse(Request{RequestID: tc.SentRequestID}, []byte(tc.ReceivedLine), "en")
			if r.ExitCode != tc.ExitCode {
				t.Errorf("exit %d, want %d", r.ExitCode, tc.ExitCode)
			}
		})
	}
}

func TestAppCommandsVocabulary(t *testing.T) {
	var vectors struct {
		Statuses []string
		Reasons  []struct {
			Reason, Status string
			ExitCode       int
		}
		Verdicts []struct {
			Status, Verdict string
			ExitCode        int
		}
	}
	readCommandVectors(t, "vocabulary", &vectors)
	if len(vectors.Reasons) < 29 || len(vectors.Verdicts) < 17 || !slices.Equal(vectors.Statuses, []string{StatusDone, StatusAccepted, StatusRefused, StatusFailed, StatusBusy}) {
		t.Fatal("unexpected response vocabulary")
	}
	for _, tc := range vectors.Reasons {
		if got := statusForExit(tc.ExitCode, tc.Reason); tc.Status != "" && got != tc.Status {
			t.Errorf("%s: status %s, want %s", tc.Reason, got, tc.Status)
		}
	}
	// Compare actual launcher producers too. Feeding the catalog's own
	// exit code to the classifier alone would miss a changed product code.
	for _, makeReply := range []func(string, string, string) Response{
		notRunningResponse, elevationResponse, busyResponse,
		timeoutResponse, olderInstanceResponse, errorResponse,
	} {
		reply := makeReply("id", "status", "en")
		matched := false
		for _, tc := range vectors.Reasons {
			if tc.Reason == reply.Reason {
				matched = tc.ExitCode == reply.ExitCode && tc.Status == reply.Status
				break
			}
		}
		if !matched || reply.Verdict != VerdictForResponse(reply.Status, reply.ExitCode) {
			t.Errorf("launcher reply outside catalog: %+v", reply)
		}
	}
	for _, tc := range vectors.Verdicts {
		if got := VerdictForResponse(tc.Status, tc.ExitCode); got != tc.Verdict {
			t.Errorf("%s/%d: verdict %s, want %s", tc.Status, tc.ExitCode, got, tc.Verdict)
		}
	}
}

func TestAppCommandsBounds(t *testing.T) {
	type boundary struct {
		Name, Prefix, Filler, Suffix, Outcome, Reason string
		Count, UTF8Bytes, ExitCode                    int
	}
	var vectors struct {
		LineBound, ArgBound            int
		Requests, Arguments, Responses []boundary
	}
	readCommandVectors(t, "size-bounds", &vectors)
	if vectors.LineBound != MaxPipeLineBytes || vectors.ArgBound != MaxArgBytes ||
		len(vectors.Requests) < 3 || len(vectors.Arguments) < 3 || len(vectors.Responses) < 2 {
		t.Fatal("unexpected wire bounds or incomplete cases")
	}
	payload := func(tc boundary) []byte {
		line := []byte(tc.Prefix + strings.Repeat(tc.Filler, tc.Count) + tc.Suffix)
		if len(line) != tc.UTF8Bytes {
			t.Fatalf("%s: %d bytes, want %d", tc.Name, len(line), tc.UTF8Bytes)
		}
		return line
	}
	for _, tc := range vectors.Arguments {
		err := CheckBounds([]string{string(payload(tc))})
		if (err == nil) != (tc.Outcome == "accepted") || err != nil && (err.Reason != tc.Reason || tc.ExitCode != ExitUsage) {
			t.Errorf("%s: got %v, want %s", tc.Name, err, tc.Outcome)
		}
	}
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range vectors.Requests {
		line, _ := HandlePipeRequest(context.Background(), m, &stubInstanceHandler{}, "en", payload(tc))
		var got Response
		if err := json.Unmarshal(line, &got); err != nil {
			t.Fatal(err)
		}
		// The example's note verb is unknown here. Reaching dispatch proves
		// the complete line passed the wire-size check.
		if tc.Outcome == "accepted" {
			if got.Reason != ReasonUnknownVerb {
				t.Errorf("%s: got %s before dispatch", tc.Name, got.Reason)
			}
		} else if got.Reason != tc.Reason || got.ExitCode != tc.ExitCode || got.Status != StatusRefused {
			t.Errorf("%s: unexpected refusal %+v", tc.Name, got)
		}
	}
	for _, tc := range vectors.Responses {
		var original, got Response
		if err := json.Unmarshal(payload(tc), &original); err != nil {
			t.Fatal(err)
		}
		line := encodePipeResponse("en", original)
		if err := json.Unmarshal(line, &got); err != nil {
			t.Fatal(err)
		}
		if len(bytes.TrimRight(line, "\r\n")) > MaxPipeLineBytes || got.RequestID != original.RequestID ||
			got.Reason != tc.Reason || got.ExitCode != tc.ExitCode || (tc.Outcome == "sent" && !bytes.Equal(got.Data, original.Data)) {
			t.Errorf("%s: got %d bytes, reason %q, exit %d", tc.Name, len(line), got.Reason, got.ExitCode)
		}
	}
	// A refused request can contain a huge unknown command. Its echo must
	// not make the replacement failure too large to send.
	reply := encodePipeResponse("en", Response{SchemaVersion: SchemaVersion, Command: strings.Repeat("x", MaxPipeLineBytes), Status: StatusDone})
	if len(reply)-1 > MaxPipeLineBytes || !json.Valid(reply) {
		t.Errorf("invalid replacement response of %d bytes", len(reply))
	}
}
