package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"nssh/internal/ops"
	"nssh/internal/ssh"
)

func newFwdCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "fwd <host> [start|stop|list] [--spec type:listen[:target]]",
		Short: "Manage port-forward tunnels",
		Long: `Manage port-forward tunnels for a host (ssh -N -L/-R/-D).

With no action, "start" is used. The forward rules come from the host's
inventory entry (nssh edit) or from repeatable --spec flags:

  nssh fwd prod-web start
  nssh fwd prod-web --spec local:127.0.0.1:5432:localhost:5432
  nssh fwd prod-web --spec dynamic:127.0.0.1:1080
  nssh fwd prod-web stop
  nssh fwd list                 (all tunnels)`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			values, err := cmd.Flags().GetStringArray("spec")
			if err != nil {
				return err
			}
			specs, err := parseForwardSpecs(values)
			if err != nil {
				return err
			}
			emit := func(s string) { fmt.Fprintln(cmd.OutOrStdout(), s) }

			if args[0] == "list" {
				if len(args) > 2 {
					return fmt.Errorf("usage: nssh fwd list [host]")
				}
				hostFilter := ""
				if len(args) == 2 {
					hostFilter = args[1]
				}
				return runFwdList(cmd, hostFilter)
			}
			if len(args) > 2 {
				return fmt.Errorf("usage: nssh fwd <host> [start|stop|list]")
			}
			target := args[0]
			action := "start"
			if len(args) == 2 {
				action = args[1]
			}
			switch action {
			case "start":
				return ops.ForwardStart(target, specs, emit)
			case "stop":
				return ops.ForwardStop(target, emit)
			case "list":
				return runFwdList(cmd, target)
			default:
				return fmt.Errorf("unknown action %q — expected start, stop or list", action)
			}
		},
	}
	cmd.Flags().StringArray("spec", nil,
		"explicit forward: local|remote|dynamic:listen[:target] (repeatable)")
	return cmd
}

func runFwdList(cmd *cobra.Command, filter string) error {
	states, _, err := ops.ForwardList(filter)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if len(states) == 0 {
		if filter != "" {
			fmt.Fprintf(out, "no tunnels for %s\n", filter)
		} else {
			fmt.Fprintln(out, "no tunnels running")
		}
		return nil
	}
	fmt.Fprintf(out, "%-20s %-45s %-8s %s\n", "HOST", "FORWARDS", "PID", "STATUS")
	for _, st := range states {
		status := "running"
		if !st.Alive() {
			status = "stale (not running)"
		}
		since := st.Started.Local().Format("2006-01-02 15:04:05")
		fmt.Fprintf(out, "%-20s %-45s %-8d %s since %s\n",
			st.Host, strings.Join(st.Flags, " "), st.Pid, status, since)
	}
	return nil
}

// parseForwardSpecs converts repeatable --spec flag values into forward
// specs. Forms: "dynamic:1080", "dynamic:127.0.0.1:1080",
// "local:5432:localhost:5432", "local:127.0.0.1:5432:localhost:5432".
func parseForwardSpecs(values []string) ([]ssh.ForwardSpec, error) {
	var out []ssh.ForwardSpec
	for _, v := range values {
		spec, err := parseForwardSpec(v)
		if err != nil {
			return nil, err
		}
		out = append(out, spec)
	}
	return out, nil
}

func parseForwardSpec(v string) (ssh.ForwardSpec, error) {
	v = strings.TrimSpace(v)
	parts := strings.Split(v, ":")
	if len(parts) < 2 {
		return ssh.ForwardSpec{}, fmt.Errorf(
			"bad --spec %q — expected type:listen[:target], e.g. local:127.0.0.1:5432:localhost:5432", v)
	}
	kind := parts[0]
	rest := parts[1:]
	switch kind {
	case "dynamic":
		return ssh.ForwardSpec{Type: "dynamic", Listen: strings.Join(rest, ":")}, nil
	case "local", "remote":
		var listen, target string
		switch {
		case len(rest) >= 4: // bind:port:host:port
			listen = strings.Join(rest[:2], ":")
			target = strings.Join(rest[2:], ":")
		case len(rest) == 3: // port:host:port (bind defaults to loopback)
			listen = rest[0]
			target = strings.Join(rest[1:], ":")
		default:
			return ssh.ForwardSpec{}, fmt.Errorf(
				"bad --spec %q — %s needs listen and target, e.g. %s:127.0.0.1:5432:localhost:5432",
				v, kind, kind)
		}
		return ssh.ForwardSpec{Type: kind, Listen: listen, Target: target}, nil
	default:
		return ssh.ForwardSpec{}, fmt.Errorf(
			"bad --spec %q — type must be local, remote or dynamic", v)
	}
}
