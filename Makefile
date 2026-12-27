# Local targets that mirror CI (.github/workflows). Plain `make` only builds; `make check` runs the checks that need no node and
# no image, and `make help` lists all targets.

SHELL    := bash
GO       ?= go
GOLANGCI ?= github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
FUZZTIME ?= 30s
CROSS_OS ?= linux darwin freebsd netbsd openbsd
# Empty where neither git nor the archive says it, which leaves the version to what Go knows.
STAMP     = $(shell scripts/version.sh 2>/dev/null)
# go test says nothing of a test that was skipped.
SKIPPED   = [ -n "$$PARLIAMENT_TYTO" ] || echo "NOT RUN: the tests with real nodes, as PARLIAMENT_TYTO is not set. See make real"

.PHONY: build test race fuzz fmt lint cross spdx check real images reference dist clean help

## build: every package, and the program as ./parliament
build:
	$(GO) build ./...
	$(GO) build -ldflags '-X github.com/sineferro/flightpath/program.stamped=$(STAMP)' -o ./parliament .

## test: every test. Those with real nodes are skipped where the environment names none
test:
	$(GO) test ./...
	@$(SKIPPED)

## race: the same under the race detector
race:
	$(GO) test -race ./...

## fuzz: run each fuzz target for FUZZTIME (default 30s); test runs only their seeds
fuzz:
	@failed=""; pkgs=$$($(GO) list ./...) || exit 1; for pkg in $$pkgs; do \
		list=$$($(GO) test -list '^Fuzz' $$pkg) || { echo "fuzz: cannot list $$pkg"; exit 1; }; \
		for target in $$(grep '^Fuzz' <<<"$$list" || true); do \
			echo "$$pkg $$target"; \
			$(GO) test -run '^$$' -fuzz "^$$target$$" -fuzztime $(FUZZTIME) $$pkg || failed="$$failed $$pkg.$$target"; \
		done; \
	done; \
	if [ -n "$$failed" ]; then echo "fuzz failures:$$failed"; exit 1; fi

## fmt: rewrite files with the configured formatters (gofmt)
fmt:
	$(GO) run $(GOLANGCI) fmt

## reference: what docs/reference has from the code. The tests fail where it is not what this writes
reference:
	$(GO) test -count=1 -run '^Test(Reference|Schema)IsWritten$$' ./internal/command ./api -update

## real: every test, with the real nodes of PARLIAMENT_TYTO on PARLIAMENT_ROOST
real:
	test -x "$(PARLIAMENT_TYTO)" && test -d "$(PARLIAMENT_ROOST)"
	$(GO) test -count=1 -p 1 ./...
	@[ "$$($(GO) env GOOS)" = linux ] || echo "NOT RUN: the tests that need Linux, which are most of internal/command/e2e"

## lint: gofmt, go vet and golangci-lint (.golangci.yml)
lint:
	test -z "$$(gofmt -l .)"
	$(GO) vet ./...
	$(GO) run $(GOLANGCI) run

## cross: every package builds and vets, tests included, on each unix of CROSS_OS
cross:
	@set -e; for os in $(CROSS_OS); do echo "cross: $$os"; export GOOS=$$os GOARCH=amd64; \
		$(GO) build ./...; $(GO) vet ./...; done

## spdx: every .go file has its SPDX line
spdx:
	scripts/check-spdx.sh

## check: the checks that need nothing else
check: build lint cross spdx test race
	@$(SKIPPED)

## dist: the program for each system that a release has, checked, and the licences, into local/dist
dist:
	scripts/build-release.sh local/dist

## images: the images of a lab, built, and a lab of each kind of network. It needs docker, or CLI=nerdctl, and the network
images:
	scripts/check-images.sh

## clean: remove the built binary and the test cache
clean:
	$(GO) clean .
	$(GO) clean -testcache

## help: list targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/^## //'
