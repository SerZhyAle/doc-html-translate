// closure.go implements the summary-time closure judge, the Decision 6 baseline approval
// record loader, the B-env scope rule for registry-free scenes, and FINDINGS.md routing
// for record-level P0/P1 findings (D2HTML-0263).

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	approvalFormat          = 1
	defaultZeroControlFloor = 2.0
)

type machineInfo struct {
	Name  string `json:"name"`
	OS    string `json:"os"`
	Notes string `json:"notes,omitempty"`
}

type approvedBudget struct {
	Status       string  `json:"status"`
	Rule         string  `json:"rule"`
	FsyncFloorMs float64 `json:"fsync_floor_ms,omitempty"`
}

type budgetAmendment struct {
	Budget     string  `json:"budget"`
	Probe      string  `json:"probe"`
	FloorMs    float64 `json:"floor_ms"`
	Rule       string  `json:"rule"`
	SignedDate string  `json:"signed_date"`
}

type baselineApproval struct {
	Format                int                       `json:"format"`
	Decision              string                    `json:"decision"`
	SignedBy              string                    `json:"signed_by"`
	SignedDate            string                    `json:"signed_date"`
	ClosureScope          string                    `json:"closure_scope,omitempty"`
	ReferenceMachine      machineInfo               `json:"reference_machine"`
	Release               string                    `json:"release,omitempty"`
	Binaries              map[string]string         `json:"binaries,omitempty"`
	ApprovedControls      []string                  `json:"approved_controls,omitempty"`
	AllowControlsSince    string                    `json:"allow_controls_since,omitempty"`
	ZeroControlP95FloorMs float64                   `json:"zero_control_p95_floor_ms,omitempty"`
	Budgets               map[string]approvedBudget `json:"budgets,omitempty"`
	Amendments            []budgetAmendment         `json:"amendments,omitempty"`
}

func approvalPath() string {
	return filepath.Join("PLAN", "113_2026-10-11_dynamic-behaviour-audit", "baseline-approval.json")
}

func loadBaselineApproval(path string) (*baselineApproval, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var a baselineApproval
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if a.Format != approvalFormat {
		return nil, fmt.Errorf("%s: unknown approval format %d (want %d)", path, a.Format, approvalFormat)
	}
	if strings.TrimSpace(a.SignedBy) == "" || strings.TrimSpace(a.SignedDate) == "" {
		return nil, fmt.Errorf("%s: missing signed_by or signed_date", path)
	}
	return &a, nil
}

func (a *baselineApproval) fsyncFloorMs() float64 {
	if a == nil {
		return 0
	}
	if b, ok := a.Budgets["H10"]; ok && b.FsyncFloorMs > 0 {
		return b.FsyncFloorMs
	}
	for _, am := range a.Amendments {
		if am.Budget == "H10" && am.Probe == "P6.fsync-writer" && am.FloorMs > 0 {
			return am.FloorMs
		}
	}
	return 0
}

func (a *baselineApproval) zeroControlFloorMs() float64 {
	if a == nil || a.ZeroControlP95FloorMs <= 0 {
		return defaultZeroControlFloor
	}
	return a.ZeroControlP95FloorMs
}

func (a *baselineApproval) approvesControl(ctrl *record) bool {
	if ctrl == nil {
		return false
	}
	if ctrl.BaselineApproved {
		return true
	}
	if a == nil {
		return false
	}
	for _, id := range a.ApprovedControls {
		if id == ctrl.RunID {
			return true
		}
	}
	if a.AllowControlsSince != "" && !ctrl.CreatedAt.IsZero() {
		if ctrl.CreatedAt.Format("2006-01-02") >= a.AllowControlsSince {
			return true
		}
	}
	return false
}

func (a *baselineApproval) matchesBinaries(r *record) (bool, string) {
	if a == nil || len(a.Binaries) == 0 {
		return true, ""
	}
	if len(r.Binaries) == 0 {
		return false, "missing binary digests"
	}
	for role, got := range r.Binaries {
		want, ok := a.Binaries[role]
		if !ok || want == "" {
			continue
		}
		if !strings.EqualFold(got.SHA256, want) {
			return false, fmt.Sprintf("binary digest mismatch (%s)", role)
		}
	}
	return true, ""
}

