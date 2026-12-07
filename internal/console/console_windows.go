//go:build windows

// Package console prepares the process terminal for UTF-8 output.
// Without this, non-ASCII paths and output render as mojibake in cmd/pwsh.
package console

import "golang.org/x/sys/windows"

// Enable switches the Windows console to UTF-8 (code page 65001) for both
// input and output.
func Enable() {
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	setCP := kernel32.NewProc("SetConsoleCP")
	setOutCP := kernel32.NewProc("SetConsoleOutputCP")
	const utf8 = 65001
	// Errors are ignored: the calls fail harmlessly when stdin/stdout is a pipe.
	_, _, _ = setCP.Call(utf8)
	_, _, _ = setOutCP.Call(utf8)
}
