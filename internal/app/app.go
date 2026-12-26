package app

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"doc-html-translate/internal/config"
	"doc-html-translate/internal/dialog"
	"doc-html-translate/internal/events"
	"doc-html-translate/internal/fdsec"
	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/logging"
	"doc-html-translate/internal/ocr"
	"doc-html-translate/internal/pipeline"
	"doc-html-translate/internal/report"
	"doc-html-translate/internal/syslocale"
	"doc-html-translate/internal/windowsreg"
)

type App struct {
	cfg config.Config
}

func New(cfg config.Config) App {
	// The only place the interface language is resolved. Everything downstream - this package's
	// console output and the page chrome in internal/htmlgen - reads i18n.Language(), so a run
	// speaks one language from its first line to the generated navigation bar.
	i18n.SetLanguage(i18n.Resolve(cfg.UILang, "", syslocale.Lang()))
	return App{cfg: cfg}
}

// Run executes the application logic. Returns exit code and error.
func (a App) Run() (int, error) {
	// Explicit opt-in: become the default handler for all supported types, and make
	// sure the non-destructive right-click entry exists too.
	if a.cfg.Register {
		var reg windowsreg.Registration
		var err, menuErr error
		windowsreg.Batch(func() {
			reg, err = windowsreg.RegisterHandler()
			if err != nil {
				return
			}
			_, menuErr = windowsreg.RegisterContextMenu()
		})
		if err != nil {
			return 1, err
		}
		printSplash()
		printIntegrationErrors(nil, menuErr)
		printDefaultHandlerResult(reg)
		offerDefaultAppsSettings(reg)
		printPressEnterAndPause()
		return 0, nil
	}

	// First run (no args): OFFER the non-destructive right-click "Convert to HTML" entry +
	// "Open with" for every supported type, then OFFER to become the default handler.
	// Nothing is written before the user says yes, and "no" to both leaves a working app
	// (APP-BEHAVIOUR rules 4 and 11).
	if a.cfg.FirstRun {
		printSplash()
		fmt.Println(i18n.S("  Supported file types: %s", strings.Join(append(append([]string(nil), windowsreg.SupportedExtensions...), windowsreg.ShellOnlyExtensions...), " ")))
		fmt.Println()
		if promptAddShellEntries() {
			var openWithErr, menuErr error
			var added []string
			windowsreg.Batch(func() {
				_, openWithErr = windowsreg.RegisterOpenWith()
				added, menuErr = windowsreg.RegisterContextMenu()
			})
			printFirstRunRegistered(added)
			printIntegrationErrors(openWithErr, menuErr)
		} else {
			fmt.Println(i18n.S(`  Nothing was added. You can add it later with -register-openwith, or under "Windows integration" in the app.`))
			fmt.Println()
		}
		if promptSetDefault() {
			reg, err := windowsreg.RegisterHandler()
			if err != nil {
				fmt.Fprintln(os.Stderr, i18n.S("  Could not set as default handler: %v", err))
			}
			printDefaultHandlerResult(reg)
			offerDefaultAppsSettings(reg)
		}
		printPressEnterAndPause()
		return 0, nil
	}

	// Non-destructive: add the app to the "Open with" list and the right-click menu
	// without becoming the default handler. Scriptable; prints its result and exits.
	if a.cfg.RegisterOpenWith {
		var advertised []string
		var err, menuErr error
		windowsreg.Batch(func() {
			advertised, err = windowsreg.RegisterOpenWith()
			if err != nil {
				return
			}
			_, menuErr = windowsreg.RegisterContextMenu()
		})
		if err != nil {
			return 1, err
		}
		printIntegrationErrors(nil, menuErr)
		fmt.Println(`Added to the Windows "Open with" list and right-click menu for:`)
		for _, ext := range advertised {
			fmt.Printf("  * %s\n", ext)
		}
		return 0, nil
	}

	// Release the default-handler association (leaves the right-click entry + "Open with").
	if a.cfg.Unregister {
		released, err := windowsreg.Unregister()
		printUnregistered(released)
		printStillDefault(windowsreg.HandlerStatus().Default)
		if err != nil {
			return 1, err
		}
		return 0, nil
	}

	// OCR language management commands: run and exit without a document.
	if a.cfg.OCRList {
		printOCRLangs()
		return 0, nil
	}
	// Pack the recent run logs for the author and exit. The CLI prints where the archive is and
	// stops there - opening a mail program is the GUI's job, not a console tool's.
	if a.cfg.Report {
		path, dropped, err := report.Build(report.BuildOptions{
			AppVersion: logging.AppVersion,
			Packaged:   false,
			At:         time.Now(),
		})
		if err != nil {
			return 1, err
		}
		fmt.Println(i18n.S("Report written to:"))
		// The path itself is printed raw so it can be copied out of the console verbatim.
		fmt.Println(path)
		if dropped > 0 {
			fmt.Println(i18n.S("%d older logs did not fit and were left out.", dropped))
		}
		return 0, nil
	}

	if a.cfg.OCRDownload != "" {
		if err := ocr.CheckLang(a.cfg.OCRDownload); err != nil {
			return 1, err
		}
		fmt.Printf("Downloading OCR language %q (%s)..\n", a.cfg.OCRDownload, ocr.LangName(a.cfg.OCRDownload))
		if err := ocr.Download(a.cfg.OCRDownload); err != nil {
			return 1, err
		}
		fmt.Printf("Installed into %s\n", ocr.UserDataDir())
		return 0, nil
	}

	// Keep Go's GC below any active OS job/process commit limit so it reclaims memory before
	// VirtualAlloc fails with an unrecoverable runtime OOM.
	limits.ApplyMemoryLimit()

	// A plain copy a killed or crashed run left behind must not outlive it: sweep before any run.
	fdsec.SweepStale()
	// Remove stale Xpdf/pdftotext cache left behind by versions before built-in PDFium (D2HTML-0448).
	CleanupStalePdftotext()

	dialog.SetUnattended(unattendedRun(a.cfg.NoOpen, logging.StdoutIsTerminal()))

	for _, n := range a.cfg.Notices {
		logging.Println(n)
	}

	// Ctrl+C cancels the run cooperatively: the pipeline stops between pages and returns
	// ExitInterrupted instead of the process exiting in the middle of a page write. Once the
	// first interrupt is seen the default handling is back, so a second Ctrl+C still kills a run
	// that is stuck inside one long step.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	context.AfterFunc(ctx, stop)
	ctx, stopCancel := watchCancel(ctx)
	defer stopCancel()
	// -stop-file and -events: the CLI-EVENT-STREAM channels of a headless run (D2HTML-0292). The stop takes the
	// same cooperative path as Ctrl+C; the pipeline then removes the partial output and returns ExitStopped.
	ctx, endWatch := events.WatchStop(ctx, a.cfg.StopFile)
	defer endWatch()
	stream, err := events.Open(a.cfg.EventsFile)
	if err != nil {
		return pipeline.ExitIOError, fmt.Errorf("open events file: %w", err)
	}
	defer stream.Close()
	if stream != nil {
		stream.Run(logging.AppVersion, a.cfg.InputFile)
		dialog.SetProgressHook(stream.Progress)
		defer dialog.SetProgressHook(nil)
	}
	code, err := pipeline.NewRunner(a.cfg).RunContext(ctx)
	stream.Result(code, code == pipeline.ExitStopped)
	return code, err
}

