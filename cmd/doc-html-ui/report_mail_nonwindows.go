//go:build !windows

package main

func composeReportMail(path, recipient, subject, body string) reportMailResult {
	return mailUnavailable
}
func copyReportFile(path string) bool { return false }
func mailHandlerRegistered() bool     { return false }
