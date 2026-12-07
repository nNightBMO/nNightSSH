// nssh — nNightSSH: an SSH connection manager (CLI + TUI).
package main

import (
	"fmt"
	"os"

	"nssh/internal/cli"
	"nssh/internal/console"
)

// version is linked at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	console.Enable()
	if err := cli.Execute(version); err != nil {
		fmt.Fprintln(os.Stderr, "nssh: "+err.Error())
		os.Exit(1)
	}
}
