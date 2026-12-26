package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"doc-html-translate/internal/config"
	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/ocr"
	"doc-html-translate/internal/readiness"
)

// ReasonTargetMissing is the closed reason token of APP-COMMANDS rule 12 for a verb whose named thing does not exist; it
// goes with exit 11.
const ReasonTargetMissing = "target-missing"

// The inspection group (ticket E0146) is stateless, in-process and read-only: it needs neither the console's run log nor
// Ctrl+C, so both executables serve it and no hook of Env is involved.

// targetMissing is the answer for a document that does not exist: one sentence on standard error, exit 11, reason
// target-missing. Nothing else was done.
func (f *front) targetMissing() int {
	_, stderr := f.streams()
	fmt.Fprintf(stderr, "Error: %s\n", i18n.T(f.lang(), msgNoSuchDocument))
	return ExitNotFound
}

// respond writes the data to --result when it was given (whole or not at all, rule 9), then prints it: as the JSON object
// with --json, as the readable form otherwise. A result file that cannot be written leaves standard output empty.
func (f *front) respond(inv *Invocation, asJSON bool, data []byte, readable string) int {
	if code := f.answer(inv, data); code != ExitDone {
		return code
	}
	stdout, _ := f.streams()
	if asJSON {
		_, _ = stdout.Write(data)
	} else {
		_, _ = io.WriteString(stdout, readable)
	}
	return ExitDone
}

// doctor serves `doctor`: what this machine can do, as data. Without --ollama no service is asked.
func (f *front) doctor(inv *Invocation) int {
	asJSON, uerr := inv.Bool("json")
	if uerr != nil {
		return f.refuse(uerr)
	}
	withOllama, uerr := inv.Bool("ollama")
	if uerr != nil {
		return f.refuse(uerr)
	}
	model, uerr := inv.String("ollama-model")
	if uerr != nil {
		return f.refuse(uerr)
	}
	rep := readiness.Diagnose(context.Background(), f.env.Version, readiness.DoctorOptions{Ollama: withOllama, OllamaModel: model})
	return f.respond(inv, asJSON, encode(rep), ReadableDoctor(rep))
}

// ReadableDoctor is `doctor` without --json: the data as `key: value` lines. The keys are the data names, so they stay
// as they are in every interface language (ticket E0145 assumption Y8, kept by E0146).
func ReadableDoctor(rep readiness.Report) string {
	var b strings.Builder
	line := func(key string, v any) { fmt.Fprintf(&b, "%s: %v\n", key, v) }
	tool := func(name string, t readiness.ToolInfo) {
		switch {
		case !t.Found:
			line("tool "+name, "missing")
		case t.Version == "":
			line("tool "+name, "found")
		default:
			line("tool "+name, "found "+t.Version)
		}
	}
	line("version", rep.Version)
	line("packaged", rep.Packaged)
	tool(readiness.ToolTesseract, rep.Tools.Tesseract)
	tool(readiness.ToolCalibre, rep.Tools.Calibre)
	tool(readiness.ToolSevenZip, rep.Tools.SevenZip)
	tool(readiness.ToolFileDO, rep.Tools.FileDO)
	if len(rep.OCRLangs) == 0 {
		line("ocrLangs", "none")
	} else {
		line("ocrLangs", strings.Join(rep.OCRLangs, " "))
	}
	line("googleKeyPresent", rep.GoogleKeyPresent)
	if o := rep.Ollama; o != nil {
		line("ollama", fmt.Sprintf("model %s, reachable %v, modelPresent %v", o.Model, o.Reachable, o.ModelPresent))
	}
	for _, f := range rep.Formats {
		state := "ready"
		if !f.Ready {
			state = "not ready, needs " + f.Tool
		} else if f.Tool != "" {
			state = "ready, needs " + f.Tool
		}
		if f.OptionalTool != "" {
			state += ", optional " + f.OptionalTool
		}
		line("format "+f.Ext, state)
	}
	return b.String()
}

// InputCheckData is the data of `input check`: the window's answer without its display-only members (the Google cost
// limit belongs to the cost dialog).
type InputCheckData struct {
	State  string            `json:"state"`
	Issues []readiness.Issue `json:"issues"`
}

// inputCheck serves `input check`: the window's pre-flight for one document, as data.
func (f *front) inputCheck(inv *Invocation) int {
	asJSON, uerr := inv.Bool("json")
	if uerr != nil {
		return f.refuse(uerr)
	}
	in, uerr := inv.String("in")
	if uerr != nil {
		return f.refuse(uerr)
	}
	abs, err := filepath.Abs(in)
	if err != nil {
		return f.failText(err.Error())
	}
	info, statErr := os.Stat(abs)
	if errors.Is(statErr, fs.ErrNotExist) {
		return f.targetMissing()
	}
	inputReason := inputIssueReason(info, statErr)
	// The converter's own parser reads the options, so the defaults (--src en, the default Ollama model) and the alias
	// --free are the converter's; the verb has no second set.
	args, uerr := LegacyArgs(inv, abs, "in", "json", "result")
	if uerr != nil {
		return f.refuse(uerr)
	}
	cfg, err := config.ParseArgs(args)
	if err != nil {
		// A value the grammar accepted and the parser refuses: usage, this verb has no exit 1 for it.
		_, stderr := f.streams()
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return ExitUsage
	}
	res := readiness.Check(context.Background(), readiness.Request{
		Input:       abs,
		Google:      cfg.UseGoogle,
		Ollama:      cfg.UseOllama,
		OllamaModel: cfg.OllamaModel,
		SrcLang:     cfg.SourceLang,
		OCR:         cfg.OCR,
		OCRLang:     cfg.OCRLang,
	})
	data := InputCheckData{State: res.State, Issues: res.Issues}
	return f.respond(inv, asJSON, encode(data), readableInputCheck(data, inputReason))
}

