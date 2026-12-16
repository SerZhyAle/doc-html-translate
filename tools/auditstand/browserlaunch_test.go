package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// stubBrowser doubles the test binary as an instrumented browser: it serves the debugging
// endpoint over loopback (the marker target or app target among its pages, a CDP websocket beside
// it) and stays alive until killed, so the session's ownership discipline is exercised for real.
func stubBrowser(args []string) int {
	port := 0
	targetURL := ""
	userDataDir := ""
	for i := 0; i < len(args); i++ {
		switch {
		case strings.HasPrefix(args[i], "--remote-debugging-port="):
			_, _ = fmt.Sscanf(strings.TrimPrefix(args[i], "--remote-debugging-port="), "%d", &port)
		case strings.HasPrefix(args[i], "--user-data-dir="):
			userDataDir = strings.TrimPrefix(args[i], "--user-data-dir=")
		case strings.HasPrefix(args[i], "--app="):
			targetURL = strings.TrimPrefix(args[i], "--app=")
		case strings.HasPrefix(args[i], "--"):
		default:
			targetURL = args[i]
		}
	}
	if port == 0 {
		return 2
	}
	// The merged-launch mode: a browser that exits at once, the way a real launch does when a
	// running instance of the same profile absorbs it.
	if os.Getenv("AUDITSTAND_STUB_BROWSER_MODE") == "exit" {
		return 0
	}
	mode := os.Getenv("AUDITSTAND_STUB_MODE")
	if os.Getenv("AUDITSTAND_STUB_BROWSER_SIMULATE_GUI") != "1" {
		appOrigin := "http://127.0.0.1:8123/"
		mux := http.NewServeMux()
		mux.HandleFunc("/json/version", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"Browser":"stub/1"}`)
		})
		mux.HandleFunc("/json/list", func(w http.ResponseWriter, r *http.Request) {
			wsHost := fmt.Sprintf("ws://127.0.0.1:%d", port)
			fmt.Fprintf(w, `[{"id":"stub-marker","type":"page","title":"stub marker","url":%q,"webSocketDebuggerUrl":%q},{"id":"stub-app","type":"page","title":"stub app","url":%q,"webSocketDebuggerUrl":%q}]`,
				targetURL, wsHost+"/ws", appOrigin, wsHost+"/ws")
		})
		mux.Handle("/ws", websocket.Handler(func(ws *websocket.Conn) {
			defer ws.Close()
			for {
				var request struct {
					ID     int    `json:"id"`
					Method string `json:"method"`
				}
				if websocket.JSON.Receive(ws, &request) != nil {
					return
				}
				var result any
				switch request.Method {
				case "Memory.getDOMCounters":
					result = map[string]int{"documents": 1, "nodes": 42, "jsEventListeners": 3}
				case "Runtime.getHeapUsage":
					result = map[string]int{"usedSize": 1024, "totalSize": 2048}
				default:
					result = map[string]any{"result": map[string]any{"value": true}}
				}
				if websocket.JSON.Send(ws, map[string]any{"id": request.ID, "result": result}) != nil {
					return
				}
			}
		}))
		if err := http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", port), mux); err != nil {
			return 1
		}
		return 0
	}

	// Simulated GUI / Reader CDP session backed by the real stubUI HTTP server and userDataDir storage.
	var mu sync.Mutex
	currentURL := targetURL
	hostBase := ""
	if strings.HasPrefix(targetURL, "http://") {
		hostBase = strings.TrimRight(targetURL, "/")
	}
	lsPath := ""
	if userDataDir != "" {
		lsPath = filepath.Join(userDataDir, "stub-localstorage.json")
	}
	readLS := func() map[string]string {
		out := map[string]string{}
		if lsPath != "" {
			if b, err := os.ReadFile(lsPath); err == nil {
				_ = json.Unmarshal(b, &out)
			}
		}
		return out
	}
	writeLS := func(m map[string]string) {
		if lsPath == "" {
			return
		}
		_ = os.MkdirAll(filepath.Dir(lsPath), 0o755)
		b, _ := json.Marshal(m)
		_ = os.WriteFile(lsPath, b, 0o644)
	}

	type stubQItem struct {
		Name  string `json:"name"`
		State string `json:"state"`
		Input string `json:"input"`
	}
	var (
		assocPrompted = false
		assocLoaded   = false
		outputFolder  = ""
		queueItems    []stubQItem
		queueBusy     = false
		logText       = ""
		token         = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		envLang       = "ru"
		readerLang    = "en"
		regStatusText = ""
		btnDefVisible = false

		// Phase 4 stub state.
		uiLang           = "en"
		currentPageName  = "convert"
		grpUpdatesOpen   = false
		autoUpdatesOn    = false
		ocrOn            = false
		ocrLangChoice    = ""
		fraInstalled     = false
		ocrBusy          = false
		ocrStatusText    = "English is built-in"
		updateStatusText = ""
		shellStatusText  = "Optional."
		activeFocusID    = "tab-convert"
		railIdx          = 0
		guiMember        = &stubGUIMember{}
		tabStopIdx       = 0
		helpOpen         = false
		shellOn          = false
		postStubSettings = func() {
			if hostBase == "" {
				return
			}
			b, _ := json.Marshal(map[string]any{
				"page":          currentPageName,
				"autoUpdates":   autoUpdatesOn,
				"ocr":           ocrOn,
				"ocrLangChoice": ocrLangChoice,
				"assocPrompted": assocPrompted,
			})
			req, _ := http.NewRequest(http.MethodPost, hostBase+"/api/settings", bytes.NewReader(b))
			req.Header.Set("X-DHT-Token", token)
			req.Header.Set("Content-Type", "application/json")
			if resp, rErr := http.DefaultClient.Do(req); rErr == nil {
				_ = resp.Body.Close()
			}
		}
	)
	detectFileLang := func(u string) {
		if !strings.HasPrefix(u, "file://") {
			return
		}
		localPath := strings.TrimPrefix(u, "file:///")
		if b, err := os.ReadFile(filepath.FromSlash(localPath)); err == nil {
			if strings.Contains(strings.ToLower(string(b)), `lang="ru"`) {
				readerLang = "ru"
			} else {
				readerLang = "en"
			}
		}
	}
	detectFileLang(targetURL)
	loadInitialSettings := func() {
		if assocLoaded || hostBase == "" {
			return
		}
		assocLoaded = true
		if resp, err := http.Get(hostBase + "/api/env"); err == nil {
			var ev struct {
				Lang string `json:"lang"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&ev)
			_ = resp.Body.Close()
			if ev.Lang != "" {
				envLang = ev.Lang
			}
		}
		if resp, err := http.Get(hostBase + "/api/settings"); err == nil {
			var st map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&st)
			_ = resp.Body.Close()
			if v, ok := st["assocPrompted"].(bool); ok && v {
				assocPrompted = true
			}
		}
	}
	loadInitialSettings()

	runStubQueue := func(indices []int) {
		go func() {
			for _, idx := range indices {
				mu.Lock()
				it := queueItems[idx]
				out := outputFolder
				mu.Unlock()

				payload, _ := json.Marshal(map[string]any{"input": it.Input, "output": out, "noOpen": true, "uiLang": "en"})
				resp, err := http.Post(hostBase+"/api/run", "application/json", bytes.NewReader(payload))
				state := "failed"
				if err == nil {
					raw, _ := io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					text := string(raw)
					switch {
					case strings.Contains(text, `"state":"done"`):
						state = "done"
					case strings.Contains(text, `"state":"cancelled"`):
						state = "cancelled"
					}
					mu.Lock()
					logText += text + "\n"
					mu.Unlock()
				}
				mu.Lock()
				queueItems[idx].State = state
				mu.Unlock()
			}
			mu.Lock()
			queueBusy = false
			logText += "Queue summary complete\n"
			mu.Unlock()
		}()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"Browser":"stub-gui/1"}`)
	})
	mux.HandleFunc("/json/list", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		u := currentURL
		mu.Unlock()
		wsHost := fmt.Sprintf("ws://127.0.0.1:%d", port)
		fmt.Fprintf(w, `[{"id":"stub-app","type":"page","title":"DOC-HTML-UI","url":%q,"webSocketDebuggerUrl":%q}]`, u, wsHost+"/ws")
	})
	mux.Handle("/ws", websocket.Handler(func(ws *websocket.Conn) {
		defer ws.Close()
		for {
			var request struct {
				ID     int             `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if websocket.JSON.Receive(ws, &request) != nil {
				return
			}
			var result any
			switch request.Method {
			case "Browser.close":
				_ = websocket.JSON.Send(ws, map[string]any{"id": request.ID, "result": map[string]any{}})
				go func() {
					time.Sleep(20 * time.Millisecond)
					os.Exit(0)
				}()
				return
			case "Memory.getDOMCounters":
				result = map[string]int{"documents": 1, "nodes": 120, "jsEventListeners": 12}
			case "Runtime.getHeapUsage":
				result = map[string]int{"usedSize": 4096, "totalSize": 8192}
			case "Page.navigate":
				var p struct {
					URL string `json:"url"`
				}
				_ = json.Unmarshal(request.Params, &p)
				mu.Lock()
				currentURL = p.URL
				detectFileLang(p.URL)
				mu.Unlock()
				result = map[string]any{"frameId": "f1"}
			case "Runtime.evaluate":
				var p struct {
					Expression string `json:"expression"`
				}
				_ = json.Unmarshal(request.Params, &p)
				expr := p.Expression
				var val any = true
				mu.Lock()
				switch {
				case strings.Contains(expr, "/*audit:gm-"):
					val = guiMember.eval(expr, mode, hostBase)
				case strings.Contains(expr, "settingsLoaded"):
					val = true
				case strings.Contains(expr, "assocPromptText") && strings.Contains(expr, "docLang"):
					dl := envLang
					if mode == "s01-wrong-lang" {
						dl = "en"
					}
					valBytes, _ := json.Marshal(map[string]any{
						"docLang":      dl,
						"currentLang":  dl,
						"userLang":     nil,
						"assocVisible": !assocPrompted,
						"assocText":    "Add this app to Windows?",
					})
					val = string(valBytes)
				case strings.Contains(expr, "assocPromptNo"):
					if mode != "s01-no-persist" {
						assocPrompted = true
						_, _ = http.Post(hostBase+"/api/settings", "application/json", strings.NewReader(`{"assocPrompted":true}`))
					}
					val = true
				case strings.Contains(expr, "getElementById('assocPrompt')") || strings.Contains(expr, `getElementById("assocPrompt")`):
					if strings.Contains(expr, "display==='none'") || strings.Contains(expr, `display === "none"`) {
						val = assocPrompted
					} else {
						val = !assocPrompted
					}
				case strings.Contains(expr, "outputFolder") && strings.Contains(expr, "addPickedPaths"):
					// Extract outputFolder JSON string and addPickedPaths JSON array.
					if i := strings.Index(expr, "outputFolder').value = "); i >= 0 {
						rest := expr[i+len("outputFolder').value = "):]
						if j := strings.Index(rest, ";"); j >= 0 {
							_ = json.Unmarshal([]byte(rest[:j]), &outputFolder)
						}
					}
					if i := strings.Index(expr, "addPickedPaths("); i >= 0 {
						rest := expr[i+len("addPickedPaths("):]
						if j := strings.Index(rest, ");"); j >= 0 {
							var paths []string
							if json.Unmarshal([]byte(rest[:j]), &paths) == nil {
								queueItems = nil
								for _, pp := range paths {
									queueItems = append(queueItems, stubQItem{Name: filepath.Base(pp), State: "pending", Input: pp})
								}
							}
						}
					}
					if len(queueItems) > 0 && strings.Contains(expr, "btnRun") {
						queueBusy = true
						idxs := make([]int, len(queueItems))
						for i := range queueItems {
							queueItems[i].State = "running"
							idxs[i] = i
						}
						if len(queueItems) == 4 {
							// Keep sequential order for S09 cancel test.
							for i := 1; i < len(queueItems); i++ {
								queueItems[i].State = "pending"
							}
							go func() {
								for i := 0; i < len(queueItems); i++ {
									mu.Lock()
									queueItems[i].State = "running"
									it := queueItems[i]
									out := outputFolder
									mu.Unlock()
									payload, _ := json.Marshal(map[string]any{"input": it.Input, "output": out, "noOpen": true, "uiLang": "en"})
									resp, err := http.Post(hostBase+"/api/run", "application/json", bytes.NewReader(payload))
									state := "failed"
									if err == nil {
										raw, _ := io.ReadAll(resp.Body)
										_ = resp.Body.Close()
										text := string(raw)
										switch {
										case strings.Contains(text, `"state":"done"`):
											state = "done"
										case strings.Contains(text, `"state":"cancelled"`):
											state = "cancelled"
										}
										mu.Lock()
										logText += text + "\n"
										mu.Unlock()
									}
									mu.Lock()
									queueItems[i].State = state
									mu.Unlock()
								}
								mu.Lock()
								queueBusy = false
								logText += "Queue summary complete\n"
								mu.Unlock()
							}()
						} else {
							runStubQueue(idxs)
						}
					}
					val = true
				case strings.Contains(expr, "addPickedPaths("):
					if i := strings.Index(expr, "addPickedPaths("); i >= 0 {
						rest := expr[i+len("addPickedPaths("):]
						if j := strings.Index(rest, ");"); j >= 0 {
							var paths []string
							if json.Unmarshal([]byte(rest[:j]), &paths) == nil {
								for _, pp := range paths {
									queueItems = append(queueItems, stubQItem{Name: filepath.Base(pp), State: "pending", Input: pp})
								}
							}
						}
					}
					val = true
				case strings.Contains(expr, "btnQueueClear"):
					queueItems = nil
					val = true
				case strings.Contains(expr, "queue.length === 0"):
					val = len(queueItems) == 0
				case strings.Contains(expr, "btnCancel"):
					for _, it := range queueItems {
						if it.State == "running" {
							body, _ := json.Marshal(map[string]string{"input": it.Input, "output": outputFolder})
							req, _ := http.NewRequest(http.MethodPost, hostBase+"/api/cancel", bytes.NewReader(body))
							req.Header.Set("X-DHT-Token", token)
							_, _ = http.DefaultClient.Do(req)
						}
					}
					val = true
				case strings.Contains(expr, "queue[2].state"):
					if len(queueItems) > 2 {
						val = queueItems[2].State
					} else {
						val = ""
					}
				case strings.Contains(expr, "btnRetryFailed"):
					if strings.Contains(expr, "disabled") && !strings.Contains(expr, ".click()") {
						any := false
						for _, it := range queueItems {
							if it.State == "failed" || it.State == "cancelled" {
								any = true
							}
						}
						val = !queueBusy && any
					} else {
						if mode != "s09-retry-wedged" {
							var idxs []int
							for i := range queueItems {
								if queueItems[i].State == "failed" || queueItems[i].State == "cancelled" {
									queueItems[i].State = "pending"
									idxs = append(idxs, i)
								}
							}
							if len(idxs) > 0 {
								queueBusy = true
								runStubQueue(idxs)
							}
						}
						val = true
					}
				case strings.Contains(expr, "queue.map(it => it.state)"):
					st := make([]string, len(queueItems))
					for i, it := range queueItems {
						st[i] = it.State
					}
					b, _ := json.Marshal(st)
					val = string(b)
				case strings.Contains(expr, "queue.map(it => ({name"):
					b, _ := json.Marshal(queueItems)
					val = string(b)
				case strings.Contains(expr, "!queueBusy"):
					val = !queueBusy
				case strings.Contains(expr, "logArea"):
					val = logText
				case strings.Contains(expr, "dht-theme-sel") && strings.Contains(expr, "scrollTo"):
					ls := readLS()
					if mode != "s04-drop-theme" {
						ls["dht_theme"] = "sepia"
					}
					ls["dht_pos:book"] = `{"frac":0.5}`
					writeLS(ls)
					val = true
				case strings.Contains(expr, "localStorage") && strings.Contains(expr, "dht_theme"):
					ls := readLS()
					val = ls["dht_theme"] == "sepia" && ls["dht_pos:book"] != ""
				case strings.Contains(expr, "getAttribute('data-dht-theme') === 'sepia'"):
					ls := readLS()
					val = ls["dht_theme"] == "sepia"
				case strings.Contains(expr, "scrollY") && strings.Contains(expr, "posCount"):
					ls := readLS()
					th := ls["dht_theme"]
					scrollY := 0.0
					if ls["dht_pos:book"] != "" {
						scrollY = 120
					}
					b, _ := json.Marshal(map[string]any{
						"lang":     readerLang,
						"theme":    th,
						"sel":      th,
						"scrollY":  scrollY,
						"posCount": len(ls),
					})
					val = string(b)
				case strings.Contains(expr, "docDir") && strings.Contains(expr, "shellLabel"):
					dir := "ltr"
					if uiLang == "ar" || uiLang == "ur" {
						dir = "rtl"
					}
					locStr := func(en, key string) string {
						if uiLang == "en" || (mode == "phase4-missing-locale" && uiLang == "uk" && key == "shellLabel") {
							return en
						}
						return "[" + uiLang + "] " + en
					}
					b, _ := json.Marshal(map[string]any{
						"docLang":             uiLang,
						"docDir":              dir,
						"shellLabel":          locStr("Windows Explorer integration", "shellLabel"),
						"shellStatus":         locStr(shellStatusText, "shellStatus"),
						"defaultHandlerLabel": locStr("Make this app the default handler", "defaultHandlerLabel"),
						"registerStatus":      locStr(regStatusText, "registerStatus"),
						"autoUpdatesLabel":    locStr("Check automatically (once a day)", "autoUpdatesLabel"),
						"autoUpdatesHint":     locStr("Checks the release feed once a day", "autoUpdatesHint"),
						"btnUpdateCheck":      locStr("Check for updates", "btnUpdateCheck"),
						"updateStatus":        locStr(updateStatusText, "updateStatus"),
						"ocrLabel":            locStr("Overlay translatable text on images", "ocrLabel"),
						"ocrHint":             locStr("Recognizes text baked into images", "ocrHint"),
						"ocrAddLangLabel":     locStr("Add language:", "ocrAddLangLabel"),
						"btnOcrDownload":      locStr("Download", "btnOcrDownload"),
						"ocrStatus":           locStr(ocrStatusText, "ocrStatus"),
					})
					val = string(b)
				case strings.Contains(expr, "document.documentElement.lang ==="):
					want := ""
					if i := strings.Index(expr, "==="); i >= 0 {
						_ = json.Unmarshal([]byte(strings.TrimSpace(expr[i+3:])), &want)
					}
					val = uiLang == want
				case strings.Contains(expr, "langSwitch") && strings.Contains(expr, "sw.value="):
					if i := strings.Index(expr, "sw.value="); i >= 0 {
						rest := expr[i+len("sw.value="):]
						if j := strings.Index(rest, ";"); j >= 0 {
							_ = json.Unmarshal([]byte(rest[:j]), &uiLang)
						}
					}
					val = true
				case strings.Contains(expr, "window.__auditDispatchKey"):
					if i := strings.Index(expr, "window.__auditDispatchKey("); i >= 0 {
						rest := expr[i+len("window.__auditDispatchKey("):]
						if j := strings.Index(rest, ")"); j >= 0 {
							var kp struct {
								Key      string `json:"key"`
								ShiftKey bool   `json:"shiftKey"`
								CtrlKey  bool   `json:"ctrlKey"`
							}
							if json.Unmarshal([]byte(rest[:j]), &kp) == nil {
								pages := []string{"convert", "ollama", "ocr", "windows", "interface", "advanced", "about"}
								switch {
								case kp.Key == "ArrowDown":
									railIdx = (railIdx + 1) % len(pages)
									currentPageName = pages[railIdx]
									activeFocusID = "tab-" + currentPageName
								case kp.Key == "Tab":
									if mode == "phase4-focus-trap" {
										activeFocusID = "trapped-btn"
									} else {
										stops := []string{"btnRun", "dropZone", "chkOCR", "chkAutoUpdates", "tab-" + currentPageName}
										if kp.ShiftKey {
											tabStopIdx = (tabStopIdx - 1 + len(stops)) % len(stops)
										} else {
											tabStopIdx = (tabStopIdx + 1) % len(stops)
										}
										activeFocusID = stops[tabStopIdx]
									}
								case kp.Key == " ":
									switch activeFocusID {
									case "chkOCR":
										ocrOn = !ocrOn
										postStubSettings()
									case "chkAutoUpdates":
										if mode != "phase4-sticky-toggle" || !autoUpdatesOn {
											autoUpdatesOn = !autoUpdatesOn
										}
										postStubSettings()
									case "chkShellEntries":
										shellOn = !shellOn
										body := fmt.Sprintf(`{"enabled":%v}`, shellOn)
										req, _ := http.NewRequest(http.MethodPost, hostBase+"/api/shell-entries", strings.NewReader(body))
										req.Header.Set("X-DHT-Token", token)
										req.Header.Set("Content-Type", "application/json")
										if resp, rErr := http.DefaultClient.Do(req); rErr == nil {
											_ = resp.Body.Close()
										}
										if shellOn {
											shellStatusText = "Shell entries added"
										} else {
											shellStatusText = "Shell entries removed"
										}
									}
								case kp.Key == "Enter" && kp.CtrlKey:
									if len(queueItems) > 0 {
										queueBusy = true
										idxs := make([]int, len(queueItems))
										for k := range queueItems {
											queueItems[k].State = "running"
											idxs[k] = k
										}
										runStubQueue(idxs)
									}
								case kp.Key == "Enter":
									switch activeFocusID {
									case "grpUpdatesSummary":
										grpUpdatesOpen = true
									case "btnUpdateCheck":
										req, _ := http.NewRequest(http.MethodPost, hostBase+"/api/update-check", strings.NewReader(`{"automatic":false}`))
										req.Header.Set("X-DHT-Token", token)
										req.Header.Set("Content-Type", "application/json")
										if resp, rErr := http.DefaultClient.Do(req); rErr == nil {
											_ = resp.Body.Close()
										}
										updateStatusText = "Up to date"
									case "optHelpBtn":
										helpOpen = true
									}
								case kp.Key == "Escape":
									if helpOpen {
										helpOpen = false
										activeFocusID = "optHelpBtn"
									}
								case kp.Key == "F" && kp.CtrlKey && kp.ShiftKey:
									activeFocusID = "dropZone"
								}
							}
						}
					}
					val = true
				case strings.Contains(expr, "btnUpdateCheck") && strings.Contains(expr, "b.click()"):
					req, _ := http.NewRequest(http.MethodPost, hostBase+"/api/update-check", strings.NewReader(`{"automatic":false}`))
					req.Header.Set("X-DHT-Token", token)
					req.Header.Set("Content-Type", "application/json")
					if resp, rErr := http.DefaultClient.Do(req); rErr == nil {
						_ = resp.Body.Close()
					}
					updateStatusText = "Up to date"
					val = true
				case strings.Contains(expr, "showPage(") && strings.Contains(expr, "saveSettings"):
					for _, pg := range []string{"about", "ocr", "windows", "convert"} {
						if strings.Contains(expr, "'"+pg+"'") {
							currentPageName = pg
							break
						}
					}
					if strings.Contains(expr, "grpUpdates") {
						grpUpdatesOpen = true
					}
					postStubSettings()
					val = true
				case strings.Contains(expr, "showPage("):
					for _, pg := range []string{"convert", "ollama", "ocr", "windows", "interface", "advanced", "about"} {
						if strings.Contains(expr, "'"+pg+"'") || strings.Contains(expr, `"`+pg+`"`) {
							currentPageName = pg
							break
						}
					}
					switch {
					case strings.Contains(expr, "chkOCR"):
						activeFocusID = "chkOCR"
					case strings.Contains(expr, "opt-help"):
						activeFocusID = "optHelpBtn"
					case strings.Contains(expr, "chkShellEntries"):
						activeFocusID = "chkShellEntries"
					case strings.Contains(expr, "grpUpdates"):
						activeFocusID = "grpUpdatesSummary"
					}
					val = true
				case strings.Contains(expr, "getElementById('chkAutoUpdates')") && strings.Contains(expr, "c.focus()"):
					activeFocusID = "chkAutoUpdates"
					val = true
				case strings.Contains(expr, "document.getElementById('chkAutoUpdates')?.checked ==="):
					want := strings.Contains(expr, "=== true")
					val = autoUpdatesOn == want
				case strings.Contains(expr, "document.getElementById('chkAutoUpdates')?.checked === false && document.getElementById('chkShellEntries')?.checked === false"):
					val = !autoUpdatesOn && !shellOn
				case strings.Contains(expr, "document.getElementById('chkShellEntries')?.checked ==="):
					want := strings.Contains(expr, "=== true")
					val = shellOn == want
				case strings.Contains(expr, "getElementById('chkAutoUpdates')"):
					if strings.Contains(expr, "c.checked=true") {
						autoUpdatesOn = true
						postStubSettings()
						val = true
					} else if strings.Contains(expr, "c.checked=false") {
						if mode != "phase4-sticky-toggle" {
							autoUpdatesOn = false
						}
						postStubSettings()
						val = true
					} else {
						val = true
					}
				case strings.Contains(expr, "document.getElementById('chkOCR')?.checked ==="):
					want := strings.Contains(expr, "=== true")
					val = ocrOn == want
				case strings.Contains(expr, "getElementById('chkOCR')"):
					if strings.Contains(expr, "c.checked=true") {
						ocrOn = true
						postStubSettings()
						val = true
					} else if strings.Contains(expr, "c.checked=false") {
						ocrOn = false
						postStubSettings()
						val = true
					} else {
						val = true
					}
				case strings.Contains(expr, "ocrDownloadSel") && strings.Contains(expr, "options.length > 0"):
					val = true
				case strings.Contains(expr, "ocrDownloadSel") && strings.Contains(expr, "includes('fra')"):
					val = "fra"
				case strings.Contains(expr, "btnOcrDownload") && strings.Contains(expr, "b.click()"):
					ocrBusy = true
					req, _ := http.NewRequest(http.MethodPost, hostBase+"/api/ocr-download", strings.NewReader(`{"lang":"fra"}`))
					req.Header.Set("X-DHT-Token", token)
					req.Header.Set("Content-Type", "application/json")
					if resp, rErr := http.DefaultClient.Do(req); rErr == nil {
						_ = resp.Body.Close()
					}
					fraInstalled = true
					ocrBusy = false
					ocrLangChoice = "fra"
					ocrStatusText = "French installed"
					postStubSettings()
					val = true
				case strings.Contains(expr, "btnOcrDownload") && strings.Contains(expr, "ocrCatalog"):
					val = !ocrBusy && fraInstalled
				case strings.Contains(expr, "getElementById('ocrLang')"):
					ocrLangChoice = ""
					postStubSettings()
					val = true
				case strings.Contains(expr, "getElementById('ocrStatus')"):
					if strings.Contains(expr, "length > 0") {
						val = ocrStatusText != ""
					} else {
						val = ocrStatusText
					}
				case strings.Contains(expr, "t('ocrInstalledMsg'"):
					val = "French installed"
				case strings.Contains(expr, "getElementById('updateStatus')"):
					val = updateStatusText != ""
				case strings.Contains(expr, "srcLang") && strings.Contains(expr, "s.value='de'"):
					ocrStatusText = "Missing German OCR data"
					val = true
				case strings.Contains(expr, "tab-convert"):
					activeFocusID = "tab-convert"
					val = true
				case strings.Contains(expr, `role="tab"`):
					val = currentPageName
				case strings.Contains(expr, "opt-pop") && strings.Contains(expr, "!p.hidden"):
					val = helpOpen
				case strings.Contains(expr, "opt-pop") && strings.Contains(expr, "p.hidden"):
					val = !helpOpen && activeFocusID == "optHelpBtn"
				case strings.Contains(expr, "document.activeElement?.id === 'dropZone'"):
					val = activeFocusID == "dropZone"
				case strings.Contains(expr, "document.activeElement?.id === 'btnUpdateCheck'"):
					val = activeFocusID == "btnUpdateCheck"
				case strings.Contains(expr, "document.activeElement"):
					val = activeFocusID
				case strings.Contains(expr, "btnUpdateCheck") && strings.Contains(expr, "b.focus()"):
					activeFocusID = "btnUpdateCheck"
					val = true
				case strings.Contains(expr, "aria-expanded") && strings.Contains(expr, "=== 'true'"):
					val = helpOpen
				case strings.Contains(expr, "aria-expanded") && strings.Contains(expr, "=== 'false'"):
					val = !helpOpen
				case strings.Contains(expr, "grpUpdates") && strings.Contains(expr, "open"):
					val = !grpUpdatesOpen
				case strings.Contains(expr, "progressStage") && strings.Contains(expr, "readiness"):
					val = true
				case strings.Contains(expr, "queue[0].state === 'done'"):
					val = !queueBusy && len(queueItems) == 1 && queueItems[0].State == "done"
				case strings.Contains(expr, "document.documentElement.lang"):
					val = readerLang
				case strings.Contains(expr, "document.readyState"):
					val = true
				case strings.Contains(expr, "document.activeElement === null"):
					val = false
				case strings.Contains(expr, "scrollHeight <= window.innerHeight"):
					val = false
				case strings.Contains(expr, "chkDefaultHandler !== null"):
					val = true
				case strings.Contains(expr, "toggleDefaultHandler"):
					on := strings.Contains(expr, "c.checked=true")
					ep := "/api/unregister"
					if on {
						ep = "/api/register"
					}
					req, _ := http.NewRequest(http.MethodPost, hostBase+ep, nil)
					req.Header.Set("X-DHT-Token", token)
					if resp, rErr := http.DefaultClient.Do(req); rErr == nil {
						var st struct {
							State   string   `json:"state"`
							Blocked []string `json:"blocked"`
						}
						_ = json.NewDecoder(resp.Body).Decode(&st)
						_ = resp.Body.Close()
						btnDefVisible = len(st.Blocked) > 0 || st.State == "blocked"
					}
					if on {
						regStatusText = "done"
					} else {
						regStatusText = "unregistered"
					}
					val = true
				case strings.Contains(expr, "registerStatus"):
					val = regStatusText != ""
				case strings.Contains(expr, "btnDefaultApps"):
					val = btnDefVisible
				case strings.Contains(expr, "toggleShellEntries"):
					on := strings.Contains(expr, "c.checked=true")
					body := fmt.Sprintf(`{"enabled":%v}`, on)
					req, _ := http.NewRequest(http.MethodPost, hostBase+"/api/shell-entries", strings.NewReader(body))
					req.Header.Set("X-DHT-Token", token)
					req.Header.Set("Content-Type", "application/json")
					if resp, rErr := http.DefaultClient.Do(req); rErr == nil {
						_ = resp.Body.Close()
					}
					val = true
				}
				mu.Unlock()
				result = map[string]any{"result": map[string]any{"value": val}}
			}
			if websocket.JSON.Send(ws, map[string]any{"id": request.ID, "result": result}) != nil {
				return
			}
		}
	}))
	if err := http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", port), mux); err != nil {
		return 1
	}
	return 0
}

