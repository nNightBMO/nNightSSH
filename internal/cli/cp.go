package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"nssh/internal/ops"
)

func newCPCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "cp <src> <dst>",
		Short: "Copy files between local and remote hosts (scp)",
		Long: `Copy files between local and remote hosts through the system scp.

The remote side is written as <host>:<path> where <host> is an inventory
name or user@host. Host→host copies relay through this machine (scp -3).

Examples:
  nssh cp ./build.tar.gz prod-web:/tmp/
  nssh cp prod-web:/var/log/app.log ./app.log
  nssh cp prod-web:/etc/app.conf db-internal:/etc/app.conf`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return ops.CP(args[0], args[1], func(s string) {
				fmt.Fprintln(cmd.OutOrStdout(), s)
			})
		},
	}
}
