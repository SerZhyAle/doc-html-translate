package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBaselineApprovalLoadsAndValidates(t *testing.T) {
	realPath := filepath.Join("..", "..", approvalPath())
	a, err := loadBaselineApproval(realPath)
	if err != nil {
		t.Fatalf("load real approval %s: %v", realPath, err)
	}
	if a.Decision != "Decision 6" || a.fsyncFloorMs() != 15.0 || a.zeroControlFloorMs() != 2.0 {
		t.Fatalf("unexpected approval fields: %+v", a)
	}
	if _, err := loadBaselineApproval(filepath.Join(t.TempDir(), "missing.json")); !os.IsNotExist(err) {
		t.Fatalf("want IsNotExist, got %v", err)
	}
	badJSON := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(badJSON, []byte(`{"format": 99}`), 0o600)
	if _, err := loadBaselineApproval(badJSON); err == nil {
		t.Fatal("expected error for unknown format")
	}
	noSigner := filepath.Join(t.TempDir(), "nosigner.json")
	_ = os.WriteFile(noSigner, []byte(`{"format": 1}`), 0o600)
	if _, err := loadBaselineApproval(noSigner); err == nil {
		t.Fatal("expected error for missing signed_by")
	}
}

func makeTestApproval() *baselineApproval {
	return &baselineApproval{
		Format:                1,
		Decision:              "Decision 6",
		SignedBy:              "owner",
		SignedDate:            "2026-12-15",
		ApprovedControls:      []string{"ctrl-1"},
		AllowControlsSince:    "2026-12-14",
		ZeroControlP95FloorMs: 2.0,
		Binaries: map[string]string{
			"app": "app-sha",
			"ui":  "ui-sha",
		},
		Budgets: map[string]approvedBudget{
			"H10": {Status: "amended", FsyncFloorMs: 15.0},
		},
	}
}

func makeBaseControl(now time.Time) *record {
	return &record{
		RunID:     "ctrl-1",
		Kind:      "control",
		CreatedAt: now.Add(-time.Minute),
		Valid:     true,
		Measurements: []measurement{
			{Probe: "P6.fsync-writer", N: 100, P95Ms: 1.56, MaxMs: 16.0},
			{Probe: "P6.http-fetch", N: 100, P95Ms: 0.0, MaxMs: 1.58},
			{Probe: "P6.message-latency", N: 100, P95Ms: 0.0, MaxMs: 0.50},
		},
	}
}

func makeBaseScene(now time.Time, sc string, iso string) *record {
	r := &record{
		RunID:      "run-" + sc,
		Kind:       "scene",
		Scene:      sc,
		CreatedAt:  now,
		Isolation:  iso,
		Valid:      true,
		ControlRef: "ctrl-1",
		TreeBefore: "tree",
		TreeAfter:  "tree",
		Binaries: map[string]binaryID{
			"app": {Path: "app.exe", SHA256: "app-sha"},
			"ui":  {Path: "ui.exe", SHA256: "ui-sha"},
		},
	}
	if iso == "B-full" {
		r.RestoreVerified = true
		r.RecoverySHA256 = "rec-sha"
	}
	return r
}

