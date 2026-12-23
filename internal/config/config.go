// Package config keeps the user's settings between sessions.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Config holds the settings.
type Config struct {
	Theme string `json:"theme,omitempty"`
	// Terminal lists, for each Makefile, the targets to run in the terminal
	// although nothing in the Makefile shows that they need it.
	Terminal map[string][]string `json:"terminal,omitempty"`
}

// Path returns where the settings live: $XDG_CONFIG_HOME/lazymake/config.json,
// or the same under ~/.config.
func Path() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "lazymake", "config.json"), nil
}

// Load reads the settings. A missing file gives the defaults.
func Load(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Update changes the settings on disk. They are read again first, so that two
// open lazymakes don't undo each other's changes.
func Update(path string, change func(*Config)) error {
	c, err := Load(path)
	if err != nil {
		return err
	}
	change(&c)
	return Save(path, c)
}

// SetTerminal adds a target to Terminal, or removes it.
func (c *Config) SetTerminal(makefile, target string, on bool) {
	list := slices.DeleteFunc(slices.Clone(c.Terminal[makefile]), func(t string) bool { return t == target })
	if on {
		list = append(list, target)
	}
	if c.Terminal == nil {
		c.Terminal = map[string][]string{}
	}
	c.Terminal[makefile] = list
	if len(list) == 0 {
		delete(c.Terminal, makefile)
	}
}

// Save writes the settings.
func Save(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
