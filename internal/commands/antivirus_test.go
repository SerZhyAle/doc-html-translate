package commands

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"doc-html-translate/internal/report"
	"doc-html-translate/internal/windowsreg"
)

// stubAntivirus replaces Defender with a recorder that succeeds, or answers fail for all three calls.
func stubAntivirus(t *testing.T, fail error) *[]string {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	saved := avfx
	t.Cleanup(func() { avfx = saved })
	var log []string
	targets := windowsreg.DefenderTargets{Paths: []string{`C:\A B\x.exe`}, Processes: []string{`C:\A B\x.exe`}}
	answer := func(name, state string, prompt bool) (windowsreg.DefenderStatus, error) {
		log = append(log, name+" prompt="+strconv.FormatBool(prompt))
		if fail != nil {
			return windowsreg.DefenderStatus{}, fail
		}
		return windowsreg.DefenderStatus{State: state, Paths: targets.Paths, Processes: targets.Processes}, nil
	}
	avfx = antivirusEffects{
		targets: func() windowsreg.DefenderTargets { return targets },
		status: func(windowsreg.DefenderTargets) (windowsreg.DefenderStatus, error) {
			return answer("status", windowsreg.DefenderStateUnknown, false)
		},
		add: func(_ windowsreg.DefenderTargets, prompt bool) (windowsreg.DefenderStatus, error) {
			return answer("add", windowsreg.DefenderStateExcluded, prompt)
		},
		remove: func(_ windowsreg.DefenderTargets, prompt bool) (windowsreg.DefenderStatus, error) {
			return answer("remove", windowsreg.DefenderStateNotExcluded, prompt)
		},
	}
	return &log
}

var antivirusLines = [][]string{{"antivirus", "status"}, {"antivirus", "add", "--yes"}, {"antivirus", "remove"}}

// runAntivirus runs the front as either executable: the group needs no hook, so a bare Env is both of them.
func runAntivirus(args ...string) (*capture, bool, int) {
	c := &capture{}
	handled, code := Front(args, c.env())
	return c, handled, code
}

func TestAntivirusAnswers(t *testing.T) {
	log := stubAntivirus(t, nil)
	states := []string{"unknown", "excluded", "not-excluded"}
	for i, line := range antivirusLines {
		res := filepath.Join(t.TempDir(), "r.json")
		c, handled, code := runAntivirus(append(append([]string{}, line...), "--json", "--result", res)...)
		answered(t, c, handled, code)
		want := `{"state":"` + states[i] + `","paths":["C:\\A B\\x.exe"],"processes":["C:\\A B\\x.exe"]}` + "\n"
		if c.out.String() != want {
			t.Errorf("%v: stdout = %q, want %q", line, c.out.String(), want)
		}
		if b, err := os.ReadFile(res); err != nil || string(b) != want {
			t.Errorf("%v: result = %q (%v)", line, b, err)
		}
		c, handled, code = runAntivirus(line...)
		answered(t, c, handled, code)
		if want := "state: " + states[i] + "\npaths: C:\\A B\\x.exe\nprocesses: C:\\A B\\x.exe\n"; c.out.String() != want {
			t.Errorf("%v: readable = %q", line, c.out.String())
		}
		c, handled, code = runAntivirus(append(append([]string{}, line...), "--result", filepath.Join(t.TempDir(), "no", "r.json"))...)
		failed(t, c, handled, code, ExitFailed, "the result file could not be written")
	}
	for _, call := range *log {
		if !strings.HasSuffix(call, "prompt=false") {
			t.Errorf("a verb allowed an elevation prompt: %s", call)
		}
	}
}

func TestAntivirusAddNeedsYes(t *testing.T) {
	log := stubAntivirus(t, nil)
	for _, line := range [][]string{{"antivirus", "add"}, {"antivirus", "add", "--yes=false"}} {
		c, handled, code := runAntivirus(line...)
		failed(t, c, handled, code, ExitUsage, `missing required --yes for "antivirus add"`)
	}
	if !reflect.DeepEqual(*log, []string(nil)) {
		t.Errorf("Defender was asked: %v", *log)
	}
}

func TestAntivirusRefusals(t *testing.T) {
	for _, tc := range []struct {
		err      error
		code     int
		sentence string
	}{
		{windowsreg.ErrDefenderNeedsAdmin, ExitPermission, "run this command as administrator"},
		{windowsreg.ErrDefenderNotActive, ExitNotFound, "is not active"},
		{windowsreg.ErrDefenderVerifyFailed, ExitFailed, "did not keep the change"},
		{errors.New("boom"), ExitFailed, "boom"},
	} {
		stubAntivirus(t, tc.err)
		for _, line := range antivirusLines {
			c, handled, code := runAntivirus(line...)
			failed(t, c, handled, code, tc.code, tc.sentence)
		}
	}
}

func TestAntivirusCommandsAreLogged(t *testing.T) {
	stubAntivirus(t, windowsreg.ErrDefenderNeedsAdmin)
	runAntivirus("antivirus", "add") // refused before acceptance: no line
	for _, line := range antivirusLines {
		runAntivirus(line...)
	}
	files, err := filepath.Glob(filepath.Join(report.LogsDir(), "run-*-commands.log"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no command log: %v %v", files, err)
	}
	var text strings.Builder
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		text.Write(b)
	}
	if n := strings.Count(text.String(), "\n"); n != len(antivirusLines) {
		t.Errorf("%d lines, want %d: %q", n, len(antivirusLines), text.String())
	}
	for _, name := range []string{"antivirus status", "antivirus add", "antivirus remove"} {
		want := "Command: " + name + " (origin cli, pid " + strconv.Itoa(os.Getpid()) + ") ended: exit code " + strconv.Itoa(ExitPermission)
		if !strings.Contains(text.String(), want) {
			t.Errorf("missing %q in %q", want, text.String())
		}
	}
	if strings.Contains(text.String(), `x.exe`) {
		t.Errorf("a path was logged: %q", text.String())
	}
}

func TestAntivirusManifest(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for name, risk := range map[string]string{"antivirus status": "safe", "antivirus add": "writes-user-data", "antivirus remove": "writes-user-data"} {
		c := m.Find(strings.Fields(name)...)
		if c == nil || c.Risk != risk || c.Forward != "never" || c.ColdStart != "oneshot" || c.Exe != "" || c.Since != "1.1" {
			t.Errorf("%s: manifest entry %+v", name, c)
		}
	}
}