// ReadableInputCheck is `input check` without --json: the state, then each issue line with a plain-language
// explanation and next step.
func ReadableInputCheck(d InputCheckData) string {
	return readableInputCheck(d, "")
}

func readableInputCheck(d InputCheckData, inputReason string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "state: %s\n", d.State)
	for _, i := range d.Issues {
		fmt.Fprintf(&b, "issue: %s %s", i.Code, i.Level)
		if i.Detail != "" {
			fmt.Fprintf(&b, " %s", i.Detail)
		}
		b.WriteString("\n")
		if hint := inputCheckIssueHint(i, inputReason); hint != "" {
			fmt.Fprintf(&b, "  %s\n", hint)
		}
	}
	return b.String()
}

func inputIssueReason(info fs.FileInfo, err error) string {
	switch {
	case err != nil || info == nil:
		return "unreadable"
	case info.IsDir():
		return "dir"
	case !info.Mode().IsRegular():
		return "not-regular"
	case info.Size() == 0:
		return "empty"
	default:
		return ""
	}
}

func inputCheckIssueHint(i readiness.Issue, inputReason string) string {
	switch i.Code {
	case "input":
		switch inputReason {
		case "empty":
			return "The file is empty (0 bytes). Choose a non-empty document file to convert."
		case "dir":
			return "The path is a folder, not a file. Pass a single document file path instead."
		case "not-regular":
			return "The path is not a regular file. Pass a document file path instead."
		case "unreadable":
			return "The file could not be read. Check file permissions and path, then try again."
		default:
			return "The input is not a valid non-empty file. Choose an existing, non-empty document file."
		}
	case "filedo":
		return `Opening a FileDO secret file (.fd-sec) needs FileDO. Install FileDO (winget install SerZhyAle.FileDO, or from the Microsoft Store), then run "doctor" to verify.`
	case "fdsecScreen":
		return "This file cannot be a FileDO secret file because its size rules it out. It is not a valid .fd-sec container or it is damaged."
	case "unsupportedFormat":
		if i.Detail != "" {
			return fmt.Sprintf(`Unsupported file format (%s). Choose a supported document, comic, or image file, or run "doctor" to list supported formats.`, i.Detail)
		}
		return `Unsupported file format. Choose a supported document, comic, or image file, or run "doctor" to list supported formats.`
	case "outputPathTooLong":
		if i.Detail != "" {
			return fmt.Sprintf("Output path is too long for the browser (%s characters, limit 259). Choose a shorter output folder with --folder.", i.Detail)
		}
		return "Output path is too long for the browser (limit 259 characters). Choose a shorter output folder with --folder."
	case "calibre":
		return `Calibre (ebook-convert) is missing. DRM-free MOBI and AZW3 books convert with the built-in reader; install Calibre from https://calibre-ebook.com only as an optional fallback, then run "doctor" to verify.`
	case "sevenzip":
		return `7-Zip is missing. CBR and CB7 comics convert with the built-in readers; install 7-Zip from https://www.7-zip.org only as an optional fallback, then run "doctor" to verify.`
	case "tesseract":
		return `Tesseract OCR is missing; text inside images will not be recognized. Text documents still convert; install Tesseract and run "doctor" to verify.`
	case "ocrData":
		var cmds []string
		for _, part := range strings.Split(i.Detail, ",") {
			if code := strings.TrimSpace(part); code != "" {
				cmds = append(cmds, fmt.Sprintf(`"ocr download --lang %s"`, code))
			}
		}
		if len(cmds) == 0 {
			return `OCR language data is missing; image text will not be recognized. Run "ocr langs" to list and download packs.`
		}
		return fmt.Sprintf(`OCR language data missing (%s); image text will not be recognized. Run %s (or "ocr langs" to list packs).`, i.Detail, strings.Join(cmds, ", "))
	case "googleKey":
		return "Google Cloud Translation API key is missing. The book will convert without API translation; add a key in doc-html-ui.exe or omit --google."
	case "maxCost":
		if i.Detail != "" {
			return fmt.Sprintf("Invalid max cost (%s). Give a non-negative USD amount (for example --max-cost 2).", i.Detail)
		}
		return "Invalid max cost. Give a non-negative USD amount (for example --max-cost 2)."
	case "ollamaService":
		return "Ollama server is unavailable. Start Ollama locally to translate with it, or omit --ollama to convert without translation."
	case "ollamaModel":
		if i.Detail != "" {
			return fmt.Sprintf(`Ollama model %q is not installed locally. Run "ollama pull %s", or omit --ollama to convert without translation.`, i.Detail, i.Detail)
		}
		return "The requested Ollama model is not installed locally. Pull it in Ollama, or omit --ollama to convert without translation."
	default:
		return ""
	}
}

// ocrLangs serves `ocr langs`: the catalogue with the installed languages marked. Without --json it prints the
// readable listing with verb-mode download hints (`ocr download --lang <code>`).
func (f *front) ocrLangs(inv *Invocation) int {
	asJSON, uerr := inv.Bool("json")
	if uerr != nil {
		return f.refuse(uerr)
	}
	data := encode(struct {
		Languages []ocr.LangRow `json:"languages"`
	}{ocr.LangRows()})
	return f.respond(inv, asJSON, data, ocr.LangsTextVerb())
}
