# Shortcuts for building, testing and trying sot. Run `make` for the list.
#
# Packages are those of this module (./...); the src/ prototype is a module
# of its own and is not touched by these targets.

GO      ?= go
BIN     ?= bin
SOT     := $(BIN)/sot
FILE    ?= examples/01-basics.sot
ARGS    ?=
COVER   ?= coverage.out

# examples that run offline, and the one that needs the network
EXAMPLES     := $(filter-out examples/05-curl-json.sot examples/11-http.sot,$(wildcard examples/*.sot))
NET_EXAMPLES := examples/05-curl-json.sot examples/11-http.sot

.DEFAULT_GOAL := help
.PHONY: help build install run edit check-file ops examples examples-net test \
	test-race cover cover-html vet fmt fmt-check tidy verify clean

## help: list the targets
help:
	@echo "usage: make <target> [FILE=examples/x.sot] [ARGS='-def name=value']"
	@echo
	@awk 'sub(/^## /, "") { i = index($$0, ": "); printf "  %-13s %s\n", substr($$0, 1, i - 1), substr($$0, i + 2) }' $(MAKEFILE_LIST)

## build: build the sot binary into bin/
build:
	$(GO) build -o $(SOT) ./cmd/sot

## install: install sot into GOBIN (or GOPATH/bin)
install:
	$(GO) install ./cmd/sot

## run: run FILE with ARGS, e.g. make run FILE=examples/02-shell.sot ARGS='-def text="a b"'
run:
	$(GO) run ./cmd/sot run $(FILE) $(ARGS)

## edit: edit a chain in the full-screen editor; make edit FILE=x.sot opens a file
edit: build
	$(SOT) edit $(if $(filter command line,$(origin FILE)),$(FILE))

## check-file: validate FILE without running it
check-file:
	$(GO) run ./cmd/sot check $(FILE)

## ops: list the builtin operators
ops:
	@$(GO) run ./cmd/sot ops

## examples: run every offline example
examples: build
	@for f in $(EXAMPLES); do \
		echo "== $$f"; \
		$(SOT) run $$f || exit 1; \
	done

## examples-net: run the examples that need network access
examples-net: build
	@for f in $(NET_EXAMPLES); do \
		echo "== $$f"; \
		$(SOT) run $$f || exit 1; \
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
