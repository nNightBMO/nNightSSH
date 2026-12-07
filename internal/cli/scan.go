package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"nssh/internal/scan"
)

func newScanCmd() *cobra.Command {
	var (
		target  string
		all     bool
		ports   string
		timeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Find SSH services on the local network",
		Long: `Scan the local network for machines running an SSH server.

By default the subnet of the interface with the default route is swept on
the usual SSH ports (22, 2222, 2022, 2200). Only ports that actually
answer with an SSH identification string are reported.

Examples:
  nssh scan                        # the local network (LAN)
  nssh scan --all                  # every subnet of every interface
  nssh scan --target 10.0.0.0/24   # a range you name
  nssh scan --ports 22,2222 --timeout 1s`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var plan scan.Plan
			var err error
			switch {
			case target != "":
				plan, err = scan.PlanForTargets(target)
			case all:
				plan, err = scan.PlanFor(scan.ScopeAll)
			default:
				plan, err = scan.PlanFor(scan.ScopeLAN)
			}
			if err != nil {
				return err
			}

			opt := scan.DefaultOptions()
			opt.Timeout = timeout
			if ports != "" {
				opt.Ports, err = parsePorts(ports)
				if err != nil {
					return err
				}
			}

			fmt.Printf("scanning %s\n", strings.Join(plan.Nets, ", "))
			for _, n := range plan.Notes {
				fmt.Printf("note: %s\n", n)
			}
			fmt.Printf("%d address(es) × %d port(s) = %d probes (timeout %s)\n\n",
				len(plan.Targets), len(opt.Ports), len(plan.Targets)*len(opt.Ports), opt.Timeout)

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			var found []scan.Result
			st := scan.Run(ctx, plan.Targets, opt, func(ev scan.Event) {
				if ev.Kind != scan.EventFound {
					return
				}
				found = append(found, ev.Result)
				fmt.Printf("  %-22s %-7s %-32s %s\n",
					ev.Result.Target(), "ssh", ev.Result.Server(), ev.Result.Latency.Round(time.Millisecond))
			})

			fmt.Printf("\n%d probe(s) in %s", st.Probes, st.Elapsed.Round(time.Millisecond))
			if ctx.Err() != nil {
				fmt.Printf(" — cancelled")
			}
			fmt.Printf(", %d SSH service(s) found\n", len(found))
			if len(found) == 0 {
				fmt.Println("nothing found — try --all (every interface) or --target <range>")
				return nil
			}
			fmt.Println("\nnext: nssh <ip>:<port>   (quick connect)")
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&target, "target", "", "explicit address or range: 192.168.1.10 or 10.0.0.0/24")
	f.BoolVar(&all, "all", false, "sweep every subnet of every interface (LAN, VPN, docker)")
	f.StringVar(&ports, "ports", "", "comma-separated ports (default: 22,2222,2022,2200)")
	f.DurationVar(&timeout, "timeout", 250*time.Millisecond, "per-address connect timeout")
	return cmd
}

// parsePorts turns "22,2222" into []int{22, 2222}.
func parsePorts(s string) ([]int, error) {
	var out []int
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := strconv.Atoi(part)
		if err != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("invalid port %q — expected 1-65535", part)
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no ports in %q — expected e.g. --ports 22,2222", s)
	}
	return out, nil
}
