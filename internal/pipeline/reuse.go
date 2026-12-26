package pipeline

import (
	"fmt"
	"strings"

	"doc-html-translate/internal/outputpath"
)

// rebuildMessage tells the reader why an existing output is converted again instead of being
// opened. Without it a rebuild after an option change looks like the shortcut broke.
// Conversion progress stdout is always English (shared with the diagnostic run log).
func rebuildMessage(reason outputpath.Reason, changed []string, verbMode bool) string {
	switch reason {
	case outputpath.ReuseSourceChanged:
		return "The document changed since it was converted - rebuilding the output."
	case outputpath.ReuseOptionsChanged:
		return fmt.Sprintf("The existing output was made with different settings (%s) - rebuilding it.", formatChangedFlags(changed, verbMode))
	case outputpath.ReusePartial:
		return "The existing output is only partially translated - rebuilding it."
	case outputpath.ReuseUntranslated:
		return "The existing output was never translated - rebuilding it."
	case outputpath.ReuseOCRIncomplete:
		return "The previous run could not finish text recognition (OCR) - retrying it."
	default:
		return "The existing output is incomplete (interrupted, or made by an older version) - rebuilding it."
	}
}

// formatChangedFlags formats option names from outputpath.CheckReuse for the caller's CLI mode:
// legacy bare calls use single-dash (-multipage), verb mode (`convert`) uses double-dash (--multipage).
func formatChangedFlags(changed []string, verbMode bool) string {
	if !verbMode {
		return strings.Join(changed, ", ")
	}
	out := make([]string, len(changed))
	for i, item := range changed {
		parts := strings.Split(item, "/")
		for j, p := range parts {
			if strings.HasPrefix(p, "-") && !strings.HasPrefix(p, "--") {
				parts[j] = "-" + p
			}
		}
		out[i] = strings.Join(parts, "/")
	}
	return strings.Join(out, ", ")
}
