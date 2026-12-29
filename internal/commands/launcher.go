package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/i18n"
)

func (f *front) pipeName() string {
	if f.env.PipeName != "" {
		return f.env.PipeName
	}
	if f.env.Launcher != nil && f.env.Launcher.PipeName != "" {
		return f.env.Launcher.PipeName
	}
	return DefaultPipeName()
}

func (f *front) mutexName() string {
	if f.env.MutexName != "" {
		return f.env.MutexName
	}
	if f.env.Launcher != nil && f.env.Launcher.MutexName != "" {
		return f.env.Launcher.MutexName
	}
	return DefaultMutexName()
}

func notRunningResponse(reqID, cmdName, lang string) Response {
	return Response{
		SchemaVersion: SchemaVersion,
		RequestID:     reqID,
		Command:       cmdName,
		Status:        StatusRefused,
		Verdict:       VerdictNotProven,
		ExitCode:      ExitNotFound,
		Reason:        ReasonNotRunning,
		Message:       i18n.T(lang, msgNotRunning),
	}
}

func elevationResponse(reqID, cmdName, lang string) Response {
	return Response{
		SchemaVersion: SchemaVersion,
		RequestID:     reqID,
		Command:       cmdName,
		Status:        StatusRefused,
		Verdict:       VerdictNotProven,
		ExitCode:      ExitPermission,
		Reason:        ReasonElevation,
		Message:       i18n.T(lang, msgElevationRefused),
	}
}

func busyResponse(reqID, cmdName, lang string) Response {
	return Response{
		SchemaVersion: SchemaVersion,
		RequestID:     reqID,
		Command:       cmdName,
		Status:        StatusBusy,
		Verdict:       VerdictNotProven,
		ExitCode:      ExitNotFound,
		Reason:        ReasonBusy,
		Message:       i18n.T(lang, msgLauncherBusy),
	}
}

func timeoutResponse(reqID, cmdName, lang string) Response {
	return Response{
		SchemaVersion: SchemaVersion,
		RequestID:     reqID,
		Command:       cmdName,
		Status:        StatusFailed,
		Verdict:       VerdictNotProven,
		ExitCode:      ExitNotProven,
		Reason:        ReasonTimeout,
		Message:       i18n.T(lang, msgTimeout),
	}
}

func olderInstanceResponse(reqID, cmdName, lang string) Response {
	return Response{
		SchemaVersion: SchemaVersion,
		RequestID:     reqID,
		Command:       cmdName,
		Status:        StatusRefused,
		Verdict:       VerdictNotProven,
		ExitCode:      ExitNotProven,
		Reason:        ReasonSchema,
		Message:       i18n.T(lang, msgOlderInstance),
	}
}

func errorResponse(reqID, cmdName, lang string) Response {
	return Response{
		SchemaVersion: SchemaVersion,
		RequestID:     reqID,
		Command:       cmdName,
		Status:        StatusFailed,
		Verdict:       VerdictFailed,
		ExitCode:      ExitFailed,
		Reason:        ReasonError,
		Message:       i18n.T(lang, msgPipeFailed),
	}
}

func (f *front) forward(cmd *Command, rawArgs []string, resultPath string, allowFg bool) Response {
	cwd, _ := os.Getwd()
	timeout := 10 * time.Second
	if cmd != nil && cmd.TimeoutMs != nil && *cmd.TimeoutMs > 0 {
		timeout = time.Duration(*cmd.TimeoutMs) * time.Millisecond
	}
	req := Request{
		SchemaVersion: SchemaVersion,
		Command:       cmd.Name,
		Args:          rawArgs,
		WorkingDir:    cwd,
		Origin:        "cli",
		RequestID:     newRequestID(),
		Wait:          "done",
		ResultPath:    resultPath,
	}
	resp := dialAndExchange(f.pipeName(), f.mutexName(), req, DeliveryBound, timeout, allowFg, f.lang())
	if resp.Command == "" {
		resp.Command = req.Command
	}
	return resp
}

