// Package fdsectest is a stand-in for FileDO's restore verb, so the tests of this package and of
// the pipeline can exercise every outcome class without a real FileDO or a real container.
//
// A test binary calls RunFakeIfAsked first thing in TestMain and points DOCHT_FILEDO (or
// DOCHT_FILEDO_EXE) at its own executable; setting DOCHT_FAKE_FILEDO to a mode then makes that
// executable behave as FileDO.
package fdsectest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

// Env selects the mode; BuildEnv overrides the build printed in the banner.
const (
	Env      = "DOCHT_FAKE_FILEDO"
	BuildEnv = "DOCHT_FAKE_FILEDO_BUILD"
	// CLIVersionEnv overrides the cliVersion emitted by `commands --json`.
	CLIVersionEnv = "DOCHT_FAKE_FILEDO_CLI_VERSION"
	// CarriedCLIVersionEnv overrides cliVersion when sibling filedo.carried exists.
	CarriedCLIVersionEnv = "DOCHT_FAKE_FILEDO_CARRIED_CLI_VERSION"
	// RightPassword is the one password the "wrong" mode accepts.
	RightPassword = "right-pw"
	// TrueName is the name the fake seals into every container: tests assert it never appears.
	TrueName = "Sealed True Name"
	// SecretVar is the variable FileDO's pe: source reads.
	SecretVar = "DOCHT_FDSEC_SECRET"
)

func hasSiblingCarried() bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	st, err := os.Stat(filepath.Join(filepath.Dir(self), "filedo.carried"))
	return err == nil && !st.IsDir()
}

func emitFakeManifest() {
	mode := os.Getenv(Env)
	build := os.Getenv(BuildEnv)
	if mode != "" && build != "" && build < "2609260512" {
		// Simulate a legacy pre-manifest FileDO binary that predates `commands --json`.
		os.Exit(10)
	}
	cliVer := os.Getenv(CLIVersionEnv)
	if cliVer == "" {
		cliVer = "1.2"
	}
	if hasSiblingCarried() {
		if cv := os.Getenv(CarriedCLIVersionEnv); cv != "" {
			cliVer = cv
		}
	}
	fmt.Printf(`{"schemaVersion":1,"product":"FileDO","exe":"filedo.exe","cliVersion":%q,"families":[{"name":"target-first","exe":"filedo.exe","operations":[{"name":"delete","options":["--yes","--json","nohist"],"supportsJson":true,"exitCodes":[0,1,2,10,11,12,13,14,15,16]}]},{"name":"fdsec","exe":"filedo.exe","operations":[{"name":"unsecure","options":["to","-y","pe:","--json","nohist"],"supportsJson":true,"exitCodes":[0,1,2,10,11,12,13,14,15,16,20,21,22]}]}]}`, cliVer)
	fmt.Println()
	os.Exit(0)
}

// RunFakeIfAsked behaves as FileDO and exits when Env is set (or when invoked as
// `commands --json`); otherwise it returns. Every exit code it answers is the unified
// FileDO vocabulary of FDSEC-BEHAVIOUR 2.0 section 7.1 (10 usage, 20 credential,
// 21 damaged, 22 unsupported, 11-15 the I/O split, 16 stopped, 1 unknown code).
func RunFakeIfAsked() {
	if len(os.Args) >= 3 && os.Args[1] == "commands" && os.Args[2] == "--json" &&
		(os.Getenv(Env) != "" || os.Getenv(CLIVersionEnv) != "" || os.Getenv(CarriedCLIVersionEnv) != "" || hasSiblingCarried()) {
		emitFakeManifest()
	}
	mode := os.Getenv(Env)
	if mode == "" {
		return
	}
	build := os.Getenv(BuildEnv)
	if build == "" {
		build = "2610040306"
	}
	jsonMode := false
	for _, a := range os.Args[1:] {
		if a == "--json" {
			jsonMode = true
			break
		}
	}
	if !jsonMode {
		// FileDO's banner is its first output line; a successful restore then prints the true name.
		fmt.Printf("\n2026-10-06 12:00:00 sza@ukr.net %s\n", build)
	}
	os.Exit(run(mode, os.Args[1:], jsonMode))
}

func emitJSONAnswer(code int, reason, secret, container string) {
	var status, verdict string
	switch code {
	case 0:
		status = "done"
		verdict = "Done"
	case 16:
		status = "stopped"
		verdict = "Stopped"
	case 1, 20, 21:
		status = "defect"
		verdict = "Failed"
	default:
		// APP-COMMANDS 0.14 / CLI-EVENT-STREAM 0.27: 10-15 and 22 are "Not proven",
		// never "Failed" (which is reserved strictly for proven defects 1, 20, 21).
		status = "refused"
		verdict = "Not proven"
	}
	msg := ""
	if code != 0 {
		// Deliberately include sensitive text in message so tests prove zero leakage.
		msg = fmt.Sprintf("fake filedo: %s failed (%s) %s", TrueName, secret, container)
	}
	payload := map[string]any{
		"schemaVersion": 1,
		"command":       "unsecure",
		"status":        status,
		"verdict":       verdict,
		"exitCode":      code,
		"reason":        reason,
		"message":       msg,
	}
	b, _ := json.Marshal(payload)
	fmt.Println(string(b))
}