type cellJudgement struct {
	Closed     bool
	Record     *record
	Budgets    []budgetVerdict
	OpenReason string
}

// judgeCell evaluates whether any recorded scene run closes (id, prop), returning the newest
// closing run and its judged budgets, or the reason the newest candidate remains open.
func judgeCell(recs []*record, id sceneID, prop int, approval *baselineApproval) cellJudgement {
	var bestRec *record
	var bestBudgets []budgetVerdict
	var latestCandidate *record
	var latestReason string

	for _, r := range recs {
		if r.Kind != "scene" || r.Scene != string(id) {
			continue
		}
		for _, c := range r.Cells {
			if c.Scene != string(id) || c.Property != prop {
				continue
			}
			judged, closed, reason := evalCellClosure(recs, r, c, approval)
			if closed {
				if bestRec == nil || r.CreatedAt.After(bestRec.CreatedAt) {
					bestRec = r
					bestBudgets = judged
				}
				continue
			}
			if latestCandidate == nil || r.CreatedAt.After(latestCandidate.CreatedAt) {
				latestCandidate = r
				latestReason = reason
			}
		}
	}
	if bestRec != nil {
		return cellJudgement{Closed: true, Record: bestRec, Budgets: bestBudgets}
	}
	if latestCandidate != nil {
		return cellJudgement{OpenReason: latestReason}
	}
	return cellJudgement{OpenReason: "no record"}
}

func evalCellClosure(recs []*record, r *record, c cellResult, approval *baselineApproval) ([]budgetVerdict, bool, string) {
	cell, ok := cellFor(sceneID(c.Scene), c.Property)
	if !ok || cell.state == cellNA {
		return nil, false, "cell not applicable"
	}
	if !r.Valid || len(r.InvalidReasons) > 0 {
		return nil, false, "invalid run"
	}
	if r.TreeBefore == "" || r.TreeBefore != r.TreeAfter {
		return nil, false, "tree unstable"
	}
	if c.Evidence == "" {
		return nil, false, "missing cell evidence"
	}

	sc, sceneOK := sceneByID(sceneID(c.Scene))
	if !sceneOK {
		return nil, false, "unknown scene"
	}
	switch r.Isolation {
	case "B-full":
		if !r.RestoreVerified || r.RecoverySHA256 == "" {
			return nil, false, "isolation (B-full missing restore verification)"
		}
	case "B-env":
		if sc.touchesRegistry {
			return nil, false, fmt.Sprintf("isolation (B-env disallowed for registry-touching scene %s)", r.Scene)
		}
	default:
		return nil, false, fmt.Sprintf("isolation (%q unsupported)", r.Isolation)
	}

	if ok, reason := approval.matchesBinaries(r); !ok {
		return nil, false, reason
	}

	if r.ControlRef == "" {
		return nil, false, "missing control reference"
	}
	var ctrl *record
	for _, cand := range recs {
		if cand.RunID == r.ControlRef && cand.Kind == "control" {
			ctrl = cand
			break
		}
	}
	if ctrl == nil {
		return nil, false, fmt.Sprintf("missing control (%s)", r.ControlRef)
	}
	if !ctrl.Valid || len(ctrl.InvalidReasons) > 0 {
		return nil, false, fmt.Sprintf("invalid control (%s)", r.ControlRef)
	}
	if !ctrl.CreatedAt.Before(r.CreatedAt) || ctrl.CreatedAt.Format("2006-01-02") != r.CreatedAt.Format("2006-01-02") {
		return nil, false, fmt.Sprintf("control not same-day prior (%s)", r.ControlRef)
	}
	if !approval.approvesControl(ctrl) {
		return nil, false, fmt.Sprintf("unapproved control (%s)", r.ControlRef)
	}

	if approval == nil {
		if c.State != "measured" {
			return nil, false, "advisory state without approval"
		}
		for _, id := range cell.budgets {
			found := false
			for _, b := range c.Budgets {
				if b.ID == id && (b.Verdict == "pass" || b.Verdict == "fail") && b.Observed != "" && b.Limit != "" {
					if isRelativeBudget(id) && b.Within2xControl == nil {
						continue
					}
					found = true
				}
			}
			if !found {
				return nil, false, fmt.Sprintf("missing or unapproved budget (%s)", id)
			}
		}
		return c.Budgets, true, ""
	}

	judged := rejudgeCellBudgets(r, c, ctrl, approval)
	var missing []string
	var advisory []string
	for _, id := range cell.budgets {
		hasEntry := false
		for _, b := range judged {
			if b.ID != id {
				continue
			}
			hasEntry = true
			if b.Verdict != "pass" && b.Verdict != "fail" {
				advisory = appendUnique(advisory, id)
				continue
			}
			if b.Observed == "" || b.Limit == "" {
				advisory = appendUnique(advisory, id)
				continue
			}
		}
		if !hasEntry {
			missing = appendUnique(missing, id)
		}
	}
	// Extra entries (e.g. a second H10 probe or H11 count) must also be non-advisory.
	for _, b := range judged {
		if (b.Verdict != "pass" && b.Verdict != "fail") || b.Observed == "" || b.Limit == "" {
			advisory = appendUnique(advisory, b.ID)
		}
	}
	if len(missing) > 0 {
		return judged, false, fmt.Sprintf("missing budget entry (%s)", strings.Join(missing, ", "))
	}
	if len(advisory) > 0 {
		return judged, false, fmt.Sprintf("advisory budget (%s)", strings.Join(advisory, ", "))
	}
	return judged, true, ""
}

