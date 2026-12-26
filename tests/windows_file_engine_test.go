package tests

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestWindowsFileEngineContractPointerHygiene(t *testing.T) {
	contractsDir := filepath.Join("..", "dev", "contracts")
	if _, err := os.Stat(contractsDir); os.IsNotExist(err) {
		t.Skip("dev/contracts is gitignored and absent in this checkout")
	}

	pointerPath := filepath.Join(contractsDir, "WINDOWS-FILE-ENGINE.md")
	readmePath := filepath.Join(contractsDir, "README.md")

	pointerBytes, err := os.ReadFile(pointerPath)
	if err != nil {
		t.Fatalf("read %s: %v", pointerPath, err)
	}
	readmeBytes, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("read %s: %v", readmePath, err)
	}

	pointer := string(pointerBytes)
	readme := string(readmeBytes)

	if !strings.Contains(pointer, "- **Id:** `WINDOWS-FILE-ENGINE`") {
		t.Errorf("WINDOWS-FILE-ENGINE.md missing '- **Id:** `WINDOWS-FILE-ENGINE`'")
	}
	if !strings.Contains(pointer, "- **Version:** 0.1") {
		t.Errorf("WINDOWS-FILE-ENGINE.md missing '- **Version:** 0.1'")
	}
	if !strings.Contains(readme, "[WINDOWS-FILE-ENGINE.md](WINDOWS-FILE-ENGINE.md)") {
		t.Errorf("dev/contracts/README.md missing pointer link to WINDOWS-FILE-ENGINE.md")
	}
	if !strings.Contains(readme, "`WINDOWS-FILE-ENGINE`") {
		t.Errorf("dev/contracts/README.md missing `WINDOWS-FILE-ENGINE` id")
	}

	pDriveRe := regexp.MustCompile(`(?i)\bP:[\\/]`)
	if loc := pDriveRe.FindString(pointer); loc != "" {
		t.Errorf("WINDOWS-FILE-ENGINE.md must cite by id only, found absolute P: path marker %q", loc)
	}
	if loc := pDriveRe.FindString(readme); loc != "" {
		t.Errorf("dev/contracts/README.md must cite by id only, found absolute P: path marker %q", loc)
	}
}

