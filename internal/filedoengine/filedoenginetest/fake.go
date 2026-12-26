// Package filedoenginetest provides a stand-in FileDO executable for unit tests
// across packages without requiring a live FileDO binary or modifying user state.
//
// A package test calls RunIfFake first in TestMain and points DOCHT_FILEDO_EXE at
// os.Args[0]; setting ModeEnv activates the fake responses.
package filedoenginetest

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// ModeEnv selects the fake behavior (ok, file-in-use, cancelled, etc.).
	ModeEnv = "DOCHT_FAKE_FILEDO_ENGINE"
	// TierBEnv enables advertising and serving `engine serve` when set to "1".
	TierBEnv = "DOCHT_FAKE_FILEDO_TIERB"
	// NoHistEnv disables advertising `nohist` when set to "0".
	NoHistEnv = "DOCHT_FAKE_FILEDO_NOHIST"
	// LogEnv appends one line per invocation (state dir, pid, argv) to this file.
	LogEnv = "DOCHT_FAKE_FILEDO_LOG"
	// RawProse is injected into JSON `message` fields so tests assert zero leaks.
	RawProse = "RAW_FILEDO_ENGLISH_MESSAGE"
)

// RunIfFake runs the fake FileDO CLI and exits when ModeEnv is set; otherwise it returns.
func RunIfFake() {
	mode := os.Getenv(ModeEnv)
	if mode == "" {
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "commands" && os.Args[2] == "--json" {
		emitManifest()
		os.Exit(0)
	}
	if len(os.Args) >= 3 && os.Args[1] == "engine" && os.Args[2] == "serve" {
		serveTierB(mode)
		os.Exit(0)
	}
	resp, code := executeArgs(mode, "tiera", os.Args[1:])
	if mode == "invalid-json" {
		fmt.Println("not-json")
		os.Exit(0)
	}
	if mode == "crash" {
		os.Exit(99)
	}
	b, _ := json.Marshal(resp)
	fmt.Println(string(b))
	os.Exit(code)
}

func appendLog(line string) {
	p := os.Getenv(LogEnv)
	if p == "" {
		return
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.WriteString(line + "\n")
}

func emitManifest() {
	addNoHist := os.Getenv(NoHistEnv) != "0"
	opts := func(base ...string) []string {
		if addNoHist {
			return append(base, "nohist")
		}
		return base
	}
	ops := []map[string]any{
		{
			"name":         "delete",
			"options":      opts("--yes", "--json"),
			"supportsJson": true,
			"exitCodes":    []int{0, 2, 10, 11, 12, 13, 14, 15, 16},
		},
		{
			"name":         "list",
			"options":      opts("--depth", "--type", "--json"),
			"supportsJson": true,
			"exitCodes":    []int{0, 2, 10, 11, 12, 14, 15, 16},
		},
		{
			"name":         "sizes",
			"options":      opts("--depth", "--json"),
			"supportsJson": true,
			"exitCodes":    []int{0, 2, 10, 11, 12, 14, 15, 16},
		},
		{
			"name":         "hash",
			"options":      opts("--algo", "--expect", "--json"),
			"supportsJson": true,
			"exitCodes":    []int{0, 1, 2, 10, 11, 12, 13, 14, 15, 16},
		},
		{
			"name":         "copy",
			"options":      opts("replace", "--json"),
			"supportsJson": true,
			"exitCodes":    []int{0, 1, 2, 10, 11, 12, 13, 14, 15, 16},
		},
	}
	if os.Getenv(TierBEnv) == "1" {
		ops = append(ops, map[string]any{
			"name":         "engine serve",
			"options":      []string{},
			"supportsJson": true,
			"exitCodes":    []int{0, 1, 2, 16},
		})
	}
	manifest := map[string]any{
		"schemaVersion": 1,
		"product":       "FileDO",
		"exe":           "filedo.exe",
		"cliVersion":    "1.2",
		"families": []map[string]any{
			{
				"name":       "target-first",
				"exe":        "filedo.exe",
				"operations": ops,
			},
		},
	}
	b, _ := json.Marshal(manifest)
	fmt.Println(string(b))
}

func serveTierB(mode string) {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req struct {
			SchemaVersion int      `json:"schemaVersion"`
			Kind          string   `json:"kind"`
			RequestID     string   `json:"requestId"`
			Argv          []string `json:"argv"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		if req.Kind != "call" {
			continue
		}
		if mode == "invalid-json" {
			fmt.Println("not-json")
			continue
		}
		if mode == "crash" {
			os.Exit(99)
		}
		resp, _ := executeArgs(mode, "tierb", req.Argv)
		resp["kind"] = "result"
		resp["requestId"] = req.RequestID
		b, _ := json.Marshal(resp)
		fmt.Println(string(b))
	}
}

func errResp(verb string, code int, status, verdict, reason string) (map[string]any, int) {
	return map[string]any{
		"schemaVersion": 1,
		"command":       verb,
		"status":        status,
		"verdict":       verdict,
		"exitCode":      code,
		"reason":        reason,
		"message":       RawProse + " " + verb + " " + reason,
	}, code
}

func executeArgs(mode, transport string, args []string) (map[string]any, int) {
	verb := ""
	if len(args) > 0 {
		verb = args[0]
	}
	appendLog(fmt.Sprintf("%s|pid=%d|state=%s|args=%s", transport, os.Getpid(), os.Getenv("FILEDO_STATE_DIR"), strings.Join(args, " ")))

	switch mode {
	case "file-in-use":
		return errResp(verb, 2, "not-proven", "Not proven", "file-in-use")
	case "cancelled":
		return errResp(verb, 16, "stopped", "Stopped", "cancelled")
	case "access-denied":
		return errResp(verb, 12, "refused", "Not proven", "access-denied")
	case "volume-full":
		return errResp(verb, 13, "failed", "Not proven", "volume-full")
	case "target-missing":
		return errResp(verb, 11, "not-proven", "Not proven", "target-missing")
	case "protected-target":
		return errResp(verb, 12, "refused", "Not proven", "protected-target")
	case "exists":
		return errResp(verb, 10, "refused", "Not proven", "exists")
	case "invalid-json", "crash":
		return map[string]any{}, 0
	}

	if os.Getenv("FILEDO_STATE_DIR") == "" {
		return errResp(verb, 10, "refused", "Not proven", "bad-argument")
	}

	switch verb {
	case "delete":
		var targets []string
		for _, a := range args[1:] {
			if strings.HasPrefix(a, "-") || a == "nohist" {
				break
			}
			targets = append(targets, a)
		}
		if mode == "liar" {
			return map[string]any{"schemaVersion": 1, "command": "delete", "status": "done", "verdict": "Done", "exitCode": 0, "reason": ""}, 0
		}
		for _, target := range targets {
			if err := os.RemoveAll(target); err != nil {
				return errResp("delete", 12, "refused", "Not proven", "access-denied")
			}
		}
		return map[string]any{"schemaVersion": 1, "command": "delete", "status": "done", "verdict": "Done", "exitCode": 0, "reason": ""}, 0

	case "list":
		if len(args) < 2 {
			return errResp("list", 10, "refused", "Not proven", "bad-argument")
		}
		dir := args[1]
		if mode == "incomplete" {
			return map[string]any{
				"schemaVersion": 1, "command": "list", "status": "done", "verdict": "Done", "exitCode": 0,
				"data": map[string]any{"files": []any{}, "incomplete": true},
			}, 0
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return errResp("list", 11, "not-proven", "Not proven", "target-missing")
			}
			return errResp("list", 12, "refused", "Not proven", "access-denied")
		}
		files := make([]map[string]any, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			files = append(files, map[string]any{"path": e.Name(), "sizeBytes": info.Size()})
		}
		return map[string]any{
			"schemaVersion": 1, "command": "list", "status": "done", "verdict": "Done", "exitCode": 0,
			"data": map[string]any{"files": files, "incomplete": false, "truncated": false, "unreadable": []any{}},
		}, 0

	case "sizes":
		if len(args) < 2 {
			return errResp("sizes", 10, "refused", "Not proven", "bad-argument")
		}
		dir := args[1]
		if mode == "incomplete" {
			return map[string]any{
				"schemaVersion": 1, "command": "sizes", "status": "done", "verdict": "Done", "exitCode": 0,
				"data": map[string]any{"incomplete": true},
			}, 0
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return errResp("sizes", 11, "not-proven", "Not proven", "target-missing")
			}
			return errResp("sizes", 12, "refused", "Not proven", "access-denied")
		}
		var count int64
		var total int64
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			count++
			total += info.Size()
		}
		return map[string]any{
			"schemaVersion": 1, "command": "sizes", "status": "done", "verdict": "Done", "exitCode": 0,
			"numbers": map[string]any{"rootFilesCount": count, "rootFilesBytes": total},
			"data": map[string]any{
				"incomplete": false,
				"rootFiles":  map[string]any{"fileCount": count, "sizeBytes": total},
			},
		}, 0

	case "hash":
		if len(args) < 2 {
			return errResp("hash", 10, "refused", "Not proven", "bad-argument")
		}
		target := args[1]
		want := ""
		for i := 2; i < len(args)-1; i++ {
			if args[i] == "--expect" {
				want = strings.ToLower(strings.TrimSpace(args[i+1]))
				break
			}
		}
		if mode == "checksum-mismatch" {
			return map[string]any{
				"schemaVersion": 1, "command": "hash", "status": "defect", "verdict": "Failed", "exitCode": 1,
				"reason": "checksum-mismatch", "message": RawProse + " mismatch",
				"data": map[string]any{"algorithm": "sha256", "expected": want, "actual": strings.Repeat("0", 64), "match": false},
			}, 1
		}
		f, err := os.Open(target)
		if err != nil {
			if os.IsNotExist(err) {
				return errResp("hash", 11, "not-proven", "Not proven", "target-missing")
			}
			return errResp("hash", 12, "refused", "Not proven", "access-denied")
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, f)
		_ = f.Close()
		if copyErr != nil {
			return errResp("hash", 12, "refused", "Not proven", "access-denied")
		}
		got := hex.EncodeToString(h.Sum(nil))
		if want != "" && got != want {
			return map[string]any{
				"schemaVersion": 1, "command": "hash", "status": "defect", "verdict": "Failed", "exitCode": 1,
				"reason": "checksum-mismatch", "message": RawProse + " mismatch",
				"data": map[string]any{"algorithm": "sha256", "expected": want, "actual": got, "match": false},
			}, 1
		}
		return map[string]any{
			"schemaVersion": 1, "command": "hash", "status": "done", "verdict": "Done", "exitCode": 0,
			"data": map[string]any{"algorithm": "sha256", "hash": got, "expected": want, "match": true},
		}, 0

	case "copy":
		if len(args) < 3 {
			return errResp("copy", 10, "refused", "Not proven", "bad-argument")
		}
		src, dst := args[1], args[2]
		if mode == "liar" {
			return map[string]any{"schemaVersion": 1, "command": "copy", "status": "done", "verdict": "Done", "exitCode": 0, "reason": ""}, 0
		}
		if st, err := os.Stat(dst); err == nil && st.IsDir() {
			dst = filepath.Join(dst, filepath.Base(src))
		}
		data, err := os.ReadFile(src)
		if err != nil {
			if os.IsNotExist(err) {
				return errResp("copy", 11, "not-proven", "Not proven", "target-missing")
			}
			return errResp("copy", 12, "refused", "Not proven", "access-denied")
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return errResp("copy", 12, "refused", "Not proven", "access-denied")
		}
		return map[string]any{"schemaVersion": 1, "command": "copy", "status": "done", "verdict": "Done", "exitCode": 0, "reason": ""}, 0
	}
	return errResp(verb, 10, "refused", "Not proven", "bad-argument")
}
