package tests

// PACKAGE-VERSIONING 0.12 section 4 rung 2a and section 8 E4:
// Fixed-instant rendering and monotonic channel-ordering tests covering every shipping channel
// (github, winget, msstore, installer, chrome, edge) plus source-pin consistency checks.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

type releaseInstant struct {
	year, month, day, hour, minute int
}

func (r releaseInstant) validate(t *testing.T) {
	t.Helper()
	if r.year < 2000 || r.year > 2099 {
		t.Fatalf("year %d out of 2000..2099", r.year)
	}
	tm := time.Date(r.year, time.Month(r.month), r.day, r.hour, r.minute, 0, 0, time.UTC)
	if tm.Year() != r.year || int(tm.Month()) != r.month || tm.Day() != r.day || tm.Hour() != r.hour || tm.Minute() != r.minute {
		t.Fatalf("not a valid calendar instant: %+v", r)
	}
}

func (r releaseInstant) desktopStamp() string {
	return fmt.Sprintf("%02d.%02d%02d.%02d%02d", r.year%100, r.month, r.day, r.hour, r.minute)
}

func (r releaseInstant) githubTag() string {
	return "v" + r.desktopStamp()
}

func (r releaseInstant) wingetVersion() string {
	return r.desktopStamp()
}

func (r releaseInstant) msixVersion() string {
	mmdd := r.month*100 + r.day
	hhmm := r.hour*100 + r.minute
	return fmt.Sprintf("%d.%d.%d.0", r.year%100, mmdd, hhmm)
}

func (r releaseInstant) installerVersion() string {
	return r.desktopStamp()
}

func (r releaseInstant) installerAsset() string {
	return fmt.Sprintf("doc-html-translate-setup-%s.exe", r.desktopStamp())
}

func (r releaseInstant) peFixedVersion() [4]uint16 {
	return [4]uint16{
		uint16(r.year % 100),
		uint16(r.month),
		uint16(r.day),
		uint16(r.hour*100 + r.minute),
	}
}

func (r releaseInstant) extensionVersion() string {
	mmdd := r.month*100 + r.day
	hhmm := r.hour*100 + r.minute
	return fmt.Sprintf("%d.%d.%d", r.year%100, mmdd, hhmm)
}

func (r releaseInstant) chromeTag() string {
	return "ext-cws-v" + r.extensionVersion()
}

func (r releaseInstant) edgeTag() string {
	return "ext-edge-v" + r.extensionVersion()
}

func parseDottedParts(t *testing.T, v string, wantCount int) []int {
	t.Helper()
	raw := strings.Split(v, ".")
	if len(raw) != wantCount {
		t.Fatalf("version %q has %d parts, want %d", v, len(raw), wantCount)
	}
	out := make([]int, wantCount)
	for i, s := range raw {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatalf("version %q part %q: %v", v, s, err)
		}
		if n < 0 || n > 65535 {
			t.Fatalf("version %q part %d out of uint16 range", v, n)
		}
		out[i] = n
	}
	return out
}

