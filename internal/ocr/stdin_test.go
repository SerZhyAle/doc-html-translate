package ocr

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"doc-html-translate/internal/procrun"
)

func TestOCRWorkersForBounded(t *testing.T) {
	cases := []struct {
		cpus int
		want int
	}{
		{0, 1},
		{1, 1},
		{2, 1},
		{4, 2},
		{8, 4},
		{12, 6},
		{16, 6},
		{20, 6},
		{64, 6},
	}
	for _, c := range cases {
		if got := ocrWorkersFor(c.cpus); got != c.want {
			t.Errorf("ocrWorkersFor(%d) = %d, want %d", c.cpus, got, c.want)
		}
	}
}

func TestEncodeOCRPNGPreservesGreyAndRGBA(t *testing.T) {
	grey := image.NewGray(image.Rect(0, 0, 16, 12))
	grey.SetGray(5, 6, color.Gray{Y: 142})
	b, err := encodeOCRPNG(grey)
	if err != nil {
		t.Fatalf("encodeOCRPNG(grey): %v", err)
	}
	im, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("decode grey PNG: %v", err)
	}
	g, ok := im.(*image.Gray)
	if !ok {
		t.Fatalf("decoded type = %T, want *image.Gray", im)
	}
	if got := g.GrayAt(5, 6).Y; got != 142 {
		t.Errorf("grey pixel = %d, want 142", got)
	}

	rgba := image.NewRGBA(image.Rect(0, 0, 10, 8))
	rgba.SetRGBA(3, 4, color.RGBA{R: 12, G: 34, B: 56, A: 255})
	b2, err := encodeOCRPNG(rgba)
	if err != nil {
		t.Fatalf("encodeOCRPNG(rgba): %v", err)
	}
	im2, err := png.Decode(bytes.NewReader(b2))
	if err != nil {
		t.Fatalf("decode rgba PNG: %v", err)
	}
	r, gr, bl, _ := im2.At(3, 4).RGBA()
	if uint8(r>>8) != 12 || uint8(gr>>8) != 34 || uint8(bl>>8) != 56 {
		t.Errorf("rgba pixel = (%d,%d,%d), want (12,34,56)", r>>8, gr>>8, bl>>8)
	}
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("staging dir %s is not empty; temp files were created: %v", dir, names)
	}
}

func TestPrepareForOCRUsesZeroTempFiles(t *testing.T) {
	stageDir := t.TempDir()
	useStagingRoot(t, []string{stageDir}, unchanged)

	// 1. Low-DPI image (triggers upscale): must stage in memory via stdin with zero temp files.
	lowDPI := tempImageFile(t, 480, 640)
	frame, scale, _, cleanup := prepareForOCR(lowDPI)
	defer cleanup()
	if scale != ocrUpscaleFactor || frame.path != "stdin" || len(frame.payload) == 0 {
		t.Fatalf("low-DPI prepareForOCR: scale=%d path=%q payload=%d", scale, frame.path, len(frame.payload))
	}
	assertEmptyDir(t, stageDir)

	// 2. EXIF-rotated image: must stage in memory via stdin with zero temp files.
	rotPath := filepath.Join(t.TempDir(), "rot.jpg")
	if err := os.WriteFile(rotPath, exifJPEG(t, image.NewRGBA(image.Rect(0, 0, 40, 20)), orientRotate90), 0o644); err != nil {
		t.Fatal(err)
	}
	frameRot, _, _, cleanupRot := prepareForOCR(rotPath)
	defer cleanupRot()
	if frameRot.path != "stdin" || len(frameRot.payload) == 0 {
		t.Fatalf("EXIF prepareForOCR: path=%q payload=%d", frameRot.path, len(frameRot.payload))
	}
	assertEmptyDir(t, stageDir)

	// 3. Non-ASCII mid-DPI path (no upscale): must use either an 8.3 short ASCII path or stdin
	// streaming, creating zero temp files in the staging directory.
	cyrDir := nonASCIIDir(t, t.TempDir())
	cyrImg := filepath.Join(cyrDir, "страница.png")
	writePNGFile(t, cyrImg, image.NewGray(image.Rect(0, 0, 2200, 1600)))
	frameCyr, scaleCyr, _, cleanupCyr := prepareForOCR(cyrImg)
	defer cleanupCyr()
	if scaleCyr != 1 || frameCyr.srcPath != cyrImg || frameCyr.payload != nil {
		t.Fatalf("non-ASCII prepareForOCR: scale=%d path=%q srcPath=%q payload=%d", scaleCyr, frameCyr.path, frameCyr.srcPath, len(frameCyr.payload))
	}
	if safe, ok := asciiForm(cyrImg, shortPath); ok {
		if frameCyr.path != safe {
			t.Errorf("non-ASCII with 8.3 alias: path=%q, want %q", frameCyr.path, safe)
		}
	} else if frameCyr.path != "stdin" {
		t.Errorf("non-ASCII without 8.3 alias: path=%q, want stdin", frameCyr.path)
	}
	assertEmptyDir(t, stageDir)
}

