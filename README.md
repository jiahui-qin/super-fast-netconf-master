# lighty-go

A single-binary, embeddable Go replacement for lighty.io's YANG / NETCONF /
RESTCONF runtime: no Java, no OSGi/Karaf/ODL. Design goals are simpler, lighter,
easier to use and fast:

| Budget | Target |
|---|---|
| Cold start to serving | < 50 ms |
| Resident RSS | < 30 MB |
| Single binary size | < 15 MB |
| NETCONF/RESTCONF throughput | target 10k–50k rpc/s; measured 9.1k NETCONF / 19.3k RESTCONF with codec path uncached (see below) |

> **Status (implemented):** the full runtime is implemented and tested against
> [`docs/ARCH.md`](docs/ARCH.md): YANG 1.0/1.1 compiler (`internal/yang`),
> in-memory COW datastore (`internal/datastore`), RFC 7950/7951 codec
> (`internal/codec`), NETCONF-over-SSH server (`internal/netconf`), RESTCONF
> HTTP server (`internal/restconf`), runtime assembly (`internal/server`),
> embeddable SDK (`pkg/lighty`), CLI (`cmd/lighty`), embedded models
> (`models/`) and runnable examples (`examples/`). Local checks pass:
> `go build ./...`, `go vet ./...`, `go test ./...`, `bash scripts/acceptance.sh`
> (e2e) and `bash scripts/bench.sh`.

## Quick start (CLI)

```sh
go build -o bin/lighty ./cmd/lighty

bin/lighty version
# lighty 0.1.0-dev

bin/lighty yang validate --models models
# OK modules=<n> module-set-id=<64 hex>

bin/lighty serve --models models \
  --netconf-addr 127.0.0.1:8300 --restconf-addr 127.0.0.1:8181 \
  --username admin --password admin
# stdout prints exactly one line: LIGHTY READY
# SIGINT/SIGTERM -> graceful shutdown (5 s budget), exit 0
```

Flags (fixed contract, `docs/ARCH.md` §11): `--models <dir>` is optional for
`serve` — when omitted, only the embedded `models/std` + `models/examples` are
loaded; when given it must be an existing directory and adds/overrides YANG
modules from it. `--netconf-addr` (default `127.0.0.1:8300`),
`--restconf-addr` (default `127.0.0.1:8181`), `--username` (default `admin`),
`--password` (default `admin`), optional `--host-key <pem>` (otherwise an
ephemeral Ed25519 host key is generated). For `yang validate`, `--models <dir>`
is required. stdout carries only the contract lines (`LIGHTY READY`,
`OK modules=...`, `lighty <version>`); logs and diagnostics go to stderr.
Exit codes: 0 success, 1 runtime/validation failure, 2 usage error.

## Embedded SDK (~5 lines)

```go
cfg := lighty.DefaultConfig().
    WithNetconfAddr("127.0.0.1:8300").
    WithRestconfAddr("127.0.0.1:8181").
    WithCredentials("admin", "admin")
ctrl, err := lighty.Start(cfg)
if err != nil { return err }
defer ctrl.Stop(context.Background())

fmt.Println(ctrl.RestconfAddr(), ctrl.NetconfAddr())
tree, _ := ctrl.DataStore().Snapshot(lighty.DatastoreRunning)
```

- `DefaultConfig()` fills the CLI defaults; builder methods
  `WithModels`, `WithNetconfAddr`, `WithRestconfAddr`, `WithCredentials`
  (plus `WithDisableAuth`, `WithHostKeyPath`, `WithLogger`) return a modified
  `Config`. The same names exist as `lighty.Option` values for
  `lighty.Start(cfg, lighty.WithCredentials("u", "p"))`.
- Models are embedded in the binary (`models/std` + `models/examples`) and are
  always loaded; a working copy of this repository is **not** required at
  runtime. `WithModels("dir")` is optional and only adds/overrides additional
  YANG modules from directories (the same applies to CLI `serve --models`).
- `Start(cfg)` loads models and starts NETCONF + RESTCONF, returning once both
  listeners are bound. `New(cfg)` + `Controller.Start(ctx)` or
  `StartContext(ctx, cfg)` bound startup with a caller context.
- `Controller` exposes `Start(ctx)`, `Stop(ctx)` (idempotent; alias `Close`),
  `Wait()`, `NetconfAddr()`, `RestconfAddr()` (actual bound addresses, including
  `:0` ephemeral ports) and `DataStore()`.
- `DataStore` (public wrapper, no `internal/*` types in signatures):
  `Snapshot(ds)` returns a plain `*lighty.Tree` (`Node{Module, Name, Kind,
  Value, Values, Children, Entries, Raw}`); `Apply(ctx, ds, format, doc)` merges
  and `Replace(ctx, ds, format, doc)` replaces using RFC 7951 JSON or RFC 7950
  XML (`<config>`/`<data>` envelope); plus `Validate`, `Clear`, `Commit`,
  `DiscardChanges`. Datastores are `DatastoreRunning`, `DatastoreCandidate`,
  `DatastoreStartup`. In-process writes use the system session.