func getServerHost(port int) string { return fmt.Sprintf("http://127.0.0.1:%d", port) }

// TestBrowserPrelaunchMarkerClose pins step 00.08 against the stub browser: the launch opens
// the debugging endpoint, the marker target is found by its URL, the DOM counters flow
// through the websocket, and closing the session kills the instance and the port.
func TestBrowserPrelaunchMarkerClose(t *testing.T) {
	if testing.Short() {
		t.Skip("the stub browser is a real child process")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AUDITSTAND_STUB_BROWSER", "1")
	marker, err := startMarkerServer()
	if err != nil {
		t.Fatal(err)
	}
	defer marker.close()
	if !strings.Contains(marker.title, markerTitlePrefix) {
		t.Fatalf("marker title %q lost its prefix", marker.title)
	}
	port, err := freeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	session, err := prelaunchBrowser(exe, port, marker.url, marker.title)
	if err != nil {
		t.Fatalf("prelaunch against the stub browser failed: %v", err)
	}
	if !session.owned {
		t.Fatal("a fresh stub launch must be owned by the session")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	target, err := session.markerTarget(ctx)
	if err != nil {
		t.Fatalf("marker target not found: %v", err)
	}
	if target.ID != "stub-marker" {
		t.Fatalf("wrong marker target: %+v", target)
	}
	app, err := session.appTarget(ctx, "http://127.0.0.1:8123/")
	if err != nil {
		t.Fatalf("app target not found: %v", err)
	}
	if app.ID != "stub-app" {
		t.Fatalf("wrong app target: %+v", app)
	}
	probe, err := connectBrowserProbe(ctx, getServerHost(port), target.ID)
	if err != nil {
		t.Fatal(err)
	}
	fields, err := probe.sampleDOM(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fields["dom_nodes"] != 42 {
		t.Fatalf("wrong counters: %v", fields)
	}
	_ = probe.conn.Close()
	if err := session.close(); err != nil {
		t.Fatalf("close must leave the port shut: %v", err)
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 500*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("the debugging port is still open after the session closed")
	}
}

// TestBrowserPrelaunchMergedLaunch pins the honest fallback: a browser that never opens the
// endpoint reports errBrowserPortUnavailable, and the session it returns refuses to kill
// anything it did not start.
func TestBrowserPrelaunchMergedLaunch(t *testing.T) {
	if testing.Short() {
		t.Skip("the stub browser is a real child process")
	}
	oldTimeout := browserReadyTimeout
	browserReadyTimeout = 500 * time.Millisecond
	defer func() { browserReadyTimeout = oldTimeout }()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A stub that exits at once never opens the endpoint: the merged-launch path.
	t.Setenv("AUDITSTAND_STUB_BROWSER", "1")
	t.Setenv("AUDITSTAND_STUB_BROWSER_MODE", "exit")
	port, err := freeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	// Occupy nothing: the port stays closed, so readiness never succeeds.
	session, err := prelaunchBrowser(exe, port, "http://127.0.0.1:1/", "merged")
	if err == nil {
		_ = session.close()
		t.Fatal("a launch whose endpoint never opened must report the fallback sentinel")
	}
	if err != errBrowserPortUnavailable {
		t.Fatalf("wrong error: %v", err)
	}
	if session == nil || session.owned {
		t.Fatal("an unopened endpoint must leave the session unowned")
	}
	if killErr := session.close(); killErr != nil {
		t.Fatalf("an unowned session must close without killing anything: %v", killErr)
	}
}

// TestBrowserEndpointRefusesNonLoopback keeps the discovery loopback-only.
func TestBrowserEndpointRefusesNonLoopback(t *testing.T) {
	if err := browserEndpointReady("http://example.com/json/version"); err == nil {
		t.Fatal("a non-loopback endpoint was accepted")
	}
}

// TestGridMaxDiff pins the capture-diff comparator: incomparable grids must read as changed,
// a small cursor blink must read as unchanged and a real repaint as changed.
func TestGridMaxDiff(t *testing.T) {
	a := make([]byte, 64*48)
	if got := gridMaxDiff(a, a); got != 0 {
		t.Fatalf("identical grids differ by %d", got)
	}
	if got := gridMaxDiff(a, nil); got < captureDiffSensitivity {
		t.Fatal("incomparable grids must never read as unchanged")
	}
	b := make([]byte, 64*48)
	copy(b, a)
	b[100] = byte(captureDiffSensitivity - 1)
	if got := gridMaxDiff(a, b); got >= captureDiffSensitivity {
		t.Fatalf("a sub-threshold change read as a reaction (%d)", got)
	}
	b[100] = byte(captureDiffSensitivity + 8)
	if got := gridMaxDiff(a, b); got < captureDiffSensitivity {
		t.Fatal("a real repaint did not reach the sensitivity threshold")
	}
}

func TestBrowserPrelaunchWithOptsUserDataDir(t *testing.T) {
	if testing.Short() {
		t.Skip("the stub browser is a real child process")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AUDITSTAND_STUB_BROWSER", "1")
	userDir := filepath.Join(t.TempDir(), "edge-profile")
	port, err := freeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	s, err := prelaunchBrowserWithOpts(browserLaunchOpts{
		Exe:         exe,
		Port:        port,
		URL:         "http://127.0.0.1:8123/",
		UserDataDir: userDir,
		AppMode:     true,
	})
	if err != nil {
		t.Fatalf("prelaunchBrowserWithOpts: %v", err)
	}
	defer func() { _ = s.close() }()
	if _, err := os.Stat(userDir); err != nil {
		t.Fatalf("expected userDataDir %s to be created: %v", userDir, err)
	}
	if !s.owned || s.pid == 0 {
		t.Fatalf("expected owned session with pid, got %+v", s)
	}
}
