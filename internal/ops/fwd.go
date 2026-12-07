package ops

// fwd.go implements the tunnel operations behind `nssh fwd`:
// start (inventory forwards or explicit --spec), stop and list.

import (
	"fmt"
	"strings"
	"time"

	"nssh/internal/history"
	"nssh/internal/host"
	"nssh/internal/ssh"
)

// ForwardStart launches the tunnels for a host: the rules stored on the
// inventory host plus any explicit --spec overrides.
func ForwardStart(request string, extra []ssh.ForwardSpec, emit func(string)) error {
	if err := ssh.Require(""); err != nil {
		return err
	}
	spec, err := Resolve(request)
	if err != nil {
		return err
	}

	var fwds []ssh.ForwardSpec
	if spec.Name != "" {
		if store, e := host.Load(); e == nil {
			if h := store.Find(spec.Name); h != nil {
				for _, f := range h.Forwards {
					fwds = append(fwds, ssh.ForwardSpec{
						Type:   f.Type,
						Listen: f.Listen,
						Target: f.Target,
					})
				}
			}
		}
	}
	fwds = append(fwds, extra...)
	if len(fwds) == 0 {
		return fmt.Errorf("no forwards configured for %s — add them with `nssh edit %s` "+
			"or pass --spec type:listen[:target]", spec.Display(), label(spec))
	}

	var flags []string
	for _, f := range fwds {
		fl, err := f.Flag()
		if err != nil {
			return fmt.Errorf("%s: %w", label(spec), err)
		}
		flags = append(flags, fl)
	}

	start := time.Now()
	args := append(flags, sshArgs(spec)...)
	st, err := ssh.StartForward(label(spec), spec.Target, args)
	if err != nil {
		_ = record(spec, history.KindFwd, strings.Join(flags, " "), start, history.StatusError)
		return err
	}
	emit("tunnel started: " + strings.Join(st.Flags, " ") + " → " + spec.Display())
	emit("stop with: nssh fwd " + label(spec) + " stop")
	_ = record(spec, history.KindFwd, strings.Join(flags, " "), start, history.StatusOK)
	return nil
}

// ForwardStop stops the recorded tunnel for a host.
func ForwardStop(request string, emit func(string)) error {
	if err := ssh.Require(""); err != nil {
		return err
	}
	spec, err := Resolve(request)
	if err != nil {
		return err
	}
	st, err := ssh.LoadFwdStateByLabel(label(spec))
	if err != nil {
		return fmt.Errorf("no tunnel running for %s — start it: nssh fwd %s start",
			label(spec), label(spec))
	}
	if err := ssh.StopForward(st); err != nil {
		return err
	}
	_ = ssh.RemoveFwdState(label(spec))
	emit("tunnel stopped: " + strings.Join(st.Flags, " "))
	_ = record(spec, history.KindFwd, "stop "+strings.Join(st.Flags, " "),
		time.Now(), history.StatusOK)
	return nil
}

// ForwardList returns the tunnels to display: all running ones, or only
// the ones for a specific host when request is not empty.
func ForwardList(request string) ([]*ssh.FwdState, string, error) {
	var filter string
	if strings.TrimSpace(request) != "" {
		spec, err := Resolve(request)
		if err != nil {
			return nil, "", err
		}
		filter = label(spec)
	}
	states, err := ssh.ListFwdStates()
	if err != nil {
		return nil, "", err
	}
	var out []*ssh.FwdState
	for _, st := range states {
		if filter != "" && st.Host != filter {
			continue
		}
		out = append(out, st)
	}
	return out, filter, nil
}

// label is the state-file key: the inventory name, else the target.
func label(spec Spec) string {
	if spec.Name != "" {
		return spec.Name
	}
	return spec.Target
}