func isRelativeBudget(id string) bool {
	switch id {
	case "H1", "H2", "H3", "H4", "H5", "H6", "H7", "H9", "H10", "H11":
		return true
	default:
		return false
	}
}

func rejudgeCellBudgets(r *record, c cellResult, ctrl *record, approval *baselineApproval) []budgetVerdict {
	out := make([]budgetVerdict, len(c.Budgets))
	copy(out, c.Budgets)

	// Match H9/H10/H11 "p95 <X> ms" verdicts 1-to-1 to the corresponding P6 probe measurement.
	p6Matched := matchP6ProbesForBudgets(r, out, ctrl)
	for i := range out {
		b := &out[i]
		if b.Limit == "" {
			b.Limit = findBudget(b.ID).limit
		}
		switch b.ID {
		case "H9", "H10", "H11":
			if probeName, ok := p6Matched[i]; ok {
				rejudgeP6Budget(b, r, ctrl, probeName, approval)
			}
		case "H1", "H2", "H3", "H4", "H5", "H6", "H7":
			if b.Verdict == "advisory" {
				rejudgeLatencyAdvisory(b, r, ctrl, approval)
			}
		case "H8":
			if b.Verdict == "advisory" && len(r.OutcomeChecks) > 0 {
				b.Verdict = passFail(allOutcomeChecksOK(r.OutcomeChecks))
			}
		case "H13":
			if b.Verdict == "advisory" {
				rejudgeH13Advisory(b, r)
			}
		case "H14":
			if b.Verdict == "advisory" && (len(r.OutcomeChecks) > 0 || len(r.StateChecks) > 0) {
				b.Verdict = passFail(allOutcomeChecksOK(r.OutcomeChecks) && allStateChecksOK(r.StateChecks))
			}
		}
	}
	return out
}

func probesForBudget(id string) []string {
	switch id {
	case "H9":
		return []string{"P6.clipboard-read", "P6.focus-observer"}
	case "H10":
		return []string{"P6.fsync-writer", "P6.http-fetch", "P6.message-latency", "P6.keyboard-hook"}
	case "H11":
		return []string{"P6.shell-notify"}
	default:
		return nil
	}
}

