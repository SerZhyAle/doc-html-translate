package tests

// DOC-INTERNAL-QUALITY 0.10 (ticket 122, item 7; REPO-LAYOUT 0.13, D2HTML-0252): the local, git-ignored engineering corpus - the ticket store
// PLAN and the private notes dev/private - is judged for links independently of the committed one. A relative
// link of a local document resolves to a file or folder that is on disk, in the local corpus or in the repository,
// and a heading anchor names a heading or id the target renders. The registry half (every local document is a record
// of dev/DOCUMENT_REGISTRY_LOCAL.jsonl, and the record names no file the committed registry holds) is
// scripts/doc-registry-local.ps1, which also runs this test.
//
// The check is opt-in: the corpus is edited by many sessions at once and exists only on the owner's machine, so it
// is not part of the Go suite's verdict. scripts/doc-registry-local.ps1 sets DOCHT_LOCAL_CORPUS=1.

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// localTrees are the git-ignored trees of the engineering folder (.gitignore), in the repository's spelling.
var localTrees = []string{"PLAN", "dev/private", "dev/releases", "extension/store", "publishing/store"}

// globToRegex mirrors ConvertTo-GlobRegex in scripts/lib/docregistry.ps1 for registry path globs.
func globToRegex(glob string) *regexp.Regexp {
	var sb strings.Builder
	sb.WriteByte('^')
	for i := 0; i < len(glob); {
		if strings.HasPrefix(glob[i:], "**/") {
			sb.WriteString("(?:.*/)?")
			i += 3
			continue
		}
		if strings.HasPrefix(glob[i:], "**") {
			sb.WriteString(".*")
			i += 2
			continue
		}
		switch glob[i] {
		case '*':
			sb.WriteString("[^/]*")
		case '?':
			sb.WriteString("[^/]")
		case '[':
			if end := strings.IndexByte(glob[i+1:], ']'); end >= 0 {
				sb.WriteString(glob[i : i+1+end+1])
				i += end + 2
				continue
			}
			sb.WriteString(`\[`)
		default:
			sb.WriteString(regexp.QuoteMeta(glob[i : i+1]))
		}
		i++
	}
	sb.WriteByte('$')
	return regexp.MustCompile(sb.String())
}

