package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"doc-html-translate/internal/commands"
)

type openEventMsg struct {
	Type  string   `json:"type"`
	ID    string   `json:"id,omitempty"`
	Paths []string `json:"paths,omitempty"`
}

const (
	windowOpeningWindow = 10 * time.Second
	quitEventGrace      = 600 * time.Millisecond
	quitCloseGrace      = 1400 * time.Millisecond
	quitPollTick        = 25 * time.Millisecond
)

type instanceState struct {
	version        string
	mu             sync.Mutex
	initial        []string
	initialSent    bool
	pendingOpen    []string
	subs           map[chan openEventMsg]struct{}
	acks           map[string]chan int
	seq            atomic.Int64
	openingSince   time.Time
	windowOpenedCh chan struct{}

	windowOpen     func() bool
	waitWindowOpen func(context.Context) bool
	activeRuns     func() int
	cancelRuns     func() int
	isClosing      func() bool
	setClosing     func()
	openWindow     func()
	raiseWindow    func() (found, focused bool)
	closeWindows   func(time.Duration) int
	onQuit         func()
}

func newDefaultInstanceState() *instanceState {
	st := &instanceState{
		version:     Version,
		subs:        map[chan openEventMsg]struct{}{},
		acks:        map[string]chan int{},
		windowOpen:  func() bool { return aliveStreams.Load() > 0 },
		activeRuns:  conversionsCount,
		cancelRuns:  cancelAllRuns,
		isClosing:   isClosing,
		setClosing:  setClosing,
		raiseWindow: func() (bool, bool) { return raiseLauncherWindow() },
	}
	st.waitWindowOpen = st.waitForWindowOpen
	return st
}

func (s *instanceState) markWindowOpening() {
	s.mu.Lock()
	s.markWindowOpeningLocked()
	s.mu.Unlock()
}

func (s *instanceState) markWindowOpeningLocked() {
	s.openingSince = time.Now()
	if s.windowOpenedCh == nil {
		s.windowOpenedCh = make(chan struct{})
	}
}

func (s *instanceState) isWindowOpeningLocked() bool {
	return !s.openingSince.IsZero() && time.Since(s.openingSince) < windowOpeningWindow
}

// notifyWindowOpen records that the browser app window has connected /api/alive, waking any
// cold-start show/open request waiting for the window to appear (APP-COMMANDS 0.4 case C24).
func (s *instanceState) notifyWindowOpen() {
	s.mu.Lock()
	s.openingSince = time.Time{}
	if s.windowOpenedCh != nil {
		close(s.windowOpenedCh)
		s.windowOpenedCh = nil
	}
	s.mu.Unlock()
}

func (s *instanceState) waitForWindowOpen(ctx context.Context) bool {
	if s.windowOpen() {
		return true
	}
	s.mu.Lock()
	if s.windowOpen() {
		s.mu.Unlock()
		return true
	}
	if s.windowOpenedCh == nil {
		s.windowOpenedCh = make(chan struct{})
	}
	ch := s.windowOpenedCh
	s.mu.Unlock()

	select {
	case <-ch:
		return true
	case <-ctx.Done():
		s.mu.Lock()
		s.openingSince = time.Time{}
		s.mu.Unlock()
		return false
	}
}

var uiState = newDefaultInstanceState()

func (s *instanceState) setInitialFiles(paths []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initial = dedupLocalPaths(paths)
	s.initialSent = false
	s.pendingOpen = nil
}

func (s *instanceState) handleInitial(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	files := append([]string(nil), s.initial...)
	s.initial = nil
	s.initialSent = true
	s.mu.Unlock()
	first := ""
	if len(files) > 0 {
		first = files[0]
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"file":  first,
		"files": nonNil(files),
	})
}

