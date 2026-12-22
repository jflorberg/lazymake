package makefile

import (
	"reflect"
	"testing"
)

func TestParams(t *testing.T) {
	t.Setenv("LAZYMAKE_TEST_ENV", "x")
	f := parse(t, map[string]string{"Makefile": `
TAG ?= dev
HASH ?= $(shell git rev-parse HEAD)
SEED ?= .seed
LAZYMAKE_TEST_ENV ?= fallback
LDFLAGS := -X main.version=$(TAG)
GO = go
define SCRIPT
endef
new: ## Create a migration: make new name=add_meals
	@[ -n "$(name)" ] || (echo "usage: make new name=add_meals" && exit 1)
	$(GO) run create $(name)
token: ## Print a token (user=anna|erik|sam)
	@token.sh $(or $(user),anna)
logs: ## Tail logs (s=api to filter one service)
	docker compose logs -f $(s) $(if $(since),--since $(since))
build:
	$(GO) build -ldflags "$(LDFLAGS)" -X $(HASH) -o $@ $(HOME)
check:
	$(if $(env),,$(error env is not set))
	rm -f "$$SEED" "$$OTHER"
filter:
	@if [ -n "$(only)" ]; then echo "$(only:.go=)"; fi
none: DEBUG = 1
none: ## Nothing to fill in. Uses .env
	$(MAKE) $(DEBUG) $(SCRIPT) $(RM) $@ $(foreach l,a b,$(l)) $(call SCRIPT,x)
env:
	echo $(LAZYMAKE_TEST_ENV)
script: ## Runs elsewhere, for example with MODE=<fast>
	./x.sh
`})
	for name, want := range map[string][]Param{
		"new":    {{Name: "name", Example: "add_meals", Required: true}},
		"token":  {{Name: "user", Default: "anna", Choices: []string{"anna", "erik", "sam"}}},
		"logs":   {{Name: "s", Example: "api"}, {Name: "since"}},
		"build":  {{Name: "TAG", Default: "dev"}, {Name: "HASH", Default: "$(shell git rev-parse HEAD)"}},
		"check":  {{Name: "env", Required: true}, {Name: "SEED", Default: ".seed"}},
		"filter": {{Name: "only"}},
		"none":   nil,
		"env":    {{Name: "LAZYMAKE_TEST_ENV", Default: "fallback"}},
		"script": {{Name: "MODE", Example: "<fast>"}},
	} {
		if got := target(t, f, name).Params; !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
	}
	if got := target(t, f, "token").Params[0].Hint(); got != "anna | erik | sam, default anna" {
		t.Errorf("hint %q", got)
	}
}
