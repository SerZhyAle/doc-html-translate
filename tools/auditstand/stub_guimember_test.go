package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
)

// stubGUIMember is the stub browser's half of guimember.go: it answers the /*audit:gm-*/
// expressions. Mode "gm-cost" opens the paid-translation question (Russian) before the run;
// "gm-fail" ends the run failed and opens the failure dialog (Ukrainian).
type stubGUIMember struct {
	mu             sync.Mutex
	setupDone      bool
	started        bool
	inFlight       bool
	dlgOpen        bool
	surface        string
	text           string
	stageKey       string
	stageCls       string
	focusAfter     bool
	setupInput     string
	setupOutput    string
	setupLang      string
	setupBeforeRun bool
}

func (s *stubGUIMember) eval(expr, mode, hostBase string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case strings.Contains(expr, "/*audit:gm-setup*/"):
		var cfg struct {
			Input  string `json:"input"`
			Output string `json:"output"`
			Lang   string `json:"lang"`
		}
		if i := strings.Index(expr, "const cfg = "); i >= 0 {
			rest := expr[i+len("const cfg = "):]
			if j := strings.Index(rest, ";\n"); j >= 0 {
				_ = json.Unmarshal([]byte(rest[:j]), &cfg)
			}
		}
		s.setupDone = true
		s.setupInput, s.setupOutput, s.setupLang = cfg.Input, cfg.Output, cfg.Lang
		return true
	case strings.Contains(expr, "/*audit:gm-start*/"):
		var cfg struct {
			Input  string `json:"input"`
			Output string `json:"output"`
			Lang   string `json:"lang"`
		}
		if i := strings.Index(expr, "const cfg = "); i >= 0 {
			rest := expr[i+len("const cfg = "):]
			if j := strings.Index(rest, ";\n"); j >= 0 {
				_ = json.Unmarshal([]byte(rest[:j]), &cfg)
			}
		}
		if cfg.Input == "" && s.setupDone {
			cfg.Input, cfg.Output, cfg.Lang = s.setupInput, s.setupOutput, s.setupLang
		}
		s.setupBeforeRun = s.setupDone && !s.dlgOpen && !s.inFlight
		s.started = true
		switch mode {
		case "gm-cost":
			s.dlgOpen, s.surface, s.text = true, "dlg-cost", "Платный перевод\nОценка стоимости превышает порог. Потратить?"
			s.inFlight = true
			go s.run(hostBase, cfg.Input, cfg.Output, cfg.Lang)
		case "gm-fail":
			s.dlgOpen, s.surface, s.text = true, "dlg-run-failed", "Не вдалося перетворити\nАрхів пошкоджено."
			s.stageKey, s.stageCls = "runFailedTitle", "fail"
		default:
			s.inFlight = true
			go s.run(hostBase, cfg.Input, cfg.Output, cfg.Lang)
		}
		return true
	case strings.Contains(expr, "/*audit:gm-wait*/"):
		return s.dlgOpen || (s.started && !s.inFlight)
	case strings.Contains(expr, "/*audit:gm-dialog*/"):
		b, _ := json.Marshal(map[string]any{"open": s.dlgOpen, "surface": s.surface, "text": s.text, "focusSafe": s.dlgOpen, "lang": "en"})
		return string(b)
	case strings.Contains(expr, "/*audit:gm-closed*/"):
		return !s.dlgOpen
	case strings.Contains(expr, "/*audit:gm-click*/"):
		if s.dlgOpen {
			s.dlgOpen = false
			s.focusAfter = true
		}
		return true
	case strings.Contains(expr, "/*audit:gm-focus*/"):
		return s.focusAfter
	case strings.Contains(expr, "/*audit:gm-state*/"):
		b, _ := json.Marshal(map[string]any{"inFlight": s.inFlight, "stageKey": s.stageKey, "stageCls": s.stageCls, "stage": s.stageKey, "lang": "en", "dlgOpen": s.dlgOpen})
		return string(b)
	}
	return true
}

func (s *stubGUIMember) run(hostBase, input, output, lang string) {
	state := "failed"
	if hostBase != "" {
		payload, _ := json.Marshal(map[string]any{"input": input, "output": output, "noOpen": true, "uiLang": lang})
		if resp, err := http.Post(hostBase+"/api/run", "application/json", bytes.NewReader(payload)); err == nil {
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if strings.Contains(string(raw), `"state":"done"`) {
				state = "done"
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inFlight = false
	if state == "done" {
		s.stageKey, s.stageCls = "progressDone", ""
	} else {
		s.stageKey, s.stageCls = "runFailedTitle", "fail"
	}
}
