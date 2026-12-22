package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"doc-html-translate/internal/commands"
)

var uiTestSeq atomic.Int64

func newTestPipeMutex() (string, string) {
	n := uiTestSeq.Add(1)
	pid := os.Getpid()
	return fmt.Sprintf(`\\.\pipe\DocHtmlTranslate_UITest_%d_%d`, pid, n),
		fmt.Sprintf(`Local\DocHtmlTranslate_UITest_%d_%d`, pid, n)
}

func TestInstanceCommandStatusShowQuitOpenAndEvents(t *testing.T) {
	m, err := commands.Load()
	if err != nil {
		t.Fatal(err)
	}
	pipeName, mutexName := newTestPipeMutex()
	lock, acquired, err := commands.AcquireInstanceLock(mutexName)
	if err != nil || !acquired {
		t.Fatalf("AcquireInstanceLock: acquired=%v err=%v", acquired, err)
	}
	defer lock.Release()

	var winOpen atomic.Bool
	var runsActive atomic.Int64
	var cancelled atomic.Int64
	var openedWindow atomic.Int64
	var raisedWindow atomic.Int64
	var quitTriggered atomic.Bool

	st := &instanceState{
		version:     "26.1116.0001",
		subs:        map[chan openEventMsg]struct{}{},
		acks:        map[string]chan int{},
		windowOpen:  winOpen.Load,
		activeRuns:  func() int { return int(runsActive.Load()) },
		cancelRuns:  func() int { n := runsActive.Load(); cancelled.Store(n); runsActive.Store(0); return int(n) },
		isClosing:   func() bool { return false },
		setClosing:  func() {},
		openWindow:  func() { openedWindow.Add(1) },
		raiseWindow: func() (bool, bool) { raisedWindow.Add(1); return true, true },
		onQuit:      func() { quitTriggered.Store(true) },
	}

	ps, err := commands.StartPipeServer(pipeName, func(line []byte) ([]byte, func()) {
		return commands.HandlePipeRequest(context.Background(), m, st, "en", line)
	}, "en")
	if err != nil {
		t.Fatalf("StartPipeServer: %v", err)
	}
	defer ps.Close()

	var outBuf, errBuf bytes.Buffer
	env := commands.Env{
		Version:   "26.1116.0001",
		Open:      func() (io.Writer, io.Writer) { return &outBuf, &errBuf },
		Lang:      "en",
		PipeName:  pipeName,
		MutexName: mutexName,
		Launcher:  &commands.LauncherHooks{PipeName: pipeName, MutexName: mutexName},
	}

	// 1. status while no page is open -> windowOpen=false, acceptsRestrictedCommands=false.
	outBuf.Reset()
	errBuf.Reset()
	if handled, code := commands.Front([]string{"status", "--json"}, env); !handled || code != commands.ExitDone {
		t.Fatalf("status: handled=%v code=%d err=%q", handled, code, errBuf.String())
	}
	var statusResp commands.Response
	if err := json.Unmarshal(bytes.TrimSpace(outBuf.Bytes()), &statusResp); err != nil {
		t.Fatalf("invalid status json: %v", err)
	}
	var sd commands.StatusData
	if err := json.Unmarshal(statusResp.Data, &sd); err != nil || sd.WindowOpen || sd.AcceptsRestrictedCommands || sd.PID != os.Getpid() {
		t.Fatalf("unexpected status data: %+v (err=%v)", sd, err)
	}

	// 2. show while no page is open -> reopened=true, openWindow called once.
	outBuf.Reset()
	if handled, code := commands.Front([]string{"show", "--json"}, env); !handled || code != commands.ExitDone {
		t.Fatalf("show cold: handled=%v code=%d", handled, code)
	}
	var showResp commands.Response
	_ = json.Unmarshal(bytes.TrimSpace(outBuf.Bytes()), &showResp)
	var sh1 commands.ShowData
	_ = json.Unmarshal(showResp.Data, &sh1)
	if !sh1.Reopened || openedWindow.Load() != 1 {
		t.Fatalf("show without page: %+v, opened=%d", sh1, openedWindow.Load())
	}

	// 3. show while page is open -> reopened=false, raiseWindow called.
	winOpen.Store(true)
	outBuf.Reset()
	if handled, code := commands.Front([]string{"show", "--json"}, env); !handled || code != commands.ExitDone {
		t.Fatalf("show warm: handled=%v code=%d", handled, code)
	}
	_ = json.Unmarshal(bytes.TrimSpace(outBuf.Bytes()), &showResp)
	var sh2 commands.ShowData
	_ = json.Unmarshal(showResp.Data, &sh2)
	if sh2.Reopened || !sh2.Focused || raisedWindow.Load() != 1 {
		t.Fatalf("show with page: %+v, raised=%d", sh2, raisedWindow.Load())
	}

	// 4. open before /api/events connects -> populates /api/initial with both "file" and "files".
	dir := t.TempDir()
	f1 := filepath.Join(dir, "one.epub")
	f2 := filepath.Join(dir, "two.pdf")
	f3 := filepath.Join(dir, "three.txt")
	for _, p := range []string{f1, f2, f3} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	outBuf.Reset()
	if handled, code := commands.Front([]string{"open", "--in", f1, "--in", f2, "--json"}, env); !handled || code != commands.ExitDone {
		t.Fatalf("open initial: handled=%v code=%d err=%q", handled, code, errBuf.String())
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/initial", getOnly(st.handleInitial))
	mux.HandleFunc("/api/events", getOnly(st.handleEvents))
	mux.HandleFunc("/api/events-ack", jsonPost(st.handleEventsAck))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	respInit, err := http.Get(srv.URL + "/api/initial")
	if err != nil {
		t.Fatal(err)
	}
	var initPayload struct {
		File  string   `json:"file"`
		Files []string `json:"files"`
	}
	_ = json.NewDecoder(respInit.Body).Decode(&initPayload)
	_ = respInit.Body.Close()
	if initPayload.File != f1 || len(initPayload.Files) != 2 || initPayload.Files[1] != f2 {
		t.Fatalf("/api/initial = %+v", initPayload)
	}

	// 5. Connect /api/events and verify open pushes f3 to the live stream and receives ack.
	evCtx, evCancel := context.WithCancel(context.Background())
	defer evCancel()
	evReq, _ := http.NewRequestWithContext(evCtx, http.MethodGet, srv.URL+"/api/events", nil)
	evResp, err := http.DefaultClient.Do(evReq)
	if err != nil {
		t.Fatal(err)
	}
	defer evResp.Body.Close()

	evCh := make(chan openEventMsg, 4)
	go func() {
		sc := bufio.NewScanner(evResp.Body)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var msg openEventMsg
			if json.Unmarshal([]byte(line), &msg) == nil && msg.Type == "open" {
				ackBody, _ := json.Marshal(map[string]any{"id": msg.ID, "queued": len(msg.Paths)})
				_, _ = http.Post(srv.URL+"/api/events-ack", "application/json", bytes.NewReader(ackBody))
				evCh <- msg
			}
		}
	}()

	// Wait briefly until subscriber is registered.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		st.mu.Lock()
		nSubs := len(st.subs)
		st.mu.Unlock()
		if nSubs > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	outBuf.Reset()
	raisedBefore := raisedWindow.Load()
	if handled, code := commands.Front([]string{"open", "--in", f3, "--json"}, env); !handled || code != commands.ExitDone {
		t.Fatalf("open live: handled=%v code=%d err=%q", handled, code, errBuf.String())
	}
	if raisedWindow.Load() <= raisedBefore {
		t.Errorf("open live did not raise the open window (before=%d, after=%d)", raisedBefore, raisedWindow.Load())
	}
	select {
	case got := <-evCh:
		if len(got.Paths) != 1 || got.Paths[0] != f3 {
			t.Fatalf("event paths = %v, want [%s]", got.Paths, f3)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for /api/events open message")
	}

	// 6. quit busy (exit 11) vs quit --cancel-runs (exit 0).
	runsActive.Store(1)
	outBuf.Reset()
	if handled, code := commands.Front([]string{"quit"}, env); !handled || code != commands.ExitNotFound {
		t.Fatalf("quit busy: handled=%v code=%d", handled, code)
	}
	outBuf.Reset()
	if handled, code := commands.Front([]string{"quit", "--cancel-runs", "--json"}, env); !handled || code != commands.ExitDone {
		t.Fatalf("quit cancel-runs: handled=%v code=%d", handled, code)
	}
	if !quitTriggered.Load() || cancelled.Load() != 1 {
		t.Fatalf("quitTriggered=%v cancelled=%d", quitTriggered.Load(), cancelled.Load())
	}
}

func TestInstanceUIHTMLHasEventsHandlerWithoutNewControls(t *testing.T) {
	for _, needle := range []string{"/api/events", "/api/events-ack", "receiveOpenPaths", "d.files"} {
		if !strings.Contains(uiHTML, needle) {
			t.Errorf("ui.html missing %q", needle)
		}
	}
}

// APP-COMMANDS 0.4 item AC / case C24: during a cold start the resident has already triggered
// openAppWindow before its pipe accepts the handed-off `show` or `open`. Neither verb may launch a
// second browser window, and both wait for the window to connect (/api/alive -> notifyWindowOpen)
// before answering done.
func TestInstanceColdStartShowAndOpenCoordinateSingleWindow(t *testing.T) {
	t.Run("cold show waits for initial window without opening a second one", func(t *testing.T) {
		var winOpen atomic.Bool
		var openCalls atomic.Int32
		st := &instanceState{
			version:    "26.1207.0001",
			subs:       map[chan openEventMsg]struct{}{},
			acks:       map[string]chan int{},
			windowOpen: winOpen.Load,
			isClosing:  func() bool { return false },
			openWindow: func() { openCalls.Add(1) },
		}
		st.waitWindowOpen = st.waitForWindowOpen
		st.markWindowOpening()

		done := make(chan struct{})
		var data commands.ShowData
		var code int
		var reason string
		go func() {
			data, code, reason, _ = st.Show(context.Background())
			close(done)
		}()

		select {
		case <-done:
			t.Fatal("Show returned before the browser window connected /api/alive")
		case <-time.After(40 * time.Millisecond):
		}

		winOpen.Store(true)
		st.notifyWindowOpen()

		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("Show did not unblock after notifyWindowOpen")
		}
		if code != commands.ExitDone || reason != "" || !data.Reopened || !data.Focused {
			t.Fatalf("Show = (%+v, %d, %q), want reopened/focused exit 0", data, code, reason)
		}
		if openCalls.Load() != 0 {
			t.Fatalf("Show called openWindow %d times while initial launch was already in flight, want 0", openCalls.Load())
		}
	})

	t.Run("cold show times out cleanly and clears opening flag", func(t *testing.T) {
		var openCalls atomic.Int32
		st := &instanceState{
			version:    "26.1207.0001",
			subs:       map[chan openEventMsg]struct{}{},
			acks:       map[string]chan int{},
			windowOpen: func() bool { return false },
			isClosing:  func() bool { return false },
			openWindow: func() { openCalls.Add(1) },
		}
		st.waitWindowOpen = st.waitForWindowOpen
		st.markWindowOpening()

		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		_, code, reason, _ := st.Show(ctx)
		if code != commands.ExitNotProven || reason != commands.ReasonTimeout {
			t.Fatalf("timed-out Show = (code=%d, reason=%q), want 2/timeout", code, reason)
		}
		if openCalls.Load() != 0 {
			t.Fatalf("openCalls = %d, want 0 during initial opening window", openCalls.Load())
		}

		// After the timed-out attempt cleared openingSince, a later Show tries openWindow once.
		ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel2()
		_, _, _, _ = st.Show(ctx2)
		if openCalls.Load() != 1 {
			t.Fatalf("follow-up Show openCalls = %d, want 1", openCalls.Load())
		}
	})

	t.Run("cold open queues initial files without opening a second window", func(t *testing.T) {
		var winOpen atomic.Bool
		var openCalls atomic.Int32
		st := &instanceState{
			version:    "26.1207.0001",
			subs:       map[chan openEventMsg]struct{}{},
			acks:       map[string]chan int{},
			windowOpen: winOpen.Load,
			isClosing:  func() bool { return false },
			openWindow: func() { openCalls.Add(1) },
		}
		st.waitWindowOpen = st.waitForWindowOpen
		st.markWindowOpening()

		done := make(chan struct{})
		var data commands.OpenData
		var code int
		go func() {
			data, code, _, _ = st.Open(context.Background(), []string{`C:\books\cold.epub`})
			close(done)
		}()

		select {
		case <-done:
			t.Fatal("Open returned before window connected")
		case <-time.After(40 * time.Millisecond):
		}

		winOpen.Store(true)
		st.notifyWindowOpen()

		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("Open did not unblock after notifyWindowOpen")
		}
		if code != commands.ExitDone || data.Queued != 1 || !data.Reopened {
			t.Fatalf("Open = (%+v, %d), want queued=1 reopened=true exit=0", data, code)
		}
		if openCalls.Load() != 0 {
			t.Fatalf("Open called openWindow %d times while initial launch was in flight, want 0", openCalls.Load())
		}
		if len(st.initial) != 1 || st.initial[0] != `C:\books\cold.epub` {
			t.Fatalf("st.initial = %v, want [C:\\books\\cold.epub]", st.initial)
		}
	})
}

