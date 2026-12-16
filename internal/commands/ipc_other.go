//go:build !windows

package commands

import (
	"errors"
	"time"
)

// DefaultMutexName returns the single-instance lock identifier.
func DefaultMutexName() string { return "DocHtmlTranslateSingleInstance" }

// DefaultPipeName returns the local command pipe name.
func DefaultPipeName() string { return "" }

type noopLock struct{}

func (noopLock) Release() {}

// AcquireInstanceLock always acquires on non-Windows where the Windows pipe single-instance is inactive.
func AcquireInstanceLock(_ string) (InstanceLock, bool, error) { return noopLock{}, true, nil }

func mutexExists(_ string) (exists bool, accessDenied bool) { return false, false }

// PipeServer is a no-op stub on non-Windows.
type PipeServer struct{}

// StartPipeServer is a no-op on non-Windows.
func StartPipeServer(_ string, _ func([]byte) ([]byte, func()), _ string) (*PipeServer, error) {
	return &PipeServer{}, nil
}

// Close is a no-op on non-Windows.
func (*PipeServer) Close() {}

func defaultSpawnFirstInstance() (SpawnedProcess, error) {
	return nil, errors.New("launcher cold-start hand-off is only implemented on Windows")
}

func dialAndExchange(_, _ string, req Request, _, _ time.Duration, _ bool, lang string) Response {
	return notRunningResponse(req.RequestID, req.Command, lang)
}

func dialColdAndExchange(_, _ string, req Request, _ time.Time, _ bool, lang string, _ SpawnedProcess) Response {
	return errorResponse(req.RequestID, req.Command, lang)
}