func TestRecognizeRunsRescueAndGreySweepWithZeroTempFiles(t *testing.T) {
	stageDir := t.TempDir()
	useStagingRoot(t, []string{stageDir}, unchanged)

	// Stub execTesseract to verify every pass receives stdin + decodable PNG and creates 0 files.
	saved := execTesseract
	t.Cleanup(func() { execTesseract = saved })

	const emptyTSV = "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n" +
		"1\t1\t0\t0\t0\t0\t0\t0\t960\t1280\t-1\t\n"
	const unreadTSV = "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n" +
		"1\t1\t0\t0\t0\t0\t0\t0\t960\t1280\t-1\t\n" +
		"4\t1\t1\t1\t1\t0\t20\t20\t200\t40\t-1\t\n" +
		"5\t1\t1\t1\t1\t1\t20\t20\t200\t40\t95\tHello\n" +
		"4\t1\t2\t1\t1\t0\t20\t200\t200\t40\t-1\t\n"

	// Subcase A: primary pass returns 0 blocks -> triggers greyRescue (3 rungs).
	calls := 0
	execTesseract = func(_ context.Context, _ procrun.Budget, _, _ string, stdinData []byte, args []string) (procrun.Result, error) {
		calls++
		if len(args) == 0 || args[0] != "stdin" {
			t.Errorf("call %d: args[0] = %v, want stdin", calls, args)
		}
		if len(stdinData) == 0 {
			t.Errorf("call %d: empty stdinData", calls)
		} else if im, err := png.Decode(bytes.NewReader(stdinData)); err != nil {
			t.Errorf("call %d: stdinData is not valid PNG: %v", calls, err)
		} else if calls >= 2 {
			if _, isGray := im.(*image.Gray); !isGray {
				t.Errorf("call %d (greyRescue): decoded %T, want *image.Gray", calls, im)
			}
		}
		assertEmptyDir(t, stageDir)
		return procrun.Result{Stdout: []byte(emptyTSV)}, nil
	}
	imgPath := tempImageFile(t, 480, 640)
	if _, err := Recognize(context.Background(), "fake-tesseract", imgPath, "eng", ""); err != nil {
		t.Fatalf("Recognize (rescue path): %v", err)
	}
	if calls < 4 {
		t.Errorf("expected primary + 3 greyRescue calls (>=4), got %d", calls)
	}
	assertEmptyDir(t, stageDir)

	// Subcase B: primary pass returns a block plus an unread region -> triggers greySweep.
	sweepCalls := 0
	execTesseract = func(_ context.Context, _ procrun.Budget, _, _ string, stdinData []byte, args []string) (procrun.Result, error) {
		sweepCalls++
		if len(args) == 0 || args[0] != "stdin" {
			t.Errorf("sweep call %d: args[0] = %v, want stdin", sweepCalls, args)
		}
		if len(stdinData) == 0 {
			t.Errorf("sweep call %d: empty stdinData", sweepCalls)
		}
		assertEmptyDir(t, stageDir)
		if sweepCalls == 1 {
			return procrun.Result{Stdout: []byte(unreadTSV)}, nil
		}
		return procrun.Result{Stdout: []byte(emptyTSV)}, nil
	}
	if _, err := Recognize(context.Background(), "fake-tesseract", imgPath, "eng", ""); err != nil {
		t.Fatalf("Recognize (greySweep path): %v", err)
	}
	if sweepCalls != 2 {
		t.Errorf("expected primary + greySweep (2 calls), got %d", sweepCalls)
	}
	assertEmptyDir(t, stageDir)
}

func TestRecognizeStdinMatchesFileWithInstalledTesseract(t *testing.T) {
	bin, err := Locate()
	if err != nil {
		t.Skipf("tesseract not installed: %v", err)
	}
	img := image.NewGray(image.Rect(0, 0, 200, 80))
	for y := range 80 {
		for x := range 200 {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	pngBytes, err := encodeOCRPNG(img)
	if err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(t.TempDir(), "blank.png")
	if err := os.WriteFile(filePath, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	resFile, err := runTesseractInput(ctx, procrun.Tesseract, bin, filePath, nil, tesseractArgs(filePath, "eng", "", 150, thresholdEngineDefault, ocrPageSegMode))
	if err != nil {
		t.Fatalf("file pass failed: %v", err)
	}
	resStdin, err := runTesseractInput(ctx, procrun.Tesseract, bin, "", pngBytes, tesseractArgs("stdin", "eng", "", 150, thresholdEngineDefault, ocrPageSegMode))
	if err != nil {
		t.Fatalf("stdin pass failed: %v", err)
	}
	if !bytes.Equal(resFile.Stdout, resStdin.Stdout) {
		t.Errorf("stdin TSV differs from file TSV:\nfile:  %q\nstdin: %q", resFile.Stdout, resStdin.Stdout)
	}
}
