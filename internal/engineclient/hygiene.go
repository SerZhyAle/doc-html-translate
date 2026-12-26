package engineclient

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const filedoStateDirEnv = "FILEDO_STATE_DIR"

// ErrCredentialOnCommandLine is returned when an invocation attempts to pass a
// password or secret value on the command line instead of via child
// environment variables (WINDOWS-FILE-ENGINE rule 18).
var ErrCredentialOnCommandLine = errors.New("engineclient: credential-on-command-line")

// StderrLineRule maps an exact closed stderr sentinel line to a safe diagnostic
// token without retaining or exposing arbitrary stderr prose (rule 18).
type StderrLineRule struct {
	ExactLine string
	Token     string
}

// DestinationNameStderrRule matches FileDO's closed destination-name sentinel
// line on stderr (FDSEC-BEHAVIOUR 2.0 section 19).
var DestinationNameStderrRule = StderrLineRule{
	ExactLine: "reason=destination-name",
	Token:     "destination-name",
}

// CredentialArg validates envVarName and returns the `pe:<VAR>` argument form
// that tells FileDO to read the credential strictly from the child environment.
func CredentialArg(envVarName string) (string, error) {
	if !isValidEnvVarName(envVarName) {
		return "", ErrCredentialOnCommandLine
	}
	return "pe:" + envVarName, nil
}

func isValidEnvVarName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