// forwardOrColdStart implements the waiting client hand-off of APP-COMMANDS 0.4 item AC:
// the invoked process never acquires the single-instance mutex. If a first instance is already running it
// forwards directly; otherwise it starts the first instance as a separate detached process with no inherited
// standard handles, waits for its pipe listener, forwards the request once, and exits with the answer inside
// the verb's timeoutMs.
func (f *front) forwardOrColdStart(cmd *Command, rawArgs []string, resultPath string, allowFg bool) Response {
	cwd, _ := os.Getwd()
	timeout := 10 * time.Second
	if cmd != nil && cmd.TimeoutMs != nil && *cmd.TimeoutMs > 0 {
		timeout = time.Duration(*cmd.TimeoutMs) * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	req := Request{
		SchemaVersion: SchemaVersion,
		Command:       cmd.Name,
		Args:          rawArgs,
		WorkingDir:    cwd,
		Origin:        "cli",
		RequestID:     newRequestID(),
		Wait:          "done",
		ResultPath:    resultPath,
	}
	pipeName := f.pipeName()
	mutexName := f.mutexName()
	lang := f.lang()

	exists, accessDenied := mutexExists(mutexName)
	if exists || accessDenied {
		rem := time.Until(deadline)
		if rem <= 0 {
			return timeoutResponse(req.RequestID, req.Command, lang)
		}
		deliv := DeliveryBound
		if rem < deliv {
			deliv = rem
		}
		resp := dialAndExchange(pipeName, mutexName, req, deliv, rem, allowFg, lang)
		if resp.Reason != ReasonNotRunning {
			if resp.Command == "" {
				resp.Command = req.Command
			}
			return resp
		}
		if time.Until(deadline) <= 0 {
			return timeoutResponse(req.RequestID, req.Command, lang)
		}
	}

	spawn := defaultSpawnFirstInstance
	if f.env.QueueSpawn != nil {
		spawn = f.env.QueueSpawn // the converter starts the launcher, not another copy of itself
	}
	if f.env.Launcher != nil && f.env.Launcher.SpawnFirstInstance != nil {
		spawn = f.env.Launcher.SpawnFirstInstance
	}
	proc, err := spawn()
	if err != nil {
		return errorResponse(req.RequestID, req.Command, lang)
	}
	if proc != nil {
		defer proc.Close()
	}
	resp := dialColdAndExchange(pipeName, mutexName, req, deadline, allowFg, lang, proc)
	if resp.Command == "" {
		resp.Command = req.Command
	}
	return resp
}

func (f *front) emitForwardResponse(inv *Invocation, resp Response) int {
	asJSON, uerr := inv.Bool("json")
	if uerr != nil {
		return f.refuse(uerr)
	}
	resultPath, uerr := inv.String("result")
	if uerr != nil {
		return f.refuse(uerr)
	}
	if resp.Status == StatusDone && resp.ExitCode == ExitDone && resultPath != "" && len(resp.Data) > 0 {
		out := append(append([]byte(nil), resp.Data...), '\n')
		if err := fsutil.WriteFile(resultPath, out, 0o644); err != nil {
			return f.fail(msgResultFailed)
		}
	}
	stdout, stderr := f.streams()
	if asJSON {
		_, _ = stdout.Write(encodePipeResponse(f.lang(), resp))
		return resp.ExitCode
	}
	if resp.ExitCode == ExitDone {
		fmt.Fprintln(stdout, resp.Message)
	} else {
		fmt.Fprintf(stderr, "Error: %s\n", resp.Message)
	}
	return resp.ExitCode
}

func (f *front) emitLocalDone(cmdName string, inv *Invocation, data any, msgKey string, msgArgs ...any) int {
	asJSON, uerr := inv.Bool("json")
	if uerr != nil {
		return f.refuse(uerr)
	}
	resultPath, uerr := inv.String("result")
	if uerr != nil {
		return f.refuse(uerr)
	}
	raw := encodeCompact(data)
	if resultPath != "" {
		out := append(append([]byte(nil), raw...), '\n')
		if err := fsutil.WriteFile(resultPath, out, 0o644); err != nil {
			return f.fail(msgResultFailed)
		}
	}
	msg := i18n.T(f.lang(), msgKey, msgArgs...)
	stdout, _ := f.streams()
	if asJSON {
		resp := Response{
			SchemaVersion: SchemaVersion,
			RequestID:     newRequestID(),
			Command:       cmdName,
			Status:        StatusDone,
			Verdict:       VerdictDone,
			ExitCode:      ExitDone,
			Message:       msg,
			Data:          raw,
		}
		_, _ = stdout.Write(encodePipeResponse(f.lang(), resp))
		return ExitDone
	}
	fmt.Fprintln(stdout, msg)
	return ExitDone
}

func (f *front) launcherStatus(cmd *Command, inv *Invocation) int {
	if _, uerr := inv.Bool("json"); uerr != nil {
		return f.refuse(uerr)
	}
	resultPath, uerr := inv.String("result")
	if uerr != nil {
		return f.refuse(uerr)
	}
	resp := f.forward(cmd, nil, resultPath, false)
	return f.emitForwardResponse(inv, resp)
}

func (f *front) launcherQuit(cmd *Command, inv *Invocation, _ []string) int {
	cancelRuns, uerr := inv.Bool("cancel-runs")
	if uerr != nil {
		return f.refuse(uerr)
	}
	if _, uerr := inv.Bool("json"); uerr != nil {
		return f.refuse(uerr)
	}
	resultPath, uerr := inv.String("result")
	if uerr != nil {
		return f.refuse(uerr)
	}
	var fwdArgs []string
	if cancelRuns {
		fwdArgs = []string{"--cancel-runs"}
	}
	resp := f.forward(cmd, fwdArgs, resultPath, false)
	if resp.Reason == ReasonNotRunning {
		resp = Response{
			SchemaVersion: SchemaVersion,
			RequestID:     resp.RequestID,
			Command:       cmd.Name,
			Status:        StatusDone,
			Verdict:       VerdictDone,
			ExitCode:      ExitDone,
			Message:       i18n.T(f.lang(), msgNotRunning),
			Data:          encodeCompact(QuitData{CancelledRuns: 0}),
		}
	}
	return f.emitForwardResponse(inv, resp)
}

func (f *front) launcherShow(cmd *Command, inv *Invocation) int {
	if _, uerr := inv.Bool("json"); uerr != nil {
		return f.refuse(uerr)
	}
	resultPath, uerr := inv.String("result")
	if uerr != nil {
		return f.refuse(uerr)
	}
	if f.env.Launcher.BypassSingleInstance {
		return f.env.Launcher.StartFirstInstance(nil, nil, func() {
			_ = f.emitLocalDone(cmd.Name, inv, ShowData{Focused: true, Reopened: true}, msgShowDone)
		})
	}
	resp := f.forwardOrColdStart(cmd, nil, resultPath, true)
	return f.emitForwardResponse(inv, resp)
}

func (f *front) launcherOpen(cmd *Command, inv *Invocation) int {
	if _, uerr := inv.Bool("json"); uerr != nil {
		return f.refuse(uerr)
	}
	resultPath, uerr := inv.String("result")
	if uerr != nil {
		return f.refuse(uerr)
	}
	cwd, _ := os.Getwd()
	paths, missing := resolveExistingPaths(cwd, inv.Strings("in"))
	if missing {
		return f.targetMissing()
	}
	unique := dedupPaths(paths)
	if f.env.Launcher != nil && f.env.Launcher.BypassSingleInstance {
		return f.env.Launcher.StartFirstInstance(nil, unique, func() {
			_ = f.emitLocalDone(cmd.Name, inv, OpenData{Queued: len(unique), Reopened: true}, msgOpenDone, len(unique))
		})
	}
	fwdArgs := make([]string, 0, len(unique)*2)
	for _, p := range unique {
		fwdArgs = append(fwdArgs, "--in", p)
	}
	resp := f.forwardOrColdStart(cmd, fwdArgs, resultPath, true)
	return f.emitForwardResponse(inv, resp)
}

func (f *front) launcherBareShow() int {
	lock, acquired, err := AcquireInstanceLock(f.mutexName())
	if err != nil {
		return ExitFailed
	}
	if acquired {
		return f.env.Launcher.StartFirstInstance(lock, nil, nil)
	}
	showCmd := &Command{Name: "show"}
	resp := f.forward(showCmd, nil, "", true)
	return resp.ExitCode
}

func (f *front) launcherDefaultOpen(args []string) (bool, int) {
	if len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if _, err := os.Stat(args[0]); err != nil {
			return true, f.refuse(usage(ReasonUnknownVerb, msgUnknownCommand, args[0]))
		}
	}
	cwd, _ := os.Getwd()
	paths, missing := resolveExistingPaths(cwd, args)
	if missing {
		return true, f.targetMissing()
	}
	unique := dedupPaths(paths)
	if f.env.Launcher.BypassSingleInstance {
		return false, 0
	}
	fwdArgs := make([]string, 0, len(unique)*2)
	for _, p := range unique {
		fwdArgs = append(fwdArgs, "--in", p)
	}
	openCmd := &Command{Name: "open"}
	if m, err := Load(); err == nil {
		if c := m.Find("open"); c != nil {
			openCmd = c
		}
	}
	resp := f.forwardOrColdStart(openCmd, fwdArgs, "", true)
	if resp.ExitCode != ExitDone {
		_, stderr := f.streams()
		fmt.Fprintf(stderr, "Error: %s\n", resp.Message)
	}
	return true, resp.ExitCode
}

func dedupPaths(paths []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		clean := filepath.Clean(p)
		key := clean
		if runtime.GOOS == "windows" {
			key = strings.ToLower(clean)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, clean)
	}
	return out
}
