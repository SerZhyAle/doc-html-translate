package tests

// Enforces the ui-cli-parity invariant by code: the GUI (cmd/doc-html-ui) must expose
// every CLI flag defined in internal/config/flags.go, either by forwarding it in
// assembleArgs or through a GUI-native endpoint/button (allow-listed below with a
// reason). See docs/PARITY.md "Settings defaults".

import (
	"regexp"
	"strings"
	"testing"
)

func TestParityGUIExposesEveryCLIFlag(t *testing.T) {
	flagsSrc := readRepoFile(t, "internal", "config", "flags.go")
	guiSrc := readRepoFile(t, "cmd", "doc-html-ui", "main.go")

	// Flags the GUI handles through its own endpoints/buttons rather than by forwarding
	// the CLI flag to the converter.
	guiNative := map[string]string{
		"register":           `"Make default handler" toggle (on) + /api/register`,
		"unregister":         `"Make default handler" toggle (off) + /api/unregister`,
		"register-openwith":  `"Right-click entry" toggle + first-run question + /api/shell-entries (adds "Open with" + "Convert to HTML" without setting a default; never on its own)`,
		"version":            `/api/version`,
		"ocr-langs":          `/api/ocr-langs`,
		"ocr-download":       `/api/ocr-download`,
		"free":               `alias of -ollama`,
		"report":             `About section "Send logs to the author" button + /api/report`,
		"fdsec-password-env": `the window asks for the password in its own masked dialog over the host channel (/api/secret); a variable name is a scripting source`,
		"events":             `CLI-EVENT-STREAM channel file for scripts that follow a run (headless progress feed); the window shows its own progress`,
		"stop-file":          `CLI-EVENT-STREAM stop request for scripts (headless cancel by file); the window has its own cancel control`,
	}

	re := regexp.MustCompile(`fs\.(?:Bool|String|Int|Float64)\("([a-z0-9-]+)"`)
	ms := re.FindAllStringSubmatch(flagsSrc, -1)
	if len(ms) == 0 {
		t.Fatal("no flags parsed from flags.go")
	}
	for _, m := range ms {
		name := m[1]
		if _, ok := guiNative[name]; ok {
			continue
		}
		if !strings.Contains(guiSrc, `"-`+name+`"`) {
			t.Errorf("CLI flag -%s is not surfaced by the GUI (cmd/doc-html-ui/main.go). "+
				"The GUI must expose every CLI flag; forward it in assembleArgs or add it to guiNative "+
				"with a reason - see docs/PARITY.md.", name)
		}
	}
}
