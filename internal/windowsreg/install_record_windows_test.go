package windowsreg

import "testing"

func TestSiblingRecordPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, existing, incoming string
		samePath, keep           bool
	}{
		{"setup wins", "installer", "winget", false, true},
		{"package survives another copy", "msix", "copy", false, true},
		{"package refreshes its own version", "msix", "msix", true, false},
		{"winget wins", "winget", "copy", false, true},
		{"winget claims copy", "copy", "winget", false, false},
		{"copy refreshes its own version", "copy", "copy", true, false},
		{"copy preserves another live copy", "copy", "copy", false, true},
		{"winget refreshes its own version", "winget", "winget", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe := "C:\\WinGet\\doc-html-translate.exe"
			recorded := "C:\\Other\\doc-html-translate.exe"
			if tc.samePath {
				recorded = "c:\\winget\\DOC-HTML-TRANSLATE.EXE"
			}
			if got := keepSiblingRecord(recorded, tc.existing, exe, tc.incoming); got != tc.keep {
				t.Fatalf("keepSiblingRecord = %t, want %t", got, tc.keep)
			}
		})
	}
}

func TestSiblingRecordWinGetLocation(t *testing.T) {
	const dir = "D:\\Custom Programs\\doc-html"
	for _, tc := range []struct {
		name, product, installerType, location string
		want                                   bool
	}{
		{"custom location", siblingProductID, "portable", dir + "\\", true},
		{"different install", siblingProductID, "portable", dir + "-old", false},
		{"different package", "Another.Product", "portable", dir, false},
		{"non-portable installer", siblingProductID, "inno", dir, false},
		{"relative location", siblingProductID, "portable", ".", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := matchesWinGetInstallLocation(tc.product, tc.installerType, tc.location, dir)
			if got != tc.want {
				t.Fatalf("matchesWinGetInstallLocation = %t, want %t", got, tc.want)
			}
		})
	}
}
