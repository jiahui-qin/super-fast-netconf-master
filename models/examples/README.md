# Example YANG models

All files here are embedded (`models.Builtin`) and loaded by default; they are
self-contained except `example-augment`, which imports `example-system`. No
`--models` directory or SDK `WithModels` call is required to use them; those
options only add or override models from external directories.

## Shipped

- `example-system@2026-12-25.yang` — minimal P0 model: typedef,
  grouping/uses/refine, container/presence, list/key (`max-elements 64`),
  leaf and leaf-list, choice/case, identity/identityref, enumeration, bits,
  boolean, empty, decimal64, binary, union, absolute leafref (`parent`),
  relative leafref (`sibling-name`, `../name`), instance-identifier, relative
  augment (inside `container system`: `augment interface { leaf description; }`),
  rpc (`reset-interface`), top-level notification and anydata. The committed
  32-interface benchmark seed (`bench/data/seed.json`) stays valid. Defaults are
  normalized by the YANG compiler via `internal/value.ParseDefault` with the
  module's prefix→module map (`default ethernet` → `example-system:ethernet`).
- `example-augment@2026-12-25.yang` — absolute cross-module augment fixture
  (Y-04): imports `example-system` (prefix `exsys`, revision-date
  `2026-12-25`) and augments `/exsys:system/exsys:interface` with leaf
  `qos-policy`; augmented nodes are owned by QName module `example-augment`.
- `example-device@2026-12-25.yang` — compact device model for SDK and CLI
  examples: typedef `device-name`, identities `device-role`/`router`/`switch`,
  leaf-list `tag`, list `device` (key `name`, choice `management`, defaults),
  leaf `location`, rpc `reboot-device` with a leafref input. Sample payload:
  `examples/data/example-device.json`.

## Parser requirement (MVP, docs/ARCH.md §7.2)

Whatever is committed under `models/examples` is embedded and loaded by
default. The MVP YANG parser MUST at least parse and structurally retain every
statement used in committed models (including P1 statements such as `action`,
`feature`, `must`, `when`, `anydata`, `leaf-list default`, `choice default`,
`require-instance false`, `unique`); P1 runtime semantics (feature pruning,
must/when evaluation, action invocation, nested notifications) stay P1.
`Module.Features` lists every declared feature (sorted) in MVP.

## Planned (P1, not yet committed)

- `example-p1@2026-12-25.yang` — companion P1 constructs: `action ping` under
  `system/interface` (QName **`example-p1:ping`**, matching
  `server.ExamplePing`), `feature qos` + `if-feature`, `must`/`when`, nested
  notification.
- `example-ext@2026-12-25.yang` — extension declaration/usage + unknown
  extension tolerance fixture.
- `example-deviations@2026-12-25.yang` — deviation
  (not-supported/replace/add/delete).
