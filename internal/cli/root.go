// Package cli implements the nssh command line on cobra. The root command
// opens the TUI; subcommands cover inventory, keys, history, snippets and
// quick connects.
package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"nssh/internal/ops"
	"nssh/internal/ssh"
	"nssh/internal/tui"
)

// Execute runs the CLI with the build-time version string.
func Execute(version string) error {
	// Hidden askpass helper: ssh-add has no -P flag, so an agent load of an
	// encrypted key is handed the passphrase through SSH_ASKPASS pointing
	// back at this binary (see internal/ssh.agentAddAskpass). Nothing else
	// may be printed here — the output becomes the passphrase.
	if pass, ok := os.LookupEnv(ssh.AskpassEnv); ok && pass != "" {
		fmt.Print(pass)
		return nil
	}
	return newRootCmd(version).Execute()
}

func newRootCmd(version string) *cobra.Command {
	root := &cobra.Command{
		Use:   "nssh",
		Short: "nNightSSH — comfortable SSH connection manager",
		Long: `nNightSSH (nssh) stores your SSH hosts, keys, history and prepared
commands, and gives you a TUI plus a fast CLI for connecting.`,
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				// Quick connect: nssh <host> | user@host[:port] [-i key] [-p port]
				return ops.Connect(strings.Join(args, " "), func(s string) {
					fmt.Fprintln(cmd.OutOrStdout(), s)
				})
			}
			return tui.Run(version)
		},
	}
	// Option-like tokens after the target belong to quick connect, not to us.
	root.Flags().SetInterspersed(false)
	root.AddCommand(newVersionCmd(version))
	for _, c := range newHostCmds() {
		root.AddCommand(c)
	}
	root.AddCommand(newExecCmd())
	root.AddCommand(newHistoryCmd())
	root.AddCommand(newKeyCmd())
	root.AddCommand(newScanCmd())
	root.AddCommand(newSnippetsCmd())
	root.AddCommand(newDoCmd())
	root.AddCommand(newCPCmd())
	root.AddCommand(newFwdCmd())
	root.AddCommand(newConfigCmd())
	return root
}

func newVersionCmd(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print nNightSSH version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintf(cmd.OutOrStdout(), "nNightSSH %s\n", version)
		},
	}
}
