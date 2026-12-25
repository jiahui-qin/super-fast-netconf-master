# models/

YANG models shipped with lighty-go. `models.go` embeds `std/` and `examples/`
into the binary via `go:embed`.

- `std/` — standard IETF/IANA models (embedded; populated in M4).
- `examples/` — `example-system@2026-12-25.yang` (minimal P0, relative
  augment/relative leafref) and `example-augment@2026-12-25.yang` (absolute
  cross-module augment), plus planned P1 companions (see `examples/README.md`).
- `manifest.json` (planned M4) — name, revision, namespace, source, sha256 and
  dependencies for every shipped model.

## Module revision resolution (single algorithm; docs/ARCH.md §7.2)

1. Candidates are keyed by `(name, revision)` across the embedded set and all
   `--models` directories (recursive `*.yang`). A directory file with the same
   `(name, revision)` replaces the embedded file. Two directory files with the
   same `(name, revision)` are a load error naming both paths.
2. At most **one active revision per module name** is compiled into `Schema`
   (`Schema.ModuleIndex` is keyed by name).
3. Active revision selection is a fixed point:
   - start with the latest revision (lexicographic revision date; `""` sorts
     first) present among candidates for each module name;
   - if any active module has an explicit `import ... { revision-date R; }`,
     the imported module's active revision becomes `R` and the scan repeats
     (bounded iterations; changing an active revision re-scans its imports);
   - two active modules pinning different revisions of the same module name,
     or a pin to a missing `(name, R)`, is a load error listing the importers.
   - an import without `revision-date` uses the active revision (latest unless
     pinned by an explicit import).
4. Unselected candidate revisions are ignored (not errors). A newer revision in
   `--models` therefore overrides an older embedded revision unless an active
   module pins the older revision explicitly.
5. `ModuleSetID` is derived from the active modules (docs/ARCH.md §4.2).

MVP: `Module.Features` lists every declared feature (sorted); schema is not
pruned by `if-feature`; `Import`-only modules are not separately modelled.
