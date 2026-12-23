package makefile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDangerousCommands(t *testing.T) {
	const vars = "COMPOSE := docker compose -f dev.yaml\nOUT := bin\nAPP = $(OUT)/x.app\nDEST := $(HOME)/Applications/x.app\n"
	for recipe, want := range map[string]string{
		"$(COMPOSE) down -v --remove-orphans":               "deletes Docker volumes",
		"docker compose down --volumes":                     "deletes Docker volumes",
		"docker volume rm -f $(NAME)_pgdata":                "deletes Docker volumes",
		"$(COMPOSE) down --remove-orphans":                  "",
		"$(COMPOSE) up -d":                                  "",
		"docker rm -rf old":                                 "",
		"git rm -r old":                                     "",
		"rm -rf bin":                                        "",
		"rm -rf $(APP) ./dist 2>/dev/null":                  "",
		"rm -f $(HOME)/x.pid":                               "",
		"rm -rf $(CURDIR)/bin":                              "",
		"rm -rf /tmp/build":                                 "",
		"@rm -rf $(DEST)":                                   "deletes files outside the project",
		"-sudo rm -r -f /var/lib/x":                         "deletes files outside the project",
		"rm -rf ../other":                                   "deletes files outside the project",
		"rm -rf ~/x":                                        "deletes files outside the project",
		"rm -rf $(UNSET_VARIABLE)/":                         "deletes files outside the project",
		"rm -rf ./*":                                        "deletes the whole project",
		"rm -rf $(CURDIR)":                                  "deletes the whole project",
		"rm -rf .git":                                       "deletes the git history",
		`rm -rf "$$DIR"`:                                    "deletes a path only known when it runs",
		"if true; then rm -rf /opt/x; fi":                   "deletes files outside the project",
		"cd x && \\\n\t  rm -rf /opt/x":                     "deletes files outside the project",
		"git reset --hard origin/main":                      "discards uncommitted changes",
		"git reset HEAD~1":                                  "",
		"git clean -fdx":                                    "deletes untracked files",
		"git push --force-with-lease origin x":              "overwrites remote history",
		"git push -f":                                       "overwrites remote history",
		"git push origin feature-f":                         "",
		"terraform -chdir=infra destroy":                    "destroys infrastructure",
		"kubectl delete ns x":                               "deletes Kubernetes resources",
		`psql -c "drop database x"`:                         "drops database data",
		`echo "DROP TABLE x" | psql`:                        "drops database data",
		`@echo "make reset runs rm -rf / and drop table x"`: "",
		"# rm -rf /":                                        "",
	} {
		f := parse(t, map[string]string{"Makefile": vars + "x:\n\t" + recipe + "\n"})
		var got []string
		for _, d := range target(t, f, "x").Dangers {
			got = append(got, d.Why)
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("%s: got %q, want %q", recipe, got, want)
		}
	}
}

// A project can itself live in /tmp, which must not turn the checks off.
func TestDangerInTmp(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "lazymake")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "Makefile")
	text := "a:\n\trm -rf .git\nb:\n\trm -rf $(CURDIR)\nc:\n\trm -rf ../other\nd:\n\trm -rf /tmp/../etc\nok:\n\trm -rf bin /tmp/x\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Parse(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range f.Targets {
		if got, want := len(x.Dangers) > 0, x.Name != "ok"; got != want {
			t.Errorf("%s: dangerous %v, want %v", x.Name, got, want)
		}
	}
}

func TestDangerThroughOtherTargets(t *testing.T) {
	f := parse(t, map[string]string{"Makefile": `
reset: up
	docker compose down -v
clean: reset
fresh:
	@$(MAKE) --no-print-directory clean A=1
up: fresh
elsewhere:
	$(MAKE) -C deploy reset
	cd deploy && $(MAKE) reset
## DESTRUCTIVE: calls a script
script:
	./wipe.sh
safe:
	echo reset
`})
	for name, want := range map[string]string{
		"reset": "reset", "clean": "reset", "fresh": "reset", "up": "reset",
		"elsewhere": "", "script": "script", "safe": "",
	} {
		got := ""
		if d := target(t, f, name).Dangers; len(d) == 1 {
			got = d[0].Target
		} else if len(d) > 1 {
			t.Errorf("%s: %v", name, d)
		}
		if got != want {
			t.Errorf("%s: danger from %q, want %q", name, got, want)
		}
	}
	if d := target(t, f, "reset").Dangers[0]; d.Command != "docker compose down -v" {
		t.Errorf("command %q", d.Command)
	}
}