func matchP6ProbesForBudgets(r *record, verdicts []budgetVerdict, ctrl *record) map[int]string {
	matched := map[int]string{}
	usedMeas := map[int]bool{}

	// Pass 1: exact match via recorded control_p95_ms.
	for i, b := range verdicts {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(b.Observed)), "p95 ") || b.ControlP95Ms <= 0 {
			continue
		}
		candidates := probesForBudget(b.ID)
		for _, pName := range candidates {
			cm, cok := findMeasurement(ctrl, pName)
			if !cok || cm.P95Ms <= 0 || math.Abs(cm.P95Ms-b.ControlP95Ms) >= 1e-6 {
				continue
			}
			for mi, m := range r.Measurements {
				if !usedMeas[mi] && m.Probe == pName {
					matched[i] = pName
					usedMeas[mi] = true
					break
				}
			}
			if _, ok := matched[i]; ok {
				break
			}
		}
	}

	// Pass 2: match remaining p95 entries by parsed p95 value, then by probe order.
	for i, b := range verdicts {
		if _, ok := matched[i]; ok {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(b.Observed)), "p95 ") {
			continue
		}
		candidates := probesForBudget(b.ID)
		if len(candidates) == 0 {
			continue
		}
		obsVal, hasObs := parseFirstMs(b.Observed)
		bestIdx := -1
		if hasObs {
			for mi, m := range r.Measurements {
				if usedMeas[mi] || !stringIn(m.Probe, candidates) {
					continue
				}
				if math.Abs(m.P95Ms-obsVal) <= 0.015 {
					bestIdx = mi
					break
				}
			}
		}
		if bestIdx < 0 {
			for mi, m := range r.Measurements {
				if usedMeas[mi] || !stringIn(m.Probe, candidates) {
					continue
				}
				bestIdx = mi
				break
			}
		}
		if bestIdx >= 0 {
			matched[i] = r.Measurements[bestIdx].Probe
			usedMeas[bestIdx] = true
		}
	}
	return matched
}

func rejudgeP6Budget(b *budgetVerdict, r *record, ctrl *record, probeName string, approval *baselineApproval) {
	sm, sok := findMeasurement(r, probeName)
	cm, cok := findMeasurement(ctrl, probeName)
	if !sok || !cok || cm.N <= 0 {
		return
	}
	obsMs := sm.P95Ms
	var limitMs float64
	if probeName == "P6.fsync-writer" && approval.fsyncFloorMs() > 0 {
		limitMs = math.Max(2*cm.P95Ms, approval.fsyncFloorMs())
	} else if cm.P95Ms > 0 {
		limitMs = 2 * cm.P95Ms
	} else {
		limitMs = math.Max(cm.MaxMs, approval.zeroControlFloorMs())
	}
	within := obsMs <= limitMs
	b.ControlP95Ms = cm.P95Ms
	b.Within2xControl = &within
	b.Verdict = passFail(within)
}

