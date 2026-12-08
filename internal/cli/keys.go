package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"nssh/internal/ssh"
	"nssh/internal/textutil"
)

func newKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "key",
		Short: "Manage SSH keys, the agent and known_hosts",
	}
	cmd.AddCommand(
		newKeyGenCmd(),
		newKeyListCmd(),
		newKeyImportCmd(),
		newKeyFindCmd(),
		newKeyAddCmd(),
		newKeyRmCmd(),
		newKeyShowCmd(),
		newKeyCommentCmd(),
		newKeyScanCmd(),
		newKeyKnownCmd(),
	)
	return cmd
}

func newKeyGenCmd() *cobra.Command {
	var (
		path, keyType, comment, name string
		force, add                   bool
	)
	cmd := &cobra.Command{
		Use:   "gen",
		Short: "Generate a new SSH key pair",
		Example: `  nssh key gen                          # ~/.ssh/id_ed25519
  nssh key gen --name deploy -C deploy@prod
  nssh key gen -t rsa -f ~/.ssh/id_rsa_old --force`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := ssh.Require("ssh-keygen"); err != nil {
				return err
			}
			if path == "" {
				dir, err := ssh.SshDir()
				if err != nil {
					return err
				}
				base := "id_" + keyType
				if name != "" {
					base += "_" + name
				}
				path = filepath.Join(dir, base)
			}
			fmt.Printf("Generating %s key: %s\n", keyType, path)
			info, err := ssh.KeyGen(path, keyType, comment, force)
			if err != nil {
				return err
			}
			fmt.Printf("fingerprint: %s\n", info.Fingerprint)
			if info.Comment != "" {
				fmt.Printf("comment:     %s\n", info.Comment)
			}
			if add {
				if err := ssh.AgentAdd(info.Path, ""); err != nil {
					return fmt.Errorf("key created, but agent load failed: %w", err)
				}
				fmt.Println("loaded into ssh-agent")
			} else {
				fmt.Printf("next: nssh key add %s\n", info.Path)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&path, "path", "f", "", "key path (default: ~/.ssh/id_<type>[_name])")
	f.StringVarP(&keyType, "type", "t", "ed25519", "key type: ed25519, rsa, ecdsa")
	f.StringVarP(&comment, "comment", "C", "", "key comment (default: user@host)")
	f.StringVar(&name, "name", "", "suffix for the default path (id_ed25519_<name>)")
	f.BoolVar(&force, "force", false, "overwrite an existing key")
	f.BoolVar(&add, "add", false, "load the key into ssh-agent after generation")
	return cmd
}

func newKeyListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List keys in ~/.ssh and ssh-agent status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := ssh.Require("ssh-keygen"); err != nil {
				return err
			}
			keys, err := ssh.KeyList()
			if err != nil {
				return err
			}
			switch agent, aerr := ssh.AgentStatus(); {
			case aerr != nil:
				fmt.Printf("agent: %v\n", aerr)
			case len(agent) == 0:
				fmt.Println("agent: running, no keys loaded")
			default:
				fmt.Printf("agent: running, %d key(s) loaded\n", len(agent))
			}
			if len(keys) == 0 {
				fmt.Println("no keys found — create one: nssh key gen")
				return nil
			}
			fpW, typeW := 10, 4
			for _, k := range keys {
				if n := len(shortFP(k.Fingerprint)); n > fpW {
					fpW = n
				}
				if n := len(k.Type); n > typeW {
					typeW = n
				}
			}
			fmt.Printf("\n%-3s %-*s  %-*s  %s\n", "", fpW, "FINGERPRINT", typeW, "TYPE", "KEY")
			for _, k := range keys {
				mark := " "
				if k.Loaded {
					mark = "●"
				}
				name := filepath.Base(k.Path)
				if k.Comment != "" {
					name += "  (" + k.Comment + ")"
				}
				fmt.Printf("%-*s %-*s  %-*s  %s\n", 1, mark,
					fpW, shortFP(k.Fingerprint), typeW, k.Type, name)
			}
			fmt.Println("\n● = loaded in agent")
			return nil
		},
	}
}

func newKeyImportCmd() *cobra.Command {
	var (
		name  string
		force bool
	)
	cmd := &cobra.Command{
		Use:   "import [key]",
		Short: "Add an existing key to the nssh inventory",
		Long: `Import an existing SSH private key so that nssh key list shows it.

The key is copied into ~/.ssh when it lives elsewhere, and its .pub half
is derived from the private key. An encrypted key asks for its passphrase
(hidden input, up to three attempts) instead of prompting through ssh-keygen.

Examples:
  nssh key import ~/.ssh/id_ed25519_work     # already in ~/.ssh: just registers
  nssh key import ~/keys/deploy_key          # copied into ~/.ssh
  nssh key import ~/keys/deploy --name prod  # stored as ~/.ssh/prod`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := ssh.Require("ssh-keygen"); err != nil {
				return err
			}
			info, err := ssh.KeyImport(args[0], name, force, "")
			if errors.Is(err, ssh.ErrPassphraseRequired) {
				err = promptPassphrase(args[0], func(passphrase string) error {
					var ierr error
					info, ierr = ssh.KeyImport(args[0], name, force, passphrase)
					return ierr
				})
			}
			if err != nil {
				return err
			}
			fmt.Printf("imported %s\n", info.Path)
			fmt.Printf("fingerprint: %s\n", info.Fingerprint)
			if info.Comment != "" {
				fmt.Printf("comment:     %s\n", info.Comment)
			}
			fmt.Println("next: nssh key list")
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "file name inside ~/.ssh (default: the source name)")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing file in ~/.ssh")
	return cmd
}

func newKeyFindCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "find",
		Short: "Search the home directory for keys nssh does not show yet",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := ssh.Require("ssh-keygen"); err != nil {
				return err
			}
			found, err := ssh.FindExistingKeys()
			if err != nil {
				return err
			}
			if len(found) == 0 {
				fmt.Println("no unlisted private keys found under the home directory")
				return nil
			}
			fmt.Printf("found %d key(s) not in the inventory:\n\n", len(found))
			for _, p := range found {
				fmt.Printf("  %s\n", p)
			}
			fmt.Println("\nnext: nssh key import <path>")
			return nil
		},
	}
}

func newKeyAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <key>",
		Short: "Load a private key into ssh-agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ssh.ExpandPath(args[0])
			err := ssh.AgentAdd(path, "")
			if errors.Is(err, ssh.ErrPassphraseRequired) {
				err = promptPassphrase(path, func(passphrase string) error {
					return ssh.AgentAdd(path, passphrase)
				})
			}
			if err != nil {
				return err
			}
			fmt.Printf("loaded %s into ssh-agent\n", path)
			return nil
		},
	}
}

func newKeyRmCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm <key>",
		Short: "Delete a key pair (private + public)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ssh.ExpandPath(args[0])
			if !yes {
				if !isTerminal() {
					return fmt.Errorf("refusing to delete a key without confirmation — pass --yes")
				}
				ok, err := confirm(bufio.NewReader(os.Stdin),
					fmt.Sprintf("Delete key %s (and .pub)?", path))
				if err != nil {
					return err
				}
				if !ok {
					return fmt.Errorf("aborted")
				}
			}
			if err := ssh.KeyRemove(path); err != nil {
				return err
			}
			fmt.Printf("removed %s\n", path)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip confirmation")
	return cmd
}

func newKeyShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show [key]",
		Short: "Print the public key (for authorized_keys)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var pub string
			if len(args) == 1 {
				pub = ssh.ExpandPath(args[0])
				if !strings.HasSuffix(pub, ".pub") {
					if _, err := os.Stat(pub + ".pub"); err == nil {
						pub += ".pub"
					}
				}
			} else {
				keys, err := ssh.KeyList()
				if err != nil {
					return err
				}
				if len(keys) == 0 {
					return fmt.Errorf("no keys found — create one: nssh key gen")
				}
				pub = keys[0].PubPath
			}
			data, err := os.ReadFile(pub)
			if err != nil {
				return fmt.Errorf("read %s: %w", pub, err)
			}
			fmt.Print(string(data))
			return nil
		},
	}
}

func newKeyCommentCmd() *cobra.Command {
	var comment string
	cmd := &cobra.Command{
		Use:   "comment <key>",
		Short: "Change the comment of an existing key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if comment == "" {
				return fmt.Errorf("--comment is required")
			}
			path := ssh.ExpandPath(args[0])
			if err := ssh.KeyComment(path, comment); err != nil {
				return err
			}
			fmt.Printf("comment of %s set to %q\n", path, comment)
			return nil
		},
	}
	cmd.Flags().StringVarP(&comment, "comment", "C", "", "new comment")
	return cmd
}

func newKeyScanCmd() *cobra.Command {
	var port int
	cmd := &cobra.Command{
		Use:   "scan <host>",
		Short: "Fetch host keys of a server (ssh-keyscan)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			lines, err := ssh.KeyScan(args[0], port)
			if err != nil {
				return err
			}
			for _, l := range lines {
				fp, err := ssh.FingerprintOfLine(l)
				if err != nil {
					fp = "?"
				}
				fmt.Printf("%s\n  fingerprint: %s\n", l, fp)
			}
			fmt.Println("\nto trust these keys: nssh key known", args[0])
			return nil
		},
	}
	cmd.Flags().IntVarP(&port, "port", "p", 22, "SSH port")
	return cmd
}

func newKeyKnownCmd() *cobra.Command {
	var port int
	cmd := &cobra.Command{
		Use:   "known <host>",
		Short: "Add a host key to known_hosts (refuses a changed key)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			host := args[0]
			lines, err := ssh.KeyScan(host, port)
			if err != nil {
				return err
			}
			changed, detail, err := ssh.HostKeyChanged(host, port, lines)
			if err != nil {
				return err
			}
			if changed {
				return fmt.Errorf(
					"host key CHANGED for %s (%s) — possible MITM. If this is legitimate, run: ssh-keygen -R %s",
					detail, host, hostKeyPattern(host, port))
			}
			existing, err := ssh.HostKeyKnownLines(host, port)
			if err != nil {
				return err
			}
			if len(existing) > 0 {
				fmt.Printf("already trusted: %s:%d\n", host, port)
				return nil
			}
			if err := ssh.KnownHostsAppend(lines); err != nil {
				return err
			}
			for _, l := range lines {
				fp, err := ssh.FingerprintOfLine(l)
				if err != nil {
					fp = "?"
				}
				fmt.Printf("trusted %s\n  fingerprint: %s\n", l, fp)
			}
			return nil
		},
	}
	cmd.Flags().IntVarP(&port, "port", "p", 22, "SSH port")
	return cmd
}

func shortFP(fp string) string {
	if strings.HasPrefix(fp, "SHA256:") {
		return textutil.Truncate(fp, 18)
	}
	return fp
}

func hostKeyPattern(host string, port int) string {
	if port > 0 && port != 22 {
		return fmt.Sprintf("[%s]:%d", host, port)
	}
	return host
}
