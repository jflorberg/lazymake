# lazymake

A terminal UI for Makefiles: browse targets, run several at once, watch them live.

```
╭─ Targets ────────────────╮╭─ api ──────────────────────────────── running 5s ─╮
│ Servers                  ││ GET /items/11 200                                 │
│ ● api                 5s ││ GET /items/12 200                                 │
│ ● worker              4s ││ GET /items/13 200                                 │
│                          ││ GET /items/14 200                                 │
│ Tools                    ││ GET /items/15 200                                 │
│ ✓ pull              0.4s ││ GET /items/16 200                                 │
│ ✗ fail              0.0s ││ GET /items/17 200                                 │
╰──────────────────────────╯╰───────────────────────────────────────────────────╯
 Start the API and log requests
 enter run  a args  t terminal  x stop  r rerun  / filter  tab switch  ? help
```

## Install and run

```sh
make install          # puts lazymake in $(go env GOPATH)/bin
cd some/project
lazymake              # or: lazymake -C dir, lazymake -f other.mk
lazymake -list        # just print the targets
```

macOS and other Unix systems. Tested on macOS only so far.

## Keys

| Key | Does |
|---|---|
| `enter` | Run, or go to the output if it is running |
| `a` | Run with arguments, such as `name=add_meals` |
| `t` | Run in the real terminal, for targets that ask for input |
| `x` | Stop; press again to kill |
| `r` | Run again with the same arguments |
| `/` | Filter by name, section or description |
| `tab` | Switch between the list and the output |
| `v` / `z` | Show the recipe / zoom the output |
| `.` | Also list targets that look like files |
| `?` / `q` | All keys / quit |

## Descriptions and sections

No changes to the Makefile are needed. Descriptions are picked up from any of these:

```makefile
build: ## Build the app

## test: run the tests
test:

## Start the dev stack.
dev:

help:
	@echo "  make lint    Lint everything"
```

Sections come from `##@ Title`, `# --- Title ---`, or a title between two lines of `# =====`.

## Good to know

- **Opening lazymake runs nothing.** The Makefile is read as text. Target names
  that come from `$(shell ...)` or other functions than `addprefix` and
  `addsuffix` are not listed, and neither are pattern rules (`%.o`).
- **Targets that can't be undone ask first** and are marked `!` in the list. Only
  `y` runs them. This covers deleted Docker volumes, `DROP DATABASE`,
  `git reset --hard`, `terraform destroy` and the like, `rm -r` outside the
  project, and descriptions with the word DESTRUCTIVE, also when another target
  does it (`clean: reset`). `rm -rf bin` does not ask. It is a safety net, not a
  guarantee: scripts and Makefiles in other directories are not looked into.
- **Stopping stops everything the target started.** First SIGINT, then SIGTERM,
  then SIGKILL, for the whole process group. Quitting does the same.
- **Servers a target leaves in the background keep running** after the target
  has finished, as they do in a shell. lazymake does not stop those.
- **Background runs get no input,** so a prompt fails at once instead of
  hanging. Use `t` for those.
- The Makefile is read again when it changes. The last 10,000 lines or so of
  output are kept per target.