// MatchStderrLines scans rawStderr line by line and emits only sanitized
// tokens whose exact trimmed line matches a caller-supplied rule. All other
// stderr content is discarded.
func MatchStderrLines(rawStderr []byte, rules []StderrLineRule) []string {
	if len(rawStderr) == 0 || len(rules) == 0 {
		return nil
	}
	lookup := make(map[string]string, len(rules))
	for _, r := range rules {
		tok := SanitizeDiagnosticToken(r.Token)
		line := strings.TrimSpace(r.ExactLine)
		if line != "" && tok != "" {
			lookup[line] = tok
		}
	}
	if len(lookup) == 0 {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	for _, rawLine := range strings.Split(string(rawStderr), "\n") {
		// Local vendored fix (tracked upstream in filedo:FILEDO-1581):
		// FDSEC-BEHAVIOUR 2.0 section 8.2 requires exact byte-for-byte line matching
		// after stripping only a single CR before LF (no TrimSpace or TrimRight).
		line := strings.TrimSuffix(rawLine, "\r")
		if tok, ok := lookup[line]; ok && !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	return out
}

// IsVDOperation reports whether the invocation targets FileDO's `vd` family.
func IsVDOperation(verb string, args []string) bool {
	norm := normalizeOpName(verb)
	if norm == "vd" || strings.HasPrefix(norm, "vd ") {
		return true
	}
	if norm != "" {
		return false
	}
	for _, arg := range args {
		a := strings.TrimSpace(arg)
		if a == "" {
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		return strings.EqualFold(a, "vd")
	}
	return false
}

// ValidateArgsHygiene ensures secrets are never passed on argv and secretEnv
// keys are valid environment variable names.
func ValidateArgsHygiene(args []string, secretEnv map[string]string) error {
	for k := range secretEnv {
		if k == "" || strings.ContainsAny(k, "=\x00") {
			return ErrCredentialOnCommandLine
		}
	}
	for _, arg := range args {
		low := strings.ToLower(strings.TrimSpace(arg))
		// Local vendored hotfix (tracked upstream in filedo:FILEDO-1580):
		// absolute Windows drive paths (P:\... or P:/...) are file targets, not p:<secret> credentials.
		if strings.HasPrefix(low, "p:") && !isAbsWindowsPath(arg) {
			return ErrCredentialOnCommandLine
		}
		if low == "--password" || strings.HasPrefix(low, "--password=") ||
			low == "--passphrase" || strings.HasPrefix(low, "--passphrase=") ||
			low == "-password" || strings.HasPrefix(low, "-password=") {
			return ErrCredentialOnCommandLine
		}
		for _, val := range secretEnv {
			if val == "" {
				continue
			}
			if arg == val || (len(val) >= 4 && strings.Contains(arg, val)) {
				return ErrCredentialOnCommandLine
			}
		}
	}
	return nil
}

// PrepareTierAInvocation constructs the validated argv slice, isolated
// environment, and flags for a Tier A one-shot call (WINDOWS-FILE-ENGINE
// rules 6, 8, 13, 18).
func PrepareTierAInvocation(cfg Config, copy ResolvedCopy, req RunRequest, eventsPath, stopFilePath string) (PreparedInvocation, error) {
	if !isAbsWindowsPath(copy.Exe) {
		return PreparedInvocation{}, &FallbackError{
			Kind: FallbackMissingExecutable,
			Verb: req.Verb,
			Code: "relative-path",
		}
	}
	effectiveStateDir := strings.TrimSpace(req.StateDir)
	if effectiveStateDir == "" {
		effectiveStateDir = strings.TrimSpace(cfg.StateDir)
	}
	if req.WorkDir != "" && !isAbsWindowsPath(req.WorkDir) {
		return PreparedInvocation{}, &FallbackError{
			Kind: FallbackStartFailed,
			Verb: req.Verb,
			Code: "workdir-relative",
		}
	}
	isVD := IsVDOperation(req.Verb, req.Args)
	shareVD := isVD && req.ShareDiskManagerState
	if !shareVD && effectiveStateDir != "" && !isAbsWindowsPath(effectiveStateDir) {
		return PreparedInvocation{}, &FallbackError{
			Kind: FallbackStartFailed,
			Verb: req.Verb,
			Code: "statedir-relative",
		}
	}
	if eventsPath != "" && !isAbsWindowsPath(eventsPath) {
		return PreparedInvocation{}, &FallbackError{
			Kind: FallbackStartFailed,
			Verb: req.Verb,
			Code: "events-relative",
		}
	}
	if stopFilePath != "" && !isAbsWindowsPath(stopFilePath) {
		return PreparedInvocation{}, &FallbackError{
			Kind: FallbackStartFailed,
			Verb: req.Verb,
			Code: "stopfile-relative",
		}
	}
	if err := ValidateArgsHygiene(req.Args, req.SecretEnv); err != nil {
		return PreparedInvocation{}, err
	}

	args := append([]string(nil), req.Args...)
	if !hasArgFlag(args, "--json") {
		args = append(args, "--json")
	}

	effectiveVerb := strings.TrimSpace(req.Verb)
	if effectiveVerb == "" && len(req.Args) > 0 {
		effectiveVerb = inferVerbFromArgs(req.Args)
	}
	nohistAdded := false
	if !shareVD && !req.DisableNohist && copy.Manifest != nil && copy.Manifest.SupportsNohist(effectiveVerb) && !hasExactWordFold(args, "nohist") {
		args = append(args, "nohist")
		nohistAdded = true
	}
	if eventsPath != "" && !hasArgFlag(args, "--events") {
		args = append(args, "--events", filepath.Clean(eventsPath))
	}
	if stopFilePath != "" && !hasArgFlag(args, "--stop-file") {
		args = append(args, "--stop-file", filepath.Clean(stopFilePath))
	}

	baseEnv := req.BaseEnv
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	env := append([]string(nil), baseEnv...)
	isolatedState := false
	if shareVD {
		env = removeEnvFold(env, filedoStateDirEnv)
	} else if effectiveStateDir != "" {
		cleanState := filepath.Clean(effectiveStateDir)
		env = setEnvFold(env, filedoStateDirEnv, cleanState)
		isolatedState = true
	}

	if len(req.SecretEnv) > 0 {
		keys := make([]string, 0, len(req.SecretEnv))
		for k := range req.SecretEnv {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			env = setEnvFold(env, k, req.SecretEnv[k])
		}
	}

	inv := PreparedInvocation{
		Exe:           filepath.Clean(copy.Exe),
		Args:          args,
		Env:           env,
		WorkDir:       cleanIfNonEmpty(req.WorkDir),
		IsolatedState: isolatedState,
		NohistAdded:   nohistAdded,
		EventsPath:    cleanIfNonEmpty(eventsPath),
		StopFilePath:  cleanIfNonEmpty(stopFilePath),
	}
	if isolatedState {
		inv.StateDir = filepath.Clean(effectiveStateDir)
	}
	return inv, nil
}

func cleanIfNonEmpty(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

func inferVerbFromArgs(args []string) string {
	var words []string
	for _, arg := range args {
		a := strings.TrimSpace(arg)
		if a == "" || strings.HasPrefix(a, "-") {
			continue
		}
		words = append(words, a)
		if len(words) == 2 {
			break
		}
	}
	if len(words) == 2 && strings.EqualFold(words[0], "vd") {
		return words[0] + " " + words[1]
	}
	if len(words) >= 1 {
		return words[0]
	}
	return ""
}

func hasArgFlag(args []string, flag string) bool {
	prefix := strings.ToLower(flag) + "="
	target := strings.ToLower(flag)
	for _, arg := range args {
		low := strings.ToLower(strings.TrimSpace(arg))
		if low == target || strings.HasPrefix(low, prefix) {
			return true
		}
	}
	return false
}

func hasExactWordFold(args []string, word string) bool {
	for _, arg := range args {
		if strings.EqualFold(strings.TrimSpace(arg), word) {
			return true
		}
	}
	return false
}

func envKey(entry string) string {
	if idx := strings.IndexByte(entry, '='); idx >= 0 {
		return entry[:idx]
	}
	return entry
}

func setEnvFold(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	replaced := false
	pair := key + "=" + value
	for _, entry := range env {
		if strings.EqualFold(envKey(entry), key) {
			if !replaced {
				out = append(out, pair)
				replaced = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !replaced {
		out = append(out, pair)
	}
	return out
}

func removeEnvFold(env []string, key string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.EqualFold(envKey(entry), key) {
			continue
		}
		out = append(out, entry)
	}
	return out
}