func rejudgeLatencyAdvisory(b *budgetVerdict, r *record, ctrl *record, approval *baselineApproval) {
	lowerObs := strings.ToLower(b.Observed)
	if strings.Contains(lowerObs, "not executed") {
		return
	}
	var probe string
	var absLimitMs float64
	var ms float64
	var maxMs float64
	hasVal := false

	switch b.ID {
	case "H1":
		probe = "P2.host"
		if r.Scene == "S17" || strings.HasPrefix(lowerObs, "idle ") {
			absLimitMs = 50
		} else {
			absLimitMs = 500
		}
		if m, ok := findMeasurement(r, probe); ok && m.N > 0 {
			ms = m.P95Ms
			maxMs = m.MaxMs
			hasVal = true
		} else if v, ok := parseFirstMs(b.Observed); ok {
			ms = v
			maxMs = v
			hasVal = true
		}
		if hasVal && maxMs > 5000 {
			b.Verdict = "fail"
			return
		}
	case "H2":
		probe = "P1.window-ping"
		if r.Scene == "S14" || strings.Contains(b.Observed, "100 ms") {
			absLimitMs = 100
		} else {
			absLimitMs = 50
		}
		if m, ok := findMeasurement(r, probe); ok && m.N > 0 {
			ms = m.P95Ms
			hasVal = true
		} else if v, ok := parseFirstMs(b.Observed); ok {
			ms = v
			hasVal = true
		}
	case "H3":
		probe = "P3.key-reaction"
		if r.Scene == "S01" || r.Scene == "S11" || r.Scene == "S17" || strings.Contains(lowerObs, "idle") {
			absLimitMs = 250
		} else {
			absLimitMs = 700
		}
		if m, ok := findMeasurement(r, probe); ok && m.N > 0 {
			ms = m.P95Ms
			hasVal = true
		} else if m, ok := findMeasurement(r, "S07.dialog-retry-ms"); ok && m.N > 0 {
			ms = m.P95Ms
			hasVal = true
		} else if v, ok := parseFirstMs(b.Observed); ok {
			ms = v
			hasVal = true
		}
	case "H4":
		absLimitMs = 2000
		if m, ok := findMeasurement(r, "S02.splash-wall"); ok && m.N > 0 {
			ms = m.P95Ms
			hasVal = true
		} else if v, ok := parseFirstMs(b.Observed); ok {
			ms = v
			hasVal = true
		}
	case "H5":
		probe = "P2.host"
		if r.Scene == "S01" || strings.Contains(b.Observed, "3000 ms") {
			absLimitMs = 3000
		} else {
			absLimitMs = 1500
		}
		if v, ok := parseFirstMs(b.Observed); ok {
			ms = v
			hasVal = true
		} else if m, ok := findMeasurement(r, "S02.first-output"); ok && m.N > 0 {
			ms = m.P95Ms
			hasVal = true
		}
	case "H6":
		absLimitMs = 1500
		if v, ok := parseFirstMs(b.Observed); ok {
			ms = v
			hasVal = true
		}
	case "H7":
		if strings.Contains(lowerObs, "clipboard") {
			probe = "P6.clipboard-read"
			absLimitMs = 100
		} else {
			probe = "S18.report-build-ms"
			absLimitMs = 5000
		}
		if m, ok := findMeasurement(r, probe); ok && m.N > 0 {
			ms = m.MaxMs
			hasVal = true
		} else if v, ok := parseFirstMs(b.Observed); ok {
			ms = v
			hasVal = true
		}
	}

	if !hasVal {
		return
	}
	absPass := ms <= absLimitMs
	if probe != "" {
		if cm, ok := findMeasurement(ctrl, probe); ok && cm.N > 0 {
			relLimit := 2 * cm.P95Ms
			if cm.P95Ms == 0 {
				relLimit = math.Max(cm.MaxMs, approval.zeroControlFloorMs())
			}
			within := ms <= relLimit
			b.ControlP95Ms = cm.P95Ms
			b.Within2xControl = &within
			b.Verdict = passFail(absPass && within)
			return
		}
	}
	// Control cannot hold this probe (no app window/CLI/report on control); absolute form decides.
	b.Verdict = passFail(absPass)
}

func rejudgeH13Advisory(b *budgetVerdict, r *record) {
	maxPeak := 0.0
	for _, m := range r.Measurements {
		if strings.HasPrefix(m.Probe, "S15.peak-private-bytes.") && m.Unit == "bytes" {
			if m.MaxMs > maxPeak {
				maxPeak = m.MaxMs
			}
		}
	}
	if maxPeak <= 0 {
		return
	}
	consistent := len(r.OutcomeChecks) > 0 && allOutcomeStateConsistent(r.OutcomeChecks)
	b.Verdict = passFail(maxPeak < peakMemoryLine && consistent)
}

func allOutcomeChecksOK(ocs []outcomeCheck) bool {
	for _, oc := range ocs {
		if !oc.NamedOutcome || !oc.BoundaryLogFound || oc.CanaryHits > 0 || !oc.StateConsistent || (oc.LocaleChecked && !oc.MessageInLocale) {
			return false
		}
	}
	return true
}

func allOutcomeStateConsistent(ocs []outcomeCheck) bool {
	for _, oc := range ocs {
		if !oc.StateConsistent || oc.CanaryHits > 0 {
			return false
		}
	}
	return true
}

func allStateChecksOK(scs []toggleCheck) bool {
	for _, sc := range scs {
		if !sc.ok() {
			return false
		}
	}
	return true
}

func findMeasurement(r *record, probe string) (measurement, bool) {
	if r == nil || probe == "" {
		return measurement{}, false
	}
	for _, m := range r.Measurements {
		if m.Probe == probe {
			return m, true
		}
	}
	return measurement{}, false
}

