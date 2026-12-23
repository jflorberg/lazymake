package makefile

import (
	"path/filepath"
	"testing"
)

func TestCommandsThatAsk(t *testing.T) {
	const vars = "COMPOSE := docker compose --env-file .env\n"
	for recipe, want := range map[string]string{
		`@read -p "Secret; or not: " x; echo "$$x"`:        "read",
		`@read -rs x && save`:                              "read",
		`@read name`:                                       "read",
		`@printf 'Name? '; IFS= read -r n; echo $$n`:       "read",
		`@if [ -z "$$A" ]; then read -p "A: " A; fi`:       "read",
		`@bash -c 'read -s -p "Key: " k; echo $$k > .key'`: "read",
		`@read x < /dev/tty`:                               "read",
		"$(COMPOSE) exec postgres psql -U x":               "docker compose exec",
		"$(COMPOSE) exec -T api seed":                      "",
		"$(COMPOSE) exec postgres psql -d shop":            "docker compose exec",
		"$(COMPOSE) exec -u root -T api seed":              "",
		"$(COMPOSE) exec -d api seed":                      "",
		"$(COMPOSE) run --rm app npm test":                 "",
		"$(COMPOSE) up -d":                                 "",
		"docker exec -it db bash":                          "docker exec -it",
		"docker run --rm -i -t alpine sh":                  "docker run -it",
		"docker run --rm alpine echo it":                   "",
		"kubectl -n x exec -ti pod -- sh":                  "kubectl exec -it",
		"psql $$URL":                                       "psql",
		"psql $$URL -c 'select 1'":                         "",
		"psql $$URL < dump.sql":                            "",
		"cat dump.sql | psql $$URL":                        "",
		"vim notes":                                        "vim",
		"cat list | while read -r x; do echo $$x; done":    "",
		"while IFS= read -r x; do echo $$x; done < list":   "",
		"read -r VERSION < VERSION":                        "",
		"git log | read x":                                 "",
		`@echo "read -p this; read the docs"`:              "",
		`@echo read the docs`:                              "",
		"go run ./cmd/read -p x":                           "",
		"npm run dev & npm test":                           "",
		"# read x":                                         "",
	} {
		f := parse(t, map[string]string{"Makefile": vars + "x:\n\t" + recipe + "\n"})
		if got := target(t, f, "x").Input; got != want {
			t.Errorf("%s: got %q, want %q", recipe, got, want)
		}
	}
}

func TestSubcommands(t *testing.T) {
	f := parse(t, map[string]string{
		"ops.sh": `#!/usr/bin/env bash
die() { echo "error: $*" >&2; exit 1; }
confirm() {
  [ -n "$YES" ] && return
  read -r -p "$1 [y/N] " answer || true
  case "$answer" in
    y|yes) ;;
    *) die "stopped; confirm it" ;;
  esac
}
unit() {
  read -r sub svc <<<"$1"
}
cmd_logs() {
  unit x
  echo "confirm nothing"
}
cmd_deploy() {
  PULLED=1 exec "$ROOT/scripts/ops.sh" _apply
}
cmd_secret() {
  token="$(ask_token)"
}
ask_token() {
  read -rs token
}
main() {
  case "${1:-}" in
    logs | tail) cmd_logs ;;
    deploy) cmd_deploy ;;
    _apply)
      if changed; then confirm "Deploy?"; fi
      ;;
    again) "$0" secret ;;
    secret) cmd_secret ;;
    *) confirm "What?" ;;
  esac
}
main "$@"; exit
`,
		"Makefile": `
RUN := ./ops.sh
logs:
	@$(RUN) logs
tail:
	@$(RUN) tail
deploy:
	@YES=$(YES) $(RUN) $@
again:
	@$(RUN) $@
secret:
	@bash ops.sh secret
any:
	@$(RUN) $$WHAT
none:
	@$(RUN)
`})
	for name, want := range map[string]string{
		"logs": "", "tail": "", "none": "", "deploy": "ops.sh line 5",
		"secret": "ops.sh line 25", "again": "ops.sh line 25", "any": "ops.sh line 5",
	} {
		if got := target(t, f, name).Input; got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestScriptsThatAsk(t *testing.T) {
	f := parse(t, map[string]string{
		"ask.sh":    "#!/usr/bin/env bash\nset -e\n# read x\ncat <<EOF\nread x\nEOF\nread -rsp \"Secret: \" \\\n  s\n",
		"plain.sh":  "#!/bin/sh\necho hi | while read x; do echo $x; done\n",
		"outer.sh":  "#!/bin/sh\n./ask.sh\n",
		"loop.sh":   "#!/bin/sh\n./loop.sh\n",
		"noext":     "#!/bin/bash\nread answer\n",
		"binary":    "\x7fELF\nread x\n",
		"ask.py":    "import getpass\n# input()\nkey = getpass.getpass()\n",
		"quiet.py":  "parse_input(x)\nself.input(x)\n",
		"other.txt": "read x\n",
		"Makefile": `
secret:
	@./ask.sh
viabash:
	@bash -e "ask.sh" arg
outer:
	NAME=x ./outer.sh
plain:
	./plain.sh
loop:
	./loop.sh
noext:
	./noext
binary:
	./binary
python:
	python3 ask.py
quiet:
	python3 quiet.py
gone:
	./gone.sh; cat ./other.txt
deploy: secret
	echo
again:
	$(MAKE) deploy
subdir:
	cd .. && ./ask.sh
`})
	for name, want := range map[string]string{
		"secret": "ask.sh line 7", "viabash": "ask.sh line 7", "outer": "ask.sh line 7",
		"plain": "", "loop": "", "noext": "noext line 2", "binary": "",
		"python": "ask.py line 3", "quiet": "", "gone": "",
		"deploy": "ask.sh line 7", "again": "ask.sh line 7", "subdir": "",
	} {
		if got := target(t, f, name).Input; got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	found := false
	for _, s := range f.Sources {
		found = found || filepath.Base(s) == "ask.sh"
	}
	if !found {
		t.Error("a script that was read should be watched for changes")
	}
}