// unattendedRun reports whether nobody is expected to click a warning: -noopen is the batch
// flag, and output piped into a script or a file has no one at a console reading it.
func unattendedRun(noOpen, stdoutTerminal bool) bool {
	return noOpen || !stdoutTerminal
}

// ExitInterrupted is the exit code of a run stopped by Ctrl+C.
const ExitInterrupted = pipeline.ExitInterrupted

// ExitStopped is the exit code of a run stopped through -stop-file (CLI-EVENT-STREAM code 16).
const ExitStopped = pipeline.ExitStopped

// printOCRLangs lists which OCR languages are installed and which can be downloaded. The listing is internal/ocr's, so
// the command `ocr langs` prints the same text.
func printOCRLangs() {
	fmt.Print(ocr.LangsText())
}

// printDefaultHandlerResult prints what "set as default handler" actually achieved. Writing
// the class key is not enough where the user has chosen an app in Windows itself, so each
// outcome gets its own list instead of one blanket "DONE".
func printDefaultHandlerResult(reg windowsreg.Registration) {
	if reg.Complete() {
		fmt.Println(i18n.S("  Windows registration: DONE"))
	} else {
		fmt.Println(i18n.S("  Windows registration: INCOMPLETE"))
	}
	printExtList(i18n.S("  Program set as default handler for:"), reg.Default)
	printExtList(i18n.S("  Registered, but Windows keeps the app you chose earlier for:"), reg.Blocked)
	printExtList(i18n.S("  Registered, but the handler Windows uses could not be read for:"), reg.Unknown)
	printExtList(i18n.S("  Could not register:"), reg.Failed)
	fmt.Println()
	if reg.Complete() {
		fmt.Println(i18n.S("  Double-clicking a file will now open it with this program."))
		return
	}
	if len(reg.Blocked)+len(reg.Unknown) > 0 {
		printDefaultAppsHowTo()
	}
}

