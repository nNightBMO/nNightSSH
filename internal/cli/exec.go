package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"nssh/internal/ops"
)

func newExecCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "exec <host> <command...>",
		Short: "Run a command on a host with streaming output",
		Long: `Run a command on a host with streaming output.

Examples:
  nssh exec prod-web -- systemctl status app
  nssh exec prod-web uptime            (no -- needed)
  nssh exec deploy@10.0.0.5:22 -- df -h`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Everything after the target is the remote command, even if it
			// looks like an option (nssh exec host ls -la).
			target := args[0]
			rest := args[1:]
			// A leading "--" is the conventional separator, not a command.
			if len(rest) > 0 && rest[0] == "--" {
				rest = rest[1:]
			}
			if len(rest) == 0 {
				return fmt.Errorf("missing command — usage: nssh exec <host> <command...>")
			}
			remote := strings.Join(rest, " ")
			return ops.Exec(target, remote, func(s string) {
				fmt.Fprintln(cmd.OutOrStdout(), s)
			})
		},
	}
	// Flags must precede the target so that `nssh exec host ls -la` works.
	cmd.Flags().SetInterspersed(false)
	return cmd
}
