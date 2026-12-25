# models/

YANG models shipped with lighty-go. `models.go` embeds `std/` and `examples/`
into the binary via `go:embed`.

- `std/` — standard IETF/IANA models (embedded).
- `examples/` — example-system and companion models (embedded).
- `manifest.json` (planned) — name, revision, namespace, source, sha256 and
  dependencies for every shipped model.

Runtime `--models <dir>` / `Config.Models` directories are loaded in addition
to the embedded set; a module with the same name and revision in a directory
replaces the embedded copy, and newer revisions may be selected according to
YANG revision resolution rules (docs/ARCH.md).
