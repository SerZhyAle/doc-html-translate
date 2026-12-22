package ocr

import (
	"context"
	"fmt"
	"image"
	_ "image/gif"  // register decoders for colour sampling
	_ "image/jpeg" //
	_ "image/png"  //
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"

	"doc-html-translate/internal/appearance"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/limits"

	_ "golang.org/x/image/tiff" // extracted PDF images may be TIFF
	_ "golang.org/x/image/webp" // EPUB images may be WebP
	gohtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// OverlayStyleNames are this edition's selectors for the overlay roles. Naming is per-edition
// (the extension uses .ocr-overlay / .ocr-plate / html.ocr-layer-off); the declarations are not.
var OverlayStyleNames = appearance.OverlayNames{
	Container:   ".ocr-fig",
	Image:       ".ocr-fig>img",
	Plate:       ".ocr-box",
	HiddenPlate: "html.dht-ocr-off .ocr-box",
}

// ocrCSS styles the overlay: a positioned container sized to the image (inline-size container
// query so font-size can scale with it), the image filling it, and opaque plates covering the
// source text; plus the rule the navbar's OCR toggle (html.dht-ocr-off) uses to reveal the
// untouched artwork. Injected once per page into <head>, so the output stays self-contained.
//
// The declarations - and the measurements behind the plate's paper carrier, padding, corner radius
// and print-color-adjust, which ship as comments - come from internal/appearance, the one source
// the extension's ocr-overlay.css is generated from as well. Edit them there, not here; see
// docs/PARITY.md "OCR" (plate shape).
var ocrCSS = appearance.OverlayCSS(OverlayStyleNames)

// ocrScript fits each plate's text to its box after layout, and again whenever the page
// translator swaps the text for a longer string - the case a compile-time font size cannot handle,
// because the plate box and font are computed from the *source* geometry while the text poured in
// (reflowed, then translated) is a different length. It shrinks the cqw font down to a floor, and
// if the text still overflows there it lets the box grow so nothing is ever clipped.
//
// The fit runs in both directions. Growing exists because the compile-time size is deliberately
// conservative - the font is the median *ink* height times ocrFontFitFactor, and an ink box is
// shorter than the type that drew it - so a plate whose text is no longer than the source's ends up
// with the string floating in white space, which reads as an oversized patch rather than as the
// original lettering. Measured on a screenshot caption: source capitals 28 px against the plate's
// 24 px, with the slack showing as margin on all four sides.
//
// Growth stops one step before the content overflows *and* at 1.15x the base, and the second bound
// is the important one. A block's box is the union of its lines, so it includes the leading between
// them; filling that box is not the same as matching the source's type, and on a loosely leaded
// block "fill the box" would print the translation larger than the words it covers. 1.15 is a
// little over 1/ocrFontFitFactor, so the plate may reach the measured ink height of the source's
// own lines and no further. The step is 4% against the shrink's 8%, because overshooting here is
// visible while undershooting is not. A translated string is normally longer than its source, so on
// a translated page this branch does not fire at all.
//
// A plate released to height:auto follows the written overflow rule of OCR-OVERLAY rule 9
// (OCR-PIPELINE amendment 1.4 A): it grows down while its bottom stays inside the picture, and once it
// would pass the picture's bottom edge lift() pins its bottom there so it grows upward over the
// picture rather than over the page text after it - never above the picture's top. Plates are in
// reading order in the document, so where one overlaps another the later one paints on top. Every fit
// restores the source top first, so a lift is undone when the text shrinks back.
//
// The plate's min-height is a percentage of the figure and Chrome reports the computed value
// unresolved ("34.29%"), so fit() resolves it against the figure's height itself; a bare parseFloat
// would pin the box to 34.29 px, past the bottom of any figure under 100 px (a phone-sized one).
//
// Injected once per overlaid page. Without it nothing is clipped either: the plate carries only a
// min-height, so overflow:hidden has no height to cut against and the box grows at the unfitted
// size, over whatever lies below (measured, DEV/research/page_ocr_placement_2026-09-25). Mirrors
// the extension's fitPlate + observer (see docs/PARITY.md and ocr-plates.js).
// OCR-OVERLAY rule 13: policy - the fit ladder - shrink 8%, floor 50%, 40 steps; grow 4%, cap 1.15,
// 20 steps; step minimum 0.3 (OCR-PIPELINE amendment 1.2 L).
const ocrScript = `(function(){
function fit(b){
  if(b.dataset.ocrTop===undefined)b.dataset.ocrTop=b.style.top||"";
  b.style.top=b.dataset.ocrTop;
  maskBackground(b,0);
  if(!b.dataset.ocrCqw){var m=/([0-9.]+)cqw/.exec(b.style.fontSize||"");b.dataset.ocrCqw=m?m[1]:"0";}
  var base=parseFloat(b.dataset.ocrCqw);
  b.style.height="";
  var mh=getComputedStyle(b).minHeight,target=/%$/.test(mh)?(parseFloat(mh)/100*b.parentNode.getBoundingClientRect().height||0):(parseFloat(mh)||0);
  if(target>0)b.style.height=target+"px";
  if(base>0){var s=base,floor=base*0.5,g=0;b.style.fontSize=s+"cqw";
    while(b.scrollHeight>b.clientHeight+1&&s>floor&&g<40){s-=Math.max(0.3,s*0.08);g++;b.style.fontSize=s+"cqw";}
    if(b.scrollHeight<=b.clientHeight+1){var cap=base*1.15,p=s,n=s,gg=0;
      while(n<cap&&gg<20){n=Math.min(cap,n+Math.max(0.3,n*0.04));b.style.fontSize=n+"cqw";gg++;
        if(b.scrollHeight>b.clientHeight+1){b.style.fontSize=p+"cqw";break;}p=n;}}}
  if(b.scrollHeight>b.clientHeight+1){b.style.height="auto";lift(b);}
}
function maskBackground(b,delta){if(b.dataset.ocrMode!=="mask")return;
  if(b.dataset.ocrBgPosition===undefined)b.dataset.ocrBgPosition=b.style.backgroundPosition||"";
  var source=b.dataset.ocrBgPosition;b.style.backgroundPosition=source;
  if(delta&&source)b.style.backgroundPosition=source.split(",").map(function(p){var a=p.trim().split(/\s+/);
    return a.length===2?a[0]+" calc("+a[1]+" + "+delta+"px)":p;}).join(",");}
function lift(b){var p=b.parentNode,h=p?p.clientHeight:0;
  if(h>0&&b.offsetTop+b.offsetHeight>h){var old=b.offsetTop,top=Math.max(0,h-b.offsetHeight);
    b.style.top=top+"px";maskBackground(b,old-top);}}
function fitAll(){var l=document.querySelectorAll(".ocr-box");for(var i=0;i<l.length;i++)fit(l[i]);}
var t;function go(){clearTimeout(t);t=setTimeout(fitAll,0);}
if(document.readyState!=="loading")fitAll();else document.addEventListener("DOMContentLoaded",fitAll);
window.addEventListener("load",fitAll);window.addEventListener("resize",go);
function watch(){new MutationObserver(function(m){for(var i=0;i<m.length;i++){var n=m[i].target;
  while(n&&n!==document.body){if(n.classList&&n.classList.contains("ocr-box")){go();return;}n=n.parentNode;}}})
  .observe(document.body,{childList:true,characterData:true,subtree:true});}
if(document.body)watch();else document.addEventListener("DOMContentLoaded",watch);
})();`

// OverlayBook OCRs every local <img> across all of a book's content files and rewrites each
// into a positioned container with opaque, translatable text plates over the image. Returns a
// per-image breakdown (see OverlayResult) rather than a bare count, so the caller can report
// an image that failed apart from one that simply had no text. Best-effort throughout: a
// missing tesseract, an unreadable page, or a single failed image never aborts the book.
//
// The batching boundary is the whole book, not one file. Recognition - the expensive part,
// one Tesseract shell-out of about a second per image - runs across ocrWorkers() processes
// over *every* image at once, so the pool stays at full width even in -multipage mode, where
// each content file holds a single page with a single image and a per-file pool would degrade
// to serial (the defect this replaced). Recognition needs only the image's path, so it is
// decoupled from the DOM in three phases:
//
//  1. parse each file, collect the recognizable image paths (deduped) - docs are released;
//  2. recognize every unique image once, across one book-wide pool;
//  3. re-parse each file one at a time and wrap its images from the precomputed results.
//
// Only the small results map (text + geometry) is held across the book - never every parsed
// page or decoded image at once - so memory stays close to the old per-file cost. decodeImage
// (for plate colours) and the HTML rewrite both stay in phase 3, one file at a time, because
// the HTML tree is not safe for concurrent mutation.
//
// onProgress, when non-nil, is called as images finish with the number done and the total to
// do across the book; the counter is per-image (not per-file), so single-page mode - where the
// whole book is one file - still shows real motion instead of sitting at 0/1.
//
// ctx is checked between images and between pages: a cancelled run stops recognizing, writes no
// further page and returns what it has, with Cancelled set.
func OverlayBook(ctx context.Context, bin string, htmlPaths []string, lang, dataDir string, langFixed bool, onProgress func(done, total int)) OverlayResult {
	var stats OverlayResult
	stats.Lang = lang

	// Phase 1: every recognizable image across the book, deduped by absolute path.
	order := collectBookImages(htmlPaths)
	if len(order) == 0 {
		return stats
	}

	// Phase 1b: let the document's own script correct a language nobody chose (see script.go).
	// Detection runs once, on the book's first image, not once per page: a book is one document in
	// one language, and the pass costs a whole extra Tesseract process - half a second here against
	// four minutes on a 480-page comic.
	script, conf, detected := "", 0.0, false
	if !langFixed {
		script, conf, detected = DetectScript(ctx, bin, order[0], dataDir)
	}
	use, note, stop := resolveScript(lang, langFixed, script, conf, detected, installedForScript(dataDir, script))
	stats.Lang, stats.ScriptNote = use, note
	// Recorded whatever the verdict was, including the silent one: OCR-OVERLAY 1.3 A (ticket 121).
	stats.Language = newLanguageRecord(lang, langFixed, script, conf, detected, use, stop)
	if stop {
		return stats
	}
	lang = use

	// Phase 2: recognize every image once, across one pool spanning the whole book.
	results := recognizePaths(ctx, bin, lang, dataDir, order, onProgress)
	for path, r := range results {
		r.language = stats.Language
		results[path] = r
	}

	// Phase 3: re-parse each file (one at a time) and wrap its images from the results.
	for _, htmlPath := range htmlPaths {
		if ctx.Err() != nil {
			stats.Cancelled = true
			return stats
		}
		doc, baseDir, err := parseHTMLFile(htmlPath)
		if err != nil {
			continue
		}
		fileStats, changed := applyOverlays(doc, baseDir, results)
		stats.Add(fileStats)
		if !changed {
			continue // nothing added, so the file on disk is already what we would write
		}
		ensureStyle(doc)
		ensureScript(doc)
		if err := renderHTMLFile(htmlPath, doc); err != nil {
			// A write failure on one page must not abort the book; it just stays un-overlaid.
			stats.Failed = append(stats.Failed, OverlayFailure{File: htmlPath, Err: err})
		}
	}
	return stats
}

// OverlayFile OCRs a single content file. It is OverlayBook over a one-file book, kept for the
// single-file callers and tests; the pool it runs is that file's images only, so prefer
// OverlayBook when a whole book's worth of pages is available.
func OverlayFile(bin, htmlPath, lang, dataDir string, onProgress func(done, total int)) (OverlayResult, error) {
	return OverlayBook(context.Background(), bin, []string{htmlPath}, lang, dataDir, true, onProgress), nil
}

// parseHTMLFile opens and parses one content file, returning its DOM and the directory its
// relative image srcs resolve against.
func parseHTMLFile(htmlPath string) (*gohtml.Node, string, error) {
	f, err := os.Open(htmlPath)
	if err != nil {
		return nil, "", err
	}
	doc, perr := gohtml.Parse(f)
	f.Close()
	if perr != nil {
		return nil, "", perr
	}
	return doc, filepath.Dir(htmlPath), nil
}

// renderHTMLFile writes the rewritten DOM back to disk. A failed render leaves the original page
// in place rather than a truncated one.
func renderHTMLFile(htmlPath string, doc *gohtml.Node) error {
	return fsutil.Write(htmlPath, 0o644, func(w io.Writer) error { return gohtml.Render(w, doc) })
}

// applyOverlays wraps every recognizable image in doc from the precomputed recognition
// results, returning the per-file breakdown and whether any overlay was added (i.e. whether
// the file needs rewriting). An image with no result (it was not recognized) is skipped.
func applyOverlays(doc *gohtml.Node, baseDir string, results map[string]recognition) (OverlayResult, bool) {
	var stats OverlayResult
	for _, job := range collectOverlayJobs(collectImgs(doc), baseDir) {
		r, found := results[job.file]
		switch {
		case !found:
			continue
		case r.err != nil:
			stats.Failed = append(stats.Failed, OverlayFailure{File: job.file, Err: r.err})
		case !r.ok:
			stats.NoText++
			// OCR-OVERLAY rule 12: the image that produced nothing is the case the discard record
			// exists for - without this line "the engine found nothing" and "every line failed the
			// floor" read the same. No blocks, so no colours to sample and no decode needed.
			recordDiagnostics(job.file, r.res, nil, r.language)
		default:
			// The boxes already arrived in display space (stageForOCR turned the picture before
			// recognition), so the colours have to be sampled from the same view - otherwise a
			// rotated photo takes each plate's paper and ink from somewhere else in the image.
			srcImg := orientImage(decodeImage(job.file), exifOrientation(job.file))
			wrapImage(job.node, r.res, srcImg)
			// Off unless DOCHT_OCR_DIAG is set; see diag.go. Never touches the DOM.
			recordDiagnostics(job.file, r.res, srcImg, r.language)
			stats.Overlaid++
		}
	}
	return stats, stats.Overlaid > 0
}

// overlayJob is one image to recognize and then wrap: the <img> node and its file on disk.
type overlayJob struct {
	node *gohtml.Node
	file string
}

// recognition is the outcome of OCRing one image path. ok and err are not opposites, and
// keeping them apart is the point: ok=false with err=nil means the image was read fine and
// simply holds no text (an art panel, a rule, a photo) - the normal case. A non-nil err means
// recognition itself failed, which never is.
type recognition struct {
	res Result
	ok  bool
	err error
	// language is how the language this image was read with was decided; the diagnostics sidecar
	// carries it so a run on an assumed language is not read as one the script check confirmed.
	language LanguageRecord
}

// OverlayResult reports what became of each image, so a caller can tell the ordinary case
// from a broken one. A bare success count cannot: a graphic novel whose art pages carry no
// dialogue and a book whose OCR is silently failing both read as "N of M overlaid", and
// telling them apart then costs an investigation per book.
type OverlayResult struct {
	Overlaid int              // images that got text plates
	NoText   int              // read fine, no text inside - expected, not a problem
	Failed   []OverlayFailure // recognition errored - always worth naming
	// Lang is the language the book was actually recognized with, which is not always the one the
	// caller asked for: an unchosen default can be corrected by the document's own script
	// (script.go). ScriptNote is the sentence explaining that, empty when nothing happened.
	Lang       string
	ScriptNote string
	// Language says how the language was decided - chosen or assumed, and what the script check made
	// of it, including when it said nothing. Empty (Check == "") for a book with no images to read.
	Language LanguageRecord
	// Cancelled is set when the run was interrupted before every page was rewritten.
	Cancelled bool
}

// OverlayFailure is one image that could not be recognized, and why.
type OverlayFailure struct {
	File string
	Err  error
}

// Add folds another file's result into this one.
func (r *OverlayResult) Add(o OverlayResult) {
	r.Overlaid += o.Overlaid
	r.NoText += o.NoText
	r.Failed = append(r.Failed, o.Failed...)
}

// collectBookImages returns every recognizable image across the book's content files, deduped
// by absolute path and in first-seen order (stable recognition + progress ordering). This is
// the batching boundary: the pool in phase 2 runs over this whole list, not one file's images.
// An unreadable page contributes nothing rather than aborting the run; an image referenced by
// more than one file is recognized once.
func collectBookImages(htmlPaths []string) []string {
	var order []string
	seen := make(map[string]bool)
	for _, htmlPath := range htmlPaths {
		doc, baseDir, err := parseHTMLFile(htmlPath)
		if err != nil {
			continue
		}
		for _, job := range collectOverlayJobs(collectImgs(doc), baseDir) {
			if !seen[job.file] {
				seen[job.file] = true
				order = append(order, job.file)
			}
		}
	}
	return order
}

// collectOverlayJobs keeps the images that are actually recognizable: a local src that
// resolves to a file on disk. Filtering up front means the progress total is the real
// amount of work, not a count padded with images that get skipped instantly.
func collectOverlayJobs(imgs []*gohtml.Node, baseDir string) []overlayJob {
	jobs := make([]overlayJob, 0, len(imgs))
	for _, img := range imgs {
		src := attrVal(img, "src")
		if src == "" || isExternal(src) || isWrapped(img) {
			continue
		}
		file := localImageFile(baseDir, src)
		if file == "" {
			continue
		}
		jobs = append(jobs, overlayJob{node: img, file: file})
	}
	return jobs
}

// localImageFile maps an <img src> to the file it loads, or "". The src is a URL: a
// ?query or #fragment is not part of the name, and generated pages percent-encode the
// path ("scan%231.png"), so the decoded path is tried first. The raw value stays the
// fallback for a page that wrote a literal name.
func localImageFile(baseDir, src string) string {
	p := src
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	var candidates []string
	if dec, err := url.PathUnescape(p); err == nil && dec != "" {
		candidates = append(candidates, dec)
	}
	candidates = append(candidates, src)
	for _, c := range candidates {
		file := filepath.Join(baseDir, filepath.FromSlash(c))
		if st, err := os.Stat(file); err == nil && st.Mode().IsRegular() {
			return file
		}
	}
	return ""
}

// ocrWorkers is how many Tesseract processes to keep in flight. Each one is essentially
// single-threaded (OMP_THREAD_LIMIT=1), so the pool is what uses multiple cores. Half the logical
// CPUs capped at 6 leaves headroom for the OS, NTFS journal flushes (H10), and the GUI streaming
// this log rather than saturating CPU and disk queues with 16 concurrent helper processes.
func ocrWorkers() int {
	return ocrWorkersFor(runtime.NumCPU())
}

func ocrWorkersFor(cpus int) int {
	const maxWorkers = 6
	n := cpus / 2
	if n > maxWorkers {
		n = maxWorkers
	}
	if n < 1 {
		n = 1
	}
	return n
}

// classifyRecognition turns one Recognize outcome into the two things the caller must be able
// to tell apart: whether there are plates to draw, and - when there are not - whether that is
// a problem. An image with no text in it is ordinary and must not be reported as a failure;
// anything that stopped recognition from happening must not be reported as an absence of text.
// Pure, so the distinction is tested without a tesseract on PATH.
func classifyRecognition(res Result, err error) (ok bool, reason error) {
	switch {
	case err != nil:
		return false, err
	case res.Width <= 0 || res.Height <= 0:
		// Tesseract returned without an error but reported no page geometry, so there is
		// nothing to position plates against. That is a failure, not an empty page.
		return false, fmt.Errorf("recognized no page dimensions")
	case len(res.Blocks) == 0:
		// Read fine, holds no text: the art panel, the photo, the rule. Not a failure.
		return false, nil
	default:
		return true, nil
	}
}

// recognizePaths OCRs every image path across poolWorkers(paths) Tesseract processes and returns a
// map from path to its outcome. The pool spans the whole slice it is given, so a book's worth
// of pages is recognized at full width rather than one file's images at a time. One process
// pins about one core, so this is what actually uses a multi-core machine; a scanned book that
// recognized serially left ~90% of the cores idle while the reader waited. Completions are
// reported to onProgress in finishing order (not path order).
func recognizePaths(ctx context.Context, bin, lang, dataDir string, paths []string, onProgress func(done, total int)) map[string]recognition {
	if onProgress != nil {
		onProgress(0, len(paths))
	}
	out := make([]recognition, len(paths))
	queue := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0

	// Computed once: poolWorkers reads every image's header, so evaluating it in the loop
	// condition re-read the whole book's headers once per worker started.
	workers := poolWorkers(paths)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range queue {
				// Recognize is self-contained (its own temp file, its own process), so it
				// is safe to run concurrently; each worker writes only its own slot.
				res, err := recognizeSafe(ctx, bin, paths[i], lang, dataDir)
				ok, reason := classifyRecognition(res, err)
				r := recognition{ok: ok, err: reason}
				switch {
				case ok:
					r.res = res
				case reason == nil:
					// Read fine, no plates. The result is kept anyway so the diagnostics can say
					// *why*: a page whose every recognized line was thrown away by the confidence
					// floor is the case this exists for, and without the record it is
					// indistinguishable from a page that genuinely holds no text. Nothing else
					// consumes it - applyOverlays still takes the !ok branch and the DOM is
					// untouched.
					r.res = Result{Width: res.Width, Height: res.Height, Dropped: res.Dropped}
				}
				out[i] = r
				mu.Lock()
				done++
				if onProgress != nil {
					onProgress(done, len(paths))
				}
				mu.Unlock()
			}
		}()
	}
	// Images already handed to a worker finish; the rest are never started, so an interrupt
	// waits for at most one Tesseract process per worker.
