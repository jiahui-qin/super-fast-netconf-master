# examples/

Runnable examples and sample data for lighty-go.

| Path | What it shows |
|---|---|
| `embed/main.go` | Five-line embedded SDK: `DefaultConfig` + `With*` builder options + `Start(cfg)`, addresses, running snapshot, `Wait`/`Stop`. `go run ./examples/embed` from the repo root. |
| `netconf/main.go` | Minimal NETCONF over SSH client (`x/crypto/ssh`, `subsystem netconf`, EOM framing): hello, `get-config`, `close-session`. `go run ./examples/netconf --addr 127.0.0.1:8300 --user admin --password admin`. |
| `restconf.sh` | curl walkthrough: host-meta, PUT/GET/DELETE data, list entry, `content=nonconfig` yang-library and netconf-state. `bash examples/restconf.sh`. |
| `data/example-system.json` | Sample `example-system` configuration (RFC 7951 JSON) used by `restconf.sh`. |
| `data/example-device.json` | Sample `example-device` configuration (typedef, list/key, leaf-list, choice, identityref). |
| `config.json` | Reference mapping of `lighty.Config` fields / builder options (`WithModels`, `WithNetconfAddr`, `WithRestconfAddr`, `WithCredentials`, `WithHostKeyPath`, `WithDisableAuth`). `"models": []` means embedded models only (no extra directories); `--models` / `WithModels` are optional. The CLI itself is flag-only (docs/ARCH.md §11). |

The example YANG models live in `models/examples/`; standard models in
`models/std/`.

Quick start:

```sh
go build -o bin/lighty ./cmd/lighty
bin/lighty serve --models models --username admin --password admin &
# wait for LIGHTY READY on stdout, then:
bash examples/restconf.sh
go run ./examples/netconf
```
