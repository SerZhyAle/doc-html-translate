//go:build !windows

package app

import "context"

// watchCancel is a no-op outside Windows: the GUI signals SIGINT to the child process group,
// which signal.NotifyContext(os.Interrupt) already receives.
func watchCancel(parent context.Context) (context.Context, func()) {
	return parent, func() {}
}