// localFrozenArchiveMatchers loads frozen_archive=true path patterns from dev/DOCUMENT_REGISTRY_LOCAL.jsonl
// (DOC-INTERNAL-QUALITY 0.14 item Q).
func localFrozenArchiveMatchers(t *testing.T, root *os.Root) []*regexp.Regexp {
	t.Helper()
	data, err := root.ReadFile("dev/DOCUMENT_REGISTRY_LOCAL.jsonl")
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read dev/DOCUMENT_REGISTRY_LOCAL.jsonl: %v", err)
	}
	var matchers []*regexp.Regexp
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec struct {
			FrozenArchive bool     `json:"frozen_archive"`
			Paths         []string `json:"paths"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("parse dev/DOCUMENT_REGISTRY_LOCAL.jsonl: %v", err)
		}
		if !rec.FrozenArchive {
			continue
		}
		for _, p := range rec.Paths {
			matchers = append(matchers, globToRegex(p))
		}
	}
	return matchers
}

func isFrozenArchiveDoc(file string, matchers []*regexp.Regexp) bool {
	for _, m := range matchers {
		if m.MatchString(file) {
			return true
		}
	}
	return false
}

// localCorpusFiles is every file on disk under the local trees, repository-relative with forward slashes.
func localCorpusFiles(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, tree := range localTrees {
		root := filepath.Join("..", filepath.FromSlash(tree))
		if _, err := os.Stat(root); err != nil {
			continue
		}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "node_modules" {
					return fs.SkipDir
				}
				return nil
			}
			rel, rerr := filepath.Rel("..", p)
			if rerr != nil {
				return rerr
			}
			out[filepath.ToSlash(rel)] = true
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", tree, err)
		}
	}
	return out
}

func localLinkProblem(root *os.Root, file string, l docLink, anchorsOf func(string) map[string]bool) string {
	targetExists := func(target string) bool {
		info, err := root.Stat(filepath.FromSlash(target))
		return err == nil && (info.Mode().IsRegular() || info.IsDir())
	}
	return linkProblemIn(file, l, targetExists, anchorsOf, func(string) bool { return false })
}

func TestLocalDocLinks(t *testing.T) {
	if os.Getenv("DOCHT_LOCAL_CORPUS") != "1" {
		t.Skip("opt-in: scripts/doc-registry-local.ps1 judges the local corpus (DOCHT_LOCAL_CORPUS=1)")
	}
	local := localCorpusFiles(t)
	if len(local) == 0 {
		t.Skip("the local corpus (PLAN, dev/private) is not on this machine")
	}
	root, err := os.OpenRoot("..")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	cache := map[string]map[string]bool{}
	anchorsOf := func(f string) map[string]bool {
		if a, ok := cache[f]; ok {
			return a
		}
		a := headingAnchors(readRepoFile(t, f))
		cache[f] = a
		return a
	}
	var docs []string
	for f := range local {
		if strings.HasSuffix(strings.ToLower(f), ".md") {
			docs = append(docs, f)
		}
	}
	sort.Strings(docs)
	if len(docs) == 0 {
		t.Skip("the local corpus holds no Markdown document")
	}
	frozenMatchers := localFrozenArchiveMatchers(t, root)
	problems := 0
	frozenSkipped := 0
	for _, f := range docs {
		// DOC-INTERNAL-QUALITY item Q: a declared frozen archive is exempt from rule 3 for links
		// inside its files, while links from outside pointing into the archive still resolve.
		if isFrozenArchiveDoc(f, frozenMatchers) {
			frozenSkipped++
			continue
		}
		for _, l := range docLinks(readRepoFile(t, f)) {
			if p := localLinkProblem(root, f, l, anchorsOf); p != "" {
				t.Errorf("%s:%d: %s (%s)", f, l.line, p, l.dest)
				problems++
			}
		}
	}
	t.Logf("%d local document(s) read (%d frozen archive exempted), %d link problem(s)", len(docs), frozenSkipped, problems)
}

// TestLocalFrozenArchiveExemption pins both halves of DOC-INTERNAL-QUALITY 0.14 item Q:
// links inside a declared frozen archive are exempt, while links from outside into it still resolve.
func TestLocalFrozenArchiveExemption(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.MkdirAll("PLAN/DONE", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := root.MkdirAll("dev", 0o755); err != nil {
		t.Fatal(err)
	}
	reg := `{"id":"plan-done-archive","frozen_archive":true,"paths":["PLAN/DONE/*.md","PLAN/DONE/*/**/*.md"]}` + "\n"
	if err := root.WriteFile("dev/DOCUMENT_REGISTRY_LOCAL.jsonl", []byte(reg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("PLAN/DONE/old.md", []byte("# Old\n\n[stale](missing-in-archive.md)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("PLAN/open.md", []byte("# Open\n\n[closed](DONE/old.md)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	matchers := localFrozenArchiveMatchers(t, root)
	if !isFrozenArchiveDoc("PLAN/DONE/old.md", matchers) {
		t.Fatal("PLAN/DONE/old.md must match frozen_archive")
	}
	if isFrozenArchiveDoc("PLAN/open.md", matchers) {
		t.Fatal("PLAN/open.md must not match frozen_archive")
	}
	anchorsOf := func(string) map[string]bool { return map[string]bool{} }
	if p := localLinkProblem(root, "PLAN/open.md", docLink{line: 3, dest: "DONE/old.md"}, anchorsOf); p != "" {
		t.Errorf("valid link into frozen archive failed: %s", p)
	}
	if p := localLinkProblem(root, "PLAN/open.md", docLink{line: 3, dest: "DONE/missing.md"}, anchorsOf); p == "" {
		t.Error("broken link into frozen archive must fail")
	}
}

// TestLocalCorpusScanPins the judgement on fixed inputs: a link into the local tree is judged here (the committed
// corpus skips it), so a regression cannot pass silently by finding nothing.
func TestLocalCorpusScanPins(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.MkdirAll("PLAN/b", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := root.MkdirAll("dev", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"PLAN/a.md", "PLAN/b/INDEX.md", "dev/README.md", "AGENTS.md", "README.md"} {
		if err := root.WriteFile(filepath.FromSlash(file), []byte("# Heading\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	anchorsOf := func(file string) map[string]bool {
		text, err := root.ReadFile(filepath.FromSlash(file))
		if err != nil {
			t.Fatal(err)
		}
		return headingAnchors(string(text))
	}
	cases := []struct {
		from, dest string
		bad        bool
	}{
		{"PLAN/a.md", "b/INDEX.md", false},
		{"PLAN/a.md", "b/", false},
		{"PLAN/a.md", "b/MISSING.md", true},
		{"PLAN/b/INDEX.md", "../a.md", false},
		{"PLAN/b/INDEX.md", "../../README.md", false},
		{"PLAN/a.md", "../dev/README.md#heading", false},
		{"PLAN/a.md", "../dev/README.md#missing", true},
		{"PLAN/a.md", "../AGENTS.md", false},
		{"PLAN/a.md", "../nope.md", true},
		{"PLAN/a.md", "../../", true},
	}
	for _, c := range cases {
		got := localLinkProblem(root, c.from, docLink{line: 1, dest: c.dest}, anchorsOf) != ""
		if got != c.bad {
			t.Errorf("%s -> %s: problem=%v, want %v", c.from, c.dest, got, c.bad)
		}
	}
	// the committed corpus does not judge the same link, on purpose
	if linkProblem("docs/x.md", docLink{line: 1, dest: "../PLAN/gone.md"}, nil, nil, anchorsOf) != "" {
		t.Error("a committed document's link into PLAN must stay unjudged")
	}
}
