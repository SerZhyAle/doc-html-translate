//go:build windows

package fdsec

import (
	"context"
	"path/filepath"

	"doc-html-translate/internal/engineclient"
	"doc-html-translate/internal/filedoengine"
	"doc-html-translate/internal/procrun"
)

func restoreModern(ctx context.Context, resolved resolvedFileDO, container, dir, cred string, secret []byte) (string, error) {
	name := filepath.Base(container)
	secretEnv := map[string]string{
		SecretEnv: string(secret),
	}
	defer func() {
		clear(secret)
		delete(secretEnv, SecretEnv)
	}()

	absContainer, err := filepath.Abs(container)
	if err != nil {
		return "", &Error{Class: IO, Name: name}
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", &Error{Class: IO, Name: name}
	}

	res, err := filedoengine.NewClient().RunTierAWithCopy(ctx, resolved.Copy, engineclient.RunRequest{
		Verb:        "unsecure",
		Args:        []string{"--no-history", absContainer, "unsecure", "to", absDir, cred, "-y"},
		StateDir:    filedoengine.StateDir(),
		SecretEnv:   secretEnv,
		StderrRules: []engineclient.StderrLineRule{engineclient.DestinationNameStderrRule},
		Timeout:     procrun.FileDO.ForFile(container),
		Mutating:    true,
	})
	clear(secret)
	delete(secretEnv, SecretEnv)

	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil || res == nil {
		return "", &Error{Class: Failed, Name: name}
	}
	if res.Stopped {
		return "", &Error{Class: Failed, Name: name}
	}
	if res.ExitCode == 0 && !res.Decision.Operational && res.Verdict != engineclient.VerdictFailed {
		return "", nil
	}
	exitCode := res.ExitCode
	if res.Response != nil && res.Response.ExitCode != 0 {
		exitCode = res.Response.ExitCode
	}
	hasDestName := res.HasStderrToken("destination-name") ||
		(res.Response != nil && res.Response.Reason == "destination-name")
	return "", &Error{Class: mapExitClass(exitCode, hasDestName), Name: name}
}
