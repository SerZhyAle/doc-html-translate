package tests

// Nothing is installed on the user's machine without their explicit consent (ticket
// bugfix-external-process-bounds, done criterion 2). The converter once started a system-wide
// `winget install` with auto-accepted agreements when the bundled pdftotext was blocked. This
// guard parses every non-test Go file under internal/ and cmd/ and fails on a string literal
// that could only be part of such a call: the bare program name "winget" (advice text naming
// the command inside a sentence is fine) or winget's agreement-accepting flags.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func canStartProcess(f *ast.File) bool {
	for _, spec := range f.Imports {
		switch path, _ := strconv.Unquote(spec.Path.Value); path {
		case "os/exec", "syscall", "doc-html-translate/internal/procrun":
			return true
		}
	}
	return false
}

func stringLitValue(expr ast.Expr) (*ast.BasicLit, string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return nil, "", false
	}
	v, err := strconv.Unquote(lit.Value)
	if err != nil {
		return nil, "", false
	}
	return lit, v, true
}

// allowedWinGetDiscoveryList allowlists only the "WinGet" path segment inside
// filepath.Join(..., "Microsoft", "WinGet", "Links", ...) in the vendored FileDO
// discovery file, and only while that file cannot start a process.
func allowedWinGetDiscoveryList(path string, f *ast.File) map[*ast.BasicLit]bool {
	if filepath.ToSlash(filepath.Clean(path)) != "../internal/engineclient/discover.go" || canStartProcess(f) {
		return nil
	}
	var allowed map[*ast.BasicLit]bool
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 3 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Join" {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "filepath" {
			return true
		}
		for i := 0; i+2 < len(call.Args); i++ {
			_, prev, ok1 := stringLitValue(call.Args[i])
			midLit, mid, ok2 := stringLitValue(call.Args[i+1])
			_, next, ok3 := stringLitValue(call.Args[i+2])
			if ok1 && ok2 && ok3 && prev == "Microsoft" && mid == "WinGet" && next == "Links" {
				if allowed == nil {
					allowed = make(map[*ast.BasicLit]bool)
				}
				allowed[midLit] = true
			}
		}
		return true
	})
	return allowed
}

func scanNoPackageManagerFile(fset *token.FileSet, path string, f *ast.File) []string {
	forbidden := map[string]bool{
		"winget":                      true,
		"winget.exe":                  true,
		"--accept-package-agreements": true,
		"--accept-source-agreements":  true,
	}
	// The sibling install record stores "winget" as a channel name. That file may say it only
	// while it has no way to start a process.
	channelLabel := filepath.Base(path) == "install_record_windows.go" && !canStartProcess(f)
	winGetDiscovery := allowedWinGetDiscoveryList(path, f)
	var violations []string
	ast.Inspect(f, func(n ast.Node) bool {
		basic, ok := n.(*ast.BasicLit)
		if !ok {
			return true
		}
		lit, v, ok := stringLitValue(basic)
		if !ok {
			return true
		}
		if channelLabel && v == "winget" {
			return true
		}
		if winGetDiscovery[lit] && v == "WinGet" {
			return true
		}
		if forbidden[strings.ToLower(v)] {
			violations = append(violations, fmt.Sprintf("%s: %q - the converter must not drive a package manager", fset.Position(lit.Pos()), v))
		}
		return true
	})
	return violations
}

func TestNoPackageManagerIsInvoked(t *testing.T) {
	for _, root := range []string{"../internal", "../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				return perr
			}
			for _, msg := range scanNoPackageManagerFile(fset, path, f) {
				t.Error(msg)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestNoPackageManagerGuardRejectsForbidden(t *testing.T) {
	cases := []struct {
		name string
		path string
		src  string
		want int
	}{
		{
			name: "discovery WinGet Links path without exec allowed",
			path: "../internal/engineclient/discover.go",
			src: `package engineclient
import "path/filepath"
func f(local string) string { return filepath.Join(local, "Microsoft", "WinGet", "Links", "filedo.exe") }
`,
			want: 0,
		},
		{
			name: "discovery WinGet Links path with os/exec rejected",
			path: "../internal/engineclient/discover.go",
			src: `package engineclient
import (
	"os/exec"
	"path/filepath"
)
var _ = exec.Command
func f(local string) string { return filepath.Join(local, "Microsoft", "WinGet", "Links", "filedo.exe") }
`,
			want: 1,
		},
		{
			name: "discovery bare WinGet outside Links path rejected",
			path: "../internal/engineclient/discover.go",
			src: `package engineclient
func f() string { return "WinGet" }
`,
			want: 1,
		},
		{
			name: "other file WinGet Links path rejected",
			path: "../internal/other/discover.go",
			src: `package other
import "path/filepath"
func f(local string) string { return filepath.Join(local, "Microsoft", "WinGet", "Links", "filedo.exe") }
`,
			want: 1,
		},
		{
			name: "discovery agreement flag rejected",
			path: "../internal/engineclient/discover.go",
			src: `package engineclient
func f() string { return "--accept-package-agreements" }
`,
			want: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, tc.path, tc.src, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", tc.path, err)
			}
			got := scanNoPackageManagerFile(fset, tc.path, f)
			if len(got) != tc.want {
				t.Fatalf("violations = %d (%v), want %d", len(got), got, tc.want)
			}
		})
	}
}