func TestWindowsFileEngineE15PlatformReach(t *testing.T) {
	// 1. MSIX manifest reach and carried-copy privacy.
	msixPath := filepath.Join("..", "publishing", "msix", "AppxManifest.xml")
	msixBytes, err := os.ReadFile(msixPath)
	if err != nil {
		t.Fatalf("read %s: %v", msixPath, err)
	}
	msix := string(msixBytes)
	if !strings.Contains(msix, `ProcessorArchitecture="x64"`) {
		t.Errorf("AppxManifest.xml missing ProcessorArchitecture=\"x64\"")
	}
	if !strings.Contains(msix, `<TargetDeviceFamily Name="Windows.Desktop" MinVersion="10.0.17763.0"`) {
		t.Errorf("AppxManifest.xml must keep MinVersion=\"10.0.17763.0\" (E15 / invariant 2)")
	}
	appTagRe := regexp.MustCompile(`(?is)<Application\b[^>]*>`)
	for _, m := range appTagRe.FindAllString(msix, -1) {
		if strings.Contains(strings.ToLower(m), "filedo.exe") {
			t.Errorf("AppxManifest.xml <Application> must not expose carried filedo.exe: %s", m)
		}
	}
	aliasRe := regexp.MustCompile(`(?is)<[^>]*ExecutionAlias\b[^>]*>`)
	for _, m := range aliasRe.FindAllString(msix, -1) {
		if strings.Contains(strings.ToLower(m), "filedo.exe") {
			t.Errorf("AppxManifest.xml ExecutionAlias must not expose carried filedo.exe: %s", m)
		}
	}

	// 2. Inno Setup universal installer reach and carried-copy gating.
	issPath := filepath.Join("..", "publishing", "installer", "doc-html-translate.iss")
	issBytes, err := os.ReadFile(issPath)
	if err != nil {
		t.Fatalf("read %s: %v", issPath, err)
	}
	iss := string(issBytes)
	if !strings.Contains(iss, "ArchitecturesAllowed=x86compatible or x64compatible") {
		t.Errorf("installer must keep ArchitecturesAllowed=x86compatible or x64compatible")
	}
	if !strings.Contains(iss, "ArchitecturesInstallIn64BitMode=x64compatible") {
		t.Errorf("installer must keep ArchitecturesInstallIn64BitMode=x64compatible")
	}
	if strings.Contains(strings.ToLower(iss), `software\sza\programs\serzhyale.filedo`) {
		t.Errorf("installer must not write a shared install record for carried filedo.exe")
	}
	section := ""
	carriedSeen := map[string]bool{}
	for _, rawLine := range strings.Split(iss, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(line)
			continue
		}
		low := strings.ToLower(line)
		switch section {
		case "[files]":
			for _, name := range []string{"filedo.exe", "filedo.carried", "filedo-version.txt"} {
				if strings.Contains(low, `\`+name+`"`) {
					carriedSeen[name] = true
					if !strings.Contains(line, "Check: Is64BitInstallMode") {
						t.Errorf("installer carried file %s missing 'Check: Is64BitInstallMode': %s", name, line)
					}
					if !strings.Contains(line, "MinVersion: 10.0") {
						t.Errorf("installer carried file %s missing 'MinVersion: 10.0': %s", name, line)
					}
				}
			}
		case "[icons]", "[run]":
			if strings.Contains(low, "filedo.exe") {
				t.Errorf("installer %s must not reference carried filedo.exe: %s", section, line)
			}
		}
	}
	for _, name := range []string{"filedo.exe", "filedo.carried", "filedo-version.txt"} {
		if !carriedSeen[name] {
			t.Errorf("installer [Files] missing expected carried entry for %s", name)
		}
	}

	// 3. winget manifest must not expose carried filedo.exe.
	wingetPath := filepath.Join("..", "publishing", "winget", "SerZhyAle.DocHtmlTranslate.installer.yaml")
	wingetBytes, err := os.ReadFile(wingetPath)
	if err != nil {
		t.Fatalf("read %s: %v", wingetPath, err)
	}
	if strings.Contains(strings.ToLower(string(wingetBytes)), "filedo.exe") {
		t.Errorf("winget installer manifest must not list carried filedo.exe in NestedInstallerFiles")
	}

	// 4. Security posture documents carried FileDO in the three expected rows.
	posturePath := filepath.Join("..", "docs", "security-posture.json")
	postureBytes, err := os.ReadFile(posturePath)
	if err != nil {
		t.Fatalf("read %s: %v", posturePath, err)
	}
	var posture struct {
		Permissions []struct {
			ID        string            `json:"id"`
			Consumers []string          `json:"consumers"`
			StoreJust string            `json:"storeJustification"`
			Public    map[string]string `json:"public"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(postureBytes, &posture); err != nil {
		t.Fatalf("parse %s: %v", posturePath, err)
	}
	wantRows := map[string]bool{
		"app-msix-runfulltrust":   false,
		"app-run-helpers":         false,
		"app-filedo-secret-files": false,
	}
	for _, row := range posture.Permissions {
		if _, wanted := wantRows[row.ID]; !wanted {
			continue
		}
		combined := strings.ToLower(strings.Join(row.Consumers, " ") + " " + row.StoreJust + " " + row.Public["en"])
		if !strings.Contains(combined, "filedo") {
			t.Errorf("security-posture row %s does not mention FileDO", row.ID)
		}
		wantRows[row.ID] = true
	}
	for id, found := range wantRows {
		if !found {
			t.Errorf("security-posture.json missing row %s", id)
		}
	}

	// 5. Retired internal/carried must not be imported anywhere in cmd/ or internal/.
	for _, rootDir := range []string{"cmd", "internal"} {
		fullRoot := filepath.Join("..", rootDir)
		err := filepath.WalkDir(fullRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			body, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			if strings.Contains(string(body), `"doc-html-translate/internal/carried"`) {
				t.Errorf("%s imports retired package doc-html-translate/internal/carried", path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", fullRoot, err)
		}
	}
}
