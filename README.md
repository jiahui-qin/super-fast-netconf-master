# lighty-go

A single-binary, embeddable Go replacement for lighty.io's YANG / NETCONF /
RESTCONF runtime: no Java, no OSGi/Karaf/ODL. Design goals are simpler, lighter,
easier to use and fast:

| Budget | Target |
|---|---|
| Cold start to serving | < 50 ms |
| Resident RSS | < 30 MB |
| Single binary size | < 15 MB |
| NETCONF `get`/`get-config` throughput | 10k–50k rpc/s (measured, see below) |

> **Status: round 2 — architecture & foundation hardening.** The frozen
> contracts (`internal/model`, `internal/api`), the shared scalar value layer
> (`internal/value`), event bus, RPC registry + built-in example handlers,
> StateProvider skeleton, minimal P0 `example-system` model, CLI skeleton and
> a reproducible benchmark-harness self-test are in place and tested. Protocol,
> YANG and datastore implementations remain stubs that report "not
> implemented"; they land in the following milestones. See
> [`docs/ARCH.md`](docs/ARCH.md).

## Quick start (fixed CLI contract)

```sh
go build -o bin/lighty ./cmd/lighty

bin/lighty version
bin/lighty yang validate --models models

bin/lighty serve --models models \
  --netconf-addr 127.0.0.1:8300 --restconf-addr 127.0.0.1:8181 \
  --username admin --password admin
# stdout prints exactly: LIGHTY READY
```

Benchmark:

```sh
bash scripts/bench.sh
# ends with METRIC startup_ms=..., METRIC rss_mb=..., METRIC binary_mb=...,
# METRIC netconf_rps=..., METRIC restconf_rps=..., METRIC yang_parse_ms=...
```

Embedded SDK (~5 lines) — see `pkg/lighty`. MVP SDK boundary: starts/stops a
node and reports the actual bound addresses (`Node.NetconfAddr()` /
`RestconfAddr()`, supporting `:0`); public data/RPC/notification access is P1
(`docs/ARCH.md` §11.5).

```go
node, err := lighty.Start(ctx, lighty.Config{
	Models:      []string{"models"},
	NetconfAddr: "127.0.0.1:8300", RestconfAddr: "127.0.0.1:8181",
	Username: "admin", Password: "admin",
})
if err != nil { return err }
defer node.Close(context.Background())
```

## Layout

| Path | Ownership |
|---|---|
| `docs/ARCH.md` | Architecture and frozen contracts (single source of truth) |
| `docs/research/` | Upstream lighty / protocol scope research (read-only input) |
| `internal/model` | Frozen shared types: schema, data tree, path, value, edit, error, event |
| `internal/api` | Frozen cross-package interfaces (SchemaProvider, DataStore, Codec, Notifier, RPCService, StateProvider, Services…) |
| `internal/value` | Shared scalar parse/normalize/validate layer (sole implementation for all modules) |
| `internal/yang` | YANG 1.0/1.1 parser, module loader, schema compiler |
| `internal/datastore` | In-memory running/candidate/startup engine, transactions, locks, validation |
| `internal/codec` | XML (RFC 7950) / JSON (RFC 7951) codec |
| `internal/netconf` | NETCONF over SSH server (RFC 6241/6242/6022/5277) |
| `internal/restconf` | RESTCONF HTTP server (RFC 8040) |
| `internal/server` | Runtime assembly, event bus, authenticator, lifecycle |
| `pkg/lighty` | Public embeddable Go SDK |
| `cmd/lighty` | Single-binary CLI |
| `bench/`, `scripts/bench.sh` | Benchmark harness and load generator |
| `e2e/` | Black-box end-to-end tests |
| `models/` | Embedded standard models (M4) and minimal P0 `example-system@2026-12-25.yang` |
| `examples/` | SDK examples and sample data |
| `reference/` | Read-only upstream lighty checkout (git-ignored) |

## Development

```sh
make build        # bin/lighty + bin/lighty-bench
make test         # go test ./... (unit/contract tests; e2e is behind -tags=e2e)
make test-harness # python3 bench/test_harness.py + bench/test_seed.py (reproducible; 8+4 cases)
make vet          # go vet ./...
make e2e          # go test -tags=e2e ./e2e/... (black-box; requires build)
make bench        # build + bash scripts/bench.sh
make check        # test + test-harness + vet
```
