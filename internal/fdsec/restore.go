package fdsec

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"

	"doc-html-translate/internal/filedoengine"
	"doc-html-translate/internal/procrun"
)

// SecretEnv is the variable that carries the password to FileDO. It is set in the FileDO
// child's environment only; FileDO removes it from its own environment the moment it reads it
// (FileDO's pe: credential source), so nothing it starts inherits it.
const SecretEnv = "DOCHT_FDSEC_SECRET"

// bannerBuild picks the build out of FileDO's first output line, which is how a "damaged" or
// "unsupported" answer is told apart from an outdated FileDO. Besides the closed line below,
// nothing else of FileDO's output is read: a successful restore prints the sealed true name there.
var bannerBuild = regexp.MustCompile(`sza@ukr\.net (\d{10})`)

// reasonDestinationName is the closed token of FDSEC-BEHAVIOUR sections 18 and 19: the one stderr line
// FileDO prints beside exit 14 when the destination cannot create the name sealed in a container
// that authenticated (exit 5 before the 2.0 unified vocabulary, section 24). It carries no name, path
// or credential. An older FileDO prints nothing.
const reasonDestinationName = "reason=destination-name"

// hasReasonLine reports whether stderr holds a line that equals want, byte for byte; only the
// line terminator (\n or \r\n) is stripped. This is the one thing read from FileDO's stderr, and
// no other byte of it leaves this function (FDSEC-BEHAVIOUR section 8.2).
func hasReasonLine(stderr []byte, want string) bool {
	for len(stderr) > 0 {
		line := stderr
		if i := bytes.IndexByte(stderr, '\n'); i >= 0 {
			line, stderr = stderr[:i], stderr[i+1:]
		} else {
			stderr = nil
		}
		if string(bytes.TrimSuffix(line, []byte{'\r'})) == want {
			return true
		}
	}
	return false
}

func mapExitClass(exitCode int, hasDestName bool) Class {
	// FDSEC-BEHAVIOUR 2.0 section 7.1 - unified FileDO exit-code vocabulary:
	// 10 usage, 20 wrong credential / not a container / tampering, 21 damaged,
	// 22 unsupported, 11-15 I/O split (14 also checks closed destination-name token).
	// A stop (16) is unrequested here (Ctrl+C cancels ctx, answered by ctx.Err()).
	switch exitCode {
	case 10:
		return RefusedCall
	case 20:
		return Credential
	case 21:
		return Damaged
	case 22:
		return Unsupported
	case 11, 12, 13, 15:
		return IO
	case 14:
		if hasDestName {
			return DestinationName
		}
		return IO
	default:
		return Failed
	}
}

// restore runs FileDO's restore verb into dir with the password in the child's environment
// and FILEDO_STATE_DIR isolated to this product's data folder (shared + carried, rule 6).
// Modern Windows builds with a non-empty password route through filedo/engineclient Tier A;
// empty-password `p:` calls and pre-manifest legacy builds keep procrun.Run until engineclient
// allows bare `p:`. FileDO's output is never forwarded beyond bannerBuild (legacy) and the
// closed destination-name sentinel line beside exit 14. secret is cleared before returning.
func restore(ctx context.Context, resolved resolvedFileDO, container, dir string, secret []byte) (string, error) {
	name := filepath.Base(container)
	cred := "p:"
	if len(secret) > 0 {
		cred = "pe:" + SecretEnv
	}
	if resolved.Modern && len(secret) > 0 {
		return restoreModern(ctx, resolved, container, dir, cred, secret)
	}
	var env []string
	var envEntry []byte
	if len(secret) > 0 {
		envEntry = append([]byte(SecretEnv+"="), secret...)
		env = append(env, string(envEntry))
	}
	// Isolate FILEDO_STATE_DIR on every call (both shared and carried, WINDOWS-FILE-ENGINE rule 6).
	env = append(env, filedoengine.StateEnvEntry())

	res, err := procrun.Run(ctx, procrun.Cmd{
		Tool:      "FileDO",
		Path:      resolved.Exe,
		Args:      []string{"--no-history", container, "unsecure", "to", dir, cred, "-y"},
		Env:       env,
		Timeout:   procrun.FileDO.ForFile(container),
		MaxStdout: 64 << 10,
		MaxStderr: 4 << 10,
	})
	clear(secret)
	clear(envEntry)

	build := ""
	if m := bannerBuild.FindSubmatch(res.Stdout); m != nil {
		build = string(m[1])
	}
	if err == nil {
		return build, nil
	}
	if ctx.Err() != nil {
		return build, ctx.Err()
	}
	class := Failed
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		class = mapExitClass(exit.ExitCode(), exit.ExitCode() == 14 && hasReasonLine(res.Stderr, reasonDestinationName))
	}
	return build, &Error{Class: class, Name: name, Build: build}
}
