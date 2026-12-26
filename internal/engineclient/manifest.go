package engineclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Manifest is the parsed capability view of `filedo commands --json`.
// Per WINDOWS-FILE-ENGINE rule 3 (E1), operations and options are indexed
// strictly from families[].operations[] (never from commands[] alone).
type Manifest struct {
	SchemaVersion int
	Product       string
	Exe           string
	CLIVersion    string
	Families      []Family

	opsByName map[string]Operation
}

// Family describes one non-forwarded console operation family.
type Family struct {
	Name       string      `json:"name"`
	Exe        string      `json:"exe"`
	Operations []Operation `json:"operations,omitempty"`
}

// Operation describes one engine operation and its advertised options.
type Operation struct {
	Name         string   `json:"name"`
	Aliases      []string `json:"aliases,omitempty"`
	Options      []string `json:"options,omitempty"`
	SupportsJSON bool     `json:"supportsJson,omitempty"`
	ExitCodes    []int    `json:"exitCodes,omitempty"`

	optionSet map[string]bool
}

// ManifestProber returns raw JSON bytes from `<exe> commands --json`.
type ManifestProber func(ctx context.Context, exe string) ([]byte, error)

type rawManifest struct {
	SchemaVersion json.RawMessage `json:"schemaVersion"`
	Product       string          `json:"product"`
	Exe           string          `json:"exe"`
	CLIVersion    string          `json:"cliVersion"`
	Families      []Family        `json:"families"`
	// Commands is intentionally ignored for engine capability indexing (rule 3).
}

func normalizeOpName(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func normalizeOptName(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// ParseManifest parses `filedo commands --json` strictly from
// families[].operations[] and each operation's options[]. Window commands in
// commands[] are never indexed as engine operations.
func ParseManifest(data []byte) (*Manifest, error) {
	var raw rawManifest
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Verb: "commands",
			Code: "manifest-json",
			Err:  err,
		}
	}
	trimmedVer := bytes.TrimSpace(raw.SchemaVersion)
	if len(trimmedVer) == 0 {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Verb: "commands",
			Code: "manifest-schema-missing",
		}
	}
	if !bytes.Equal(trimmedVer, []byte("1")) {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Verb: "commands",
			Code: "manifest-schema-unsupported",
		}
	}
	if _, err := ParseCLIVersion(raw.CLIVersion); err != nil {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Verb: "commands",
			Code: "manifest-cliversion-invalid",
			Err:  err,
		}
	}

	ops := make(map[string]Operation)
	families := make([]Family, len(raw.Families))
	for i, fam := range raw.Families {
		copiedOps := make([]Operation, len(fam.Operations))
		for j, op := range fam.Operations {
			optSet := make(map[string]bool, len(op.Options))
			for _, opt := range op.Options {
				if norm := normalizeOptName(opt); norm != "" {
					optSet[norm] = true
				}
			}
			op.optionSet = optSet
			copiedOps[j] = op
			if key := normalizeOpName(op.Name); key != "" {
				if _, exists := ops[key]; !exists {
					ops[key] = op
				}
			}
		}
		fam.Operations = copiedOps
		families[i] = fam
	}

	return &Manifest{
		SchemaVersion: 1,
		Product:       raw.Product,
		Exe:           raw.Exe,
		CLIVersion:    strings.TrimSpace(raw.CLIVersion),
		Families:      families,
		opsByName:     ops,
	}, nil
}

// HasOperation reports whether op is advertised in families[].operations[].
func (m *Manifest) HasOperation(op string) bool {
	if m == nil {
		return false
	}
	_, ok := m.opsByName[normalizeOpName(op)]
	return ok
}

// Operation returns the advertised operation entry from families[].operations[].
func (m *Manifest) Operation(op string) (Operation, bool) {
	if m == nil {
		return Operation{}, false
	}
	found, ok := m.opsByName[normalizeOpName(op)]
	return found, ok
}

