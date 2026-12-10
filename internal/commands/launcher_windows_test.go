//go:build windows

package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestColdStartHelperProcess acts as a real Windows subprocess for the APP-COMMANDS 0.4 item AC / C24 tests.
// It exits immediately unless DOCHT_COLD_HELPER is set.
func TestColdStartHelperProcess(t *testing.T) {
	mode := os.Getenv("DOCHT_COLD_HELPER")
	if mode == "" {
		return
	}
	pipeName := os.Getenv("DOCHT_HELPER_PIPE")
	mutexName := os.Getenv("DOCHT_HELPER_MUTEX")

	switch mode {
	case "crash-resident":
		os.Exit(1)

	case "slow-resident":
		lock, acquired, err := AcquireInstanceLock(mutexName)
		if err != nil || !acquired {
			os.Exit(1)
		}
		defer lock.Release()
		// Hold the mutex without ever creating the pipe; safety cap prevents leaks.
		time.Sleep(8 * time.Second)
		os.Exit(0)

	case "resident", "busy-resident":
		lock, acquired, err := AcquireInstanceLock(mutexName)
		if err != nil {
			os.Exit(1)
		}
		if !acquired {
			// Lost concurrent mutex race: mirror launcherBareShow() by forwarding show and exiting (AC.4).
			env := Env{
				Version:   testVersion,
				Lang:      "en",
				PipeName:  pipeName,
				MutexName: mutexName,
			}
			f := &front{env: env}
			resp := f.forward(&Command{Name: "show"}, nil, "", false)
			os.Exit(resp.ExitCode)
		}
		defer lock.Release()

		if delayMs, _ := strconv.Atoi(os.Getenv("DOCHT_HELPER_DELAY_MS")); delayMs > 0 {
			time.Sleep(time.Duration(delayMs) * time.Millisecond)
		}

		m, err := Load()
		if err != nil {
			os.Exit(1)
		}
		quitCh := make(chan struct{})
		var quitOnce sync.Once
		stop := func() { quitOnce.Do(func() { close(quitCh) }) }

		var h InstanceHandler
		if mode == "busy-resident" {
			h = &busyStubHandler{onQuit: stop}
		} else {
			h = &stubInstanceHandler{
				windowOpen: true,
				focused:    true,
				reopened:   true,
				onQuit:     stop,
			}
		}

		ps, err := StartPipeServer(pipeName, func(line []byte) ([]byte, func()) {
			return HandlePipeRequest(context.Background(), m, h, "en", line)
		}, "en")
		if err != nil {
			os.Exit(1)
		}
		defer ps.Close()

		select {
		case <-quitCh:
		case <-time.After(15 * time.Second):
		}
		os.Exit(0)

	case "client":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(1)
		}
		helperEnv := []string{
			"DOCHT_COLD_HELPER=resident",
			"DOCHT_HELPER_PIPE=" + pipeName,
			"DOCHT_HELPER_MUTEX=" + mutexName,
		}
		if d := os.Getenv("DOCHT_HELPER_DELAY_MS"); d != "" {
			helperEnv = append(helperEnv, "DOCHT_HELPER_DELAY_MS="+d)
		}
		env := Env{
			Version:   testVersion,
			Lang:      "en",
			PipeName:  pipeName,
			MutexName: mutexName,
			Launcher: &LauncherHooks{
				PipeName:  pipeName,
				MutexName: mutexName,
				SpawnFirstInstance: func() (SpawnedProcess, error) {
					return spawnDetachedNoInherit(exe, []string{"-test.run=^TestColdStartHelperProcess$"}, helperEnv)
				},
			},
		}
		var args []string
		if raw := os.Getenv("DOCHT_CLIENT_ARGS_JSON"); raw != "" {
			_ = json.Unmarshal([]byte(raw), &args)
		}
		_, code := Front(args, env)
		os.Exit(code)
	}
}

type busyStubHandler struct {
	onQuit func()
}

func (b *busyStubHandler) Status(_ context.Context) (StatusData, int, string, string) {
	return StatusData{}, ExitNotFound, ReasonBusy, MsgLauncherBusy
}

