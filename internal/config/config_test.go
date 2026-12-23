package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSaveAndLoad(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if c, err := Load(path); err != nil || c.Theme != "" {
		t.Errorf("without a file: %v, %v", c, err)
	}
	if err := Save(path, Config{Theme: "Nord"}); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(path); err != nil || c.Theme != "Nord" {
		t.Errorf("got %v, %v", c, err)
	}
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("want an error for a broken file")
	}

	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "/home/x")
	if path, _ := Path(); path != filepath.Join("/home/x", ".config", "lazymake", "config.json") {
		t.Errorf("path %q", path)
	}
}

func TestUpdateTerminal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x", "config.json")
	set := func(makefile, target string, on bool) {
		t.Helper()
		if err := Update(path, func(c *Config) { c.SetTerminal(makefile, target, on) }); err != nil {
			t.Fatal(err)
		}
	}
	if err := Save(path, Config{Theme: "Nord"}); err != nil {
		t.Fatal(err)
	}
	set("/a/Makefile", "secret", true)
	set("/a/Makefile", "secret", true)
	set("/a/Makefile", "login", true)
	set("/b/Makefile", "x", true)
	set("/b/Makefile", "x", false)
	c, err := Load(path)
	want := Config{Theme: "Nord", Terminal: map[string][]string{"/a/Makefile": {"secret", "login"}}}
	if err != nil || !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, %v", c, err)
	}
}