func run(mode string, args []string, jsonMode bool) int {
	secret := os.Getenv(SecretVar)
	if len(args) < 7 || args[0] != "--no-history" {
		return 10
	}
	core := args[1:7]
	tail := args[7:]
	for i := 0; i < len(tail); i++ {
		switch tail[i] {
		case "--json", "nohist":
		case "--stop-file":
			i++
			if i >= len(tail) {
				return 10
			}
		default:
			return 10
		}
	}
	if core[1] != "unsecure" || core[2] != "to" || core[5] != "-y" {
		return 10
	}
	switch core[4] {
	case "pe:" + SecretVar:
		if secret == "" {
			return 10
		}
	case "p:":
		if secret != "" {
			return 10
		}
	default:
		return 10
	}
	for _, a := range args {
		if secret != "" && strings.Contains(a, secret) {
			return 10
		}
	}
	container, dir := core[0], core[3]
	// The destination parent not found: 11, one of the I/O band that replaced the legacy 5.
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		if jsonMode {
			emitJSONAnswer(11, "target-missing", secret, container)
		}
		return 11
	}

	// What real FileDO leaks into its error stream; the converter must never forward it.
	leak := func(code int, reason string) int {
		fmt.Fprintf(os.Stderr, "fake filedo: %s failed (%s) %s\n", TrueName, secret, container)
		if jsonMode {
			emitJSONAnswer(code, reason, secret, container)
		}
		return code
	}
	switch mode {
	case "usage":
		return leak(10, "bad-argument")
	case "wrong":
		if secret != RightPassword {
			return leak(20, "credential-or-tamper")
		}
		return write(container, dir, TrueName+".txt", txtBody, jsonMode)
	case "damaged":
		return leak(21, "damaged")
	// The I/O band of FDSEC-BEHAVIOUR 2.0 section 7.1: 11 target missing, 12 permission,
	// 13 space, 15 network; 14 is covered by the destination-name modes below.
	case "io":
		return leak(13, "no-space")
	case "io-missing":
		return leak(11, "missing")
	case "io-permission":
		return leak(12, "permission")
	case "io-net":
		return leak(15, "network")
	case "destination-name":
		// FDSEC-BEHAVIOUR sections 18-19 (exit 14): leaking line first, then closed token.
		fmt.Fprintf(os.Stderr, "fake filedo: %s failed (%s) %s\n", TrueName, secret, container)
		fmt.Fprint(os.Stderr, "reason=destination-name\r\n")
		if jsonMode {
			emitJSONAnswer(14, "destination-name", secret, container)
		}
		return 14
	case "destination-name-near":
		// Lines that only look like the token: none of them may be read as it.
		fmt.Fprintf(os.Stderr, "fake filedo: %s failed (%s) %s\n", TrueName, secret, container)
		for _, l := range []string{
			"Reason=destination-name", "reason=destination-name ", " reason=destination-name",
			"reason=destination-name2", "reason=destination", "x reason=destination-name",
			"error: reason=destination-name",
		} {
			fmt.Fprintln(os.Stderr, l)
		}
		if jsonMode {
			emitJSONAnswer(14, "io-error", secret, container)
		}
		return 14
	case "destination-name-code":
		// The token beside another exit code is not the destination cause.
		fmt.Fprintf(os.Stderr, "fake filedo: %s failed (%s) %s\n", TrueName, secret, container)
		fmt.Fprintln(os.Stderr, "reason=destination-name")
		if jsonMode {
			emitJSONAnswer(21, "damaged", secret, container)
		}
		return 21
	case "unsupported":
		return leak(22, "unsupported")
	case "carried-unsupported":
		// Rule 6: BOTH carried and shared calls must isolate FILEDO_STATE_DIR.
		if os.Getenv("FILEDO_STATE_DIR") == "" {
			return leak(10, "bad-argument")
		}
		if hasSiblingCarried() {
			return leak(22, "unsupported")
		}
		return write(container, dir, TrueName+".txt", txtBody, jsonMode)
	case "stopped":
		// FDSEC-BEHAVIOUR 2.0: stopped by caller with no prior defect.
		return leak(16, "stopped")
	case "crash":
		return leak(1, "defect")
	case "ok-txt":
		return write(container, dir, TrueName+".txt", txtBody, jsonMode)
	case "ok-png":
		return write(container, dir, TrueName+".png", pngBody(), jsonMode)
	case "ok-docx":
		return write(container, dir, TrueName+".docx", []byte("PK\x03\x04 not a converted type"), jsonMode)
	case "ok-nested":
		return write(container, dir, TrueName+".fd-sec", make([]byte, 5632), jsonMode)
	case "ok-folder":
		sub := filepath.Join(dir, TrueName)
		if os.Mkdir(sub, 0o755) != nil {
			return 12
		}
		return write(container, sub, "inside.txt", txtBody, jsonMode)
	}
	return 10
}

var txtBody = []byte("Chapter one\n\nHello from the secret file.\n")

func write(container, dir, name string, body []byte, jsonMode bool) int {
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, body, 0o600); err != nil {
		if jsonMode {
			emitJSONAnswer(12, "permission", "", container)
		}
		return 12
	}
	if jsonMode {
		emitJSONAnswer(0, "", "", container)
	} else {
		fmt.Printf("OK %s -> %s (%s, %d B)\n", container, p, name, len(body))
	}
	return 0
}

func pngBody() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 8), G: uint8(y * 8), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
