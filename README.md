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

## Install

```sh
brew install jflorberg/tap/lazymake
```

Use the full name: `brew install lazymake` is a different program with the same
name. `brew upgrade` gets new versions.

Without Homebrew:

```sh
curl -fsSL https://raw.githubusercontent.com/jflorberg/lazymake/main/install.sh | sh
```

This puts the latest [release](https://github.com/jflorberg/lazymake/releases) in
`~/.local/bin`, after checking its checksum. Run it again to update. To remove
lazymake, delete `~/.local/bin/lazymake`.

With Go: `go install github.com/jflorberg/lazymake/cmd/lazymake@latest`. From a
clone: `make install`.

Works on macOS and Linux; the tests pass on both. There is no native Windows
version, since stopping a target and everything it started relies on Unix process
groups. On Windows, use it inside WSL.

## Run

```sh
cd some/project
lazymake              # or: lazymake -C dir, lazymake -f other.mk
lazymake -list        # just print the targets
```

## Keys

| Key | Does |
|---|---|
| `enter` | Run, or go to the output if it is running |
| `a` | Fill in arguments and run |
| `t` | Run in the real terminal |
| `b` | Run in the background, also when `enter` would use the terminal |
| `x` | Stop; press again to kill |
| `r` | Run again with the same arguments |
| `/` | Filter by name, section or description |
| `tab` | Switch between the list and the output |
| `v` / `z` | Show the recipe / zoom the output |
| `c` | Choose a colour theme |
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

## Arguments

`a` opens a form with a field for each variable the target can be given, so
there is nothing to look up. They are found in the Makefile:

```makefile
migrate-new: ## Create a migration: make migrate-new name=add_meals
	@[ -n "$(name)" ] || (echo "name is missing" && exit 1)

token: ## Print an access token (user=anna|erik|sam)
	@./token.sh $(or $(user),anna)
```

- Variables the recipe uses that nothing sets, or that are set with `?=`.
- `NAME=value` in the description gives an example, and `NAME=a|b|c` a list to
  step through with the left and right arrows.
- When the recipe stops without a value, `enter` opens the form by itself.

A last field takes anything else, such as `-j4`. What was filled in is
remembered until lazymake is closed. It is not written to disk, since arguments
can be secrets.

## Targets that ask for input

Some targets ask for a password or a yes, or open something like `psql`.
`enter` runs those in your own terminal, and lazymake comes back when they are
done. It never sees what you type. Other targets keep running meanwhile.

- lazymake finds them by reading the recipe, and the shell and Python scripts
  it runs, for things like `read`, `docker exec -it` and `getpass()`. For a
  script with subcommands, only the one the target uses counts.
- When it misses one and the run fails for lack of a terminal, it asks whether
  to run it there. A yes is remembered for that target, and `b` undoes it.
- If a target asks and lazymake didn't notice, use `t`. Without a terminal, a
  script may carry on with an empty answer.

Don't put secrets in the argument form: arguments are visible in the process
list.

## Themes

`c` opens the list, moving through it previews, and `enter` saves the choice in
`~/.config/lazymake/config.json` (or under `$XDG_CONFIG_HOME`). The first theme,
Terminal, uses the terminal's own colours.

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
- **Background runs get no input.** See the section above on targets that ask.
- The Makefile is read again when it changes. The last 10,000 lines or so of
  output are kept per target.

## Releasing

From an up-to-date `main`:

```sh
make release VERSION=v0.2.0
```

This tests, builds, publishes the release and updates the
[Homebrew tap](https://github.com/jflorberg/homebrew-tap).

Pushing a version tag also works. GitHub Actions then does the same, with two
differences: it tests on Linux only, and it has no access to the tap, so run
`make tap VERSION=v0.2.0` afterwards.

## License

[MIT](LICENSE)