func TestClosureJudgeBEnvScopeAndControls(t *testing.T) {
	now := time.Now()
	approval := makeTestApproval()
	ctrl := makeBaseControl(now)

	// B-env closes registry-free scene (S03 P2 H8 advisory -> pass).
	s03 := makeBaseScene(now, "S03", "B-env")
	s03.OutcomeChecks = []outcomeCheck{{Injection: "S03-first", NamedOutcome: true, BoundaryLogFound: true, StateConsistent: true}}
	s03.Cells = []cellResult{{Scene: "S03", Property: 2, State: "open", Evidence: "outcomes", Budgets: []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "ok", Limit: "H8 limit"}}}}

	j := judgeCell([]*record{ctrl, s03}, "S03", 2, approval)
	if !j.Closed || j.Record != s03 || j.Budgets[0].Verdict != "pass" {
		t.Fatalf("want S03 B-env closed pass, got %+v", j)
	}

	// B-env disallowed on registry-touching scenes (S01, S02, S11, S14).
	for _, regScene := range []string{"S01", "S02", "S11", "S14"} {
		sr := makeBaseScene(now, regScene, "B-env")
		sr.OutcomeChecks = s03.OutcomeChecks
		sr.Cells = []cellResult{{Scene: regScene, Property: 2, State: "open", Evidence: "outcomes", Budgets: []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "ok", Limit: "H8 limit"}}}}
		jr := judgeCell([]*record{ctrl, sr}, sceneID(regScene), 2, approval)
		if jr.Closed || !strings.Contains(jr.OpenReason, "B-env disallowed") {
			t.Fatalf("%s: want B-env refusal, got %+v", regScene, jr)
		}
	}

	// B-full without restore verification is refused.
	s11 := makeBaseScene(now, "S11", "B-full")
	s11.RestoreVerified = false
	s11.OutcomeChecks = s03.OutcomeChecks
	s11.Cells = []cellResult{{Scene: "S11", Property: 2, State: "open", Evidence: "outcomes", Budgets: []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "ok", Limit: "H8 limit"}}}}
	if j11 := judgeCell([]*record{ctrl, s11}, "S11", 2, approval); j11.Closed || !strings.Contains(j11.OpenReason, "restore verification") {
		t.Fatalf("want restore verification refusal, got %+v", j11)
	}

	// Missing control, wrong day, unapproved control, and binary digest mismatch refuse.
	s03NoCtrl := makeBaseScene(now, "S03", "B-env")
	s03NoCtrl.ControlRef = "missing-ctrl"
	s03NoCtrl.OutcomeChecks = s03.OutcomeChecks
	s03NoCtrl.Cells = s03.Cells
	if jMissing := judgeCell([]*record{ctrl, s03NoCtrl}, "S03", 2, approval); jMissing.Closed || !strings.Contains(jMissing.OpenReason, "missing control") {
		t.Fatalf("want missing control, got %+v", jMissing)
	}

	oldCtrl := makeBaseControl(now.Add(-48 * time.Hour))
	oldCtrl.RunID = "old-ctrl"
	s03OldCtrl := makeBaseScene(now, "S03", "B-env")
	s03OldCtrl.ControlRef = "old-ctrl"
	s03OldCtrl.OutcomeChecks = s03.OutcomeChecks
	s03OldCtrl.Cells = s03.Cells
	if jOld := judgeCell([]*record{oldCtrl, s03OldCtrl}, "S03", 2, approval); jOld.Closed || !strings.Contains(jOld.OpenReason, "same-day") {
		t.Fatalf("want same-day refusal, got %+v", jOld)
	}

	unapprovedApproval := makeTestApproval()
	unapprovedApproval.ApprovedControls = nil
	unapprovedApproval.AllowControlsSince = "2099-01-01"
	if jUnapp := judgeCell([]*record{ctrl, s03}, "S03", 2, unapprovedApproval); jUnapp.Closed || !strings.Contains(jUnapp.OpenReason, "unapproved control") {
		t.Fatalf("want unapproved control, got %+v", jUnapp)
	}

	s03BadBin := makeBaseScene(now, "S03", "B-env")
	s03BadBin.Binaries["app"] = binaryID{Path: "app.exe", SHA256: "wrong-sha"}
	s03BadBin.OutcomeChecks = s03.OutcomeChecks
	s03BadBin.Cells = s03.Cells
	if jBin := judgeCell([]*record{ctrl, s03BadBin}, "S03", 2, approval); jBin.Closed || !strings.Contains(jBin.OpenReason, "binary digest mismatch") {
		t.Fatalf("want binary digest mismatch, got %+v", jBin)
	}
}

