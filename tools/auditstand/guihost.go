package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// guiHostSession manages one headless doc-html-ui.exe instance started with DOCHT_GUI_NO_WINDOW=1
// so scenes can drive its real loopback HTTP API without launching an external browser window.
type guiHostSession struct {
	baseURL    string
	token      string
	profileDir string
	pid        int
	cmd        *exec.Cmd
	env        *runEnv
	client     *http.Client
	waitDone   chan struct{}

	waitOnce sync.Once
	waitErr  error
}

// startGUIHost launches uiBin under Level-B redirected profileDir with DOCHT_GUI_NO_WINDOW=1,
// discovers its loopback port via listeningPortsFor, and extracts its dht-token from GET /.
func startGUIHost(ctx context.Context, env *runEnv, uiBin, profileDir, workDir, canary string, extraEnv []string) (*guiHostSession, error) {
	if env.sceneRunID != "" {
		if err := env.prepareProfile(profileDir); err != nil {
			return nil, cannotVerify(err)
		}
		if workDir != "" {
			if workDir != env.runDir(env.sceneRunID) {
				if err := containedPath(env.runDir(env.sceneRunID), workDir); err != nil {
					return nil, cannotVerify(err)
				}
			}
			if err := os.MkdirAll(workDir, 0o700); err != nil {
				return nil, err
			}
		}
	}
	cmd := exec.Command(uiBin)
	cmd.Dir = workDir
	extra := append([]string{"DOCHT_GUI_NO_WINDOW=1"}, extraEnv...)
	cmd.Env = env.childEnv(profileDir, false, canary, extra)
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", filepath.Base(uiBin), err)
	}
	pid := cmd.Process.Pid
	if env.watch != nil {
		env.watch.exclude(pid)
	}
	waitDone := make(chan struct{})
	s := &guiHostSession{
		profileDir: profileDir,
		pid:        pid,
		cmd:        cmd,
		env:        env,
		client:     &http.Client{Timeout: 30 * time.Second},
		waitDone:   waitDone,
	}
	go func() {
		s.waitOnce.Do(func() {
			s.waitErr = cmd.Wait()
			close(waitDone)
		})
	}()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			_ = s.close()
			return nil, ctx.Err()
		}
		select {
		case <-waitDone:
			return nil, fmt.Errorf("gui host exited prematurely (%v): %s", s.waitErr, strings.TrimSpace(outBuf.String()))
		default:
		}
		ports, err := listeningPortsFor(pid)
		if err == nil && len(ports) > 0 {
			for _, port := range ports {
				base := fmt.Sprintf("http://127.0.0.1:%d", port)
				tok, ok := probeHostPage(base)
				if ok {
					s.baseURL = base
					s.token = tok
					return s, nil
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = s.close()
	return nil, fmt.Errorf("gui host did not open loopback port within 8s (%s)", strings.TrimSpace(outBuf.String()))
}

func probeHostPage(baseURL string) (string, bool) {
	c := &http.Client{Timeout: 1 * time.Second}
	resp, err := c.Get(baseURL + "/")
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", false
	}
	tok, err := hostPageToken(body)
	if err != nil {
		return "", false
	}
	return tok, true
}

// doJSON sends an authenticated JSON request to the GUI host and returns status code + body.
func (s *guiHostSession) doJSON(ctx context.Context, method, path string, payload any) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-DHT-Token", s.token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	return resp.StatusCode, raw, err
}

// startRunStream sends POST /api/run and returns the open response body for streaming lines.
func (s *guiHostSession) startRunStream(ctx context.Context, payload any) (*http.Response, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/api/run", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-DHT-Token", s.token)
	req.Header.Set("Content-Type", "application/json")
	streamClient := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	resp, err := streamClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("POST /api/run status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return resp, nil
}

// openAlive opens GET /api/alive to mimic an attached browser window; cancelling ctx drops the stream.
func (s *guiHostSession) openAlive(ctx context.Context) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/api/alive", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-DHT-Token", s.token)
	c := &http.Client{}
	return c.Do(req)
}

// close terminates the GUI host if still running and returns any surviving descendant processes.
func (s *guiHostSession) close() []procInfo {
	if s == nil || s.cmd == nil || s.cmd.Process == nil {
		return nil
	}
	desc := descendantProcs(s.pid)
	if isPIDAlive(s.pid) {
		_ = s.cmd.Process.Kill()
	}
	select {
	case <-s.waitDone:
	case <-time.After(3 * time.Second):
	}
	_, survivors := waitTreeExit(s.pid, desc, 2*time.Second)
	return survivors
}

// readStreamLines reads lines from r into ch until EOF or error.
func readStreamLines(r io.Reader, ch chan<- string) {
	defer close(ch)
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			ch <- strings.TrimRight(line, "\r\n")
		}
		if err != nil {
			// Caller inspects context or partial output on non-EOF errors.
			return
		}
	}
}
