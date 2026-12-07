package cli

import (
	"bufio"
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"nssh/internal/config"
	"nssh/internal/host"
	"nssh/internal/ops"
	"nssh/internal/ssh"
	"nssh/internal/textutil"
)

func newHostCmds() []*cobra.Command {
	return []*cobra.Command{
		newAddCmd(),
		newEditCmd(),
		newRmCmd(),
		newListCmd(),
		newStatusCmd(),
	}
}

func newAddCmd() *cobra.Command {
	var (
		name, hostname, user, identity, jump, tags, desc string
		port                                             int
		interactive                                      bool
	)
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a host to the inventory",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := ssh.Require(""); err != nil {
				return err
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			h := host.Host{Name: name, Hostname: hostname, User: user, Port: port,
				Identity: identity, ProxyJump: jump, Tags: splitCSV(tags), Description: desc}

			// Interactive wizard when stdin is a TUI-capable terminal and
			// the essential fields were not passed as flags.
			if (interactive || (!cmd.Flags().Changed("hostname") && isTerminal())) &&
				!cmd.Flags().Changed("name") {
				h, err = wizardAdd(cfg, h)
				if err != nil {
					return err
				}
			}
			if h.Hostname == "" {
				return fmt.Errorf("--hostname is required (or run interactively)")
			}
			if h.Name == "" {
				h.Name = autoName(h.Hostname)
			}
			h = host.Normalize(h)
			if h.User == "" {
				h.User = cfg.Defaults.User
			}
			if h.Port == 0 {
				h.Port = 22
			}
			store, err := host.Load()
			if err != nil {
				return err
			}
			if store.Find(h.Name) != nil {
				return fmt.Errorf("host %q already exists — use: nssh edit %s", h.Name, h.Name)
			}
			if err := store.Upsert(h); err != nil {
				return err
			}
			cfg.TouchRecent(h.Name, 10)
			_ = cfg.Save()
			fmt.Printf("added %s (%s)\n", h.Name, h.Address())
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "host alias (default: derived from hostname)")
	f.StringVar(&hostname, "hostname", "", "hostname or IP")
	f.StringVar(&user, "user", "", "remote user")
	f.IntVar(&port, "port", 22, "SSH port")
	f.StringVar(&identity, "identity", "", "path to private key")
	f.StringVar(&jump, "jump", "", "proxy jump host (name from inventory)")
	f.StringVar(&tags, "tags", "", "comma-separated tags")
	f.StringVar(&desc, "description", "", "description")
	f.BoolVar(&interactive, "interactive", false, "force the interactive wizard")
	return cmd
}

func newEditCmd() *cobra.Command {
	var (
		hostname, user, identity, jump, tags, desc string
		port                                       int
		clearJump                                  bool
	)
	cmd := &cobra.Command{
		Use:   "edit <host>",
		Short: "Edit an existing host",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := host.Load()
			if err != nil {
				return err
			}
			h := store.Find(args[0])
			if h == nil {
				return fmt.Errorf("host %q not found — run: nssh list", args[0])
			}
			orig := *h
			if cmd.Flags().Changed("hostname") {
				h.Hostname = hostname
			}
			if cmd.Flags().Changed("user") {
				h.User = user
			}
			if cmd.Flags().Changed("port") {
				h.Port = port
			}
			if cmd.Flags().Changed("identity") {
				h.Identity = identity
			}
			if clearJump {
				h.ProxyJump = ""
			} else if cmd.Flags().Changed("jump") {
				h.ProxyJump = jump
			}
			if cmd.Flags().Changed("tags") {
				h.Tags = splitCSV(tags)
			}
			if cmd.Flags().Changed("description") {
				h.Description = desc
			}
			// No flags given + terminal → prefilled wizard.
			if !cmd.Flags().Changed("hostname") && !cmd.Flags().Changed("user") &&
				!cmd.Flags().Changed("port") && !cmd.Flags().Changed("identity") &&
				!cmd.Flags().Changed("jump") && !cmd.Flags().Changed("tags") &&
				!cmd.Flags().Changed("description") && !clearJump && isTerminal() {
				r := bufio.NewReader(os.Stdin)
				fmt.Printf("Editing %s (empty line keeps current value)\n", h.Name)
				v, err := prompt(r, "Hostname", h.Hostname)
				if err != nil {
					return err
				}
				h.Hostname = v
				v, err = prompt(r, "User", h.User)
				if err != nil {
					return err
				}
				h.User = v
				p, err := promptInt(r, "Port", h.Port)
				if err != nil {
					return err
				}
				h.Port = p
				v, err = prompt(r, "Identity", h.Identity)
				if err != nil {
					return err
				}
				h.Identity = v
				v, err = prompt(r, "ProxyJump", h.ProxyJump)
				if err != nil {
					return err
				}
				h.ProxyJump = v
				v, err = prompt(r, "Tags (comma-separated)", strings.Join(h.Tags, ","))
				if err != nil {
					return err
				}
				h.Tags = splitCSV(v)
				v, err = prompt(r, "Description", h.Description)
				if err != nil {
					return err
				}
				h.Description = v
			}
			if reflect.DeepEqual(*h, orig) {
				return fmt.Errorf("no changes")
			}
			if err := store.Upsert(*h); err != nil {
				return err
			}
			fmt.Printf("updated %s (%s)\n", h.Name, h.Address())
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&hostname, "hostname", "", "hostname or IP")
	f.StringVar(&user, "user", "", "remote user")
	f.IntVar(&port, "port", 22, "SSH port")
	f.StringVar(&identity, "identity", "", "path to private key")
	f.StringVar(&jump, "jump", "", "proxy jump host")
	f.BoolVar(&clearJump, "clear-jump", false, "remove the proxy jump")
	f.StringVar(&tags, "tags", "", "comma-separated tags")
	f.StringVar(&desc, "description", "", "description")
	return cmd
}

func newRmCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm <host>",
		Short: "Remove a host from the inventory",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := host.Load()
			if err != nil {
				return err
			}
			name := args[0]
			if store.Find(name) == nil {
				return fmt.Errorf("host %q not found — run: nssh list", name)
			}
			if !yes {
				if !isTerminal() {
					return fmt.Errorf("refusing to delete without confirmation — pass --yes")
				}
				ok, err := confirm(bufio.NewReader(os.Stdin), fmt.Sprintf("Delete host %q?", name))
				if err != nil {
					return err
				}
				if !ok {
					return fmt.Errorf("aborted")
				}
			}
			if err := store.Remove(name); err != nil {
				return err
			}
			fmt.Printf("removed %s\n", name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip confirmation")
	return cmd
}

func newListCmd() *cobra.Command {
	var search, tag string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List hosts (search by name, hostname, user, tag, description)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := host.Load()
			if err != nil {
				return err
			}
			hosts := store.Search(search, tag)
			if len(hosts) == 0 {
				if search != "" || tag != "" {
					return fmt.Errorf("no hosts match (search=%q tag=%q) — try: nssh list", search, tag)
				}
				fmt.Println("no hosts yet — add one: nssh add --name myhost --hostname 10.0.0.5")
				return nil
			}
			printHostTable(hosts)
			return nil
		},
	}
	cmd.Flags().StringVarP(&search, "search", "s", "", "filter by name/hostname/user/tag/description")
	cmd.Flags().StringVar(&tag, "tag", "", "filter by exact tag")
	return cmd
}

func printHostTable(hosts []host.Host) {
	nameW := 4
	addrW := 7
	for _, h := range hosts {
		if n := len(h.Name); n > nameW {
			nameW = n
		}
		if n := len(h.Address()); n > addrW {
			addrW = n
		}
	}
	fmt.Printf("%-*s  %-*s  %s\n", nameW, "NAME", addrW, "ADDRESS", "TAGS / DESCRIPTION")
	for _, h := range hosts {
		meta := strings.Join(h.Tags, ",")
		if h.Description != "" {
			if meta != "" {
				meta += " — "
			}
			meta += h.Description
		}
		fmt.Printf("%-*s  %-*s  %s\n", nameW, h.Name, addrW, h.Address(), meta)
	}
}

func newStatusCmd() *cobra.Command {
	var search, tag string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "status [host]",
		Short: "Check host reachability over SSH",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := ssh.Require(""); err != nil {
				return err
			}
			store, err := host.Load()
			if err != nil {
				return err
			}
			var targets []host.Host
			if len(args) == 1 {
				h := store.Find(args[0])
				if h == nil {
					return fmt.Errorf("host %q not found — run: nssh list", args[0])
				}
				targets = []host.Host{*h}
			} else {
				targets = store.Search(search, tag)
				if len(targets) == 0 {
					return fmt.Errorf("no hosts to check — add one: nssh add")
				}
			}
			var down int
			for _, h := range targets {
				ok, latency, err := ops.Check(h.Name, timeout)
				switch {
				case err != nil:
					fmt.Printf("! %-20s error: %v\n", h.Name, err)
					down++
				case ok:
					fmt.Printf("● %-20s %s  %s\n", h.Name, h.Address(), textutil.Duration(latency))
				default:
					fmt.Printf("○ %-20s unreachable (BatchMode ssh failed)\n", h.Name)
					down++
				}
			}
			if len(targets) > 1 {
				fmt.Printf("\n%d/%d hosts reachable\n", len(targets)-down, len(targets))
			} else if down > 0 {
				return fmt.Errorf("host unreachable")
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&search, "search", "s", "", "filter hosts")
	cmd.Flags().StringVar(&tag, "tag", "", "filter by exact tag")
	cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Second, "connect timeout")
	return cmd
}

// autoName delegates to the shared alias derivation.
func autoName(hostname string) string {
	return host.AutoName(hostname)
}