func TestClosureJudgeH10FsyncFloorAndZeroControlFloor(t *testing.T) {
	now := time.Now()
	approval := makeTestApproval()
	ctrl := makeBaseControl(now)

	// 11.21 ms fsync passes under 15 ms floor; 1.14 ms http-fetch passes under 2.0 ms zero-control floor.
	s10 := makeBaseScene(now, "S10", "B-env")
	withinFalse := false
	s10.Measurements = []measurement{
		{Probe: "P6.fsync-writer", N: 10, P95Ms: 11.21},
		{Probe: "P6.http-fetch", N: 10, P95Ms: 1.14},
		{Probe: "P6.message-latency", N: 10, P95Ms: 0.0},
	}
	s10.Cells = []cellResult{{
		Scene:    "S10",
		Property: 3,
		State:    "open",
		Evidence: "citizen probes",
		Budgets: []budgetVerdict{
			{ID: "H10", Verdict: "fail", Observed: "p95 11.21 ms", Limit: "H10", ControlP95Ms: 1.56, Within2xControl: &withinFalse},
			{ID: "H10", Verdict: "advisory", Observed: "p95 1.14 ms", Limit: "H10"},
			{ID: "H10", Verdict: "advisory", Observed: "p95 0.00 ms", Limit: "H10"},
		},
	}}

	j := judgeCell([]*record{ctrl, s10}, "S10", 3, approval)
	if !j.Closed || len(j.Budgets) != 3 {
		t.Fatalf("want S10 P3 closed with 3 verdicts, got %+v", j)
	}
	for i, bv := range j.Budgets {
		if bv.Verdict != "pass" || bv.Within2xControl == nil || !*bv.Within2xControl {
			t.Fatalf("budget %d want pass/within, got %+v", i, bv)
		}
	}

	// 15.02 ms fsync fails; 5.0 ms http-fetch fails against zero-control floor (max(1.58, 2.0)=2.0).
	s10Fail := makeBaseScene(now, "S10", "B-env")
	s10Fail.Measurements = []measurement{
		{Probe: "P6.fsync-writer", N: 10, P95Ms: 15.02},
		{Probe: "P6.http-fetch", N: 10, P95Ms: 5.0},
		{Probe: "P6.message-latency", N: 10, P95Ms: 0.0},
	}
	s10Fail.Cells = s10.Cells
	jFail := judgeCell([]*record{ctrl, s10Fail}, "S10", 3, approval)
	if !jFail.Closed {
		t.Fatalf("fail verdicts should still close cell as measured fail, got %+v", jFail)
	}
	if jFail.Budgets[0].Verdict != "fail" || jFail.Budgets[1].Verdict != "fail" || jFail.Budgets[2].Verdict != "pass" {
		t.Fatalf("unexpected verdicts: %+v", jFail.Budgets)
	}
}

