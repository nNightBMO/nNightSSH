package cli

import (
	"bufio"
	"fmt"
	"os"

	"nssh/internal/config"
	"nssh/internal/host"
)

// wizardAdd runs the interactive host creation flow with prefilled values.
func wizardAdd(cfg *config.Config, h host.Host) (host.Host, error) {
	r := bufio.NewReader(os.Stdin)
	fmt.Println("New host — press Enter to accept the value in [brackets]")

	// Hostname is mandatory.
	for {
		v, err := prompt(r, "Hostname (IP or DNS)", h.Hostname)
		if err != nil {
			return h, err
		}
		if v != "" {
			h.Hostname = v
			break
		}
		fmt.Println("  hostname is required")
	}
	if h.Name == "" {
		h.Name = autoName(h.Hostname)
	}
	v, err := prompt(r, "Name (alias)", h.Name)
	if err != nil {
		return h, err
	}
	h.Name = v

	v, err = prompt(r, "User", h.User)
	if err != nil {
		return h, err
	}
	h.User = v

	p, err := promptInt(r, "Port", 22)
	if err != nil {
		return h, err
	}
	h.Port = p

	v, e := prompt(r, "Identity file (private key path)", h.Identity)
	if e != nil {
		return h, e
	}
	h.Identity = v

	v, e = prompt(r, "ProxyJump (inventory name)", h.ProxyJump)
	if e != nil {
		return h, e
	}
	h.ProxyJump = v

	v, e = prompt(r, "Tags (comma-separated)", joinCSV(h.Tags))
	if e != nil {
		return h, e
	}
	h.Tags = splitCSV(v)

	v, e = prompt(r, "Description", h.Description)
	if e != nil {
		return h, e
	}
	h.Description = v

	_ = cfg // defaults already applied by the caller
	return host.Normalize(h), nil
}

func joinCSV(tags []string) string {
	out := ""
	for i, t := range tags {
		if i > 0 {
			out += ","
		}
		out += t
	}
	return out
}