func TestInstanceIPCHeartbeatRaces(t *testing.T) {
	t.Run("Show handles nil raiseWindow without panic", func(t *testing.T) {
		st := &instanceState{
			version:    "26.1207.0001",
			subs:       map[chan openEventMsg]struct{}{},
			acks:       map[string]chan int{},
			windowOpen: func() bool { return true },
			isClosing:  func() bool { return false },
		}
		data, code, reason, _ := st.Show(context.Background())
		if code != commands.ExitDone || reason != "" || data.Focused || data.Reopened {
			t.Fatalf("Show with nil raiseWindow = (%+v, %d, %q), want focused=false reopened=false exit=0", data, code, reason)
		}
	})

	t.Run("handleInitial clears initial files after first fetch", func(t *testing.T) {
		st := &instanceState{
			subs: map[chan openEventMsg]struct{}{},
			acks: map[string]chan int{},
		}
		st.setInitialFiles([]string{`C:\books\first.epub`})

		rec1 := httptest.NewRecorder()
		st.handleInitial(rec1, httptest.NewRequest(http.MethodGet, "/api/initial", nil))
		var p1 struct {
			File  string   `json:"file"`
			Files []string `json:"files"`
		}
		if err := json.NewDecoder(rec1.Body).Decode(&p1); err != nil {
			t.Fatal(err)
		}
		if p1.File != `C:\books\first.epub` || len(p1.Files) != 1 {
			t.Fatalf("first /api/initial = %+v", p1)
		}

		rec2 := httptest.NewRecorder()
		st.handleInitial(rec2, httptest.NewRequest(http.MethodGet, "/api/initial", nil))
		var p2 struct {
			File  string   `json:"file"`
			Files []string `json:"files"`
		}
		if err := json.NewDecoder(rec2.Body).Decode(&p2); err != nil {
			t.Fatal(err)
		}
		if p2.File != "" || len(p2.Files) != 0 {
			t.Fatalf("second /api/initial = %+v, want empty", p2)
		}
	})

	t.Run("pushOpenPaths raises window when no subscribers and window is open", func(t *testing.T) {
		var raised atomic.Int32
		st := &instanceState{
			subs:        map[chan openEventMsg]struct{}{},
			acks:        map[string]chan int{},
			windowOpen:  func() bool { return true },
			isClosing:   func() bool { return false },
			raiseWindow: func() (bool, bool) { raised.Add(1); return true, true },
		}
		queued, reopened, ok := st.pushOpenPaths(context.Background(), []string{`C:\books\a.epub`})
		if !ok || reopened || queued != 1 || raised.Load() != 1 {
			t.Fatalf("pushOpenPaths = (queued=%d, reopened=%v, ok=%v, raised=%d), want (1, false, true, 1)", queued, reopened, ok, raised.Load())
		}
	})

	t.Run("pushOpenPaths returns ok=false when subscriber channel is full", func(t *testing.T) {
		ch := make(chan openEventMsg, 1)
		ch <- openEventMsg{Type: "open"}
		st := &instanceState{
			subs:       map[chan openEventMsg]struct{}{ch: {}},
			acks:       map[string]chan int{},
			windowOpen: func() bool { return true },
			isClosing:  func() bool { return false },
		}
		_, _, ok := st.pushOpenPaths(context.Background(), []string{`C:\books\full.epub`})
		if ok {
			t.Fatal("pushOpenPaths returned ok=true when all subscriber channels were full")
		}
	})

	t.Run("pushOpenPaths returns ok=false on context cancel and ack timeout", func(t *testing.T) {
		ch := make(chan openEventMsg, 2)
		st := &instanceState{
			subs:       map[chan openEventMsg]struct{}{ch: {}},
			acks:       map[string]chan int{},
			windowOpen: func() bool { return true },
			isClosing:  func() bool { return false },
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		if _, _, ok := st.pushOpenPaths(ctx, []string{`C:\books\cancel.epub`}); ok {
			t.Fatal("pushOpenPaths returned ok=true after ctx.Done()")
		}
		if _, _, ok := st.pushOpenPaths(context.Background(), []string{`C:\books\timeout.epub`}); ok {
			t.Fatal("pushOpenPaths returned ok=true after 400ms ack timeout")
		}
	})

	t.Run("watchHeartbeat shuts down server and returns cleanly without os.Exit", func(t *testing.T) {
		origTick := watchdogTick
		origClosing := closing.Load()
		origLastPing := lastPing.Load()
		origActive := activeRuns.Load()
		origAlive := aliveStreams.Load()
		defer func() {
			watchdogTick = origTick
			closing.Store(origClosing)
			lastPing.Store(origLastPing)
			activeRuns.Store(origActive)
			aliveStreams.Store(origAlive)
		}()

		watchdogTick = 10 * time.Millisecond
		closing.Store(false)
		activeRuns.Store(0)
		aliveStreams.Store(0)

		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{}
		serveErr := make(chan error, 1)
		go func() {
			serveErr <- srv.Serve(ln)
		}()

		var shutdownCalled atomic.Bool
		done := make(chan struct{})
		go func() {
			watchHeartbeat(srv, func() { shutdownCalled.Store(true) })
			close(done)
		}()

		// Push lastPing past aliveGrace after watchHeartbeat initializes it.
		time.Sleep(15 * time.Millisecond)
		lastPing.Store(time.Now().Add(-aliveGrace - 10*time.Second).Unix())

		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("watchHeartbeat did not return after grace period elapsed")
		}
		select {
		case err := <-serveErr:
			if err != http.ErrServerClosed {
				t.Fatalf("srv.Serve err = %v, want http.ErrServerClosed", err)
			}
		case <-time.After(time.Second):
			t.Fatal("srv.Serve did not unblock after watchHeartbeat shutdown")
		}
		if !shutdownCalled.Load() {
			t.Fatal("watchHeartbeat did not invoke onShutdown callback")
		}
	})
}

