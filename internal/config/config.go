// Package config stores the application-level configuration (config.json)
// in os.UserConfigDir()/nssh.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"nssh/internal/fsutil"
)

// Version is the current schema version of config.json.
const Version = 1

// Dir returns the nssh configuration directory, e.g. ~/.config/nssh on Linux.
func Dir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return filepath.Join(".", ".nssh")
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "nssh")
}

// Path returns the full path of config.json.
func Path() string {
	return filepath.Join(Dir(), "config.json")
}

// Defaults are applied to new hosts and quick connects.
type Defaults struct {
	User     string `json:"user"`
	Port     int    `json:"port"`
	Identity string `json:"identity"`
}

// Config is the application configuration.
type Config struct {
	Version  int      `json:"version"`
	Defaults Defaults `json:"defaults"`
	Recent   []string `json:"recent"`
	LastHost string   `json:"last_host"`
}

// Default returns a fresh configuration with sane values.
func Default() *Config {
	return &Config{
		Version:  Version,
		Defaults: Defaults{Port: 22},
		Recent:   []string{},
	}
}

// Load reads config.json. A missing file yields the default configuration.
func Load() (*Config, error) {
	data, err := os.ReadFile(Path())
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", Path(), err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", Path(), err)
	}
	if c.Version != Version {
		return nil, fmt.Errorf(
			"unsupported config version %d (expected %d) — regenerate with: nssh config init",
			c.Version, Version)
	}
	if c.Defaults.Port == 0 {
		c.Defaults.Port = 22
	}
	if c.Recent == nil {
		c.Recent = []string{}
	}
	return &c, nil
}

// Save writes config.json atomically.
func (c *Config) Save() error {
	c.Version = Version
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')
	if err := fsutil.AtomicWrite(Path(), data); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	return nil
}

// TouchRecent moves host to the front of the recent list, keeping it unique
// and capped at max entries.
func (c *Config) TouchRecent(host string, max int) {
	if host == "" {
		return
	}
	out := []string{host}
	for _, h := range c.Recent {
		if h != host {
			out = append(out, h)
		}
	}
	if len(out) > max {
		out = out[:max]
	}
	c.Recent = out
	c.LastHost = host
}