- `DisableAuth` is the only way to disable authentication; when false, empty
  credentials default to `admin/admin` and setting only one is an error.
- See [`examples/embed/main.go`](examples/embed/main.go).

## Performance (local measurement)

Measured with `bash scripts/bench.sh` (median of 3 runs per metric; loadgen
responses validated; benchmark server runs with `LIGHTY_DISABLE_ENCODE_CACHE=1`
so load runs measure codec/datastore work rather than document-cache hits;
`rss_mb` is serving-process VmRSS sampled after each loadgen run):

| Metric | Measured |
|---|---|
| `startup_ms` | 8.00 ms |
| `rss_mb` (serving, after load) | 17.80 MiB |
| `binary_mb` | 11.84 MiB |
| `netconf_rps` (get-config, 16 SSH sessions) | 9113 |
| `restconf_rps` (GET, 16 keep-alive workers) | 19252 |
| `yang_parse_ms` | 7.37 ms |

Environment: `go1.25.4 linux/amd64`, Linux 6.6.87.2-microsoft-standard-WSL2.
Exact metric definitions and tunables are in [`bench/README.md`](bench/README.md)
and `docs/ARCH.md` §10.3.

## Models

- `models/std/` — standard IETF/IANA modules embedded in the binary:
  `ietf-yang-types@2013-07-15`, `ietf-inet-types@2013-07-15`,
  `ietf-datastores@2018-02-14`, `ietf-interfaces@2018-02-20`,
  `ietf-ip@2018-02-22`, `iana-if-type@2023-01-26`,
  `ietf-netconf@2011-06-01`, `ietf-netconf-monitoring@2010-10-04`,
  `ietf-yang-library@2019-01-04`, `ietf-restconf@2017-01-26`.
- `models/examples/` — `example-system@2026-12-25.yang` (list/leaf/leaf-list/
  identity/choice/typedef/rpc plus leafref/union/augment/anydata),
  `example-augment@2026-12-25.yang` (cross-module augment), and
  `example-device@2026-12-25.yang` (compact device model).
- `models/manifest.json` — revision, namespace, source, sha256 and dependency
  closure for every shipped model. Revision selection rules are in
  `models/README.md`.

## Examples

| Path | What it shows |
|---|---|
| `examples/embed/main.go` | Embedded SDK, datastore snapshot, graceful stop |
| `examples/netconf/main.go` | NETCONF over SSH client (`subsystem netconf`, EOM) |
| `examples/restconf.sh` | curl walkthrough (host-meta, PUT/GET/DELETE, state) |
| `examples/data/*.json` | Sample `example-system` / `example-device` payloads |
| `examples/config.json` | Reference mapping of SDK config fields (`"models": []` means embedded models only; no extra directories) |

## Layout

| Path | Ownership |
|---|---|
| `docs/ARCH.md` | Architecture and frozen contracts (single source of truth) |
| `docs/research/` | Upstream lighty / protocol scope research (read-only input) |
| `internal/model` | Frozen shared types: schema, data tree, path, value, edit, error, event |
| `internal/api` | Frozen cross-package interfaces |
| `internal/value` | Shared scalar parse/normalize/validate layer |
| `internal/yang` | YANG 1.0/1.1 parser, module loader, schema compiler |
| `internal/datastore` | In-memory running/candidate/startup engine, transactions, locks |
| `internal/codec` | XML (RFC 7950) / JSON (RFC 7951) codec |
| `internal/netconf` | NETCONF over SSH server (RFC 6241/6242/6022) |
| `internal/restconf` | RESTCONF HTTP server (RFC 8040) |
| `internal/server` | Runtime assembly, EventBus, RPC registry, StateProvider, auth, lifecycle |
| `pkg/lighty` | Public embeddable Go SDK |
| `cmd/lighty` | Single-binary CLI (`serve`, `yang validate`, `version`) |
| `models/`, `examples/` | Embedded YANG models and runnable examples |
| `bench/`, `scripts/bench.sh` | Benchmark harness and load generator |
| `e2e/` | Black-box end-to-end tests (`-tags=e2e`) |

## Development

```sh
make build        # bin/lighty + bin/lighty-bench
make test         # go test ./... (unit/contract tests; e2e is behind -tags=e2e)
make test-harness # python3 bench/test_harness.py + bench/test_seed.py
make vet          # go vet ./...
make e2e          # go test -tags=e2e ./e2e/... (black-box; requires build)
make bench        # build + bash scripts/bench.sh
make check        # test + test-harness + vet
```