func TestInstanceQuitNotifiesEventsAndClosesWindows(t *testing.T) {
	t.Run("broadcasts quit, closes /api/events stream, waits for windowOpen drop, and calls closeWindows", func(t *testing.T) {
		var winOpen atomic.Bool
		winOpen.Store(true)
		var closingFlag atomic.Bool
		var closeCalled atomic.Int32
		var closeTimeout time.Duration
		var quitHook atomic.Bool

		st := &instanceState{
			version:    "26.1222.0001",
			subs:       map[chan openEventMsg]struct{}{},
			acks:       map[string]chan int{},
			windowOpen: winOpen.Load,
			activeRuns: func() int { return 0 },
			cancelRuns: func() int { return 0 },
			isClosing:  closingFlag.Load,
			setClosing: func() { closingFlag.Store(true) },
			closeWindows: func(timeout time.Duration) int {
				closeTimeout = timeout
				closeCalled.Add(1)
				return 0
			},
			onQuit: func() { quitHook.Store(true) },
		}

		srv := httptest.NewServer(http.HandlerFunc(st.handleEvents))
		defer srv.Close()

		evResp, err := http.Get(srv.URL + "/api/events")
		if err != nil {
			t.Fatal(err)
		}
		defer evResp.Body.Close()

		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			st.mu.Lock()
			n := len(st.subs)
			st.mu.Unlock()
			if n > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}

		gotQuit := make(chan string, 1)
		streamEnded := make(chan struct{})
		go func() {
			defer close(streamEnded)
			sc := bufio.NewScanner(evResp.Body)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line == "" {
					continue
				}
				gotQuit <- line
				winOpen.Store(false)
			}
		}()

		start := time.Now()
		_, code, reason, _, hook := st.Quit(context.Background(), false)
		elapsed := time.Since(start)
		if code != commands.ExitDone || reason != "" || hook == nil {
			t.Fatalf("Quit = (code=%d, reason=%q, hookNil=%v), want 0 and non-nil hook", code, reason, hook == nil)
		}
		select {
		case line := <-gotQuit:
			if line != `{"type":"quit"}` {
				t.Fatalf("events quit payload = %q, want {\"type\":\"quit\"}", line)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for quit event on /api/events")
		}
		select {
		case <-streamEnded:
		case <-time.After(time.Second):
			t.Fatal("/api/events stream did not close after sending quit")
		}
		if closeCalled.Load() != 1 || closeTimeout != quitCloseGrace {
			t.Fatalf("closeWindows called=%d timeout=%v, want 1 and %v", closeCalled.Load(), closeTimeout, quitCloseGrace)
		}
		if elapsed >= quitEventGrace {
			t.Fatalf("Quit took %v, expected early return once windowOpen dropped", elapsed)
		}
		hook()
		if !quitHook.Load() {
			t.Fatal("returned onQuit hook did not run")
		}
	})

	t.Run("no subscribers skips quitEventGrace and calls closeWindows clamped to ctx deadline", func(t *testing.T) {
		var closeCalled atomic.Int32
		var gotTimeout time.Duration
		st := &instanceState{
			version:    "26.1222.0001",
			subs:       map[chan openEventMsg]struct{}{},
			acks:       map[string]chan int{},
			windowOpen: func() bool { return true },
			activeRuns: func() int { return 0 },
			cancelRuns: func() int { return 0 },
			isClosing:  func() bool { return false },
			setClosing: func() {},
			closeWindows: func(timeout time.Duration) int {
				gotTimeout = timeout
				closeCalled.Add(1)
				return 0
			},
		}

		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, code, _, _, _ := st.Quit(ctx, false)
		elapsed := time.Since(start)
		if code != commands.ExitDone {
			t.Fatalf("Quit code = %d, want 0", code)
		}
		if closeCalled.Load() != 1 {
			t.Fatalf("closeWindows called = %d, want 1", closeCalled.Load())
		}
		if gotTimeout <= 0 || gotTimeout > 150*time.Millisecond {
			t.Fatalf("closeWindows timeout = %v, expected clamped to ctx deadline (~120ms)", gotTimeout)
		}
		if elapsed >= quitEventGrace {
			t.Fatalf("Quit took %v, should skip quitEventGrace when no subscribers exist", elapsed)
		}
	})

	t.Run("expired ctx still calls closeWindows with zero timeout", func(t *testing.T) {
		var gotTimeout time.Duration = -1
		st := &instanceState{
			version:    "26.1222.0001",
			subs:       map[chan openEventMsg]struct{}{},
			acks:       map[string]chan int{},
			windowOpen: func() bool { return true },
			activeRuns: func() int { return 0 },
			cancelRuns: func() int { return 0 },
			isClosing:  func() bool { return false },
			setClosing: func() {},
			closeWindows: func(timeout time.Duration) int {
				gotTimeout = timeout
				return 0
			},
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, code, _, _, _ := st.Quit(ctx, false)
		if code != commands.ExitDone || gotTimeout != 0 {
			t.Fatalf("Quit code=%d gotTimeout=%v, want 0 and 0", code, gotTimeout)
		}
	})
}

func TestUIQuitEventStopsHeartbeatAndClosesWindow(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is needed for the GUI quit event test")
	}
	cmd := exec.Command("node", "--test", "ui_quit_test.mjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("GUI quit event test: %v\n%s", err, output)
	}
}