func printExtList(title string, exts []string) {
	if len(exts) == 0 {
		return
	}
	fmt.Println(title)
	for _, ext := range exts {
		fmt.Printf("    * %s\n", ext)
	}
}

// printDefaultAppsHowTo is the manual step Windows leaves to the user: no program may
// overwrite the user's own choice.
func printDefaultAppsHowTo() {
	fmt.Println(i18n.S("  Only you can change this in Windows: open Settings > Apps > Default apps,"))
	fmt.Println(i18n.S("  search for the file type (for example .epub) and pick DOC-HTML-TRANSLATE."))
	fmt.Println()
}

// offerDefaultAppsSettings opens Default apps on an explicit yes. It asks only at a console:
// the GUI runs -register with no one to answer and offers its own button instead.
func offerDefaultAppsSettings(reg windowsreg.Registration) {
	if len(reg.Blocked)+len(reg.Unknown) == 0 || !logging.StdoutIsTerminal() {
		return
	}
	if !askYes(i18n.S("  Open Default apps in Settings now? [y/N]: ")) {
		return
	}
	if err := windowsreg.OpenDefaultAppsSettings(); err != nil {
		fmt.Fprintln(os.Stderr, i18n.S("  Could not open Settings: %v", err))
	}
}

// printIntegrationErrors reports the non-destructive integrations that could not be written,
// which used to vanish and leave the user looking for a menu entry that was never added.
func printIntegrationErrors(openWithErr, menuErr error) {
	if openWithErr != nil {
		fmt.Fprintln(os.Stderr, i18n.S(`  Could not add the "Open with" entry: %v`, openWithErr))
	}
	if menuErr != nil {
		fmt.Fprintln(os.Stderr, i18n.S(`  Could not add the right-click "Convert to HTML" entry: %v`, menuErr))
	}
}

// printFirstRunRegistered notes the non-destructive right-click entries added on first
// run, and makes clear the default handler was left untouched.
func printFirstRunRegistered(exts []string) {
	if len(exts) == 0 {
		return
	}
	fmt.Println(i18n.S(`  Added a right-click "Convert to HTML" entry and "Open with" for:`))
	for _, ext := range exts {
		fmt.Printf("    * %s\n", ext)
	}
	fmt.Println()
	fmt.Println(i18n.S("  Your default handlers were NOT changed - association is optional."))
	fmt.Println()
}

// printUnregistered reports the result of releasing the default-handler association.
func printUnregistered(released []string) {
	if len(released) == 0 {
		fmt.Println(i18n.S("Nothing to remove: the program was not the default handler."))
		return
	}
	fmt.Println(i18n.S("Default-handler association removed, and the previous handler restored where one was saved, for:"))
	for _, ext := range released {
		fmt.Printf("  * %s\n", ext)
	}
}

// printStillDefault names the types Windows keeps opening with the app after unregistering:
// the user chose it in Windows itself, and that choice is theirs to undo.
func printStillDefault(exts []string) {
	if len(exts) == 0 {
		return
	}
	fmt.Println(i18n.S("Windows still opens these with this program, because it was chosen in Windows itself:"))
	for _, ext := range exts {
		fmt.Printf("  * %s\n", ext)
	}
	fmt.Println(i18n.S("Change them in Settings > Apps > Default apps."))
}

// promptAddShellEntries asks whether to add the right-click entry and "Open with".
func promptAddShellEntries() bool {
	return askYes(i18n.S(`  Add a right-click "Convert to HTML" entry and "Open with" for these file types? [y/N]: `))
}

// promptSetDefault asks whether to become the default handler and returns the answer.
func promptSetDefault() bool {
	return askYes(i18n.S("  Make DOC-HTML-TRANSLATE the default handler for these file types? [y/N]: "))
}

// printPressEnterAndPause prints the closing rule and keeps the console open until Enter.
// Piped or redirected there is no window to hold open, so the invitation would be a lie and
// the pause a hang: print the rule and return.
func printPressEnterAndPause() {
	line := strings.Repeat("=", 62)
	fmt.Println(line)
	fmt.Println()
	if !logging.StdoutIsTerminal() {
		return
	}
	fmt.Println(i18n.S("  Press Enter to close.. (we both know you'll close the window anyway)"))
	readLine(stdin) // pause - keep console open until user presses Enter
}
