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

// maxCompileWorkers caps how many goroutines compile the engine when it is not in the cache. Every
// worker adds to the peak memory of that run; more than two added memory and no measurable speed.
const maxCompileWorkers = 2

// Runtime owns a compiled PDFium WebAssembly module and its worker pool.
type Runtime struct {
	pool  gpdfium.Pool
	cache wazero.CompilationCache // nil when the engine cache is not used
	// guarded engines can be interrupted while a call runs. The guard costs a goroutine per call,
	// which is most of the time of a call as short as "box of character i"; see TextReader for the
	// one place that uses an engine without it, and why that is safe there.
	guarded   bool
	closeOnce sync.Once
	closeErr  error
	closed    atomic.Bool
}

// sharedRuntime is one process-wide engine, created on first use.
type sharedRuntime struct {
	mu      sync.Mutex
	rt      *Runtime
	guarded bool
}

var (
	guardedShared = &sharedRuntime{guarded: true}
	fastShared    = &sharedRuntime{}
)

// NewRuntime compiles the embedded PDFium WebAssembly module into a new interruptible Runtime
// with no host filesystem mounts and fresh worker instances per document.
func NewRuntime(ctx context.Context) (*Runtime, error) {
	return newRuntime(ctx, true)
}

func newRuntime(ctx context.Context, guarded bool) (*Runtime, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cache, dir := openEngineCache()
	pool, err := initPool(ctx, guarded, cache)
	if err != nil && cache != nil && ctx.Err() == nil {
		// A cache that cannot be read or written must cost time, never the conversion.
		_ = cache.Close(context.Background())
		cache = nil
		discardEngineCache(dir)
		pool, err = initPool(ctx, guarded, nil)
	}
	if err != nil {
		if cache != nil {
			_ = cache.Close(context.Background())
		}
		return nil, fmt.Errorf("pdfium: init webassembly runtime: %w", err)
	}
	if cache != nil && sealEngineCache(dir) {
		// A compilation just happened and left a few hundred MB of garbage: give it back before
		// the next engine is compiled on top of it.
		runtime.GC()
	}
	return &Runtime{pool: pool, cache: cache, guarded: guarded}, nil
}

// initPool compiles the engine (or takes it from cache) and starts its worker pool. A panic while
// reading a damaged cache file is an error here, so the caller can go on without the cache.
func initPool(ctx context.Context, guarded bool, cache wazero.CompilationCache) (pool gpdfium.Pool, err error) {
	defer func() {
		if r := recover(); r != nil {
			pool, err = nil, fmt.Errorf("panic: %v", r)
		}
	}()

	// CoreFeaturesExceptionHandling is required by the bundled pdfium.wasm
	// (setjmp/longjmp lowered to Wasm EH). WithCloseOnContextDone lets
	// inst.Kill interrupt in-flight Wasm execution on context cancellation.
	rtCfg := wazero.NewRuntimeConfig().
		WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).
		WithCloseOnContextDone(guarded)
	if cache != nil {
		rtCfg = rtCfg.WithCompilationCache(cache)
	}

	maxTotal := max(2, runtime.NumCPU())

	return webassembly.Init(webassembly.Config{
		Context:       experimental.WithCompilationWorkers(ctx, min(runtime.NumCPU(), maxCompileWorkers)),
		MinIdle:       0,
		MaxIdle:       1,
		MaxTotal:      maxTotal,
		ReuseWorkers:  false,
		FSConfig:      wazero.NewFSConfig(),
		Stdout:        io.Discard,
		Stderr:        io.Discard,
		RuntimeConfig: rtCfg,
	})
}

// Close releases the underlying worker pool and compiled WebAssembly runtime.
// It is safe to call more than once.
func (r *Runtime) Close() error {
	r.closeOnce.Do(func() {
		r.closed.Store(true)
		if r.pool != nil {
			r.closeErr = r.pool.Close()
		}
		if r.cache != nil {
			r.closeErr = errors.Join(r.closeErr, r.cache.Close(context.Background()))
		}
	})
	return r.closeErr
}

func (s *sharedRuntime) get() (*Runtime, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rt != nil && !s.rt.closed.Load() {
		return s.rt, nil
	}
	rt, err := newRuntime(context.Background(), s.guarded)
	if err != nil {
		return nil, err
	}
	s.rt = rt
	return rt, nil
}

// OpenFile opens a PDF from path using the shared process-wide Runtime.
func OpenFile(ctx context.Context, path string) (*Document, error) {
	rt, err := guardedShared.get()
	if err != nil {
		return nil, err
	}
	return rt.OpenFile(ctx, path)
}

// OpenBytes opens a PDF from raw bytes using the shared process-wide Runtime.
func OpenBytes(ctx context.Context, data []byte) (*Document, error) {
	rt, err := guardedShared.get()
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
	// running the callback, which would deadlock waiting on killDone. An unguarded engine is
	// never killed: nothing would interrupt the running call, and closing the module under it is
	// not safe. Its document sees the cancellation at the next call instead (checkReadyLocked).
	if r.guarded && ctx.Done() != nil {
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
