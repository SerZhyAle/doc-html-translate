//go:build windows

package main

import (
	"slices"
	"testing"
	"time"
)

func TestIsClosableLauncherTitle(t *testing.T) {
	cases := []struct {
		name      string
		className string
		title     string
		want      bool
	}{
		{"edge app exact", appWindowClass, "DOC-HTML-UI", true},
		{"edge app with profile", appWindowClass, "DOC-HTML-UI - Work", true},
		{"regular edge window", appWindowClass, "DOC-HTML-UI - Personal - Microsoft Edge", false},
		{"regular edge zwsp", appWindowClass, "DOC-HTML-UI - Personal - Microsoft\u200b Edge", false},
		{"regular chrome window", appWindowClass, "DOC-HTML-UI - Google Chrome", false},
		{"non browser class", "Notepad", "DOC-HTML-UI", false},
		{"unrelated app window", appWindowClass, "Other App", false},
		{"prefix without separator", appWindowClass, "DOC-HTML-UI-Help", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isClosableLauncherTitle(tc.className, tc.title); got != tc.want {
				t.Fatalf("isClosableLauncherTitle(%q, %q) = %v, want %v", tc.className, tc.title, got, tc.want)
			}
		})
	}
}

func TestCloseLauncherWindowsWith(t *testing.T) {
	t.Run("no matching windows posts nothing", func(t *testing.T) {
		var posted []uintptr
		rem := closeLauncherWindowsWith(
			100*time.Millisecond,
			func() []uintptr { return nil },
			func(hwnd uintptr) bool { posted = append(posted, hwnd); return true },
			func(uintptr) bool { return true },
		)
		if rem != 0 || len(posted) != 0 {
			t.Fatalf("rem=%d posted=%v, want 0 and empty", rem, posted)
		}
	})

	t.Run("posts to all targets and waits until gone", func(t *testing.T) {
		var posted []uintptr
		checks := map[uintptr]int{}
		rem := closeLauncherWindowsWith(
			200*time.Millisecond,
			func() []uintptr { return []uintptr{101, 202} },
			func(hwnd uintptr) bool { posted = append(posted, hwnd); return true },
			func(hwnd uintptr) bool {
				checks[hwnd]++
				return checks[hwnd] < 2
			},
		)
		if rem != 0 || !slices.Equal(posted, []uintptr{101, 202}) {
			t.Fatalf("rem=%d posted=%v, want 0 and [101 202]", rem, posted)
		}
	})

	t.Run("skips failed postClose calls", func(t *testing.T) {
		var checked []uintptr
		rem := closeLauncherWindowsWith(
			50*time.Millisecond,
			func() []uintptr { return []uintptr{10, 20} },
			func(hwnd uintptr) bool { return hwnd == 20 },
			func(hwnd uintptr) bool { checked = append(checked, hwnd); return false },
		)
		if rem != 0 || !slices.Equal(checked, []uintptr{20}) {
			t.Fatalf("rem=%d checked=%v, want 0 and [20]", rem, checked)
		}
	})

	t.Run("returns remaining count when timeout expires", func(t *testing.T) {
		rem := closeLauncherWindowsWith(
			35*time.Millisecond,
			func() []uintptr { return []uintptr{77, 88} },
			func(uintptr) bool { return true },
			func(hwnd uintptr) bool { return hwnd == 88 },
		)
		if rem != 1 {
			t.Fatalf("rem=%d, want 1", rem)
		}
	})

	t.Run("zero timeout still posts without waiting", func(t *testing.T) {
		var posted []uintptr
		rem := closeLauncherWindowsWith(
			0,
			func() []uintptr { return []uintptr{55} },
			func(hwnd uintptr) bool { posted = append(posted, hwnd); return true },
			func(uintptr) bool { return true },
		)
		if rem != 1 || !slices.Equal(posted, []uintptr{55}) {
			t.Fatalf("rem=%d posted=%v, want 1 and [55]", rem, posted)
		}
	})
}