func TestClosureJudgeAdvisoriesH1toH14AndMissingBudget(t *testing.T) {
	now := time.Now()
	approval := makeTestApproval()
	ctrl := makeBaseControl(now)

	// H1-H3 on S04 (absolute-only because control has no P1/P2/P3); H3 "not executed" stays advisory.
	s04 := makeBaseScene(now, "S04", "B-env")
	s04.Measurements = []measurement{
		{Probe: "P2.host", N: 10, P95Ms: 0.57, MaxMs: 0.57},
		{Probe: "P1.window-ping", N: 10, P95Ms: 0.57, MaxMs: 0.57},
		{Probe: "P3.key-reaction", N: 1, P95Ms: 11.3, MaxMs: 11.3},
	}
	s04.Cells = []cellResult{{
		Scene:    "S04",
		Property: 1,
		State:    "open",
		Evidence: "P1/P2/P3",
		Budgets: []budgetVerdict{
			{ID: "H1", Verdict: "advisory", Observed: "p95 0.57 ms (max 0.57 ms)", Limit: "H1"},
			{ID: "H2", Verdict: "advisory", Observed: "p95 0.57 ms (max 0.57 ms)", Limit: "H2"},
			{ID: "H3", Verdict: "advisory", Observed: "p95 11.3 ms", Limit: "H3"},
		},
	}}
	j04 := judgeCell([]*record{ctrl, s04}, "S04", 1, approval)
	if !j04.Closed || j04.Budgets[0].Verdict != "pass" || j04.Budgets[1].Verdict != "pass" || j04.Budgets[2].Verdict != "pass" {
		t.Fatalf("want S04 P1 all pass, got %+v", j04)
	}

	// H3 not executed stays advisory -> cell remains open with advisory budget reason.
	s04NoKey := makeBaseScene(now, "S04", "B-env")
	s04NoKey.Measurements = s04.Measurements[:2]
	s04NoKey.Cells = []cellResult{{
		Scene:    "S04",
		Property: 1,
		State:    "open",
		Evidence: "P1/P2",
		Budgets: []budgetVerdict{
			{ID: "H1", Verdict: "advisory", Observed: "p95 0.57 ms", Limit: "H1"},
			{ID: "H2", Verdict: "advisory", Observed: "p95 0.57 ms", Limit: "H2"},
			{ID: "H3", Verdict: "advisory", Observed: "P3 key probe not executed", Limit: "H3"},
		},
	}}
	if jNoKey := judgeCell([]*record{ctrl, s04NoKey}, "S04", 1, approval); jNoKey.Closed || !strings.Contains(jNoKey.OpenReason, "advisory budget (H3)") {
		t.Fatalf("want advisory budget H3, got %+v", jNoKey)
	}

	// Missing required budget (e.g. S01 P3 missing H12) stays open naming H12.
	s01 := makeBaseScene(now, "S01", "B-full")
	s01.Measurements = []measurement{
		{Probe: "P6.clipboard-read", N: 10, P95Ms: 0},
		{Probe: "P6.focus-observer", N: 10, P95Ms: 0},
		{Probe: "P6.fsync-writer", N: 10, P95Ms: 2.0},
		{Probe: "P6.http-fetch", N: 10, P95Ms: 0},
		{Probe: "P6.message-latency", N: 10, P95Ms: 0},
	}
	ctrl.Measurements = append(ctrl.Measurements,
		measurement{Probe: "P6.clipboard-read", N: 10, P95Ms: 0, MaxMs: 0},
		measurement{Probe: "P6.focus-observer", N: 10, P95Ms: 0, MaxMs: 0},
		measurement{Probe: "P6.shell-notify", N: 10, P95Ms: 3.28, MaxMs: 9.0},
	)
	s01.Cells = []cellResult{{
		Scene:    "S01",
		Property: 3,
		State:    "open",
		Evidence: "P6",
		Budgets: []budgetVerdict{
			{ID: "H9", Verdict: "advisory", Observed: "p95 0.00 ms", Limit: "H9"},
			{ID: "H9", Verdict: "advisory", Observed: "p95 0.00 ms", Limit: "H9"},
			{ID: "H10", Verdict: "advisory", Observed: "p95 2.00 ms", Limit: "H10"},
			{ID: "H10", Verdict: "advisory", Observed: "p95 0.00 ms", Limit: "H10"},
			{ID: "H10", Verdict: "advisory", Observed: "p95 0.00 ms", Limit: "H10"},
			{ID: "H11", Verdict: "pass", Observed: "0 broadcasts", Limit: "H11"},
		},
	}}
	if j01 := judgeCell([]*record{ctrl, s01}, "S01", 3, approval); j01.Closed || !strings.Contains(j01.OpenReason, "missing budget entry (H12)") {
		t.Fatalf("want missing budget entry H12, got %+v", j01)
	}

	// S15 H13 peak-private-bytes advisory re-judgement.
	s15 := makeBaseScene(now, "S15", "B-env")
	s15.OutcomeChecks = []outcomeCheck{{Injection: "S15-big", NamedOutcome: true, BoundaryLogFound: true, StateConsistent: true}}
	s15.Measurements = []measurement{{Probe: "S15.peak-private-bytes.comic-2gb-pages", N: 1, P95Ms: 59000000, MaxMs: 59000000, Unit: "bytes"}}
	s15.Cells = []cellResult{{Scene: "S15", Property: 4, State: "open", Evidence: "peak", Budgets: []budgetVerdict{{ID: "H13", Verdict: "advisory", Observed: "peak private 56.1 MiB", Limit: "1 GiB"}}}}
	if j15 := judgeCell([]*record{ctrl, s15}, "S15", 4, approval); !j15.Closed || j15.Budgets[0].Verdict != "pass" {
		t.Fatalf("want S15 H13 pass, got %+v", j15)
	}

	// H14 fails when StateChecks has a non-reverted toggle.
	s11 := makeBaseScene(now, "S11", "B-full")
	s11.OutcomeChecks = []outcomeCheck{{Injection: "S11-toggle", NamedOutcome: true, BoundaryLogFound: true, StateConsistent: true}}
	s11.StateChecks = []toggleCheck{{Toggle: "def", Observable: true, Reverted: false}}
	s11.Cells = []cellResult{{Scene: "S11", Property: 5, State: "open", Evidence: "toggles", Budgets: []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "checked", Limit: "H14"}}}}
	if j11 := judgeCell([]*record{ctrl, s11}, "S11", 5, approval); !j11.Closed || j11.Budgets[0].Verdict != "fail" {
		t.Fatalf("want S11 H14 fail on unreverted toggle, got %+v", j11)
	}
}

