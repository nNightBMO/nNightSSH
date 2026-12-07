package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"nssh/internal/host"
	"nssh/internal/ssh"
)

func newConfigCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "config",
		Short: "Generate the ~/.ssh/config block or export the inventory",
	}
	root.AddCommand(newConfigInitCmd(), newConfigExportCmd())
	return root
}

func newConfigInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Write inventory hosts into ~/.ssh/config (idempotent block)",
		Long: `Write every inventory host into ~/.ssh/config as nssh-<name>,
between the markers "# >>> nssh >>>" and "# <<< nssh <<<". Re-running
replaces only that block; your own entries are never touched.

  nssh config init
  ssh nssh-prod-web`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := host.Load()
			if err != nil {
				return err
			}
			if len(store.Hosts) == 0 {
				return fmt.Errorf("inventory is empty — add hosts first: nssh add")
			}
			var stanzas []string
			for _, h := range store.Hosts {
				stanzas = append(stanzas, sshConfigStanza(h))
			}
			block := ssh.ConfigBlock(stanzas)
			if err := ssh.WriteConfigBlock(block); err != nil {
				return err
			}
			path, _ := ssh.SshConfigPath()
			fmt.Fprintf(cmd.OutOrStdout(),
				"wrote %d host(s) to %s (block between %s markers)\n",
				len(store.Hosts), path, "nssh")
			return nil
		},
	}
}

func newConfigExportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "export",
		Short: "Print the inventory as JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := host.Load()
			if err != nil {
				return err
			}
			data, err := json.MarshalIndent(store, "", "  ")
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), string(data))
			return nil
		},
	}
}

// sshConfigStanza renders one inventory host as an ssh_config block.
func sshConfigStanza(h host.Host) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Host nssh-%s\n", h.Name)
	fmt.Fprintf(&b, "  HostName %s\n", h.Hostname)
	if h.User != "" {
		fmt.Fprintf(&b, "  User %s\n", h.User)
	}
	if h.Port > 0 && h.Port != 22 {
		fmt.Fprintf(&b, "  Port %d\n", h.Port)
	}
	if h.Identity != "" {
		fmt.Fprintf(&b, "  IdentityFile %s\n", h.Identity)
	}
	if h.ProxyJump != "" {
		fmt.Fprintf(&b, "  ProxyJump nssh-%s\n", h.ProxyJump)
	}
	if h.Description != "" {
		fmt.Fprintf(&b, "  # %s\n", h.Description)
	}
	return strings.TrimRight(b.String(), "\n")
}