func compareIntSlices(a, b []int) int {
	for i := range a {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

func TestPackageVersioningFixedInstants(t *testing.T) {
	cases := []struct {
		name      string
		at        releaseInstant
		github    string
		winget    string
		msstore   string
		installer string
		asset     string
		pe        [4]uint16
		chrome    string
		edge      string
	}{
		{
			// Contract section 2 example instant: 2026-09-26 23:22
			name:      "contract example 2609262322",
			at:        releaseInstant{2026, 9, 26, 23, 22},
			github:    "v26.0926.2322",
			winget:    "26.0926.2322",
			msstore:   "26.926.2322.0",
			installer: "26.0926.2322",
			asset:     "doc-html-translate-setup-26.0926.2322.exe",
			pe:        [4]uint16{26, 9, 26, 2322},
			chrome:    "ext-cws-v26.926.2322",
			edge:      "ext-edge-v26.926.2322",
		},
		{
			name:      "midnight new year leading zeroes",
			at:        releaseInstant{2026, 1, 1, 0, 0},
			github:    "v26.0101.0000",
			winget:    "26.0101.0000",
			msstore:   "26.101.0.0",
			installer: "26.0101.0000",
			asset:     "doc-html-translate-setup-26.0101.0000.exe",
			pe:        [4]uint16{26, 1, 1, 0},
			chrome:    "ext-cws-v26.101.0",
			edge:      "ext-edge-v26.101.0",
		},
		{
			name:      "single-digit month day hour minute",
			at:        releaseInstant{2026, 7, 2, 9, 5},
			github:    "v26.0702.0905",
			winget:    "26.0702.0905",
			msstore:   "26.702.905.0",
			installer: "26.0702.0905",
			asset:     "doc-html-translate-setup-26.0702.0905.exe",
			pe:        [4]uint16{26, 7, 2, 905},
			chrome:    "ext-cws-v26.702.905",
			edge:      "ext-edge-v26.702.905",
		},
		{
			name:      "year end boundary",
			at:        releaseInstant{2026, 12, 31, 23, 59},
			github:    "v26.1231.2359",
			winget:    "26.1231.2359",
			msstore:   "26.1231.2359.0",
			installer: "26.1231.2359",
			asset:     "doc-html-translate-setup-26.1231.2359.exe",
			pe:        [4]uint16{26, 12, 31, 2359},
			chrome:    "ext-cws-v26.1231.2359",
			edge:      "ext-edge-v26.1231.2359",
		},
	}

	desktopTagRx := regexp.MustCompile(`^v\d{2}\.\d{4}\.\d{4}$`)
	extVersionRx := regexp.MustCompile(`^\d{2}\.[1-9]\d{2,3}\.(0|[1-9]\d{0,3})$`)
	msixRx := regexp.MustCompile(`^\d{2}\.[1-9]\d{2,3}\.(0|[1-9]\d{0,3})\.0$`)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.at.validate(t)
			if got := tc.at.githubTag(); got != tc.github || !desktopTagRx.MatchString(got) {
				t.Errorf("github = %q, want %q", got, tc.github)
			}
			if got := tc.at.wingetVersion(); got != tc.winget {
				t.Errorf("winget = %q, want %q", got, tc.winget)
			}
			if got := tc.at.msixVersion(); got != tc.msstore || !msixRx.MatchString(got) {
				t.Errorf("msstore = %q, want %q", got, tc.msstore)
			}
			if got := tc.at.installerVersion(); got != tc.installer {
				t.Errorf("installer = %q, want %q", got, tc.installer)
			}
			if got := tc.at.installerAsset(); got != tc.asset {
				t.Errorf("installer asset = %q, want %q", got, tc.asset)
			}
			if got := tc.at.peFixedVersion(); got != tc.pe {
				t.Errorf("pe = %v, want %v", got, tc.pe)
			}
			if got := tc.at.extensionVersion(); !extVersionRx.MatchString(got) {
				t.Errorf("extension version %q breaks no-leading-zero store regex", got)
			}
			if got := tc.at.chromeTag(); got != tc.chrome {
				t.Errorf("chrome = %q, want %q", got, tc.chrome)
			}
			if got := tc.at.edgeTag(); got != tc.edge {
				t.Errorf("edge = %q, want %q", got, tc.edge)
			}
		})
	}
}