// parseFirstMs extracts the first numeric value preceding " ms" or "ms" in observed strings.
func parseFirstMs(s string) (float64, bool) {
	fields := strings.Fields(s)
	for i, f := range fields {
		clean := strings.TrimRight(f, ",;)")
		if strings.HasSuffix(clean, "ms") && len(clean) > 2 {
			if v, err := strconv.ParseFloat(strings.TrimSuffix(clean, "ms"), 64); err == nil {
				return v, true
			}
		}
		if i+1 < len(fields) && strings.HasPrefix(strings.TrimRight(fields[i+1], ",;)"), "ms") {
			if v, err := strconv.ParseFloat(clean, 64); err == nil {
				return v, true
			}
		}
	}
	return 0, false
}

func appendUnique(xs []string, x string) []string {
	for _, existing := range xs {
		if existing == x {
			return xs
		}
	}
	return append(xs, x)
}

func formatBudgetsSummary(bs []budgetVerdict) string {
	var order []string
	verdicts := map[string]string{}
	for _, b := range bs {
		if _, seen := verdicts[b.ID]; !seen {
			order = append(order, b.ID)
			verdicts[b.ID] = b.Verdict
			continue
		}
		if b.Verdict == "fail" || (b.Verdict == "advisory" && verdicts[b.ID] == "pass") {
			verdicts[b.ID] = b.Verdict
		}
	}
	parts := make([]string, 0, len(order))
	for _, id := range order {
		parts = append(parts, id+"="+verdicts[id])
	}
	return strings.Join(parts, ", ")
}

// --- FINDINGS.md parsing and record-level P0/P1 routing -------------------------------

type findingsRow struct {
	ID       string
	Severity string
	Scene    string
	Budget   string
	Artifact string
	Routing  string
}

func splitMarkdownTableRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "|") {
		return nil
	}
	var cols []string
	var cur strings.Builder
	escaped := false
	for i := 1; i < len(trimmed); i++ {
		ch := trimmed[i]
		if escaped {
			cur.WriteByte('\\')
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '|' {
			cols = append(cols, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		cols = append(cols, s)
	}
	return cols
}

func parseFindingsRows(text string) []findingsRow {
	var out []findingsRow
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "| DYN-") {
			continue
		}
		cols := splitMarkdownTableRow(line)
		if len(cols) < 9 {
			continue
		}
		out = append(out, findingsRow{
			ID:       cols[0],
			Severity: cols[2],
			Scene:    cols[4],
			Budget:   cols[5],
			Artifact: cols[7],
			Routing:  cols[8],
		})
	}
	return out
}

func severityRank(sev string) int {
	switch strings.TrimSpace(sev) {
	case "P0":
		return 0
	case "P1":
		return 1
	case "P2":
		return 2
	case "P3":
		return 3
	default:
		return 9
	}
}

func tokenListContains(list, target string) bool {
	if target == "" {
		return true
	}
	for _, part := range strings.Split(list, ",") {
		if strings.TrimSpace(part) == target {
			return true
		}
	}
	return false
}

// findingRoutedBy checks whether a FINDINGS.md row routes a record-level P0/P1 finding:
// the row must have a non-empty routing, name the run id in Artifact, match the scene
// and budget when present, and carry at least the same severity (P0<=P1).
func findingRoutedBy(rows []findingsRow, r *record, f runFinding) (string, bool) {
	if r == nil || r.RunID == "" {
		return "", false
	}
	wantRank := severityRank(f.Severity)
	for _, row := range rows {
		if row.Routing == "" || row.Routing == "-" {
			continue
		}
		if !strings.Contains(row.Artifact, r.RunID) {
			continue
		}
		if f.Budget != "" && !tokenListContains(row.Budget, f.Budget) {
			continue
		}
		if r.Scene != "" && !tokenListContains(row.Scene, r.Scene) {
			continue
		}
		if severityRank(row.Severity) > wantRank {
			continue
		}
		return row.ID + " -> " + row.Routing, true
	}
	return "", false
}
