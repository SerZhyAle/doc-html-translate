// gui_browser.go couples doc-html-ui.exe (DOCHT_GUI_NO_WINDOW=1) with an instrumented
// browser instance (--app=<hostURL> --remote-debugging-port=<port> --user-data-dir=<dir>) and
// runs concurrent P1/P2/P4/P6 monitors across GUI scenes S01, S04, S09, and S14.

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type guiBrowserSession struct {
	host              *guiHostSession
	browser           *browserSession
	probe             *browserProbe
	hwnd              uintptr
	browserProfileDir string
	startToUsableMs   float64
}

func startGUIBrowser(ctx context.Context, env *runEnv, uiBin, profileDir, browserProfileDir, workDir, canary string, extraEnv []string) (*guiBrowserSession, error) {
	exe, err := pickAppBrowser()
	if err != nil {
		return nil, cannotVerify(err)
	}
	port, err := freeLoopbackPort()
	if err != nil {
		return nil, cannotVerify(err)
	}
	if err := os.MkdirAll(browserProfileDir, 0o755); err != nil {
		return nil, err
	}

	t0 := time.Now()
	host, err := startGUIHost(ctx, env, uiBin, profileDir, workDir, canary, extraEnv)
	if err != nil {
		return nil, err
	}

	bSession, err := prelaunchBrowserWithOpts(browserLaunchOpts{
		Exe:         exe,
		Port:        port,
		URL:         host.baseURL + "/",
		Title:       auditWindowMarker,
		UserDataDir: browserProfileDir,
		AppMode:     true,
	})
	if err != nil {
		if bSession != nil {
			_ = bSession.close()
		}
		_ = host.close()
		return nil, cannotVerify(fmt.Errorf("launch instrumented app browser: %w", err))
	}
	if env.watch != nil && bSession.pid > 0 {
		env.watch.exclude(bSession.pid)
	}

	// Wait up to 10 s for the host origin page target to register on CDP.
	var target browserTarget
	targetDeadline := time.Now().Add(10 * time.Second)
	for {
		target, err = bSession.appTarget(ctx, host.baseURL)
		if err == nil {
			break
		}
		if time.Now().After(targetDeadline) || ctx.Err() != nil {
			_ = bSession.close()
			_ = host.close()
			return nil, cannotVerify(fmt.Errorf("app target never appeared on port %d: %w", port, err))
		}
		time.Sleep(100 * time.Millisecond)
	}

	probe, err := connectBrowserProbe(ctx, fmt.Sprintf("http://127.0.0.1:%d", port), target.ID)
	if err != nil {
		_ = bSession.close()
		_ = host.close()
		return nil, cannotVerify(err)
	}

	// Wait for ui.html boot completion (settings + env + status loaded).
	bootExpr := `document.getElementById('btnRun') !== null && !document.documentElement.hasAttribute('data-boot') && (typeof settingsLoaded === 'undefined' || (settingsLoaded && envReady && statusReady))`
	if err := probe.waitCondition(ctx, bootExpr, 15*time.Second); err != nil {
		_ = probe.conn.Close()
		_ = bSession.close()
		_ = host.close()
		return nil, cannotVerify(fmt.Errorf("GUI page did not finish boot: %w", err))
	}
	startToUsableMs := float64(time.Since(t0).Microseconds()) / 1000

	var hwnd uintptr
	if wins, _ := findWindowsByTitle(auditWindowMarker); len(wins) > 0 {
		hwnd = wins[0]
	} else if bSession.pid > 0 {
		if wins, _ := findWindowsByPID(bSession.pid); len(wins) > 0 {
			hwnd = wins[0]
		}
	}

	return &guiBrowserSession{
		host:              host,
		browser:           bSession,
		probe:             probe,
		hwnd:              hwnd,
		browserProfileDir: browserProfileDir,
		startToUsableMs:   startToUsableMs,
	}, nil
}

func (g *guiBrowserSession) close() []procInfo {
	if g == nil {
		return nil
	}
	if g.probe != nil && g.probe.conn != nil {
		_ = g.probe.conn.Close()
		g.probe.conn = nil
	}
	if g.browser != nil {
		_ = g.browser.close()
	}
	if g.host != nil {
		return g.host.close()
	}
	return nil
}

func (g *guiBrowserSession) dismissAssocPromptIfVisible(ctx context.Context, profileDir string) error {
	if g == nil || g.probe == nil {
		return nil
	}
	visible, err := g.probe.evalBool(ctx, `(()=>{const el=document.getElementById('assocPrompt');return !!el && getComputedStyle(el).display!=='none';})()`)
	if err != nil || !visible {
		return nil
	}
	_, err = g.probe.evalBool(ctx, `(()=>{const b=document.getElementById('assocPromptNo');if(b)b.click();return true;})()`)
	if err != nil {
		return err
	}
	_ = g.probe.waitCondition(ctx, `(()=>{const el=document.getElementById('assocPrompt');return !el || getComputedStyle(el).display==='none';})()`, 5*time.Second)
	waitForSettingsFile(profileDir, 2*time.Second)
	return nil
}