// HasOption reports whether op advertises option in its options[] list.
func (m *Manifest) HasOption(op, option string) bool {
	found, ok := m.Operation(op)
	if !ok {
		return false
	}
	return found.optionSet[normalizeOptName(option)]
}

// SupportsAll reports whether the manifest advertises op (when non-empty) and
// every option in requiredOptions.
func (m *Manifest) SupportsAll(op string, requiredOptions ...string) bool {
	if m == nil {
		return false
	}
	normOp := normalizeOpName(op)
	if normOp == "" {
		return true
	}
	found, ok := m.opsByName[normOp]
	if !ok {
		return false
	}
	for _, opt := range requiredOptions {
		normOpt := normalizeOptName(opt)
		if normOpt == "" {
			continue
		}
		if !found.optionSet[normOpt] {
			return false
		}
	}
	return true
}

// FilterOptionalFlags returns only the flags from optionalFlags that op
// explicitly advertises in its options[] list, preserving order.
func (m *Manifest) FilterOptionalFlags(op string, optionalFlags []string) []string {
	found, ok := m.Operation(op)
	if !ok || len(optionalFlags) == 0 {
		return nil
	}
	var out []string
	for _, flag := range optionalFlags {
		if found.optionSet[normalizeOptName(flag)] {
			out = append(out, flag)
		}
	}
	return out
}

// SupportsNohist reports whether op advertises the `nohist` option.
func (m *Manifest) SupportsNohist(op string) bool {
	return m.HasOption(op, "nohist")
}

// ParseCLIVersion parses a strict dotted non-negative integer version string
// such as "1.2" or "1.10.0".
func ParseCLIVersion(s string) ([]int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("empty cliVersion")
	}
	parts := strings.Split(s, ".")
	nums := make([]int, len(parts))
	for i, p := range parts {
		if p == "" {
			return nil, fmt.Errorf("empty cliVersion segment in %q", s)
		}
		for j := 0; j < len(p); j++ {
			if p[j] < '0' || p[j] > '9' {
				return nil, fmt.Errorf("invalid cliVersion %q", s)
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("invalid cliVersion %q", s)
		}
		nums[i] = n
	}
	return nums, nil
}

// CompareCLIVersion compares two cliVersion strings numerically, returning
// -1 if a < b, 0 if a == b, or 1 if a > b. Missing trailing segments equal 0.
func CompareCLIVersion(a, b string) (int, error) {
	pa, err := ParseCLIVersion(a)
	if err != nil {
		return 0, err
	}
	pb, err := ParseCLIVersion(b)
	if err != nil {
		return 0, err
	}
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1, nil
		}
		if va > vb {
			return 1, nil
		}
	}
	return 0, nil
}

// CLIVersionAtLeast reports whether have >= min. An empty min always returns true.
func CLIVersionAtLeast(have, min string) (bool, error) {
	if strings.TrimSpace(min) == "" {
		_, err := ParseCLIVersion(have)
		return err == nil, err
	}
	cmp, err := CompareCLIVersion(have, min)
	if err != nil {
		return false, err
	}
	return cmp >= 0, nil
}

// ManifestCacheKey uniquely identifies a probed manifest entry per
// WINDOWS-FILE-ENGINE rule 3 and SIBLING-INVOCATION 0.6 rule 4.
type ManifestCacheKey struct {
	Exe        string
	ModTimeUTC int64
	CLIVersion string
}

func makeCacheKey(exe string, modTimeUTC time.Time, cliVersion string) ManifestCacheKey {
	normExe := strings.ToLower(filepath.Clean(strings.TrimSpace(exe)))
	return ManifestCacheKey{
		Exe:        normExe,
		ModTimeUTC: modTimeUTC.UTC().UnixNano(),
		CLIVersion: strings.TrimSpace(cliVersion),
	}
}

