# Shortcuts for building, testing and trying DefOpS. Run `make` for the list.
#
# Packages are those of this module (./...).

GO      ?= go
BIN     ?= bin
DEFOPS  := $(BIN)/defops
FILE    ?= examples/01-basics.dos
ARGS    ?=
COVER   ?= coverage.out

# The binary is built without cgo, so on Linux it is statically linked and
# runs on any distribution (net and os/user use Go's own resolver and user
# lookup). On macOS it links only the system libraries every Mac has.
# -trimpath keeps the paths of this machine out of it. Tests keep cgo:
# the race detector needs it.
BUILD_ENV   := CGO_ENABLED=0
BUILD_FLAGS ?= -trimpath

# examples that run offline, the ones that need the network, and the one
# that reads what is piped in, with the data it gets
NET_EXAMPLES   := examples/05-curl-json.dos examples/11-http.dos
STDIN_EXAMPLE  := examples/13-stdin.dos
STDIN_DATA     := examples/data/scores.csv
EXAMPLES       := $(filter-out $(NET_EXAMPLES) $(STDIN_EXAMPLE),$(wildcard examples/*.dos))

.DEFAULT_GOAL := help
.PHONY: help build install run edit check-file ops docs examples examples-net test \
	test-race cover cover-html vet fmt fmt-check tidy verify clean

## help: list the targets
help:
	@echo "usage: make <target> [FILE=examples/x.dos] [ARGS='-def name=value']"
	@echo
	@awk 'sub(/^## /, "") { i = index($$0, ": "); printf "  %-13s %s\n", substr($$0, 1, i - 1), substr($$0, i + 2) }' $(MAKEFILE_LIST)

## build: build the defops binary into bin/
build:
	$(BUILD_ENV) $(GO) build $(BUILD_FLAGS) -o $(DEFOPS) ./cmd/defops

## install: install defops into GOBIN (or GOPATH/bin)
install:
	$(BUILD_ENV) $(GO) install $(BUILD_FLAGS) ./cmd/defops

## run: run FILE with ARGS, e.g. make run FILE=examples/02-shell.dos ARGS='-def text="a b"'
run:
	$(GO) run ./cmd/defops run $(FILE) $(ARGS)

## edit: edit a chain in the full-screen editor; make edit FILE=x.dos opens a file
edit: build
	$(DEFOPS) edit $(if $(filter command line,$(origin FILE)),$(FILE))

## check-file: validate FILE without running it
check-file:
	$(GO) run ./cmd/defops check $(FILE)

## ops: list the builtin operations
ops:
	@$(GO) run ./cmd/defops ops

## examples: run every offline example
examples: build
	@for f in $(EXAMPLES); do \
		echo "== $$f"; \
		$(DEFOPS) run $$f < /dev/null || exit 1; \
	done
	@echo "== $(STDIN_EXAMPLE) < $(STDIN_DATA)"
	@$(DEFOPS) run $(STDIN_EXAMPLE) < $(STDIN_DATA)

## examples-net: run the examples that need network access
examples-net: build
	@for f in $(NET_EXAMPLES); do \
		echo "== $$f"; \
		$(DEFOPS) run $$f || exit 1; \
	done

## test: run the tests
test:
	$(GO) test ./...

## test-race: run the tests with the race detector, without the test cache
test-race:
	$(GO) test -race -count=1 ./...

## cover: run the tests with coverage and print the total
cover:
	$(GO) test -coverprofile=$(COVER) ./...
	$(GO) tool cover -func=$(COVER) | tail -1

## cover-html: open the coverage report in a browser
cover-html: cover
	$(GO) tool cover -html=$(COVER)

## docs: write docs/operations.md from the operations' definitions
docs:
	$(GO) run ./cmd/defops ops -md > docs/operations.md

## vet: run go vet
vet:
	$(GO) vet ./...

## fmt: format the code
fmt:
	$(GO) fmt ./...

## fmt-check: fail if any file is not formatted
fmt-check:
	@unformatted="$$(gofmt -l $$($(GO) list -f '{{.Dir}}' ./...))"; \
	if [ -n "$$unformatted" ]; then \
		echo "not formatted (run make fmt):"; echo "$$unformatted"; exit 1; \
	fi

## tidy: tidy go.mod and go.sum
tidy:
	$(GO) mod tidy

## verify: everything a commit should pass: fmt-check, vet, race tests, examples
verify: fmt-check vet test-race examples

## clean: remove build and coverage output
clean:
	rm -rf $(BIN) $(COVER)
