package commands

import (
	"errors"
	"fmt"
	"strings"

	"doc-html-translate/internal/windowsreg"
)

// The antivirus group (APP-COMMANDS section 22, item AR, ticket D2HTML-0486): `antivirus status`, `antivirus add` and
// `antivirus remove` over the program's own Microsoft Defender exclusions. Both executables serve it directly
// (`forward: never`, no hook of Env). The verbs never raise an elevation prompt: a mutating call that is not elevated is
// refused with `needs-person`, and the targets are chosen by the product, never by the caller.

type antivirusEffects struct {
	targets func() windowsreg.DefenderTargets
	status  func(windowsreg.DefenderTargets) (windowsreg.DefenderStatus, error)
	add     func(windowsreg.DefenderTargets, bool) (windowsreg.DefenderStatus, error)
	remove  func(windowsreg.DefenderTargets, bool) (windowsreg.DefenderStatus, error)
}

// avfx is what the verbs ask of Defender. The tests replace it, so no test of this package starts PowerShell.
var avfx = antivirusEffects{
	targets: func() windowsreg.DefenderTargets { return windowsreg.DiscoverDefenderTargets() },
	status:  windowsreg.QueryDefenderStatus,
	add:     windowsreg.ApplyDefenderExclusions,
	remove:  windowsreg.RemoveDefenderExclusions,
}

func (f *front) antivirusStatus(inv *Invocation) int {
	asJSON, uerr := inv.Bool("json")
	if uerr != nil {
		return f.refuse(uerr)
	}
	st, err := avfx.status(avfx.targets())
	return f.antivirusAnswer(inv, asJSON, st, err)
}

func (f *front) antivirusAdd(inv *Invocation) int {
	asJSON, uerr := inv.Bool("json")
	if uerr != nil {
		return f.refuse(uerr)
	}
	yes, uerr := inv.Bool("yes")
	if uerr != nil {
		return f.refuse(uerr)
	}
	if !yes {
		// The grammar already refuses an absent --yes; this is --yes=false.
		return f.refuse(usage(ReasonBadArgument, msgMissing, "--yes", inv.Command.Name))
	}
	st, err := avfx.add(avfx.targets(), false)
	return f.antivirusAnswer(inv, asJSON, st, err)
}

func (f *front) antivirusRemove(inv *Invocation) int {
	asJSON, uerr := inv.Bool("json")
	if uerr != nil {
		return f.refuse(uerr)
	}
	st, err := avfx.remove(avfx.targets(), false)
	return f.antivirusAnswer(inv, asJSON, st, err)
}

// antivirusAnswer prints the state, or the one sentence and exit code of the refusal.
func (f *front) antivirusAnswer(inv *Invocation, asJSON bool, st windowsreg.DefenderStatus, err error) int {
	switch {
	case err == nil:
	case errors.Is(err, windowsreg.ErrDefenderNeedsAdmin):
		return f.say(ExitPermission, msgDefenderNeedsAdmin)
	case errors.Is(err, windowsreg.ErrDefenderNotActive), errors.Is(err, windowsreg.ErrDefenderUnsupported):
		return f.say(ExitNotFound, msgDefenderNotActive)
	case errors.Is(err, windowsreg.ErrDefenderVerifyFailed):
		return f.say(ExitFailed, msgDefenderNotKept)
	default:
		return f.failText(err.Error())
	}
	st.Paths, st.Processes = notNil(st.Paths), notNil(st.Processes)
	readable := fmt.Sprintf("state: %s\npaths: %s\nprocesses: %s\n", st.State, targetList(st.Paths), targetList(st.Processes))
	return f.respond(inv, asJSON, encode(st), readable)
}

// targetList is a list of file paths as one readable value; paths hold spaces, so they are separated by "; ".
func targetList(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, "; ")
}
