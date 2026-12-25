GO ?= go
BIN := bin/lighty
BENCH_BIN := bin/lighty-bench

.PHONY: all build test test-harness vet e2e bench fmt clean check

all: build

build:
	$(GO) build -o $(BIN) ./cmd/lighty
	$(GO) build -o $(BENCH_BIN) ./bench/loadgen

# Default gate: unit/contract tests only (e2e is behind the e2e build tag).
test:
	$(GO) test ./...

# Reproducible benchmark-harness self-test (dummy binaries) and seed contract test.
test-harness:
	python3 bench/test_harness.py
	python3 bench/test_seed.py

vet:
	$(GO) vet ./...

# Black-box end-to-end tests (requires bin/lighty; not part of the default gate).
e2e: build
	$(GO) test -tags=e2e ./e2e/...

bench: build
	bash scripts/bench.sh

check: test test-harness vet

fmt:
	gofmt -w cmd internal pkg bench models e2e

clean:
	rm -rf bin
