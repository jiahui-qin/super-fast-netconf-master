GO ?= go
BIN := bin/lighty
BENCH_BIN := bin/lighty-bench

.PHONY: all build test vet bench fmt clean

all: build

build:
	$(GO) build -o $(BIN) ./cmd/lighty
	$(GO) build -o $(BENCH_BIN) ./bench/loadgen

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

bench: build
	bash scripts/bench.sh

fmt:
	gofmt -w cmd internal pkg bench models

clean:
	rm -rf bin