func TestPackageVersioningChannelMonotonicOrder(t *testing.T) {
	sequence := []releaseInstant{
		{2026, 1, 1, 0, 0},
		{2026, 1, 1, 0, 59},
		{2026, 1, 1, 1, 0},
		{2026, 1, 1, 9, 59},
		{2026, 1, 1, 10, 0},
		{2026, 1, 31, 23, 59},
		{2026, 2, 1, 0, 0},
		{2026, 9, 30, 23, 59},
		{2026, 10, 1, 0, 0},
		{2026, 12, 31, 23, 59},
		{2027, 1, 1, 0, 0},
	}

	for i := 1; i < len(sequence); i++ {
		prev, cur := sequence[i-1], sequence[i]
		prev.validate(t)
		cur.validate(t)

		// github: tag lexicographic order and numeric 3-part dotted stamp order both hold
		if prev.githubTag() >= cur.githubTag() {
			t.Errorf("github tag order failed: %s >= %s", prev.githubTag(), cur.githubTag())
		}
		// winget: 3-part dotted order (both lexical and numeric)
		if prev.wingetVersion() >= cur.wingetVersion() ||
			compareIntSlices(parseDottedParts(t, prev.wingetVersion(), 3), parseDottedParts(t, cur.wingetVersion(), 3)) >= 0 {
			t.Errorf("winget order failed: %s >= %s", prev.wingetVersion(), cur.wingetVersion())
		}
		// msstore: 4-part integer tuple (MSIX Packager requirement: each part uint16 <= 65535, revision 0)
		if compareIntSlices(parseDottedParts(t, prev.msixVersion(), 4), parseDottedParts(t, cur.msixVersion(), 4)) >= 0 {
			t.Errorf("msstore MSIX order failed: %s >= %s", prev.msixVersion(), cur.msixVersion())
		}
		// installer: Inno AppVersion dotted order + PE FixedFileInfo 4-part uint16 tuple
		if compareIntSlices(parseDottedParts(t, prev.installerVersion(), 3), parseDottedParts(t, cur.installerVersion(), 3)) >= 0 {
			t.Errorf("installer order failed: %s >= %s", prev.installerVersion(), cur.installerVersion())
		}
		pp, cp := prev.peFixedVersion(), cur.peFixedVersion()
		if compareIntSlices([]int{int(pp[0]), int(pp[1]), int(pp[2]), int(pp[3])}, []int{int(cp[0]), int(cp[1]), int(cp[2]), int(cp[3])}) >= 0 {
			t.Errorf("PE FixedFileInfo order failed: %v >= %v", pp, cp)
		}
		// chrome and edge: 3-part integer dotted comparison (extension stores compare integer segments)
		if compareIntSlices(parseDottedParts(t, prev.extensionVersion(), 3), parseDottedParts(t, cur.extensionVersion(), 3)) >= 0 {
			t.Errorf("chrome/edge extension order failed: %s >= %s", prev.extensionVersion(), cur.extensionVersion())
		}
		if prev.chromeTag() == cur.chromeTag() || prev.edgeTag() == cur.edgeTag() {
			t.Errorf("chrome/edge tags collided across distinct instants: %v vs %v", prev, cur)
		}
	}
}

func TestPackageVersioningSourcePins(t *testing.T) {
	// Verify repo scripts keep the exact remapping formulas pinned above.
	msixScript := readRepoFile(t, "publishing", "msix", "build-msix.ps1")
	if !strings.Contains(msixScript, `$MsixVersion = "{0}.{1}.{2}.0" -f $vMajor, ([int]($Stamp.Split('.')[1])), $vBuild`) {
		t.Error("publishing/msix/build-msix.ps1 changed MSIX 4-part version remap formula")
	}
	releaseScript := readRepoFile(t, "scripts", "release.ps1")
	if !strings.Contains(releaseScript, `$msixVersion = '{0}.{1}.{2}.0' -f [int]$sv[0], [int]$sv[1], [int]$sv[2]`) {
		t.Error("scripts/release.ps1 MSIX remap formula diverged from publishing/msix/build-msix.ps1")
	}
	if !strings.Contains(readRepoFile(t, "scripts", "build-installer.ps1"), `doc-html-translate-setup-$Stamp.exe`) {
		t.Error("scripts/build-installer.ps1 changed installer asset naming")
	}
	if !strings.Contains(readRepoFile(t, ".github", "workflows", "release.yml"), `^v(\d{2})\.(\d{2})(\d{2})\.(\d{2})(\d{2})$`) {
		t.Error(".github/workflows/release.yml lost strict vYY.MMDD.HHmm validation")
	}
	extScript := readRepoFile(t, "extension", "scripts", "release-version.mjs")
	if !strings.Contains(extScript, "`${yy}.${mmdd}.${hhmm}`") {
		t.Error("extension/scripts/release-version.mjs changed YY.MDD.Hmm formula")
	}

	// Extension manifest.json and package.json must carry identical valid store versions.
	var man, pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "extension", "manifest.json")), &man); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "extension", "package.json")), &pkg); err != nil {
		t.Fatal(err)
	}
	if man.Version == "" || man.Version != pkg.Version {
		t.Errorf("extension manifest.json (%q) and package.json (%q) versions disagree", man.Version, pkg.Version)
	}
	extRx := regexp.MustCompile(`^\d{2}\.[1-9]\d{2,3}\.(0|[1-9]\d{0,3})$`)
	if !extRx.MatchString(man.Version) {
		t.Errorf("extension version %q does not match YY.MDD.Hmm store format", man.Version)
	}
}
