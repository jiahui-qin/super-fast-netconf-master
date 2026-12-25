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

> **Status: round 1 — architecture & foundation.** The frozen contracts
> (`internal/model`, `internal/api`), CLI skeleton, module stubs, benchmark
> contract and directory skeleton are in place and compile. Protocol, YANG and
> datastore implementations are stubs that report "not implemented"; they land
> in the following milestones. See [`docs/ARCH.md`](docs/ARCH.md).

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

Embedded SDK (~5 lines) — see `pkg/lighty`:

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
| `internal/api` | Frozen cross-package interfaces (SchemaProvider, DataStore, Codec, Notifier, Services…) |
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
| `models/` | Embedded standard and example YANG models |
| `examples/` | SDK examples and sample data |
| `reference/` | Read-only upstream lighty checkout (git-ignored) |

## Development

```sh
make build     # bin/lighty + bin/lighty-bench
make test      # go test ./...
make vet       # go vet ./...
make bench     # build + bash scripts/bench.sh
```
