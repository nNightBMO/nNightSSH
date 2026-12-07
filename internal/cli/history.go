package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"nssh/internal/history"
	"nssh/internal/textutil"
)

func newHistoryCmd() *cobra.Command {
	var (
		search string
		limit  int
		clear  bool
	)
	cmd := &cobra.Command{
		Use:   "history",
		Short: "Show connection history (newest first)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := history.Load()
			if err != nil {
				return err
			}
			if clear {
				if err := st.Clear(); err != nil {
					return err
				}
				fmt.Println("history cleared")
				return nil
			}
			entries := st.Search(search, limit)
			if len(entries) == 0 {
				if search != "" {
					return fmt.Errorf("no history matches %q", search)
				}
				fmt.Println("no history yet — connect once: nssh <host>")
				return nil
			}
			printHistory(entries)
			return nil
		},
	}
	cmd.Flags().StringVarP(&search, "search", "s", "", "filter by host/target/command")
	cmd.Flags().IntVar(&limit, "limit", 20, "max entries (0 = all)")
	cmd.Flags().BoolVar(&clear, "clear", false, "wipe the journal")
	return cmd
}

func printHistory(entries []history.Entry) {
	timeW, targetW, kindW := 6, 6, 5
	for _, e := range entries {
		if n := len(textutil.RelativeTime(e.StartedAt)); n > timeW {
			timeW = n
		}
		if n := len(e.Target); n > targetW {
			targetW = n
		}
		if n := len(e.Kind); n > kindW {
			kindW = n
		}
	}
	fmt.Printf("%-*s  %-*s  %-*s  %-6s  %-12s  %s\n",
		timeW, "WHEN", targetW, "TARGET", kindW, "KIND", "STATUS", "DURATION", "COMMAND")
	for _, e := range entries {
		cmd := e.Command
		if cmd == "" {
			cmd = "-"
		}
		fmt.Printf("%-*s  %-*s  %-*s  %-6s  %-12s  %s\n",
			timeW, textutil.RelativeTime(e.StartedAt),
			targetW, e.Target,
			kindW, e.Kind,
			e.Status,
			textutil.Duration(time.Duration(e.DurationMS)*time.Millisecond),
			truncateCmd(cmd, 60))
	}
}

func truncateCmd(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	return textutil.Truncate(s, max)
}
