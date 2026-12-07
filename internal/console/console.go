//go:build !windows

// Package console prepares the process terminal for UTF-8 output.
// On non-Windows platforms nothing needs to be done.
package console

// Enable is a no-op outside Windows.
func Enable() {}