feed:
	for i := range paths {
		select {
		case queue <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(queue)
	wg.Wait()

	results := make(map[string]recognition, len(paths))
	for i, p := range paths {
		results[p] = out[i]
	}
	return results
}

func collectImgs(n *gohtml.Node) []*gohtml.Node {
	var imgs []*gohtml.Node
	var walk func(*gohtml.Node)
	walk = func(node *gohtml.Node) {
		if node.Type == gohtml.ElementNode && node.DataAtom == atom.Img {
			imgs = append(imgs, node)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return imgs
}

func attrVal(n *gohtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func isExternal(src string) bool {
	s := strings.ToLower(src)
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") ||
		strings.HasPrefix(s, "//") || strings.HasPrefix(s, "data:")
}

// wrapImage moves img into a new .ocr-fig container and appends one .ocr-box plate per
// recognized block, positioned in percent of the image's natural size. When srcImg is
// non-nil each plate also borrows the block's paper/ink colours from the image so the
// overlay blends in (best-effort; nil srcImg keeps the default white plate).
func wrapImage(img *gohtml.Node, res Result, srcImg image.Image) {
	parent := img.Parent
	if parent == nil {
		return
	}
	wrap := &gohtml.Node{
		Type: gohtml.ElementNode, Data: "span", DataAtom: atom.Span,
		Attr: []gohtml.Attribute{
			{Key: "class", Val: "ocr-fig"},
			// aspect-ratio keeps the container sized to the image even before a
			// lazy-loaded <img> arrives, so the percent-positioned plates line up
			// immediately (mirrors the extension's buildOverlay). Width/Height are
			// validated > 0 by the caller before wrapImage runs.
			{Key: "style", Val: fmt.Sprintf("aspect-ratio:%d / %d", res.Width, res.Height)},
		},
	}
	parent.InsertBefore(wrap, img)
	parent.RemoveChild(img)
	wrap.AppendChild(img)

	for _, b := range res.Blocks {
		style, baseCqw := percentStyleAndBase(b, res.Width, res.Height)
		attrs := []gohtml.Attribute{{Key: "class", Val: "ocr-box"}}
		if srcImg != nil {
			// How the plate hides the source (conceal.go): the fill below, a gradient rebuilt from
			// the ring, or paper over the line boxes only. The attributes are what the lab's probe
			// records; a page without a decoded image has no evidence and keeps the plain plate.
			ring := measureRing(srcImg, b)
			mode, conf := decideMode(ring)
			paint := maskPlateBounds(b, mode, res.Width, res.Height)
			style, baseCqw = percentStyleAndBase(paint, res.Width, res.Height)
			if mode == ModeMask {
				style += ";border-radius:0"
			}
			attrs = append(attrs,
				gohtml.Attribute{Key: "data-ocr-mode", Val: string(mode)},
				gohtml.Attribute{Key: "data-ocr-mode-conf", Val: fmt.Sprintf("%.2f", conf)})
			if paper, ink, ok := blockColors(srcImg, b); ok {
				// Paper and ink both land on the plate box: the box is what covers the source
				// region, so it is what has to be opaque (see the plate's background note in
				// internal/appearance for the measurement that decided this against the string).
				bg := plateBackground(mode, ring, paint, paper, res.Width)
				if bg == "" {
					bg = paper
				}
				style += ";background:" + bg + ";color:" + ink
			}
		}
		if baseCqw > 0 {
			attrs = append(attrs, gohtml.Attribute{Key: "data-ocr-cqw", Val: fmt.Sprintf("%.2f", baseCqw)})
		}
		if leftAligned(b) {
			style += ";text-align:left;justify-content:flex-start"
		}
		box := &gohtml.Node{
			Type: gohtml.ElementNode, Data: "span", DataAtom: atom.Span,
			Attr: append(attrs, gohtml.Attribute{Key: "style", Val: style}),
		}
		// Keep plate text inside one inner flow wrapper so inline highlights (<mark> from Ctrl+F
		// search or <font> from browser translation) stay in normal inline flow instead of turning
		// into sibling flex items inside the display:flex plate box.
		textSpan := &gohtml.Node{
			Type: gohtml.ElementNode, Data: "span", DataAtom: atom.Span,
			Attr: []gohtml.Attribute{{Key: "class", Val: "ocr-text"}},
		}
		textSpan.AppendChild(&gohtml.Node{Type: gohtml.TextNode, Data: b.Text})
		box.AppendChild(textSpan)
		wrap.AppendChild(box)
	}
}

// A mask's line padding must fit inside its CSS background box. Tight ink geometry used to
// clip that padding on all four edges, leaving original letter fragments visible.
func maskPlateBounds(b Block, mode Mode, w, h int) Block {
	if mode != ModeMask || len(b.Lines) == 0 {
		return b
	}
	pad := max(b.LineH/modeMaskPadDivisor, ringMinPad)
	b.X0, b.Y0 = max(0, b.X0-pad), max(0, b.Y0-pad)
	b.X1, b.Y1 = min(w, b.X1+pad), min(h, b.Y1+pad)
	return b
}

// Only a demonstrably aligned margin overrides centering. The right edge must vary;
// equally aligned sides could describe centered or justified copy. On blocks of 4+ lines,
// the first line is excluded from the left-edge spread so a paragraph indent or clustered
// byline does not force ragged-right prose to center (OCR-PIPELINE 1.11 item B, policy).
func leftAligned(b Block) bool {
	if len(b.Lines) < 2 {
		return false
	}
	leftStart := 0
	if len(b.Lines) >= 4 {
		leftStart = 1
	}
	lo, hi := b.Lines[leftStart].X0, b.Lines[leftStart].X0
	for _, l := range b.Lines[leftStart+1:] {
		lo, hi = min(lo, l.X0), max(hi, l.X0)
	}
	rlo, rhi := b.Lines[0].X1, b.Lines[0].X1
	for _, l := range b.Lines[1:] {
		rlo, rhi = min(rlo, l.X1), max(rhi, l.X1)
	}
	return (hi-lo)*2 <= fontBasis(b) && (rhi-rlo)*2 > fontBasis(b)
}

// fontFitFactor shrinks the plate font below the block's raw line height so the recognized
// text reliably fits inside the block box (which is what actually covers the source - the
// opaque box is sized by min-height, independent of the font). Without it a tall title
// block wraps to more lines than the source and the plate grows past its region, colliding
// with the next plate. 0.92 keeps plate text close to the source size while still absorbing
// font-metric and word-wrap slack. Shared with the extension's ocr-overlay.js FONT_FIT (see
// docs/PARITY.md).
// OCR-OVERLAY rule 13: policy - keeps plate text near the source size with room for wrap slack
// (OCR-PIPELINE 3.1).
const fontFitFactor = 0.92

// percentStyle positions a plate as percentages of the image dimensions and sizes its font
// from the block's type height (in cqw, i.e. percent of the container width), scaled by
// fontFitFactor so the text fits the block instead of overflowing it. The type height is the
// word-height median, not the line box (OCR-OVERLAY rule 5, OCR-PIPELINE amendment 1.4 B); a block
// that carries none falls back to its line height.
func percentStyle(b Block, w, h int) string {
	style, _ := percentStyleAndBase(b, w, h)
	return style
}

func percentStyleAndBase(b Block, w, h int) (string, float64) {
	if w <= 0 || h <= 0 {
		return "", 0
	}
	baseCqw := pct(fontBasis(b), w) * fontFitFactor
	staticCqw := fitStaticFontCqw(b.Text, b.X1-b.X0, b.Y1-b.Y0, w, baseCqw)
	return fmt.Sprintf(
		"left:%.2f%%;top:%.2f%%;width:%.2f%%;min-height:%.2f%%;font-size:%.2fcqw",
		pct(b.X0, w), pct(b.Y0, h), pct(b.X1-b.X0, w), pct(b.Y1-b.Y0, h), staticCqw,
	), baseCqw
}

// fitStaticFontCqw shrinks the written cqw font size when needed so the recognized text fits
// inside its plate box even when page scripts do not run (OCR-INVOCATION 1.3 Part 1 item J.3).
// The original baseCqw travels alongside in data-ocr-cqw so ocrScript still fits and grows from
// the exact same baseline when scripts are enabled. Mirrors ocr-plates.js fitStaticFontCqw.
func fitStaticFontCqw(text string, boxW, boxH, imgW int, baseCqw float64) float64 {
	if boxW <= 0 || boxH <= 0 || imgW <= 0 || baseCqw <= 0 || strings.TrimSpace(text) == "" {
		return baseCqw
	}
	bw, bh := float64(boxW), float64(boxH)
	basePx := baseCqw * float64(imgW) / 100.0
	if staticPlateFits(text, bw, bh, basePx) {
		return baseCqw
	}
	floorPx := max(4.0, basePx*0.25)
	if floorPx > basePx {
		floorPx = basePx
	}
	lo, hi := floorPx, basePx
	best := floorPx
	for i := 0; i < 16; i++ {
		mid := (lo + hi) / 2
		if staticPlateFits(text, bw, bh, mid) {
			best = mid
			lo = mid
		} else {
			hi = mid
		}
	}
	return best / float64(imgW) * 100.0
}

func staticPlateFits(text string, boxW, boxH, fs float64) bool {
	if fs <= 0 {
		return false
	}
	// .ocr-box carries padding:0.08em 0.28em and line-height:1.1; add conservative slack for
	// Segoe UI / Arial metric differences and container scaling.
	availW := boxW - 0.62*fs
	availH := boxH - 0.20*fs
	lineH := 1.16 * fs
	if availW <= 0 || availH < lineH {
		return false
	}
	spaceW := 0.32 * fs
	lines := 0
	for _, para := range strings.Split(text, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			lines++
			continue
		}
		lines++
		curW := 0.0
		for _, word := range words {
			ww := estimateWordWidth(word, fs)
			if ww > availW {
				return false
			}
			if curW == 0 {
				curW = ww
			} else if curW+spaceW+ww <= availW {
				curW += spaceW + ww
			} else {
				lines++
				curW = ww
			}
		}
	}
	return float64(lines)*lineH <= availH
}

func estimateWordWidth(word string, fs float64) float64 {
	total := 0.0
	for _, r := range word {
		total += estimateRuneEm(r) * fs
	}
	return total
}

func estimateRuneEm(r rune) float64 {
	switch {
	case r == ' ':
		return 0.32
	case strings.ContainsRune("ilI1jtfr.,:;!|'\"()[]", r):
		return 0.40
	case strings.ContainsRune("WMmw@%&ЖШЩЮФЫжшщюфы", r):
		return 0.98
	case (r >= 0x2E80 && r <= 0x9FFF) || (r >= 0xAC00 && r <= 0xD7AF) || (r >= 0xF900 && r <= 0xFAFF) || (r >= 0xFF00 && r <= 0xFFEF):
		return 1.05
	case unicode.IsUpper(r) || (r >= '0' && r <= '9') || r == '#' || r == '$' || r == '?':
		return 0.76
	default:
		return 0.62
	}
}

func pct(v, total int) float64 {
	if total <= 0 {
		return 0
	}
	return float64(v) / float64(total) * 100
}

// ---- Adaptive plate colours ------------------------------------------------
// decodeImage decodes an image file for colour sampling; nil on any failure (plates then
// keep the default white/dark CSS). nil too for an image whose header declares more than the
// pixel budget (internal/limits): every in-process pass is best-effort and keeps its default
// without the picture, while one such image decoded in full can exhaust the 386 build.
func decodeImage(path string) image.Image {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || limits.CheckPixels(int64(cfg.Width), int64(cfg.Height)) != nil {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	im, _, err := image.Decode(f)
	if err != nil {
		return nil
	}
	return im
}

// blockColors samples the source image so a plate can borrow the block's background
// ("paper") and text ("ink") colours - the overlay then blends into the document instead
// of being a white patch. bg is the median colour over the whole block (text is the
// minority); ink is the median of the pixels that stand out from bg within the FIRST line
// (real text lives there, not figures lower in a merged block - "the colour of the
// original's first letter"), with a near-black/near-white fallback that guarantees
// contrast. ok=false leaves the CSS default. Mirrors the extension's ocr-overlay.js
// blockColors (see docs/PARITY.md - keep the two in sync). Sampling both from the image, as
// medians rather than means, is OCR-OVERLAY rule 8: a constant white plate with black text is a
// defect, not a simplification.
func blockColors(img image.Image, b Block) (bg, ink string, ok bool) {
	bnds := img.Bounds()
	x0 := clampInt(b.X0, bnds.Min.X, bnds.Max.X)
	y0 := clampInt(b.Y0, bnds.Min.Y, bnds.Max.Y)
	x1 := clampInt(b.X1, bnds.Min.X, bnds.Max.X)
	y1 := clampInt(b.Y1, bnds.Min.Y, bnds.Max.Y)
	if x1-x0 < 2 || y1-y0 < 2 {
		return "", "", false
	}
	ar, ag, ab := samplePixels(img, x0, y0, x1, y1)
	if len(ar) == 0 {
		return "", "", false
	}
	bgR, bgG, bgB := medianOf(ar), medianOf(ag), medianOf(ab)

	lh := b.LineH
	if lh < 1 {
		lh = y1 - y0
	}
	yFirst := y0 + int(float64(lh)*inkStripLines)
	if yFirst > y1 {
		yFirst = y1
	}
	fr, fg, fb := samplePixels(img, x0, y0, x1, yFirst)
	var ir, ig, ib []int
	for i := range fr {
		if absInt(fr[i]-bgR)+absInt(fg[i]-bgG)+absInt(fb[i]-bgB) > inkDeviationMin {
			ir = append(ir, fr[i])
			ig = append(ig, fg[i])
			ib = append(ib, fb[i])
		}
	}
	c := len(ir)
	minInk := max(len(fr)*inkMinPerMille/1000, inkMinSamples)
	var inkR, inkG, inkB int
	if c >= minInk {
		// Median, not mean, and for the same reason the background is a median: a glyph's edge is
		// a ramp of antialiased pixels running from the ink to the paper, and the deviation test
		// admits most of that ramp. Averaging it drags the answer toward the paper - measured on a
		// screenshot caption whose lettering is rgb(17,17,17) on rgb(253,253,253), the mean
		// returned rgb(61,61,61) while the median of the same pixels returns rgb(7,7,7). The
		// difference is visible: the plate's text reads as grey next to black source lettering.
		inkR, inkG, inkB = medianOf(ir), medianOf(ig), medianOf(ib)
		// Which of the two colours is the paper is decided by what surrounds the block, not by
		// which of them covers more of it. The median above assumes the text is the minority of
		// its own box - true of body text in a balloon, false of heavy display capitals, whose
		// strokes cover more of a tight box than the paper between them does. Measured on the
		// reported poster (DEV/research/ocr_display_lettering_2026-08-12.md): the plate over
		// МОЖЕМ came out as cream lettering on a near-black ground, the exact inverse of the
		// poster. What is outside a text box is paper in both cases - a balloon's interior
		// around its lines, a poster's ground around its word - so the ring just outside the
		// block is what says which way round the pair goes.
		if ringNearerInk(img, x0, y0, x1, y1, lh, bgR, bgG, bgB, inkR, inkG, inkB) {
			bgR, bgG, bgB, inkR, inkG, inkB = inkR, inkG, inkB, bgR, bgG, bgB
		}
	} else {
		inkR, inkG, inkB = fallbackInk(bgR, bgG, bgB)
	}
	if absInt(luma(inkR, inkG, inkB)-luma(bgR, bgG, bgB)) < plateMinContrast {
		inkR, inkG, inkB = fallbackInk(bgR, bgG, bgB)
	}
	return fmt.Sprintf("rgb(%d,%d,%d)", bgR, bgG, bgB),
		fmt.Sprintf("rgb(%d,%d,%d)", inkR, inkG, inkB), true
}

// ringNearerInk reports whether the band just outside the block sits nearer the ink colour than
// the paper colour - which means the two were assigned the wrong way round.
//
// The band is a third of a line on each side, so it is the text's own surroundings rather than the
// next thing on the page, and it is read outside the box rather than inside it: a box drawn tightly
// around display capitals has their strokes on its own edges, so an inside ring would answer with
// the ink it is supposed to be judging. `lh` is the raw line height, not the 1.3-line strip the ink
// is sampled in. A band that falls entirely off the image (a block against the edge) leaves too few
// samples to decide and the caller keeps what it had.
func ringNearerInk(img image.Image, x0, y0, x1, y1, lh, bgR, bgG, bgB, inkR, inkG, inkB int) bool {
	pad := max(lh/ringPadDivisor, ringMinPad)
	bnds := img.Bounds()
	ox0 := clampInt(x0-pad, bnds.Min.X, bnds.Max.X)
	oy0 := clampInt(y0-pad, bnds.Min.Y, bnds.Max.Y)
	ox1 := clampInt(x1+pad, bnds.Min.X, bnds.Max.X)
	oy1 := clampInt(y1+pad, bnds.Min.Y, bnds.Max.Y)

	nearInk, nearBg := 0, 0
	count := func(sx0, sy0, sx1, sy1 int) {
		if sx1-sx0 < 1 || sy1-sy0 < 1 {
			return
		}
		rs, gs, bs := samplePixels(img, sx0, sy0, sx1, sy1)
		for i := range rs {
			dBg := absInt(rs[i]-bgR) + absInt(gs[i]-bgG) + absInt(bs[i]-bgB)
			dInk := absInt(rs[i]-inkR) + absInt(gs[i]-inkG) + absInt(bs[i]-inkB)
			if dInk < dBg {
				nearInk++
			} else if dBg < dInk {
				nearBg++
			}
		}
	}
	count(ox0, oy0, ox1, y0) // above
	count(ox0, y1, ox1, oy1) // below
	count(ox0, y0, x0, y1)   // left
	count(x1, y0, ox1, y1)   // right
	if nearInk+nearBg < ringMinSamples {
		return false
	}
	return nearInk > nearBg
}

// ringMinSamples is how many pixels the surrounding band must contribute before it is allowed to
// swap the pair. Small enough that a block against one edge of the image still decides on the
// three bands it has, large enough that a sliver is not a vote.
// OCR-OVERLAY rule 13: policy - votes needed before paper and ink may be swapped (OCR-PIPELINE
// 3.3).
const ringMinSamples = 40

// Plate colour sampling, shared verbatim with ocr-overlay.js and held equal by
// TestParityOCRPlateColourNumbers. Integer arithmetic on both sides - a truncating division here
// and Math.floor there - because a rounding difference moves a block across a threshold: the
// extension once rounded the ring band where this floors it.
const (
	// OCR-OVERLAY rule 13: policy - OCR-PIPELINE amendment 1.2 D.
	inkDeviationMin = 90 // sum of channel distances from the paper above which a pixel counts as ink
	// OCR-OVERLAY rule 13: policy - OCR-PIPELINE amendment 1.2 D.
	inkStripLines = 1.3 // ink is sampled in the first this-many line heights of the block
	// OCR-OVERLAY rule 13: policy - OCR-PIPELINE amendment 1.2 D.
	inkMinPerMille = 15 // share of that strip, per mille, that must be ink to trust the sample..
	// OCR-OVERLAY rule 13: policy - OCR-PIPELINE amendment 1.2 D.
	inkMinSamples = 6 // ..and never fewer pixels than this
	// OCR-OVERLAY rule 13: policy - OCR-PIPELINE 3.2.
	plateMinContrast = 55 // luma distance under which the fallback ink replaces the sampled one
	// OCR-OVERLAY rule 13: policy - a third of a line (OCR-PIPELINE amendment 1.2 E).
	ringPadDivisor = 3 // the ring band is the line height over this, on each side..
	// OCR-OVERLAY rule 13: policy - OCR-PIPELINE 3.3.
	ringMinPad = 2 // ..and never thinner than this many pixels
	// OCR-OVERLAY rule 13: policy - OCR-PIPELINE amendment 1.2 D.
	fallbackLumaSplit = 140 // paper lighter than this gets the dark fallback ink, else the light one
	// OCR-OVERLAY rule 13: policy - OCR-PIPELINE amendment 1.2 D.
	fallbackDarkInk = 17
	// OCR-OVERLAY rule 13: policy - OCR-PIPELINE amendment 1.2 D.
	fallbackLightInk = 240
)

func fallbackInk(r, g, b int) (int, int, int) {
	if luma(r, g, b) > fallbackLumaSplit {
		return fallbackDarkInk, fallbackDarkInk, fallbackDarkInk
	}
	return fallbackLightInk, fallbackLightInk, fallbackLightInk
}

// samplePixels returns sub-sampled 8-bit R,G,B channels for the rectangle, capped at
// ~6000 samples so large blocks stay cheap. Pixels with alpha under 128 are skipped: mostly
// transparent, they show the page behind the picture, not the picture.
func samplePixels(img image.Image, x0, y0, x1, y1 int) (rs, gs, bs []int) {
	n := (x1 - x0) * (y1 - y0)
	if n <= 0 {
		return nil, nil, nil
	}
	step := n / 6000
	if step < 1 {
		step = 1
	}
	i := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if i%step == 0 {
				cr, cg, cb, ca := img.At(x, y).RGBA()
				if ca>>8 >= 128 {
					rs = append(rs, int(cr>>8))
					gs = append(gs, int(cg>>8))
					bs = append(bs, int(cb>>8))
				}
			}
			i++
		}
	}
	return rs, gs, bs
}

func medianOf(v []int) int {
	if len(v) == 0 {
		return 0
	}
	s := append([]int(nil), v...)
	sort.Ints(s)
	return s[len(s)/2]
}

func luma(r, g, b int) int { return (299*r + 587*g + 114*b) / 1000 }

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// ensureStyle appends the overlay stylesheet to <head> (or <html>/document if there is no
// head), once per document.
func ensureStyle(doc *gohtml.Node) {
	var head, htmlEl *gohtml.Node
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if n.Type == gohtml.ElementNode {
			switch n.DataAtom {
			case atom.Head:
				if head == nil {
					head = n
				}
			case atom.Html:
				if htmlEl == nil {
					htmlEl = n
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	target := head
	if target == nil {
		target = htmlEl
	}
	if target == nil {
		target = doc
	}
	if old := findInjected(doc, atom.Style, "style", ocrCSS); old != nil {
		setText(old, ocrCSS)
		return
	}
	style := &gohtml.Node{Type: gohtml.ElementNode, Data: "style", DataAtom: atom.Style,
		Attr: []gohtml.Attribute{{Key: overlayMarker, Val: "style"}}}
	style.AppendChild(&gohtml.Node{Type: gohtml.TextNode, Data: ocrCSS})
	target.AppendChild(style)
}

// overlayMarker tags the style and script the overlay injects, so a second pass over a page -
// a re-run, or a converted page fed back in as HTML - refreshes them instead of stacking copies.
const overlayMarker = "data-dht-ocr"

// findInjected returns the element an earlier overlay pass injected for role: one carrying the
// marker, or - on a page written before the marker existed - one whose content is exactly body.
func findInjected(doc *gohtml.Node, a atom.Atom, role, body string) *gohtml.Node {
	var found *gohtml.Node
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if found != nil {
			return
		}
		if n.Type == gohtml.ElementNode && n.DataAtom == a {
			if attrVal(n, overlayMarker) == role ||
				(n.FirstChild != nil && n.FirstChild == n.LastChild && n.FirstChild.Data == body) {
				found = n
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found
}

// setText replaces n's children with one text node, bringing an earlier pass's injected style or
// script up to the current version.
func setText(n *gohtml.Node, text string) {
	for c := n.FirstChild; c != nil; c = n.FirstChild {
		n.RemoveChild(c)
	}
	n.AppendChild(&gohtml.Node{Type: gohtml.TextNode, Data: text})
}

// isWrapped reports whether img already sits in an overlay container from an earlier pass;
// wrapping it again would nest a second set of plates over the first.
func isWrapped(img *gohtml.Node) bool {
	p := img.Parent
	if p == nil || p.Type != gohtml.ElementNode {
		return false
	}
	return slices.Contains(strings.Fields(attrVal(p, "class")), "ocr-fig")
}

// ensureScript appends the plate re-fit script (ocrScript) to <body> - or <html>/document if there
// is no body - once per document. script/style are raw-text elements in html.Render, so the JS is
// written verbatim (not entity-escaped), the same as ensureStyle's CSS.
func ensureScript(doc *gohtml.Node) {
	var body, htmlEl *gohtml.Node
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if n.Type == gohtml.ElementNode {
			switch n.DataAtom {
			case atom.Body:
				if body == nil {
					body = n
				}
			case atom.Html:
				if htmlEl == nil {
					htmlEl = n
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	target := body
	if target == nil {
		target = htmlEl
	}
	if target == nil {
		target = doc
	}
	if old := findInjected(doc, atom.Script, "script", ocrScript); old != nil {
		setText(old, ocrScript)
		return
	}
	script := &gohtml.Node{Type: gohtml.ElementNode, Data: "script", DataAtom: atom.Script,
		Attr: []gohtml.Attribute{{Key: overlayMarker, Val: "script"}}}
	script.AppendChild(&gohtml.Node{Type: gohtml.TextNode, Data: ocrScript})
	target.AppendChild(script)
}

// fontBasis is the height a plate's font is sized from: the block's type height when it has one,
// else its line height. Mirrors ocr-plates.js fontBasis (docs/PARITY.md).
func fontBasis(b Block) int {
	if b.TypeH > 0 {
		return b.TypeH
	}
	return b.LineH
}