func (s *instanceState) handleEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	flusher, _ := w.(http.Flusher)

	ch := make(chan openEventMsg, 16)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	if len(s.pendingOpen) > 0 {
		ch <- openEventMsg{Type: "open", Paths: append([]string(nil), s.pendingOpen...)}
		s.pendingOpen = nil
	}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}()

	// Write one initial newline so headers flush at once and the client stream reader resolves.
	if _, err := w.Write([]byte("\n")); err != nil {
		return
	}
	if flusher != nil {
		flusher.Flush()
	}

	tick := time.NewTicker(aliveKeepalive)
	defer tick.Stop()
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			if err := enc.Encode(msg); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			if msg.Type == "quit" {
				return
			}
		case <-tick.C:
			if _, err := w.Write([]byte("\n")); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func (s *instanceState) handleEventsAck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string `json:"id"`
		Queued int    `json:"queued"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	ch, ok := s.acks[req.ID]
	s.mu.Unlock()
	if ok {
		select {
		case ch <- req.Queued:
		default:
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (s *instanceState) pushOpenPaths(ctx context.Context, paths []string) (queued int, reopened bool, ok bool) {
	unique := dedupLocalPaths(paths)
	if len(unique) == 0 {
		return 0, false, true
	}
	s.mu.Lock()
	if len(s.subs) == 0 {
		var added int
		if !s.initialSent {
			s.initial, added = appendUniquePaths(s.initial, unique)
		} else {
			s.pendingOpen, added = appendUniquePaths(s.pendingOpen, unique)
		}
		winOpen := s.windowOpen()
		needOpen := !winOpen && !s.isWindowOpeningLocked()
		if needOpen {
			s.markWindowOpeningLocked()
		}
		openFn := s.openWindow
		waitFn := s.waitWindowOpen
		raiseFn := s.raiseWindow
		s.mu.Unlock()
		if needOpen && openFn != nil {
			lastPing.Store(time.Now().Unix())
			openFn()
		} else if winOpen && raiseFn != nil {
			_, _ = raiseFn()
		}
		reopened = !winOpen
		if reopened && waitFn != nil && !waitFn(ctx) {
			return added, reopened, false
		}
		return added, reopened, true
	}

	id := fmt.Sprintf("ev-%d", s.seq.Add(1))
	ack := make(chan int, 1)
	s.acks[id] = ack
	msg := openEventMsg{Type: "open", ID: id, Paths: unique}
	delivered := 0
	for ch := range s.subs {
		select {
		case ch <- msg:
			delivered++
		default:
		}
	}
	raiseFn := s.raiseWindow
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.acks, id)
		s.mu.Unlock()
	}()

	if delivered == 0 {
		return 0, false, false
	}

	if raiseFn != nil {
		_, _ = raiseFn()
	}

	timer := time.NewTimer(400 * time.Millisecond)
	defer timer.Stop()
	select {
	case n := <-ack:
		return n, false, true
	case <-timer.C:
		return 0, false, false
	case <-ctx.Done():
		return 0, false, false
	}
}

func (s *instanceState) Status(_ context.Context) (commands.StatusData, int, string, string) {
	if s.isClosing() {
		return commands.StatusData{}, commands.ExitNotFound, commands.ReasonBusy, commands.MsgLauncherBusy
	}
	return commands.StatusData{
		Version:                   s.version,
		PID:                       os.Getpid(),
		WindowOpen:                s.windowOpen(),
		ActiveRuns:                s.activeRuns(),
		AcceptsRestrictedCommands: false,
	}, commands.ExitDone, "", commands.MsgStatusReady
}

func (s *instanceState) Show(ctx context.Context) (commands.ShowData, int, string, string) {
	if s.isClosing() {
		return commands.ShowData{}, commands.ExitNotFound, commands.ReasonBusy, commands.MsgLauncherBusy
	}
	s.mu.Lock()
	if s.windowOpen() {
		raiseFn := s.raiseWindow
		s.mu.Unlock()
		if raiseFn != nil {
			found, focused := raiseFn()
			if found {
				return commands.ShowData{Focused: focused, Reopened: false}, commands.ExitDone, "", commands.MsgShowDone
			}
		}
		return commands.ShowData{Focused: false, Reopened: false}, commands.ExitDone, "", commands.MsgShowDone
	}
	lastPing.Store(time.Now().Unix())
	needOpen := !s.isWindowOpeningLocked()
	if needOpen {
		s.markWindowOpeningLocked()
	}
	openFn := s.openWindow
	waitFn := s.waitWindowOpen
	s.mu.Unlock()
	if needOpen && openFn != nil {
		openFn()
	}
	if waitFn != nil && !waitFn(ctx) {
		if s.isClosing() {
			return commands.ShowData{}, commands.ExitNotFound, commands.ReasonBusy, commands.MsgLauncherBusy
		}
		return commands.ShowData{}, commands.ExitNotProven, commands.ReasonTimeout, commands.MsgTimeout
	}
	return commands.ShowData{Focused: true, Reopened: true}, commands.ExitDone, "", commands.MsgShowDone
}

func (s *instanceState) notifyQuit() int {
	msg := openEventMsg{Type: "quit"}
	s.mu.Lock()
	delivered := 0
	for ch := range s.subs {
		select {
		case ch <- msg:
			delivered++
		default:
		}
	}
	s.mu.Unlock()
	return delivered
}

func (s *instanceState) waitWindowClosed(ctx context.Context, timeout time.Duration) {
	if timeout <= 0 || s.windowOpen == nil || !s.windowOpen() {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	tick := time.NewTicker(quitPollTick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			return
		case <-tick.C:
			if !s.windowOpen() {
				return
			}
		}
	}
}

func (s *instanceState) Quit(ctx context.Context, cancelRuns bool) (commands.QuitData, int, string, string, func()) {
	if s.isClosing() {
		return commands.QuitData{}, commands.ExitNotFound, commands.ReasonBusy, commands.MsgLauncherBusy, nil
	}
	if s.activeRuns() > 0 && !cancelRuns {
		return commands.QuitData{}, commands.ExitNotFound, commands.ReasonBusy, commands.MsgQuitBusy, nil
	}
	s.setClosing()
	cancelled := s.cancelRuns()
	if s.notifyQuit() > 0 {
		s.waitWindowClosed(ctx, quitEventGrace)
	}
	if s.closeWindows != nil {
		grace := quitCloseGrace
		if ctx.Err() != nil {
			grace = 0
		} else if dl, ok := ctx.Deadline(); ok {
			if rem := time.Until(dl); rem < grace {
				grace = rem
			}
		}
		if grace < 0 {
			grace = 0
		}
		_ = s.closeWindows(grace)
	}
	return commands.QuitData{CancelledRuns: cancelled}, commands.ExitDone, "", commands.MsgQuitDone, s.onQuit
}

func (s *instanceState) Open(ctx context.Context, paths []string) (commands.OpenData, int, string, string) {
	if s.isClosing() {
		return commands.OpenData{}, commands.ExitNotFound, commands.ReasonBusy, commands.MsgLauncherBusy
	}
	queued, reopened, ok := s.pushOpenPaths(ctx, paths)
	if !ok {
		if s.isClosing() {
			return commands.OpenData{}, commands.ExitNotFound, commands.ReasonBusy, commands.MsgLauncherBusy
		}
		return commands.OpenData{}, commands.ExitNotProven, commands.ReasonTimeout, commands.MsgTimeout
	}
	return commands.OpenData{Queued: queued, Reopened: reopened}, commands.ExitDone, "", commands.MsgOpenDone
}

func dedupLocalPaths(paths []string) []string {
	out, _ := appendUniquePaths(nil, paths)
	return out
}

func appendUniquePaths(existing, incoming []string) ([]string, int) {
	seen := map[string]bool{}
	out := make([]string, 0, len(existing)+len(incoming))
	keyOf := func(p string) string {
		c := filepath.Clean(p)
		if runtime.GOOS == "windows" {
			return strings.ToLower(c)
		}
		return c
	}
	for _, p := range existing {
		seen[keyOf(p)] = true
		out = append(out, p)
	}
	added := 0
	for _, p := range incoming {
		k := keyOf(p)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
		added++
	}
	return out, added
}
