package ocr

import (
	"image"
	"regexp"
	"strconv"
	"strings"
	"testing"

	gohtml "golang.org/x/net/html"
)

// Chrome returns a percentage min-height unresolved, and plates carry exactly that
// (percentStyle), so a fit that only parseFloat()s it pins the box to N px instead of N% of the
// figure - past the bottom of a figure under 100 px. The structural check below is the Go-side
// guard; the rendered behaviour is covered by tools/ocrlab/runner's phone-figure browser test.
func TestOcrScriptResolvesPercentMinHeightAgainstFigure(t *testing.T) {
	for _, want := range []string{
		`/%$/.test(mh)`,
		`parseFloat(mh)/100*b.parentNode.getBoundingClientRect().height`,
		`:(parseFloat(mh)||0)`,
	} {
		if !strings.Contains(ocrScript, want) {
			t.Errorf("ocrScript lost %q: a percentage min-height must resolve against the figure height", want)
		}
	}
	if strings.Contains(ocrScript, `parseFloat(getComputedStyle(b).minHeight)`) {
		t.Error("ocrScript reads the computed min-height with a bare parseFloat again")
	}
}

func TestStaticFontFitShrinksTightPlatesAndPreservesBaseCqw(t *testing.T) {
	// Narrow box with wide uppercase lettering (like Nyoka's TREACHEROUS) must shrink static font-size
	// below baseCqw while recording the original baseCqw in data-ocr-cqw.
	tight := Block{Text: "TREACHEROUS", X0: 594, Y0: 570, X1: 715, Y1: 598, LineH: 23, TypeH: 23}
	loose := Block{Text: "OK", X0: 100, Y0: 100, X1: 400, Y1: 200, LineH: 24, TypeH: 24}

	doc, err := gohtml.Parse(strings.NewReader(`<html><head></head><body><img src="p.png"></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	imgs := collectImgs(doc)
	if len(imgs) != 1 {
		t.Fatalf("imgs=%d", len(imgs))
	}
	wrapImage(imgs[0], Result{Width: 800, Height: 1091, Blocks: []Block{tight, loose}}, image.NewRGBA(image.Rect(0, 0, 800, 1091)))

	var boxes []*gohtml.Node
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if n.Type == gohtml.ElementNode && strings.Contains(" "+attrVal(n, "class")+" ", " ocr-box ") {
			boxes = append(boxes, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if len(boxes) != 2 {
		t.Fatalf("boxes=%d, want 2", len(boxes))
	}

	fsRe := regexp.MustCompile(`font-size:([0-9.]+)cqw`)
	parseFS := func(n *gohtml.Node) float64 {
		m := fsRe.FindStringSubmatch(attrVal(n, "style"))
		if m == nil {
			t.Fatalf("missing font-size in %q", attrVal(n, "style"))
		}
		v, _ := strconv.ParseFloat(m[1], 64)
		return v
	}

	tightBase, _ := strconv.ParseFloat(attrVal(boxes[0], "data-ocr-cqw"), 64)
	tightStatic := parseFS(boxes[0])
	if tightBase <= 0 || tightStatic >= tightBase {
		t.Fatalf("tight plate should shrink static font below base: static=%v base=%v", tightStatic, tightBase)
	}

	looseBase, _ := strconv.ParseFloat(attrVal(boxes[1], "data-ocr-cqw"), 64)
	looseStatic := parseFS(boxes[1])
	if looseBase <= 0 || looseStatic != looseBase {
		t.Fatalf("loose plate should keep base font size: static=%v base=%v", looseStatic, looseBase)
	}
}

func TestOcrBoxWrapsTextInInlineSpan(t *testing.T) {
	doc, err := gohtml.Parse(strings.NewReader(`<html><head></head><body><img src="p.png"></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	imgs := collectImgs(doc)
	if len(imgs) != 1 {
		t.Fatalf("imgs=%d", len(imgs))
	}
	wrapImage(imgs[0], Result{
		Width:  800,
		Height: 1000,
		Blocks: []Block{{Text: "HARROW MUST BE WAITING", X0: 100, Y0: 100, X1: 400, Y1: 200, LineH: 24, TypeH: 24}},
	}, nil)

	var box *gohtml.Node
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if n.Type == gohtml.ElementNode && strings.Contains(" "+attrVal(n, "class")+" ", " ocr-box ") {
			box = n
			return
		}
		for c := n.FirstChild; c != nil && box == nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if box == nil {
		t.Fatal("missing .ocr-box")
	}
	child := box.FirstChild
	if child == nil || child != box.LastChild || child.Type != gohtml.ElementNode || child.Data != "span" || attrVal(child, "class") != "ocr-text" {
		t.Fatalf(".ocr-box must wrap plate text in a single <span class=\"ocr-text\">, got child=%+v", child)
	}
	if child.FirstChild == nil || child.FirstChild.Type != gohtml.TextNode || child.FirstChild.Data != "HARROW MUST BE WAITING" {
		t.Fatalf(".ocr-text child mismatch: %+v", child.FirstChild)
	}
}
