package ssh

import (
	"errors"
	"strconv"
	"time"
)

// Check probes a host with a BatchMode connect: it reports availability and
// round-trip time. args is a full ssh invocation ("ssh", options...,
// destination); Check enforces BatchMode, a connect timeout and
// accept-new host keys, and appends a trivial remote command. An
// unreachable host (refused, timeout, auth failure) returns ok=false with
// a nil error — only infrastructure problems (ssh missing, bad arguments)
// produce an error.
func Check(timeout time.Duration, args ...string) (bool, time.Duration, error) {
	if len(args) == 0 {
		return false, 0, errors.New("no arguments")
	}
	if err := Require(args[0]); err != nil {
		return false, 0, err
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	full := []string{
		args[0],
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=" + strconv.Itoa(int(timeout.Seconds())),
		"-o", "StrictHostKeyChecking=accept-new",
	}
	full = append(full, args[1:]...)
	full = append(full, "exit")
	start := time.Now()
	_, code, err := runCode("", nil, full...)
	latency := time.Since(start)
	if err != nil {
		return false, 0, err
	}
	return code == 0, latency, nil
}

// Resolve returns the effective OpenSSH configuration for a host alias or
// target after Include/Match processing (ssh -G).
type EffConfig struct {
	Hostname    string
	User        string
	Port        string
	Identity    string
	ProxyJump   string
	IdentitySet bool
}

// Resolve runs `ssh -G <target>` and parses its key/value output.
func Resolve(target string) (EffConfig, error) {
	if err := Require("ssh"); err != nil {
		return EffConfig{}, err
	}
	out, err := run("", nil, "ssh", "-G", "--", target)
	if err != nil {
		return EffConfig{}, err
	}
	var ec EffConfig
	for _, line := range splitLines(string(out)) {
		key, val, ok := cut(line, " ")
		if !ok {
			continue
		}
		switch key {
		case "hostname":
			ec.Hostname = val
		case "user":
			ec.User = val
		case "port":
			ec.Port = val
		case "identityfile":
			if !ec.IdentitySet && val != "" {
				ec.Identity, ec.IdentitySet = val, true
			}
		case "proxyjump":
			if val != "" && val != "none" {
				ec.ProxyJump = val
			}
		}
	}
	if ec.Hostname == "" {
		return ec, errors.New("ssh -G returned no hostname — check the host alias")
	}
	return ec, nil
}
