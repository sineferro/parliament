# What CI runs (.github/workflows), and more. Plain `make` only builds; `make check` runs all that CI does but what needs real
# nodes or images, and `make help` lists all targets.

SHELL    := bash
GO       ?= go
GOLANGCI ?= github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
FUZZTIME ?= 30s
CROSS_OS ?= linux darwin freebsd netbsd openbsd
# Empty where neither git nor the archive says it, which leaves the version to what Go knows.
STAMP     = $(shell scripts/version.sh 2>/dev/null)
# COUNT=1 runs every test again. Without it, Go keeps the result of a test whose package and inputs have not changed.
COUNT    ?=
TESTFLAGS = $(if $(COUNT),-count=$(COUNT))
# go test says nothing of a test that was skipped.
SKIPPED   = [ -n "$$PARLIAMENT_TYTO" ] || echo "NOT RUN: the tests with real nodes, as PARLIAMENT_TYTO is not set. See make real"

.PHONY: build test race fuzz fmt lint cross spdx check real real-contract real-beside images reference dist \
	test-image-names test-action verdict clean help

## build: every package, and the program as ./parliament
build:
	$(GO) build ./...
	$(GO) build -ldflags '-X main.stamped=$(STAMP)' -o ./parliament .

## test: every test. Those with real nodes are skipped where the environment names none
test:
	$(GO) test $(TESTFLAGS) ./...
	@$(SKIPPED)

## race: the same under the race detector
race:
	$(GO) test -race $(TESTFLAGS) ./...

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

## real-contract: those of docs/reference/contract.md alone, by their names, and with the reason of each that is skipped
real-contract:
	test -x "$(PARLIAMENT_TYTO)" && test -d "$(PARLIAMENT_ROOST)"
	$(GO) test -count=1 -v -run '^(TestDriven|TestContractNamesItsTests)$$' ./internal/serve

## real-beside: those with a real flightpath and a real updraft beside the site, both built from the modules that go.mod names
real-beside:
	test -x "$(PARLIAMENT_TYTO)" && test -d "$(PARLIAMENT_ROOST)"
	@set -e; for name in flightpath updraft; do \
		$(GO) mod download github.com/sineferro/$$name; \
		$(GO) build -C "$$($(GO) list -m -f '{{.Dir}}' github.com/sineferro/$$name)" -o "$(CURDIR)/local/beside/$$name" .; \
	done
	PARLIAMENT_FLIGHTPATH="$(CURDIR)/local/beside/flightpath" PARLIAMENT_UPDRAFT="$(CURDIR)/local/beside/updraft" \
		$(GO) test -count=1 -p 1 -run 'Updraft|Flightpath|EachForm|EveryForm|Simulators' \
		./fabrics ./plant ./internal/serve ./internal/command/e2e

## lint: gofmt, go vet and golangci-lint (.golangci.yml)
lint:
	test -z "$$(gofmt -l .)"
	$(GO) vet ./...
	$(GO) run $(GOLANGCI) run

## cross: every package builds and vets, tests included, on each unix of CROSS_OS
cross:
	@set -e; for os in $(CROSS_OS); do echo "cross: $$os"; export GOOS=$$os GOARCH=amd64; \
		$(GO) build ./...; $(GO) vet ./...; done

## spdx: every source file names its licence
spdx:
	$(GO) test -count=1 -run '^TestEveryFileNamesItsLicense$$' .

## check: all that CI runs but what needs real nodes or images, with no test result from the cache
check: COUNT := 1
check: build lint cross test-image-names test race dist
	@echo 'check: passed. CI also runs, and this did not:'
	@echo '  make real real-contract  needs a tyto and its test roost, as PARLIAMENT_TYTO and PARLIAMENT_ROOST'
	@echo '  make real-beside         needs the same'
	@echo '  make test-action         needs a tyto too, and node'
	@echo '  make images              needs docker or nerdctl'
	@echo '  the action, action.yml, used in a job of GitHub, where make test-action has a stand-in for that'

## dist: the program for each system that a release has, checked, and the licences, into local/dist
dist:
	scripts/build-release.sh local/dist

## images: the images of a lab, built, and a lab of each kind of network. It needs docker, or CLI=nerdctl, and the network
images:
	scripts/check-images.sh

## test-image-names: the script that says which release the image tag latest is of
test-image-names:
	scripts/test-image-names.sh

## test-action: the action of action.yml, run as GitHub would, on the tyto of PARLIAMENT_TYTO. It needs node, curl and jq
test-action: build
	test -x "$(PARLIAMENT_TYTO)"
	scripts/test-action.sh ./parliament "$(PARLIAMENT_TYTO)"

## verdict: fail unless each word of RESULTS is success. The job "ci" judges the other jobs so
verdict:
	@[ -n "$$RESULTS" ] || { echo 'verdict: RESULTS is empty'; exit 1; }
	@for r in $$RESULTS; do [ "$$r" = success ] || { echo "a run ended $$r"; exit 1; }; done

## clean: remove the built binary and the test cache
clean:
	$(GO) clean .
	$(GO) clean -testcache

## help: list targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/^## //'
