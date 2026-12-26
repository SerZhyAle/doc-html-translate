// Package pdfium wraps github.com/klippa-app/go-pdfium/webassembly on the
// existing wazero runtime with zero native DLLs, CGO_ENABLED=0 compatibility,
// strict pixel budgets, and deterministic context-cancellation cleanup.
package pdfium

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

	gpdfium "github.com/klippa-app/go-pdfium"
	pdfiumerrors "github.com/klippa-app/go-pdfium/errors"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

// ErrRuntimeClosed is returned when an operation is attempted on a closed Runtime.
var ErrRuntimeClosed = errors.New("pdfium: runtime is closed")

// Runtime owns a compiled PDFium WebAssembly module and its worker pool.
type Runtime struct {
	pool      gpdfium.Pool
	closeOnce sync.Once
	closeErr  error
	closed    atomic.Bool
}

var (
	defaultRuntimeMu sync.Mutex
	defaultRT        *Runtime
)

// NewRuntime compiles the embedded PDFium WebAssembly module into a new Runtime
// with no host filesystem mounts and fresh worker instances per document.
func NewRuntime(ctx context.Context) (*Runtime, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// CoreFeaturesExceptionHandling is required by the bundled pdfium.wasm
	// (setjmp/longjmp lowered to Wasm EH). WithCloseOnContextDone lets
	// inst.Kill interrupt in-flight Wasm execution on context cancellation.
	rtCfg := wazero.NewRuntimeConfig().
		WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).
		WithCloseOnContextDone(true)

	maxTotal := max(2, runtime.NumCPU())

	pool, err := webassembly.Init(webassembly.Config{
		Context:       ctx,
		MinIdle:       0,
		MaxIdle:       1,
		MaxTotal:      maxTotal,
		ReuseWorkers:  false,
		FSConfig:      wazero.NewFSConfig(),
		Stdout:        io.Discard,
		Stderr:        io.Discard,
		RuntimeConfig: rtCfg,
	})
	if err != nil {
		return nil, fmt.Errorf("pdfium: init webassembly runtime: %w", err)
	}
	return &Runtime{pool: pool}, nil
}

// Close releases the underlying worker pool and compiled WebAssembly runtime.
// It is safe to call more than once.
func (r *Runtime) Close() error {
	r.closeOnce.Do(func() {
		r.closed.Store(true)
		if r.pool != nil {
			r.closeErr = r.pool.Close()
		}
	})
	return r.closeErr
}

func defaultRuntime() (*Runtime, error) {
	defaultRuntimeMu.Lock()
	defer defaultRuntimeMu.Unlock()
	if defaultRT != nil && !defaultRT.closed.Load() {
		return defaultRT, nil
	}
	rt, err := NewRuntime(context.Background())
	if err != nil {
		return nil, err
	}
	defaultRT = rt
	return rt, nil
}

// OpenFile opens a PDF from path using the shared process-wide Runtime.
func OpenFile(ctx context.Context, path string) (*Document, error) {
	rt, err := defaultRuntime()
	if err != nil {
		return nil, err
	}
	return rt.OpenFile(ctx, path)
}

// OpenBytes opens a PDF from raw bytes using the shared process-wide Runtime.
func OpenBytes(ctx context.Context, data []byte) (*Document, error) {
	rt, err := defaultRuntime()
	if err != nil {
		return nil, err
	}
	return rt.OpenBytes(ctx, data)
}

// OpenFile opens a PDF file via FPDF_LoadCustomDocument so Windows drive paths
// are never passed into WASI.
func (r *Runtime) OpenFile(ctx context.Context, path string) (*Document, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.closed.Load() {
		return nil, ErrRuntimeClosed
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("pdfium: open file: %w", err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("pdfium: stat file: %w", err)
	}
	if fi.IsDir() {
		_ = f.Close()
		return nil, fmt.Errorf("pdfium: path is a directory: %s", path)
	}
	if fi.Size() <= 0 {
		_ = f.Close()
		return nil, errors.New("pdfium: empty PDF file")
	}

	return r.openDocument(ctx, &requests.OpenDocument{
		FileReader:     f,
		FileReaderSize: fi.Size(),
	}, f)
}

// OpenBytes opens a PDF document from an in-memory byte slice.
func (r *Runtime) OpenBytes(ctx context.Context, data []byte) (*Document, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.closed.Load() {
		return nil, ErrRuntimeClosed
	}
	if len(data) == 0 {
		return nil, errors.New("pdfium: empty PDF data")
	}

	return r.openDocument(ctx, &requests.OpenDocument{
		File: &data,
	}, nil)
}

func (r *Runtime) openDocument(ctx context.Context, req *requests.OpenDocument, ownedFile *os.File) (*Document, error) {
	if r.closed.Load() {
		if ownedFile != nil {
			_ = ownedFile.Close()
		}
		return nil, ErrRuntimeClosed
	}

	inst, err := r.pool.GetInstanceWithContext(ctx)
	if err != nil {
		if ownedFile != nil {
			_ = ownedFile.Close()
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("pdfium: borrow instance: %w", err)
	}

	d := &Document{
		inst: inst,
		file: ownedFile,
		ctx:  ctx,
	}
	// Only register AfterFunc on cancelable contexts: context.Background()
	// has a nil Done channel and AfterFunc returns stop()==false without ever
	// running the callback, which would deadlock waiting on killDone.
	if ctx.Done() != nil {
		d.killDone = make(chan struct{})
		d.stopWatch = context.AfterFunc(ctx, func() {
			defer close(d.killDone)
			d.killed.Store(true)
			_ = inst.Kill()
		})
	}

	resp, err := inst.OpenDocument(req)
	if errors.Is(err, pdfiumerrors.ErrPassword) && req.Password == nil && ctx.Err() == nil {
		if ownedFile != nil {
			_, _ = ownedFile.Seek(0, io.SeekStart)
		}
		empty := ""
		req.Password = &empty
		resp, err = inst.OpenDocument(req)
	}
	if err != nil {
		_ = d.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("pdfium: open document: %w", err)
	}

	d.doc = resp.Document
	return d, nil
}