func (b *busyStubHandler) Show(_ context.Context) (ShowData, int, string, string) {
	return ShowData{}, ExitNotFound, ReasonBusy, MsgLauncherBusy
}

func (b *busyStubHandler) Quit(_ context.Context, _ bool) (QuitData, int, string, string, func()) {
	return QuitData{CancelledRuns: 0}, ExitDone, "", MsgQuitDone, b.onQuit
}

func (b *busyStubHandler) Open(_ context.Context, _ []string) (OpenData, int, string, string) {
	return OpenData{}, ExitNotFound, ReasonBusy, MsgLauncherBusy
}

func spawnHelperResident(t *testing.T, mode, pipeName, mutexName string, delayMs int) (*winSpawnedProcess, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	extra := []string{
		"DOCHT_COLD_HELPER=" + mode,
		"DOCHT_HELPER_PIPE=" + pipeName,
		"DOCHT_HELPER_MUTEX=" + mutexName,
	}
	if delayMs > 0 {
		extra = append(extra, fmt.Sprintf("DOCHT_HELPER_DELAY_MS=%d", delayMs))
	}
	return spawnDetachedNoInherit(exe, []string{"-test.run=^TestColdStartHelperProcess$"}, extra)
}

func quitTestResident(pipeName, mutexName string) {
	var c capture
	env := c.env()
	env.PipeName = pipeName
	env.MutexName = mutexName
	_, _ = Front([]string{"quit", "--cancel-runs"}, env)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		exists, _ := mutexExists(mutexName)
		if !exists {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func terminateTestProcess(pid uint32) {
	if pid == 0 {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return
	}
	_ = windows.TerminateProcess(h, 1)
	_, _ = windows.WaitForSingleObject(h, 1000)
	_ = windows.CloseHandle(h)
}

// C24 / AC.2: A cold canonical `show` called with piped stdout starts a detached resident inheriting no
// standard handles, exits 0 with its answer and --result file, and releases the caller's pipe while the
// resident continues running.
func TestColdStartShowPipedReturnsWhileResidentStaysAlive(t *testing.T) {
	pipeName, mutexName := uniqueTestPipeAndMutex()
	t.Cleanup(func() { quitTestResident(pipeName, mutexName) })

	dir := t.TempDir()
	resPath := filepath.Join(dir, "show-result.json")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	argsJSON, _ := json.Marshal([]string{"show", "--json", "--result", resPath})

	cmd := exec.Command(exe, "-test.run=^TestColdStartHelperProcess$")
	cmd.Env = append(os.Environ(),
		"DOCHT_COLD_HELPER=client",
		"DOCHT_HELPER_PIPE="+pipeName,
		"DOCHT_HELPER_MUTEX="+mutexName,
		"DOCHT_CLIENT_ARGS_JSON="+string(argsJSON),
	)

	// Explicitly pipe stdout and stderr: if the resident inherited either handle, io.ReadAll would block
	// for 15s (the resident's safety timeout) instead of returning as soon as the client exits.
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	clientPID := cmd.Process.Pid

	done := make(chan struct{})
	var outBytes, errBytes []byte
	var waitErr error
	go func() {
		outBytes, _ = io.ReadAll(stdoutPipe)
		errBytes, _ = io.ReadAll(stderrPipe)
		waitErr = cmd.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(4 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("piped cold show did not return while resident runs (standard handles likely inherited)")
	}
	if waitErr != nil {
		t.Fatalf("client exited with %v (elapsed=%v stdout=%q stderr=%q)", waitErr, time.Since(start), outBytes, errBytes)
	}

	var resp Response
	if err := json.Unmarshal(bytes.TrimSpace(outBytes), &resp); err != nil {
		t.Fatalf("invalid client stdout JSON %q: %v", outBytes, err)
	}
	if resp.Status != StatusDone || resp.ExitCode != ExitDone {
		t.Fatalf("client response = %+v, want done/0", resp)
	}

	rb, err := os.ReadFile(resPath)
	if err != nil {
		t.Fatalf("--result file missing: %v", err)
	}
	var sd ShowData
	if err := json.Unmarshal(bytes.TrimSpace(rb), &sd); err != nil || !sd.Focused || !sd.Reopened {
		t.Fatalf("--result data = %q (err=%v, parsed=%+v)", rb, err, sd)
	}

	// Resident must still be alive as a separate process after the client exited.
	var sc capture
	senv := sc.env()
	senv.PipeName = pipeName
	senv.MutexName = mutexName
	if handled, code := Front([]string{"status", "--json"}, senv); !handled || code != ExitDone {
		t.Fatalf("status after cold show: handled=%v code=%d err=%q", handled, code, sc.err.String())
	}
	var stResp Response
	_ = json.Unmarshal(bytes.TrimSpace(sc.out.Bytes()), &stResp)
	var st StatusData
	if err := json.Unmarshal(stResp.Data, &st); err != nil || st.PID == 0 || st.PID == clientPID || st.PID == os.Getpid() {
		t.Fatalf("resident status = %+v (clientPID=%d testPID=%d)", st, clientPID, os.Getpid())
	}

	quitTestResident(pipeName, mutexName)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		exists, _ := mutexExists(mutexName)
		if !exists {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	var after capture
	aenv := after.env()
	aenv.PipeName = pipeName
	aenv.MutexName = mutexName
	if handled, code := Front([]string{"status"}, aenv); !handled || code != ExitNotFound {
		t.Fatalf("status after quit: handled=%v code=%d", handled, code)
	}
}

// AC.1 / AC.2: Cold canonical `open --in ...` and default bare `<path>` take the waiting client hand-off,
// while a missing path exits 11 without spawning a resident.
func TestColdStartOpenAndDefaultOpen(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "one.epub")
	f2 := filepath.Join(dir, "two.pdf")
	for _, p := range []string{f1, f2} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("missing path refuses without spawning", func(t *testing.T) {
		pipeName, mutexName := uniqueTestPipeAndMutex()
		var spawned atomic.Int32
		var c capture
		env := c.env()
		env.PipeName = pipeName
		env.MutexName = mutexName
		env.Launcher = &LauncherHooks{
			PipeName:  pipeName,
			MutexName: mutexName,
			SpawnFirstInstance: func() (SpawnedProcess, error) {
				spawned.Add(1)
				return nil, fmt.Errorf("must not spawn")
			},
		}
		if handled, code := Front([]string{"open", "--in", filepath.Join(dir, "missing.epub")}, env); !handled || code != ExitNotFound {
			t.Fatalf("open missing: handled=%v code=%d", handled, code)
		}
		if spawned.Load() != 0 {
			t.Fatalf("SpawnFirstInstance called %d times for missing path, want 0", spawned.Load())
		}
	})

	t.Run("cold canonical open", func(t *testing.T) {
		pipeName, mutexName := uniqueTestPipeAndMutex()
		t.Cleanup(func() { quitTestResident(pipeName, mutexName) })

		resPath := filepath.Join(dir, "open-result.json")
		var c capture
		env := c.env()
		env.PipeName = pipeName
		env.MutexName = mutexName
		env.Launcher = &LauncherHooks{
			PipeName:  pipeName,
			MutexName: mutexName,
			SpawnFirstInstance: func() (SpawnedProcess, error) {
				return spawnHelperResident(t, "resident", pipeName, mutexName, 30)
			},
		}
		if handled, code := Front([]string{"open", "--in", f1, "--in", f2, "--json", "--result", resPath}, env); !handled || code != ExitDone {
			t.Fatalf("cold open: handled=%v code=%d err=%q", handled, code, c.err.String())
		}
		var od OpenData
		rb, err := os.ReadFile(resPath)
		if err != nil || json.Unmarshal(bytes.TrimSpace(rb), &od) != nil || od.Queued != 2 {
			t.Fatalf("open result=%q err=%v parsed=%+v", rb, err, od)
		}
	})

	t.Run("cold defaultFor open", func(t *testing.T) {
		pipeName, mutexName := uniqueTestPipeAndMutex()
		t.Cleanup(func() { quitTestResident(pipeName, mutexName) })

		var c capture
		env := c.env()
		env.PipeName = pipeName
		env.MutexName = mutexName
		env.Launcher = &LauncherHooks{
			PipeName:  pipeName,
			MutexName: mutexName,
			SpawnFirstInstance: func() (SpawnedProcess, error) {
				return spawnHelperResident(t, "resident", pipeName, mutexName, 20)
			},
		}
		if handled, code := Front([]string{f1}, env); !handled || code != ExitDone {
			t.Fatalf("cold defaultFor open: handled=%v code=%d err=%q", handled, code, c.err.String())
		}
	})
}

// AC.4 / C24: Two concurrent cold canonical `show` calls both exit 0 and leave exactly one resident.
func TestColdStartConcurrentCallsLeaveOneResident(t *testing.T) {
	pipeName, mutexName := uniqueTestPipeAndMutex()
	t.Cleanup(func() { quitTestResident(pipeName, mutexName) })

	var spawnedProcsMu sync.Mutex
	var spawnedPIDs []uint32
	t.Cleanup(func() {
		spawnedProcsMu.Lock()
		defer spawnedProcsMu.Unlock()
		for _, pid := range spawnedPIDs {
			terminateTestProcess(pid)
		}
	})

	startGate := make(chan struct{})
	var wg sync.WaitGroup
	codes := make([]int, 2)
	errs := make([]string, 2)

	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate
			var c capture
			env := c.env()
			env.PipeName = pipeName
			env.MutexName = mutexName
			env.Launcher = &LauncherHooks{
				PipeName:  pipeName,
				MutexName: mutexName,
				SpawnFirstInstance: func() (SpawnedProcess, error) {
					p, err := spawnHelperResident(t, "resident", pipeName, mutexName, 50)
					if err == nil && p != nil {
						spawnedProcsMu.Lock()
						spawnedPIDs = append(spawnedPIDs, p.pid)
						spawnedProcsMu.Unlock()
					}
					return p, err
				},
			}
			_, codes[idx] = Front([]string{"show", "--json"}, env)
			errs[idx] = c.err.String()
		}(i)
	}
	close(startGate)
	wg.Wait()

	for i, code := range codes {
		if code != ExitDone {
			t.Fatalf("concurrent caller %d: exit=%d stderr=%q", i, code, errs[i])
		}
	}

	var sc capture
	senv := sc.env()
	senv.PipeName = pipeName
	senv.MutexName = mutexName
	if handled, code := Front([]string{"status", "--json"}, senv); !handled || code != ExitDone {
		t.Fatalf("status after concurrent cold starts: handled=%v code=%d err=%q", handled, code, sc.err.String())
	}
	var stResp Response
	_ = json.Unmarshal(bytes.TrimSpace(sc.out.Bytes()), &stResp)
	var st StatusData
	_ = json.Unmarshal(stResp.Data, &st)
	if st.PID == 0 {
		t.Fatalf("unexpected status data: %+v", st)
	}

	// If two residents were spawned, the losing one must exit on its own leaving only st.PID running.
	spawnedProcsMu.Lock()
	pids := append([]uint32(nil), spawnedPIDs...)
	spawnedProcsMu.Unlock()
	if len(pids) == 2 {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			alive := 0
			for _, pid := range pids {
				if isPIDAlive(pid) {
					alive++
				}
			}
			if alive == 1 {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		alive := 0
		for _, pid := range pids {
			if isPIDAlive(pid) {
				alive++
			}
		}
		if alive != 1 {
			t.Fatalf("expected exactly 1 surviving resident among spawned %v, found %d", pids, alive)
		}
	}
}

func isPIDAlive(pid uint32) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	ev, err := windows.WaitForSingleObject(h, 0)
	return err == nil && ev == uint32(windows.WAIT_TIMEOUT)
}

// AC.3 / C24: A started first instance that does not become ready inside timeoutMs yields exit 2,
// reason "timeout", no --result file, and the started instance is never killed.
func TestColdStartTimeoutExitsTwoWithoutKillingResident(t *testing.T) {
	pipeName, mutexName := uniqueTestPipeAndMutex()
	var residentPID uint32
	t.Cleanup(func() { terminateTestProcess(residentPID) })

	shortMs := 300
	cmd := &Command{Name: "show", TimeoutMs: &shortMs}
	var c capture
	env := c.env()
	env.PipeName = pipeName
	env.MutexName = mutexName
	env.Launcher = &LauncherHooks{
		PipeName:  pipeName,
		MutexName: mutexName,
		SpawnFirstInstance: func() (SpawnedProcess, error) {
			p, err := spawnHelperResident(t, "slow-resident", pipeName, mutexName, 0)
			if err == nil && p != nil {
				residentPID = p.pid
			}
			return p, err
		},
	}

	resPath := filepath.Join(t.TempDir(), "should-not-exist.json")
	f := &front{env: env}
	start := time.Now()
	resp := f.forwardOrColdStart(cmd, nil, resPath, false)
	elapsed := time.Since(start)

	if resp.ExitCode != ExitNotProven || resp.Status != StatusFailed || resp.Reason != ReasonTimeout {
		t.Fatalf("timeout resp = %+v, want exit=2 status=failed reason=timeout", resp)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout took %v, expected near 300ms", elapsed)
	}
	if _, err := os.Stat(resPath); err == nil {
		t.Fatal("--result file was created on timeout")
	}
	if residentPID == 0 || !isPIDAlive(residentPID) {
		t.Fatalf("started resident pid=%d was killed or exited prematurely on client timeout", residentPID)
	}
}

// AC.3: A start that exits with no instance holding the claim before the request was accepted
// returns failed, reason "error", exit 1 promptly without waiting for timeoutMs.
func TestColdStartEarlyExitWithoutClaimReturnsError(t *testing.T) {
	pipeName, mutexName := uniqueTestPipeAndMutex()
	var c capture
	env := c.env()
	env.PipeName = pipeName
	env.MutexName = mutexName
	env.Launcher = &LauncherHooks{
		PipeName:  pipeName,
		MutexName: mutexName,
		SpawnFirstInstance: func() (SpawnedProcess, error) {
			return spawnHelperResident(t, "crash-resident", pipeName, mutexName, 0)
		},
	}

	start := time.Now()
	handled, code := Front([]string{"show", "--json"}, env)
	elapsed := time.Since(start)
	if !handled || code != ExitFailed {
		t.Fatalf("crash-resident show: handled=%v code=%d stdout=%q stderr=%q", handled, code, c.out.String(), c.err.String())
	}
	if elapsed > 3*time.Second {
		t.Fatalf("early-exit detection took %v, should fail promptly instead of waiting 10s", elapsed)
	}
	var resp Response
	if err := json.Unmarshal(bytes.TrimSpace(c.out.Bytes()), &resp); err != nil {
		t.Fatalf("invalid json %q: %v", c.out.String(), err)
	}
	if resp.Status != StatusFailed || resp.Reason != ReasonError || resp.ExitCode != ExitFailed {
		t.Fatalf("resp = %+v, want failed/error/1", resp)
	}
}

// AC.3: A `busy` answer from the starting instance is the client's answer (exit 11, reason "busy").
func TestColdStartBusyFromStartingInstanceReturnsBusy(t *testing.T) {
	pipeName, mutexName := uniqueTestPipeAndMutex()
	t.Cleanup(func() { quitTestResident(pipeName, mutexName) })

	var c capture
	env := c.env()
	env.PipeName = pipeName
	env.MutexName = mutexName
	env.Launcher = &LauncherHooks{
		PipeName:  pipeName,
		MutexName: mutexName,
		SpawnFirstInstance: func() (SpawnedProcess, error) {
			return spawnHelperResident(t, "busy-resident", pipeName, mutexName, 20)
		},
	}

	handled, code := Front([]string{"show", "--json"}, env)
	if !handled || code != ExitNotFound {
		t.Fatalf("busy-resident show: handled=%v code=%d stdout=%q stderr=%q", handled, code, c.out.String(), c.err.String())
	}
	var resp Response
	if err := json.Unmarshal(bytes.TrimSpace(c.out.Bytes()), &resp); err != nil {
		t.Fatalf("invalid json %q: %v", c.out.String(), err)
	}
	if resp.Status != StatusBusy || resp.Reason != ReasonBusy || resp.ExitCode != ExitNotFound {
		t.Fatalf("resp = %+v, want busy/busy/11", resp)
	}
}

// AC.1 / AA / C21: Bare empty start ("") keeps becoming the first instance on cold start without spawning.
func TestColdStartBareShowStillBecomesFirstInstance(t *testing.T) {
	pipeName, mutexName := uniqueTestPipeAndMutex()
	var becameFirst, spawned atomic.Int32
	var c capture
	env := c.env()
	env.PipeName = pipeName
	env.MutexName = mutexName
	env.Launcher = &LauncherHooks{
		PipeName:  pipeName,
		MutexName: mutexName,
		StartFirstInstance: func(lock InstanceLock, files []string, onReady func()) int {
			if lock != nil {
				defer lock.Release()
			}
			becameFirst.Add(1)
			return ExitDone
		},
		SpawnFirstInstance: func() (SpawnedProcess, error) {
			spawned.Add(1)
			return nil, fmt.Errorf("bare show must not spawn")
		},
	}

	handled, code := Front(nil, env)
	if !handled || code != ExitDone || becameFirst.Load() != 1 || spawned.Load() != 0 {
		t.Fatalf("bare show: handled=%v code=%d becameFirst=%d spawned=%d", handled, code, becameFirst.Load(), spawned.Load())
	}
	if strings.TrimSpace(c.out.String()) != "" {
		t.Errorf("bare show wrote unexpected stdout %q", c.out.String())
	}
}

func TestPipeFirstInstanceRejectsDuplicate(t *testing.T) {
	pipeName, _ := uniqueTestPipeAndMutex()
	ps1, err := StartPipeServer(pipeName, func(line []byte) ([]byte, func()) {
		return []byte("{}\n"), nil
	}, "en")
	if err != nil {
		t.Fatalf("first StartPipeServer: %v", err)
	}
	defer ps1.Close()

	ps2, err := StartPipeServer(pipeName, func(line []byte) ([]byte, func()) {
		return []byte("{}\n"), nil
	}, "en")
	if err == nil {
		ps2.Close()
		t.Fatalf("second StartPipeServer on %s succeeded; want first-instance rejection", pipeName)
	}
}

func TestPipeOverlappedDeadlineEnforced(t *testing.T) {
	pipeName, _ := uniqueTestPipeAndMutex()
	userSID, _, _ := currentIdentity()
	h, err := createServerPipe(pipeName, userSID)
	if err != nil {
		t.Fatalf("createServerPipe: %v", err)
	}
	defer func() { _ = windows.CloseHandle(h) }()

	if err := writeOverlapped(h, []byte("x\n"), 0, 0); err != windows.ERROR_SEM_TIMEOUT {
		t.Fatalf("writeOverlapped with 0 bound = %v, want ERROR_SEM_TIMEOUT", err)
	}
	_, timedOut, ok := readOverlappedLineStatus(h, 0, 0)
	if !timedOut || ok {
		t.Fatalf("readOverlappedLineStatus with 0 bound = (timedOut=%v, ok=%v), want (true, false)", timedOut, ok)
	}
}

func TestPipeServerCloseDrainsConnect(t *testing.T) {
	pipeName, _ := uniqueTestPipeAndMutex()
	ps, err := StartPipeServer(pipeName, func(line []byte) ([]byte, func()) {
		return []byte("{}\n"), nil
	}, "en")
	if err != nil {
		t.Fatalf("StartPipeServer: %v", err)
	}
	// Give serve() a moment to enter overlapped ConnectNamedPipe, then Close() must cancel and drain cleanly.
	time.Sleep(15 * time.Millisecond)
	ps.Close()
}
