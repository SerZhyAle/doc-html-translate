package events

import (
	"context"
	"errors"
	"os"
	"time"
)

// ErrStopRequested is the cancellation cause of a run whose caller created its stop file. The pipeline reads it
// with context.Cause to tell a requested stop (partial output removed, exit 16) from Ctrl+C.
var ErrStopRequested = errors.New("stop requested by the caller's stop file")

// StopPoll is how often the stop file is looked for; CLI-EVENT-STREAM rule 15 asks for detection within 250 ms.
const StopPoll = 200 * time.Millisecond

// WatchStop cancels the returned context with ErrStopRequested once path exists. Only presence counts: the
// content is never read (rule 14). An empty path returns parent unchanged. The returned func ends the watch.
func WatchStop(parent context.Context, path string) (context.Context, func()) {
	if path == "" {
		return parent, func() {}
	}
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		t := time.NewTicker(StopPoll)
		defer t.Stop()
		for {
			if _, err := os.Stat(path); err == nil {
				cancel(ErrStopRequested)
				return
			}
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return ctx, func() {
		close(done)
		<-exited
		cancel(nil)
	}
}

// Stopped reports whether ctx ended because the caller's stop file appeared.
func Stopped(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), ErrStopRequested)
}
