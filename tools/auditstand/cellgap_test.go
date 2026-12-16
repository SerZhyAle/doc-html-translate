package main

import "testing"

func TestCellGapCitizenBudgetsMapEveryProbe(t *testing.T) {
	rec := &record{}
	got := citizenBudgets(rec, map[string][]float64{
		"P6.clipboard-read":  {0.1, 0.2},
		"P6.focus-observer":  {0.1},
		"P6.fsync-writer":    {1, 2, 3},
		"P6.shell-notify":    {4},
		"P2.host":            {9}, // not a citizen: never scored here
		"P6.message-latency": nil, // nothing sampled: no entry
	}, nil)
	want := map[string]int{"H9": 2, "H10": 1, "H11": 1}
	have := map[string]int{}
	for _, b := range got {
		have[b.ID]++
		if b.Observed == "" || b.Limit == "" {
			t.Errorf("%s entry lacks observed or limit: %+v", b.ID, b)
		}
	}
	for id, n := range want {
		if have[id] != n {
			t.Errorf("%s entries = %d, want %d (all: %+v)", id, have[id], n, got)
		}
	}
	if len(rec.Measurements) != 4 {
		t.Errorf("measurements = %d, want 4", len(rec.Measurements))
	}
}

func TestCellGapH12FocusVerdict(t *testing.T) {
	own := uintptr(42)
	clean := []focusEvent{{Window: own, Title: "Doc HTML"}, {Window: 7, Title: "auditstand marker " + auditWindowMarker}}
	if v := h12FocusVerdictMulti(clean, []uintptr{own}, true, "x"); v.Verdict != "pass" || v.Limit == "" {
		t.Errorf("own window and marker only: %+v", v)
	}
	steal := append(clean, focusEvent{Window: 99, Title: "Notepad"})
	if v := h12FocusVerdictMulti(steal, []uintptr{own}, true, "x"); v.Verdict != "fail" {
		t.Errorf("a foreign foreground window must fail H12: %+v", v)
	}
	if v := h12FocusVerdict(nil, 0, false, "x"); v.Verdict != "advisory" {
		t.Errorf("an observer that never ran is an advisory, never a pass: %+v", v)
	}
}