func waitForSettingsFile(profileDir string, timeout time.Duration) bool {
	p := filepath.Join(profileDir, "LocalAppData", "doc-html-translate", "ui-settings.json")
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// sceneMonitors captures P1, P2, P4 (process + DOM), and P6 citizen latency distributions
// concurrently during a GUI scene.
type sceneMonitors struct {
	mu           sync.Mutex
	latencies    map[string][]float64
	p4Samples    []sample
	probeSkipped []string
	cancel       context.CancelFunc
	wg           sync.WaitGroup
}

func startSceneMonitors(parent context.Context, host *guiHostSession, hwnd uintptr, probe *browserProbe, p6Names []string) *sceneMonitors {
	ctx, cancel := context.WithCancel(parent)
	m := &sceneMonitors{
		latencies: map[string][]float64{},
		cancel:    cancel,
	}
	recordLatency := func(name string, ms float64) {
		m.mu.Lock()
		m.latencies[name] = append(m.latencies[name], ms)
		m.mu.Unlock()
	}

	// P1.window-ping (browser window HWND)
	if hwnd != 0 {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			for {
				if ctx.Err() != nil {
					return
				}
				if ms, err := pingWindowOnce(hwnd); err == nil {
					recordLatency("P1.window-ping", ms)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(25 * time.Millisecond):
				}
			}
		}()
	}

	// P2.host (/api/version)
	if host != nil {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			for {
				if ctx.Err() != nil {
					return
				}
				t0 := time.Now()
				code, _, err := host.doJSON(ctx, http.MethodGet, "/api/version", nil)
				if err == nil && code == http.StatusOK {
					recordLatency("P2.host", float64(time.Since(t0).Microseconds())/1000)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
		}()

		// P4.process (10 Hz on GUI host PID)
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			start := time.Now()
			tick := time.NewTicker(100 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if s, ok := sampleProcess(host.pid); ok {
						m.mu.Lock()
						m.p4Samples = append(m.p4Samples, sample{
							TMs:    time.Since(start).Milliseconds(),
							Probe:  "P4.process",
							PID:    s.PID,
							Fields: sampleFields(s),
						})
						m.mu.Unlock()
					}
				}
			}
		}()
	}

	// P4.dom (every 500 ms over CDP)
	if probe != nil {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			start := time.Now()
			tick := time.NewTicker(500 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					sctx, scancel := context.WithTimeout(ctx, 2*time.Second)
					fields, err := probe.sampleDOM(sctx)
					scancel()
					if err == nil {
						m.mu.Lock()
						m.p4Samples = append(m.p4Samples, sample{
							TMs:    time.Since(start).Milliseconds(),
							Probe:  "P4.dom",
							Fields: fields,
						})
						m.mu.Unlock()
					}
				}
			}
		}()
	}

	// P6 citizen probes
	for _, name := range p6Names {
		p, ok := probeByName(name)
		if !ok {
			m.probeSkipped = append(m.probeSkipped, name+": not registered")
			continue
		}
		if avail, reason := p.available(); !avail {
			m.probeSkipped = append(m.probeSkipped, fmt.Sprintf("%s: %s", name, reason))
			continue
		}
		m.wg.Add(1)
		go func(name string, runFn func(context.Context, time.Duration, func(float64)) error) {
			defer m.wg.Done()
			_ = runFn(ctx, 0, func(ms float64) {
				recordLatency(name, ms)
			})
		}(name, p.run)
	}

	return m
}

func (m *sceneMonitors) stop() (latencies map[string][]float64, samples []sample, skipped []string) {
	if m == nil {
		return nil, nil, nil
	}
	m.cancel()
	m.wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string][]float64, len(m.latencies))
	for k, v := range m.latencies {
		out[k] = append([]float64(nil), v...)
	}
	return out, append([]sample(nil), m.p4Samples...), append([]string(nil), m.probeSkipped...)
}

// measureP3KeyReaction injects Tab against hwnd and measures CDP keyReaction (or capture-diff fallback).
// Returns (ms, usedCDP, err).
func measureP3KeyReaction(ctx context.Context, probe *browserProbe, hwnd uintptr) (float64, bool, error) {
	if !allowKeyInject || hwnd == 0 || probe == nil {
		return 0, false, fmt.Errorf("P3 requires -allow-key-inject and a visible browser HWND")
	}
	if err := bringWindowToFront(hwnd); err != nil {
		return 0, false, err
	}
	ms, err := probe.keyReaction(ctx, hwnd)
	if err == nil {
		return ms, true, nil
	}
	// Capture-diff fallback when CDP focusin cannot observe the reaction.
	if _, gridErr := captureWindowGrid(hwnd); gridErr == nil {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = injectAuditTab(hwnd)
		}()
		paintMs, changed, werr := waitWindowPaint(hwnd, 2*time.Second)
		<-done
		if werr == nil && changed {
			return paintMs, false, nil
		}
	}
	return 0, false, err
}

func checkLogsForCanary(profileDir, token string) (int, string) {
	logFiles := listFiles(filepath.Join(profileDir, "LocalAppData", "doc-html-translate", "logs"))
	hits, where := countCanary(logFiles, token)
	return hits, strings.Join(where, ", ")
}