func TestFindingsRoutingAndSummary(t *testing.T) {
	findingsDoc := `# Findings
| Id | Date | Severity | Proof | Scene | Budget | Finding | Artifact | Routing |
|---|---|---|---|---|---|---|---|---|
| DYN-07 | 2026-12-14 | P1 | L | S06, S17 | H13 | leak | STAGING runs ` + "`20261214-211748.598078400-S06`" + `, ` + "`20261215-010322.051609100-S17`" + ` | ` + "`D2HTML-0244`" + ` |
| DYN-09 | 2026-12-15 | P3 | T | Phase4 | H14, H13 | ` + "`keydown=\"А\\|KeyF\"`" + ` | STAGING run ` + "`run-p4`" + ` | ` + "`D2HTML-0254`" + ` |
| DYN-99 | 2026-12-15 | P2 | L | S06 | H13 | downgrade | STAGING run ` + "`run-s06-p2`" + ` | ` + "`D2HTML-0999`" + ` |
| DYN-98 | 2026-12-15 | P1 | L | S06 | H13 | unrouted | STAGING run ` + "`run-s06-unrouted`" + ` | - |
`
	rows := parseFindingsRows(findingsDoc)
	if len(rows) != 4 {
		t.Fatalf("want 4 parsed rows (incl. escaped pipe), got %d", len(rows))
	}
	if rows[1].Routing != "`D2HTML-0254`" {
		t.Fatalf("escaped pipe shifted columns: %+v", rows[1])
	}

	s06 := &record{RunID: "20261214-211748.598078400-S06", Scene: "S06"}
	fP1 := runFinding{Severity: "P1", Proof: "L", Budget: "H13", Detail: "leak"}
	if route, ok := findingRoutedBy(rows, s06, fP1); !ok || !strings.Contains(route, "DYN-07") {
		t.Fatalf("want DYN-07 routing, got ok=%v route=%q", ok, route)
	}
	// P2 row must not silence a P1 record finding; unrouted "-" row must not silence it either.
	if _, ok := findingRoutedBy(rows, &record{RunID: "run-s06-p2", Scene: "S06"}, fP1); ok {
		t.Fatal("P2 row must not route a P1 finding")
	}
	if _, ok := findingRoutedBy(rows, &record{RunID: "run-s06-unrouted", Scene: "S06"}, fP1); ok {
		t.Fatal("unrouted '-' row must not route a P1 finding")
	}

	// End-to-end runSummary: when open cells remain, verdict is advisory; when all cells close & P1 routed, pass.
	dir := t.TempDir()
	now := time.Now()
	ctrl := makeBaseControl(now)
	if _, err := saveRecord(filepath.Join(dir, ctrl.RunID), ctrl); err != nil {
		t.Fatal(err)
	}
	rS03 := makeBaseScene(now, "S03", "B-env")
	rS03.OutcomeChecks = []outcomeCheck{{Injection: "S03", NamedOutcome: true, BoundaryLogFound: true, StateConsistent: true}}
	rS03.Cells = []cellResult{{Scene: "S03", Property: 2, State: "open", Evidence: "oc", Budgets: []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "ok", Limit: "H8"}}}}
	if _, err := saveRecord(filepath.Join(dir, rS03.RunID), rS03); err != nil {
		t.Fatal(err)
	}

	appFile := filepath.Join(t.TempDir(), "approval.json")
	_ = os.WriteFile(appFile, []byte(`{"format":1,"decision":"Decision 6","signed_by":"owner","signed_date":"2026-12-15","approved_controls":["ctrl-1"],"binaries":{"app":"app-sha","ui":"ui-sha"}}`), 0o600)
	fFile := filepath.Join(t.TempDir(), "FINDINGS.md")
	_ = os.WriteFile(fFile, []byte(findingsDoc), 0o600)

	env := &runEnv{artifactsDir: dir, approvalPath: appFile, findingsFile: fFile}
	res := runSummary(env)
	if res.verdict != verdictAdvisory {
		t.Fatalf("want advisory with open cells, got %v (%s)", res.verdict, res.detail)
	}

	// Close every non-n/a cell in a full synthetic artifact dir and verify verdictPass.
	fullDir := t.TempDir()
	ctrlFull := &record{
		RunID:     "ctrl-full",
		Kind:      "control",
		CreatedAt: now.Add(-time.Minute),
		Valid:     true,
		Measurements: []measurement{
			{Probe: "P2.host", N: 10, P95Ms: 1.0, MaxMs: 2.0},
			{Probe: "P1.window-ping", N: 10, P95Ms: 1.0, MaxMs: 2.0},
			{Probe: "P3.key-reaction", N: 10, P95Ms: 10.0, MaxMs: 20.0},
			{Probe: "P6.clipboard-read", N: 10, P95Ms: 0, MaxMs: 1.0},
			{Probe: "P6.focus-observer", N: 10, P95Ms: 0, MaxMs: 1.0},
			{Probe: "P6.fsync-writer", N: 10, P95Ms: 1.5, MaxMs: 5.0},
			{Probe: "P6.http-fetch", N: 10, P95Ms: 0, MaxMs: 1.0},
			{Probe: "P6.message-latency", N: 10, P95Ms: 0, MaxMs: 1.0},
			{Probe: "P6.keyboard-hook", N: 10, P95Ms: 0, MaxMs: 1.0},
			{Probe: "P6.shell-notify", N: 10, P95Ms: 3.0, MaxMs: 5.0},
		},
	}
	if _, err := saveRecord(filepath.Join(fullDir, ctrlFull.RunID), ctrlFull); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(appFile, []byte(`{"format":1,"decision":"Decision 6","signed_by":"owner","signed_date":"2026-12-15","approved_controls":["ctrl-full"],"budgets":{"H10":{"status":"amended","fsync_floor_ms":15.0}}}`), 0o600)
	for _, sc := range scenes {
		cells := matrixCellsFor(sc.id)
		var resCells []cellResult
		for _, mc := range cells {
			if mc.state == cellNA {
				continue
			}
			var bvs []budgetVerdict
			for _, bid := range mc.budgets {
				within := true
				bv := budgetVerdict{ID: bid, Verdict: "pass", Observed: "ok", Limit: "limit"}
				if isRelativeBudget(bid) {
					bv.Within2xControl = &within
				}
				bvs = append(bvs, bv)
			}
			resCells = append(resCells, cellResult{Scene: string(sc.id), Property: mc.prop, State: "measured", Evidence: "complete", Budgets: bvs})
		}
		if len(resCells) == 0 {
			continue
		}
		rec := makeBaseScene(now, string(sc.id), "B-full")
		rec.ControlRef = "ctrl-full"
		rec.Cells = resCells
		if sc.id == "S06" {
			rec.RunID = "20261214-211748.598078400-S06"
			rec.Findings = []runFinding{fP1}
		}
		if _, err := saveRecord(filepath.Join(fullDir, rec.RunID), rec); err != nil {
			t.Fatal(err)
		}
	}
	fFileFull := filepath.Join(t.TempDir(), "FINDINGS-clean.md")
	_ = os.WriteFile(fFileFull, []byte(strings.ReplaceAll(findingsDoc, "| DYN-98 | 2026-12-15 | P1 | L | S06 | H13 | unrouted | STAGING run `run-s06-unrouted` | - |\n", "")), 0o600)
	resFull := runSummary(&runEnv{artifactsDir: fullDir, approvalPath: appFile, findingsFile: fFileFull})
	if resFull.verdict != verdictPass {
		t.Fatalf("want verdictPass when all cells closed and P1 routed, got %v (%s)", resFull.verdict, resFull.detail)
	}
}