// ManifestCache caches parsed manifests safely across goroutines keyed by
// (Exe, LastWriteTimeUtc, cliVersion).
type ManifestCache struct {
	mu      sync.RWMutex
	entries map[ManifestCacheKey]*Manifest
}

// NewManifestCache returns an empty thread-safe manifest cache.
func NewManifestCache() *ManifestCache {
	return &ManifestCache{
		entries: make(map[ManifestCacheKey]*Manifest),
	}
}

// Get looks up a cached manifest by exact (Exe, LastWriteTimeUtc, cliVersion).
func (c *ManifestCache) Get(exe string, modTimeUTC time.Time, cliVersion string) (*Manifest, bool) {
	if c == nil || strings.TrimSpace(cliVersion) == "" {
		return nil, false
	}
	key := makeCacheKey(exe, modTimeUTC, cliVersion)
	c.mu.RLock()
	m, ok := c.entries[key]
	c.mu.RUnlock()
	return m, ok
}

// Put stores m under (Exe, LastWriteTimeUtc, m.CLIVersion), evicting older
// entries for the same Exe so the cache stays bounded.
func (c *ManifestCache) Put(exe string, modTimeUTC time.Time, m *Manifest) {
	if c == nil || m == nil {
		return
	}
	key := makeCacheKey(exe, modTimeUTC, m.CLIVersion)
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[ManifestCacheKey]*Manifest)
	}
	for k := range c.entries {
		if k.Exe == key.Exe && k != key {
			delete(c.entries, k)
		}
	}
	c.entries[key] = m
	c.mu.Unlock()
}

// getByExeAndModTime returns a cached entry matching normalized exe and exact
// modTimeUTC regardless of cliVersion. Used by GetOrProbe only when a
// discovery source provides no ManifestVersion hint (e.g. PATH or Setup).
func (c *ManifestCache) getByExeAndModTime(exe string, modTimeUTC time.Time) (*Manifest, bool) {
	if c == nil {
		return nil, false
	}
	normExe := strings.ToLower(filepath.Clean(strings.TrimSpace(exe)))
	stamp := modTimeUTC.UTC().UnixNano()
	c.mu.RLock()
	defer c.mu.RUnlock()
	for k, m := range c.entries {
		if k.Exe == normExe && k.ModTimeUTC == stamp {
			return m, true
		}
	}
	return nil, false
}

// GetOrProbe returns a cached manifest when available; otherwise invokes prober,
// parses the output, and stores it in the cache. The bool return is true on a
// cache hit.
func (c *ManifestCache) GetOrProbe(ctx context.Context, exe string, modTimeUTC time.Time, expectedCLIVersion string, prober ManifestProber) (*Manifest, bool, error) {
	if c != nil {
		if strings.TrimSpace(expectedCLIVersion) != "" {
			if m, ok := c.Get(exe, modTimeUTC, expectedCLIVersion); ok {
				return m, true, nil
			}
		} else if m, ok := c.getByExeAndModTime(exe, modTimeUTC); ok {
			return m, true, nil
		}
	}
	if prober == nil {
		return nil, false, &FallbackError{
			Kind: FallbackStartFailed,
			Verb: "commands",
			Code: "no-prober",
		}
	}
	raw, err := prober(ctx, exe)
	if err != nil {
		if _, ok := FallbackKindOf(err); ok {
			return nil, false, err
		}
		return nil, false, &FallbackError{
			Kind: ClassifyStartError(err),
			Verb: "commands",
			Code: "probe-failed",
			Err:  err,
		}
	}
	m, err := ParseManifest(raw)
	if err != nil {
		return nil, false, err
	}
	if c != nil {
		c.Put(exe, modTimeUTC, m)
	}
	return m, false, nil
}

// Len returns the number of cached entries.
func (c *ManifestCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	n := len(c.entries)
	c.mu.RUnlock()
	return n
}

// Clear removes all cached manifest entries.
func (c *ManifestCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	clear(c.entries)
	c.mu.Unlock()
}
