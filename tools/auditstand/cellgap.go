// cellgap.go holds the shared pieces the D2HTML-0264 closing increment added so every scene writes
// an entry for every budget its matrix row names: the full P6 citizen set of a CLI scene, the
// probe-to-budget mapping, and the H12 verdict read from the focus observer.

package main

import (
	"fmt"
	"sort"
	"strings"
)

// cliCitizenProbes is the property-3 citizen set of a CLI scene: the foreign clipboard and focus
// latency (H9 - register row N1 rules out the clipboard *mechanism* of the CLI path, not a foreign
// reader's latency) plus the disk, network and message probes (H10).
var cliCitizenProbes = []string{"P6.clipboard-read", "P6.focus-observer", "P6.fsync-writer", "P6.http-fetch", "P6.message-latency"}

// s05CitizenProbes adds the foreign shell-notification latency of H11 (S05's matrix row names it:
// OCR language installs write under the profile, never the shell's association state).
var s05CitizenProbes = []string{"P6.clipboard-read", "P6.focus-observer", "P6.fsync-writer", "P6.http-fetch", "P6.message-latency", "P6.shell-notify"}

// p6BudgetFor names the budget a P6 citizen probe's p95 is judged under.
func p6BudgetFor(probe string) string {
	switch probe {
	case "P6.clipboard-read", "P6.focus-observer", "P6.clipboard-write":
		return "H9"
	case "P6.shell-notify":
		return "H11"
	default:
		return "H10"
	}
}

// citizenBudgets summarizes every citizen probe that sampled, appends its measurement to the
// record and returns one budget verdict per probe, in a stable order.
func citizenBudgets(rec *record, ms map[string][]float64, ctrl *record) []budgetVerdict {
	names := make([]string, 0, len(ms))
	for name, vs := range ms {
		if len(vs) > 0 && strings.HasPrefix(name, "P6.") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var out []budgetVerdict
	for _, name := range names {
		m := summarize(name, ms[name])
		rec.Measurements = append(rec.Measurements, m)
		out = append(out, budgetCheck(findBudget(p6BudgetFor(name)), fmt.Sprintf("p95 %.2f ms", m.P95Ms), m.P95Ms, ctrl, name))
	}
	return out
}

// h12FocusVerdict scores H12 ("no focus trap outside an open dialog; every dialog closes and
// returns focus") for a stretch where the app opened no dialog of its own: it passes when the
// focus observer saw no foreground transition to a foreign window. observed reports whether the
// observer ran at all; without it the verdict is an advisory, never a pass.
func h12FocusVerdict(events []focusEvent, ownHWND uintptr, observed bool, what string) budgetVerdict {
	return h12FocusVerdictMulti(events, []uintptr{ownHWND}, observed, what)
}

// h12FocusVerdictMulti is h12FocusVerdict over a scene whose cycles each owned a window.
func h12FocusVerdictMulti(events []focusEvent, own []uintptr, observed bool, what string) budgetVerdict {
	v := budgetVerdict{ID: "H12", Limit: findBudget("H12").limit}
	if !observed {
		v.Verdict = "advisory"
		v.Observed = "focus observer did not run (" + what + ")"
		return v
	}
	var foreign []focusEvent
	for _, ev := range events {
		mine := false
		for _, h := range own {
			if h != 0 && ev.Window == h {
				mine = true
			}
		}
		if !mine {
			foreign = append(foreign, ev)
		}
	}
	steals := countForeignFocusSteals(foreign, 0)
	v.Verdict = passFail(steals == 0)
	v.Observed = fmt.Sprintf("%d foreign foreground transition(s) of %d observed (%s)", steals, len(events), what)
	return v
}
