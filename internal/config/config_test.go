package config

import (
	"os"
	"path/filepath"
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
