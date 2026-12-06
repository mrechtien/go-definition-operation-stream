# Shortcuts for building, testing and trying fsc. Run `make` for the list.
#
# Packages are those of this module (./...); the src/ prototype is a module
# of its own and is not touched by these targets.

GO      ?= go
BIN     ?= bin
FSC     := $(BIN)/fsc
FILE    ?= examples/01-basics.fsc
ARGS    ?=
COVER   ?= coverage.out

# examples that run offline, and the one that needs the network
EXAMPLES     := $(filter-out examples/05-curl-json.fsc,$(wildcard examples/*.fsc))
NET_EXAMPLES := examples/05-curl-json.fsc

.DEFAULT_GOAL := help
.PHONY: help build install run repl check-file ops examples examples-net test \
	test-race cover cover-html vet fmt fmt-check tidy verify clean

## help: list the targets
help:
	@echo "usage: make <target> [FILE=examples/x.fsc] [ARGS='-def name=value']"
	@echo
	@awk 'sub(/^## /, "") { i = index($$0, ": "); printf "  %-13s %s\n", substr($$0, 1, i - 1), substr($$0, i + 2) }' $(MAKEFILE_LIST)

## build: build the fsc binary into bin/
build:
	$(GO) build -o $(FSC) ./cmd/fsc

## install: install fsc into GOBIN (or GOPATH/bin)
install:
	$(GO) install ./cmd/fsc

## run: run FILE with ARGS, e.g. make run FILE=examples/02-shell.fsc ARGS='-def text="a b"'
run:
	$(GO) run ./cmd/fsc run $(FILE) $(ARGS)

## repl: build a chain line by line; make repl FILE=x.fsc starts from a file
repl: build
	$(FSC) repl $(if $(filter command line,$(origin FILE)),$(FILE))

## check-file: validate FILE without running it
check-file:
	$(GO) run ./cmd/fsc check $(FILE)

## ops: list the builtin operators
ops:
	@$(GO) run ./cmd/fsc ops

## examples: run every offline example
examples: build
	@for f in $(EXAMPLES); do \
		echo "== $$f"; \
		$(FSC) run $$f || exit 1; \
	done

## examples-net: run the examples that need network access
examples-net: build
	@for f in $(NET_EXAMPLES); do \
		echo "== $$f"; \
		$(FSC) run $$f || exit 1; \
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
