package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"nssh/internal/host"
	"nssh/internal/ops"
	"nssh/internal/snippet"
	"nssh/internal/textutil"
)

func newSnippetsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "snippets",
		Short: "Manage prepared commands (snippets)",
	}
	cmd.AddCommand(
		newSnippetListCmd(),
		newSnippetAddCmd(),
		newSnippetRmCmd(),
		newSnippetEditCmd(),
	)
	return cmd
}

func newSnippetListCmd() *cobra.Command {
	var search string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List snippets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := snippet.Load()
			if err != nil {
				return err
			}
			list := st.Search(search)
			if len(list) == 0 {
				if search != "" {
					return fmt.Errorf("no snippets match %q", search)
				}
				fmt.Println("no snippets yet — add one: nssh snippets add --name restart --cmd 'systemctl restart app'")
				return nil
			}
			nameW := 4
			for _, s := range list {
				if n := len(s.Name); n > nameW {
					nameW = n
				}
			}
			fmt.Printf("%-*s  %s\n", nameW, "NAME", "COMMAND / DESCRIPTION")
			for _, s := range list {
				meta := s.Description
				if len(s.Tags) > 0 {
					if meta != "" {
						meta += " — "
					}
					meta += strings.Join(s.Tags, ",")
				}
				fmt.Printf("%-*s  %s\n", nameW, s.Name, meta)
				fmt.Printf("%-*s    %s\n", nameW, "", textutil.Truncate(s.Command, 72))
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&search, "search", "s", "", "filter by name/command/description/tag")
	return cmd
}

func newSnippetAddCmd() *cobra.Command {
	var name, command, desc, tags string
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a snippet (interactive without --cmd)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if command == "" {
				if !isTerminal() {
					return fmt.Errorf("--cmd is required in non-interactive mode")
				}
				r := bufio.NewReader(os.Stdin)
				if name == "" {
					v, err := prompt(r, "Name", "")
					if err != nil {
						return err
					}
					name = v
				}
				v, err := prompt(r, "Command", "")
				if err != nil {
					return err
				}
				command = v
				v, err = prompt(r, "Description", "")
				if err != nil {
					return err
				}
				desc = v
				v, err = prompt(r, "Tags (comma-separated)", "")
				if err != nil {
					return err
				}
				tags = v
			}
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			st, err := snippet.Load()
			if err != nil {
				return err
			}
			sn := snippet.Snippet{
				Name:        name,
				Command:     command,
				Description: desc,
				Tags:        splitCSV(tags),
			}
			if err := st.Upsert(sn); err != nil {
				return err
			}
			fmt.Printf("saved snippet %q\n", sn.Name)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "snippet name")
	f.StringVarP(&command, "cmd", "c", "", "the remote command")
	f.StringVarP(&desc, "description", "d", "", "description")
	f.StringVarP(&tags, "tags", "t", "", "comma-separated tags")
	return cmd
}

func newSnippetEditCmd() *cobra.Command {
	var command, desc string
	cmd := &cobra.Command{
		Use:   "edit <name>",
		Short: "Edit a snippet's command/description",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := snippet.Load()
			if err != nil {
				return err
			}
			sn := st.Find(args[0])
			if sn == nil {
				return fmt.Errorf("snippet %q not found — run: nssh snippets list", args[0])
			}
			changed := false
			if cmd.Flags().Changed("cmd") {
				sn.Command = command
				changed = true
			}
			if cmd.Flags().Changed("description") {
				sn.Description = desc
				changed = true
			}
			if !changed {
				return fmt.Errorf("nothing changed — pass --cmd and/or --description")
			}
			if err := st.Upsert(*sn); err != nil {
				return err
			}
			fmt.Printf("updated snippet %q\n", sn.Name)
			return nil
		},
	}
	cmd.Flags().StringVarP(&command, "cmd", "c", "", "the remote command")
	cmd.Flags().StringVarP(&desc, "description", "d", "", "description")
	return cmd
}

func newSnippetRmCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm <name>",
		Short: "Delete a snippet",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				if !isTerminal() {
					return fmt.Errorf("refusing to delete without confirmation — pass --yes")
				}
				ok, err := confirm(bufio.NewReader(os.Stdin), fmt.Sprintf("Delete snippet %q?", args[0]))
				if err != nil {
					return err
				}
				if !ok {
					return fmt.Errorf("aborted")
				}
			}
			st, err := snippet.Load()
			if err != nil {
				return err
			}
			if err := st.Remove(args[0]); err != nil {
				return err
			}
			fmt.Printf("removed snippet %q\n", args[0])
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip confirmation")
	return cmd
}

func newDoCmd() *cobra.Command {
	var all bool
	var search, tag string
	cmd := &cobra.Command{
		Use:   "do <snippet> <host...>",
		Short: "Run a snippet on one or more hosts",
		Long: `Run a prepared command (snippet) on hosts.

Examples:
  nssh do restart-app prod-web
  nssh do uptime prod-web staging db
  nssh do uptime --all            (every host in the inventory)
  nssh do uptime --tag prod       (hosts tagged "prod")`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := snippet.Load()
			if err != nil {
				return err
			}
			sn := st.Find(args[0])
			if sn == nil {
				return fmt.Errorf("snippet %q not found — run: nssh snippets list", args[0])
			}
			var targets []string
			switch {
			case all || search != "" || tag != "":
				store, err := host.Load()
				if err != nil {
					return err
				}
				for _, h := range store.Search(search, tag) {
					targets = append(targets, h.Name)
				}
				if len(targets) == 0 {
					return fmt.Errorf("no hosts match (search=%q tag=%q)", search, tag)
				}
			default:
				targets = args[1:]
				if len(targets) == 0 {
					return fmt.Errorf("no hosts given — pass host names or --all")
				}
			}
			fmt.Printf("snippet %q → %d host(s)\n", sn.Name, len(targets))
			failed := ops.Batch(targets, sn.Command, func(s string) {
				fmt.Println(s)
			})
			if failed > 0 {
				return fmt.Errorf("%d of %d host(s) failed", failed, len(targets))
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&all, "all", false, "run on every host in the inventory")
	f.StringVarP(&search, "search", "s", "", "run on hosts matching the filter")
	f.StringVarP(&tag, "tag", "T", "", "run on hosts with this tag")
	return cmd
}
